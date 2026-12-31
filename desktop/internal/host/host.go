// Package host decides where a command of the agent-sandbox CLI runs: on this
// machine, or over SSH on another one (desktop spec 5.7).
package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// endTimeout is how long a cancelled command may take to end by itself.
const endTimeout = 3 * time.Second

// Kind says what has to happen before a host can be used.
type Kind string

// Kinds of an Error.
const (
	Disconnected Kind = "disconnected" // not reachable now; trying again may help
	Login        Kind = "login"        // ssh has to ask the user something
	HostKey      Kind = "hostkey"      // another host key than before
	Off          Kind = "off"          // the user disconnected it
	Setup        Kind = "setup"        // no agent-sandbox there that the app can use
)

// Error is a host that cannot be used at the moment.
type Error struct {
	Kind Kind
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

// KindOf returns the kind of the Error in err, or "".
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

// maxOutput bounds what a command may print, since a remote host could send
// output without end.
const maxOutput = 32 << 20

var errTooMuch = errors.New("the command printed too much")

// limited does not embed its buffer, whose ReadFrom has no limit.
type limited struct{ b bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if l.b.Len()+len(p) > maxOutput {
		return 0, errTooMuch
	}
	return l.b.Write(p)
}

type result struct {
	stdout []byte
	stderr string
	code   int
}

// run runs cmd in a process group of its own. When its context ends, it gets
// SIGTERM; with group, so does the whole process group, and whatever is left
// of it is killed then.
func run(ctx context.Context, cmd *exec.Cmd, group bool) (result, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if group {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = endTimeout
	}
	var stdout, stderr limited
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if group && ctx.Err() != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // what ignored SIGTERM, if anything
	}
	r := result{stdout: stdout.b.Bytes()}
	r.stderr = strings.ReplaceAll(strings.TrimSpace(stderr.b.String()), "\r\n", "\n") // ssh ends its lines this way
	if ctx.Err() != nil && err != nil {
		return r, ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		r.code = exit.ExitCode()
		return r, nil
	}
	// The process ended, but something it started still holds its output.
	if errors.Is(err, exec.ErrWaitDelay) {
		return r, nil
	}
	return r, err
}

// failure describes an agent-sandbox command that did not succeed.
func failure(command string, r result) error {
	if r.stderr != "" {
		return fmt.Errorf("agent-sandbox %s: %s", command, r.stderr)
	}
	return fmt.Errorf("agent-sandbox %s: exit status %d", command, r.code)
}

// terminal is the environment for a command in a terminal tab.
func terminalEnv(env []string, dir string) []string {
	return append(append([]string{}, env...), "PWD="+dir, "TERM=xterm-256color", "COLORTERM=truecolor")
}

// noProject is where commands run that belong to no project.
func noProject() string { return os.TempDir() }
