// Package terminal runs interactive commands, each in its own host PTY
// (desktop spec 5.4).
package terminal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"

	"github.com/creack/pty"
)

// Output the window has not drawn yet is bounded, so a command that prints a
// lot slows down instead of freezing the window, and Ctrl-C takes effect soon.
const (
	maxUnacked = 128 << 10 // on its way to the window
	maxPending = 128 << 10 // read, and waiting for the window
	maxChunk   = 64 << 10  // in one Output call
)

// maxHeld bounds the output kept while waiting for Options.After.
const maxHeld = 64 << 10

// Options are a new terminal's options.
type Options struct {
	Cols, Rows uint16
	// After is the text of the line the output starts after, "" for none. If
	// it never comes, the output before it is passed on at the end.
	After string
	// Detached means that closing the terminal ends nothing that matters, so
	// quitting the app neither asks about it nor waits for it.
	Detached bool
}

// Handler receives a terminal's output and its end. Its methods are called
// from one goroutine per terminal, Exited last.
type Handler interface {
	Output(id string, data []byte)
	Exited(id string, code int)
}

// Manager owns the open terminals.
type Manager struct {
	handler Handler

	mu    sync.Mutex
	next  int
	terms map[string]*term
	// closed refuses new terminals once CloseAll has begun.
	closed bool
}

type term struct {
	cmd      *exec.Cmd
	tty      *os.File
	detached bool
	done     chan struct{}

	after string // Options.After until it was seen; only read uses these two
	held  []byte

	mu      sync.Mutex
	changed *sync.Cond // any of the fields below
	pending []byte
	eof     bool
	unacked int
	closing bool // no longer waits for the window
	discard bool // the window is gone
	code    int  // exit code, set before done is closed
}

// NewManager returns a Manager that reports to h.
func NewManager(h Handler) *Manager {
	return &Manager{handler: h, terms: map[string]*term{}}
}

// Start runs cmd in a new PTY and returns the terminal's ID.
func (m *Manager) Start(cmd *exec.Cmd, o Options) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return "", errors.New("the app is closing")
	}
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: o.Cols, Rows: o.Rows})
	if err != nil {
		return "", err
	}
	m.next++
	id := strconv.Itoa(m.next)
	t := &term{cmd: cmd, tty: tty, detached: o.Detached, after: o.After, done: make(chan struct{})}
	t.changed = sync.NewCond(&t.mu)
	m.terms[id] = t
	go t.read()
	go m.send(id, t)
	return id, nil
}

// read collects output until the command and everything it started closed the
// PTY. A PTY hands out at most 4 KB at a time; what gathers while the window is
// busy is sent in one piece.
func (t *term) read() {
	buf := make([]byte, 32<<10)
	for {
		n, err := t.tty.Read(buf)
		data := t.skip(buf[:n], err != nil)
		t.mu.Lock()
		if !t.discard {
			t.pending = append(t.pending, data...)
		}
		t.eof = err != nil // EIO on Linux, EOF on macOS
		t.changed.Broadcast()
		for len(t.pending) >= maxPending && !t.discard {
			t.changed.Wait()
		}
		t.mu.Unlock()
		if err != nil {
			break
		}
	}
	_ = t.cmd.Wait()
	t.code = t.cmd.ProcessState.ExitCode()
	if ws, ok := t.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		t.code = 128 + int(ws.Signal())
	}
	close(t.done)
}

// skip returns what of data to pass on: nothing until the line with t.after.
func (t *term) skip(data []byte, end bool) []byte {
	if t.after == "" {
		return data
	}
	t.held = append(t.held, data...)
	if i := bytes.Index(t.held, []byte(t.after)); i >= 0 {
		if j := bytes.IndexByte(t.held[i:], '\n'); j >= 0 {
			data, t.held, t.after = t.held[i+j+1:], nil, ""
			return data
		}
	}
	if end {
		return t.held
	}
	if n := len(t.held) - maxHeld; n > 0 {
		t.held = append(t.held[:0], t.held[n:]...)
	}
	return nil
}

// next returns the next piece of output, or nil at the end.
func (t *term) next() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.pending) == 0 && !t.eof || len(t.pending) > 0 && t.unacked >= maxUnacked && !t.closing {
		t.changed.Wait()
	}
	n := min(len(t.pending), maxChunk)
	if n == 0 {
		return nil
	}
	data := append([]byte(nil), t.pending[:n]...)
	t.pending = append(t.pending[:0], t.pending[n:]...)
	t.unacked += n
	t.changed.Broadcast()
	return data
}

// send passes the output on and reports the command's end.
func (m *Manager) send(id string, t *term) {
	for data := t.next(); data != nil; data = t.next() {
		m.handler.Output(id, data)
	}
	<-t.done
	m.mu.Lock()
	delete(m.terms, id)
	m.mu.Unlock()
	_ = t.tty.Close()
	m.handler.Exited(id, t.code)
}

func (m *Manager) get(id string) (*term, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.terms[id]
	if !ok {
		return nil, fmt.Errorf("terminal %q is not open", id)
	}
	return t, nil
}

// Write sends input to the terminal.
func (m *Manager) Write(id string, data []byte) error {
	t, err := m.get(id)
	if err != nil {
		return err
	}
	_, err = t.tty.Write(data)
	return err
}

// Resize sets the terminal's size.
func (m *Manager) Resize(id string, cols, rows uint16) error {
	t, err := m.get(id)
	if err != nil {
		return err
	}
	return pty.Setsize(t.tty, &pty.Winsize{Cols: cols, Rows: rows})
}

// Ack reports that the window has drawn n bytes of output.
func (m *Manager) Ack(id string, n int) error {
	t, err := m.get(id)
	if err != nil {
		return nil // it ended meanwhile
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.unacked = max(0, t.unacked-max(0, n))
	t.changed.Broadcast()
	return nil
}

// Close asks the command to end with SIGTERM. Its output is read until it
// exits, so the CLI can finish its post-session scan; Exited reports the end.
func (m *Manager) Close(id string) error {
	t, err := m.get(id)
	if err != nil {
		return err
	}
	t.close(false)
	return nil
}

func (t *term) close(discard bool) {
	t.mu.Lock()
	t.closing = true
	if discard {
		t.discard, t.pending = true, nil
	}
	t.changed.Broadcast()
	t.mu.Unlock()
	_ = t.cmd.Process.Signal(syscall.SIGTERM)
}

// Busy returns the number of open terminals that are not detached.
func (m *Manager) Busy() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, t := range m.terms {
		if !t.detached {
			n++
		}
	}
	return n
}

// CloseAll closes every terminal, refuses new ones and waits until all
// commands have exited, except for detached ones, or ctx ends. It drops their remaining output: while the
// app quits, its window takes no more events and a Handler call may block.
func (m *Manager) CloseAll(ctx context.Context) error {
	m.mu.Lock()
	m.closed = true
	var open []*term
	for _, t := range m.terms {
		open = append(open, t)
	}
	m.mu.Unlock()
	for _, t := range open {
		t.close(true)
	}
	for _, t := range open {
		if t.detached {
			continue
		}
		select {
		case <-t.done:
		case <-ctx.Done():
			return fmt.Errorf("sessions are still ending: %w", ctx.Err())
		}
	}
	return nil
}
