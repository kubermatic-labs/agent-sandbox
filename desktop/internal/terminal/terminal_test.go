package terminal

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// recorder collects output and acknowledges it unless told not to.
type recorder struct {
	m     *Manager
	noAck bool

	mu   sync.Mutex
	out  bytes.Buffer
	exit chan int
}

func newRecorder() *recorder {
	r := &recorder{exit: make(chan int, 10)}
	r.m = NewManager(r)
	return r
}

func (r *recorder) Output(id string, data []byte) {
	r.mu.Lock()
	r.out.Write(data)
	r.mu.Unlock()
	if !r.noAck {
		_ = r.m.Ack(id, len(data))
	}
}

func (r *recorder) Exited(_ string, code int) { r.exit <- code }

func (r *recorder) output() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.out.String()
}

func (r *recorder) start(t *testing.T, script string) string {
	t.Helper()
	id, err := r.m.Start(exec.Command("sh", "-c", script), Options{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (r *recorder) waitFor(t *testing.T, s string) {
	t.Helper()
	for range 500 {
		if strings.Contains(r.output(), s) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %q in %q", s, r.output())
}

func (r *recorder) waitExit(t *testing.T) int {
	t.Helper()
	select {
	case code := <-r.exit:
		return code
	case <-time.After(10 * time.Second):
		t.Fatal("still running")
		return 0
	}
}

func TestInteractive(t *testing.T) {
	r := newRecorder()
	id := r.start(t, `stty size; read x; echo "got $x"; stty size; exit 7`)
	r.waitFor(t, "24 80")
	if err := r.m.Resize(id, 100, 30); err != nil {
		t.Fatal(err)
	}
	if err := r.m.Write(id, []byte("hello\r")); err != nil {
		t.Fatal(err)
	}
	if code := r.waitExit(t); code != 7 {
		t.Errorf("exit %d", code)
	}
	if out := r.output(); !strings.Contains(out, "got hello") || !strings.Contains(out, "30 100") {
		t.Errorf("output %q", out)
	}
	if err := r.m.Write(id, []byte("x")); err == nil {
		t.Error("wrote to an ended terminal")
	}
}

// A window that stops drawing stops the command, not the app.
func TestOutputWaitsForTheWindow(t *testing.T) {
	r := newRecorder()
	r.noAck = true
	id := r.start(t, "head -c 5000000 /dev/zero | tr '\\0' x; echo; echo end")
	time.Sleep(300 * time.Millisecond)
	before := len(r.output())
	if before == 0 || before > maxUnacked+maxChunk {
		t.Fatalf("%d bytes without an acknowledgement", before)
	}
	for !strings.Contains(r.output(), "end") {
		_ = r.m.Ack(id, maxUnacked)
		time.Sleep(time.Millisecond)
	}
	r.waitExit(t)
}

// Closing a tab must let the CLI finish its scan, even if the window no
// longer draws.
func TestCloseReadsToTheEnd(t *testing.T) {
	r := newRecorder()
	r.noAck = true
	id := r.start(t, `trap 'head -c 2000000 /dev/zero | tr "\0" x; echo scanned; exit 3' TERM; echo ready; while :; do sleep 0.05; done`)
	r.waitFor(t, "ready")
	if err := r.m.Close(id); err != nil {
		t.Fatal(err)
	}
	if code := r.waitExit(t); code != 3 || !strings.HasSuffix(r.output(), "scanned\r\n") {
		t.Errorf("exit %d after %d bytes", code, len(r.output()))
	}
}

func TestCloseAll(t *testing.T) {
	r := newRecorder()
	for range 3 {
		r.start(t, "sleep 60")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.m.CloseAll(ctx); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if code := r.waitExit(t); code != 143 {
			t.Errorf("exit %d", code)
		}
	}
	if _, err := r.m.Start(exec.Command("true"), Options{Cols: 80, Rows: 24}); err == nil || r.m.Busy() != 0 {
		t.Errorf("started a terminal while closing: %v, %d open", err, r.m.Busy())
	}
}

func TestCloseAllGivesUp(t *testing.T) {
	r := newRecorder()
	id := r.start(t, `trap "" TERM; echo ready; read x`)
	r.waitFor(t, "ready")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := r.m.CloseAll(ctx); err == nil {
		t.Error("no error for a session that does not end")
	}
	_ = r.m.Write(id, []byte("\r"))
	r.waitExit(t)
}

// A window that is going away may block a Handler call for good. The commands
// must still be able to print everything and end.
func TestCloseAllWithBlockedWindow(t *testing.T) {
	r := newRecorder()
	blocked := blockingHandler{started: make(chan struct{}, 100)}
	r.m = NewManager(blocked)
	r.start(t, `trap 'head -c 2000000 /dev/zero | tr "\0" x; exit 0' TERM; echo ready; while :; do sleep 0.05; done`)
	<-blocked.started
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.m.CloseAll(ctx); err != nil {
		t.Error(err)
	}
}

type blockingHandler struct{ started chan struct{} }

func (b blockingHandler) Output(string, []byte) {
	b.started <- struct{}{}
	select {}
}

func (blockingHandler) Exited(string, int) {}

// Startup files on a remote host may print anything before the command does.
func TestOutputStartsAfterTheMarker(t *testing.T) {
	for name, tt := range map[string]struct{ script, want string }{
		"noise":           {"echo welcome; printf 'no newline'; echo MARK; echo real; echo MARK", "real\r\nMARK\r\n"},
		"in pieces":       {"printf MA; sleep 0.2; printf RK; sleep 0.2; echo; echo real", "real\r\n"},
		"much noise":      {"head -c 300000 /dev/zero | tr '\\0' x; echo; echo MARK; echo real", "real\r\n"},
		"never":           {"echo command not found; exit 127", "command not found\r\n"},
		"nothing follows": {"echo MARK", ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRecorder()
			if _, err := r.m.Start(exec.Command("sh", "-c", tt.script), Options{Cols: 80, Rows: 24, After: "MARK"}); err != nil {
				t.Fatal(err)
			}
			r.waitExit(t)
			if got := r.output(); got != tt.want {
				t.Errorf("%q, want %q", got, tt.want)
			}
		})
	}
}

func TestQuittingDoesNotWaitForDetached(t *testing.T) {
	r := newRecorder()
	if _, err := r.m.Start(exec.Command("sh", "-c", `trap "" TERM; echo ready; sleep 3`), Options{Cols: 80, Rows: 24, Detached: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, "ready")
	if r.m.Busy() != 0 {
		t.Error("counted as busy")
	}
	begin := time.Now()
	if err := r.m.CloseAll(context.Background()); err != nil || time.Since(begin) > time.Second {
		t.Errorf("%v after %s", err, time.Since(begin))
	}
}
