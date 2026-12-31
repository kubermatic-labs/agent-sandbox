package ptytest

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Term is a command in a terminal of its own.
type Term struct {
	t      *testing.T
	Cmd    *exec.Cmd
	master *os.File
	done   chan struct{}

	mu  sync.Mutex
	out strings.Builder
}

// Start runs cmd as the leader of a new terminal session. The test's cleanup
// closes the terminal and kills the command.
func Start(t *testing.T, cmd *exec.Cmd, cols, rows int) *Term {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	term := &Term{t: t, Cmd: cmd, master: master, done: make(chan struct{})}
	term.Resize(cols, rows)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = slave.Close()
	go term.read()
	go func() {
		_ = cmd.Wait()
		close(term.done)
	}()
	t.Cleanup(func() {
		term.Close()
		_ = cmd.Process.Kill()
		<-term.done
	})
	return term
}

func (term *Term) read() {
	buf := make([]byte, 32<<10)
	for {
		n, err := term.master.Read(buf)
		term.mu.Lock()
		term.out.Write(buf[:n])
		term.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// Output is everything the terminal received so far, escape sequences included.
func (term *Term) Output() string {
	term.mu.Lock()
	defer term.mu.Unlock()
	return term.out.String()
}

// WaitFor waits until the terminal received s.
func (term *Term) WaitFor(s string) {
	term.t.Helper()
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if strings.Contains(term.Output(), s) {
			return
		}
	}
	term.t.Fatalf("the terminal never showed %q; it got %q", s, term.Output())
}

// Type sends s as keyboard input.
func (term *Term) Type(s string) {
	term.t.Helper()
	if _, err := term.master.WriteString(s); err != nil {
		term.t.Fatal(err)
	}
}

// Resize changes the terminal's size.
func (term *Term) Resize(cols, rows int) {
	term.t.Helper()
	ws := &unix.Winsize{Col: uint16(cols), Row: uint16(rows)}
	if err := unix.IoctlSetWinsize(int(term.master.Fd()), unix.TIOCSWINSZ, ws); err != nil {
		term.t.Fatal(err)
	}
}

// Close hangs up the terminal, as a dropped connection does.
func (term *Term) Close() { _ = term.master.Close() }

// Wait returns the command's exit code, -1 if a signal ended it.
func (term *Term) Wait() int {
	term.t.Helper()
	select {
	case <-term.done:
	case <-time.After(60 * time.Second):
		term.t.Fatalf("the command did not end; the terminal got %q", term.Output())
	}
	return term.Cmd.ProcessState.ExitCode()
}
