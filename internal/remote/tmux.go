package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Each session has a tmux server of its own. An agent that found a way into
// its server would not reach another session, each session keeps the
// environment of its own login, and each one's unit can be stopped alone.
//
// tmuxConfig is that server's whole configuration: -f keeps tmux from reading
// the system's and the user's. The program in the session is the adversary.
// Its output must not write the clipboard (set-clipboard, allow-passthrough)
// or rename anything, and without key and mouse bindings no input runs a tmux
// command, except that the wheel scrolls back where the program does not use
// the mouse. No format here contains text the program controls.
const tmuxConfig = `set-option -s set-clipboard off
set-option -g allow-passthrough off
set-option -g allow-rename off
set-option -g automatic-rename off
set-option -g set-titles off
set-option -g remain-on-exit off
set-option -g status off
set-option -g prefix None
set-option -g prefix2 None
unbind-key -a -T prefix
unbind-key -a -T root
unbind-key -a -T copy-mode
unbind-key -a -T copy-mode-vi
set-option -g mode-keys emacs
bind-key -T root WheelUpPane if-shell -F "#{||:#{alternate_on},#{||:#{pane_in_mode},#{mouse_any_flag}}}" "send-keys -M" "copy-mode -e"
bind-key -T copy-mode WheelUpPane send-keys -N 5 -X scroll-up
bind-key -T copy-mode WheelDownPane send-keys -N 5 -X scroll-down
bind-key -T copy-mode Any send-keys -X cancel
set-option -g mouse on
set-option -s focus-events on
set-option -s escape-time 20
set-option -g window-size latest
set-option -g history-limit 10000
set-option -g default-terminal tmux-256color
set-option -as terminal-features ",*:RGB"
set-environment -g COLORTERM truecolor
`

// tmuxSession is the name of the only session on each server.
const tmuxSession = "asb"

// tmuxTimeout bounds tmux and systemd calls other than attaching.
const tmuxTimeout = 10 * time.Second

var tmuxVersionRE = regexp.MustCompile(`^tmux ((?:next-)?([0-9]+)\.([0-9]+)[a-z0-9.-]*)\n?$`)

// parseTmuxVersion returns the version `tmux -V` printed, or "" if it is older
// than 3.3: allow-passthrough does not exist there, so a program's output
// would reach the terminal unfiltered.
func parseTmuxVersion(out string) string {
	m := tmuxVersionRE.FindStringSubmatch(out)
	if m == nil {
		return ""
	}
	major, _ := strconv.Atoi(m[2])
	minor, _ := strconv.Atoi(m[3])
	if major < 3 || major == 3 && minor < 3 {
		return ""
	}
	return m[1]
}

// findTmux returns tmux's path and version, or "" if there is no usable one.
func findTmux(ctx context.Context) (bin, version string) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		return "", ""
	}
	out, err := output(ctx, bin, "-V")
	if err != nil {
		return "", ""
	}
	if version = parseTmuxVersion(string(out)); version == "" {
		return "", ""
	}
	return bin, version
}

// startArgs is the tmux command line that starts session id detached. exe and
// its arguments are separate words, so tmux runs them without a shell. The
// session's directory is not passed: tmux expands formats in -c, and
// `#(command)` in a directory name would run.
func (s *store) startArgs(id, exe string, cols, rows int) []string {
	return []string{
		"-u", "-S", s.socket(id), "-f", s.confPath(id),
		"new-session", "-d", "-s", tmuxSession, "-x", strconv.Itoa(cols), "-y", strconv.Itoa(rows),
		"--", exe, SessionCommand, id,
	}
}

// clientArgs is a tmux command line on session id's server; -N keeps tmux from
// starting one.
func (s *store) clientArgs(id string, args ...string) []string {
	return append([]string{"-N", "-u", "-S", s.socket(id), "-f", "/dev/null"}, args...)
}

func (s *store) attachArgs(id string) []string {
	return s.clientArgs(id, "attach-session", "-t", "="+tmuxSession)
}

// scopeArgs is the systemd-run command line that runs args in a unit of the
// user's service manager, so they outlive the login. A scope, unlike a
// service, inherits the environment: it is never copied into a unit.
func scopeArgs(id string, args ...string) []string {
	return append([]string{"--user", "--scope", "--quiet", "--collect", "--unit=" + unitName(id), "--"}, args...)
}

func unitName(id string) string { return "agent-sandbox-remote-" + id }

// tmuxEnv is this process's environment without the marks of a tmux session it
// may itself run in, and with a terminal type tmux can use.
func tmuxEnv() []string {
	var out []string
	term := false
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		switch {
		case k == "TMUX" || k == "TMUX_PANE":
			continue
		case k == "TERM" && (v == "" || v == "dumb" || v == "unknown"):
			continue
		case k == "TERM":
			term = true
		}
		out = append(out, kv)
	}
	if !term {
		out = append(out, "TERM=xterm-256color")
	}
	return out
}

// output runs a short command and returns its stdout. The error carries its
// stderr.
func output(ctx context.Context, bin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, tmuxTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = tmuxEnv()
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if msg := strings.TrimSpace(stderr.String()); err != nil && msg != "" {
		err = fmt.Errorf("%w: %s", err, msg)
	}
	return stdout.Bytes(), err
}

// startTmux starts session id in a tmux server of its own, in the user's
// service manager if there is one.
func (s *store) startTmux(ctx context.Context, bin, id string, cols, rows int) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.confPath(id), []byte(tmuxConfig), 0o600); err != nil {
		return err
	}
	defer func() { _ = os.Remove(s.confPath(id)) }()
	args := s.startArgs(id, exe, cols, rows)
	scopeErr := exec.ErrNotFound
	if systemdRun, err := exec.LookPath("systemd-run"); err == nil {
		if _, scopeErr = output(ctx, systemdRun, scopeArgs(id, append([]string{bin}, args...)...)...); scopeErr == nil {
			return nil
		}
	}
	// Without a service manager the session ends when the host ends the
	// login's processes; the app knows that from the check operation. If the
	// first try got further than it seems, tmux refuses the second session.
	if _, err := output(ctx, bin, args...); err != nil {
		return errors.Join(fmt.Errorf("starting tmux: %w", err), scopeErr)
	}
	return nil
}

// attached reports whether a terminal shows session id.
func (s *store) attached(ctx context.Context, bin, id string) bool {
	out, err := output(ctx, bin, s.clientArgs(id, "list-sessions", "-F", "#{session_attached}")...)
	n := strings.TrimSpace(string(out))
	return err == nil && n != "" && n != "0"
}

// saveLast keeps the end of the session's screen. The messages the CLI prints
// last, such as an error or scan findings, would otherwise vanish with tmux.
func (s *store) saveLast(ctx context.Context, bin, id string) error {
	// Let tmux read what was just printed.
	time.Sleep(100 * time.Millisecond)
	out, err := output(ctx, bin, s.clientArgs(id, "capture-pane", "-p", "-e", "-S", "-200", "-t", "="+tmuxSession+":")...)
	if err != nil {
		return err
	}
	return os.WriteFile(s.lastPath(id), append(bytes.TrimRight(out, " \n"), '\n'), 0o600)
}
