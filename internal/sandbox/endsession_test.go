package sandbox

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"k8c.io/agent-sandbox/internal/engine"
)

// hangupEngine's exec client gets signals and exits with code.
type hangupEngine struct {
	engine.Engine
	signal syscall.Signal
	code   int
	err    error
	endErr error
	ended  []string
}

func (e *hangupEngine) Exec(context.Context, engine.Stdio, engine.ExecSpec) (int, error) {
	if e.signal != 0 {
		// Go delivers signals to every channel at once.
		seen := make(chan os.Signal, 1)
		signal.Notify(seen, e.signal)
		defer signal.Stop(seen)
		_ = syscall.Kill(os.Getpid(), e.signal)
		<-seen
		time.Sleep(10 * time.Millisecond)
	}
	return e.code, e.err
}

func (*hangupEngine) RetriesExecOn125() bool { return false }

func (e *hangupEngine) EndSession(ctx context.Context, container, session string, uid, gid int) error {
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("not bounded")
	}
	e.ended = append(e.ended, container+" "+session)
	return e.endErr
}

func TestExecEndsSignalledSession(t *testing.T) {
	for _, tc := range []struct {
		name string
		e    hangupEngine
		want bool
	}{
		{"normal exit", hangupEngine{code: 3}, false},
		{"terminal closed", hangupEngine{signal: syscall.SIGHUP, code: 1}, true},
		{"terminated", hangupEngine{signal: syscall.SIGTERM, code: 1}, true},
		{"client died first", hangupEngine{code: 129}, true},
		{"never started", hangupEngine{code: -1, err: errors.New("no podman")}, false},
		{"end fails", hangupEngine{code: 143, endErr: errors.New("boom")}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			s := &Sandbox{Engine: &tc.e, Log: &log, Container: "c", Session: "id", ensured: true}
			code, _ := s.Exec(context.Background(), execArgv)
			if code != tc.e.code {
				t.Errorf("code = %d, want %d", code, tc.e.code)
			}
			if got := strings.Join(tc.e.ended, ","); (got == "c id") != tc.want || (got != "") != tc.want {
				t.Errorf("ended %q, want %v", got, tc.want)
			}
			if warned := strings.Contains(log.String(), "may still be running"); warned != (tc.e.endErr != nil) {
				t.Errorf("log %q", log.String())
			}
		})
	}
}
