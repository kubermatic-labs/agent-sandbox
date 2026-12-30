package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"k8c.io/agent-sandbox/internal/ptytest"
)

// The test binary stands in for agent-sandbox: with _remote or _remote-session
// it runs this package's code, with $ASB_FAKE_CLI as the CLI.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && (os.Args[1] == "_remote" || os.Args[1] == SessionCommand) {
		cli := func(args []string) int {
			cmd := exec.Command("sh", "-c", os.Getenv("ASB_FAKE_CLI"), "agent-sandbox")
			cmd.Args = append(cmd.Args, args...)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
			_ = cmd.Run()
			return cmd.ProcessState.ExitCode()
		}
		if os.Args[1] == "_remote" {
			os.Exit(Main(context.Background(), os.Args[2:], os.Stdout, os.Stderr, cli))
		}
		os.Exit(SessionMain(context.Background(), os.Args[2], os.Stderr, cli))
	}
	os.Exit(m.Run())
}

type host struct {
	t   *testing.T
	dir string
}

// newHost is a host with directories of its own, where sessions run script.
func newHost(t *testing.T, script string) *host {
	t.Helper()
	if bin, _ := findTmux(context.Background()); bin == "" {
		t.Skip("no tmux 3.3 or newer")
	}
	setDirs(t)
	t.Setenv("ASB_FAKE_CLI", script)
	h := &host{t: t, dir: t.TempDir()}
	t.Cleanup(func() {
		s, err := openStore()
		if err != nil {
			t.Error(err)
			return
		}
		recs, err := s.list()
		if err != nil {
			t.Error(err)
		}
		for _, r := range recs {
			_ = exec.Command("tmux", s.clientArgs(r.ID, "kill-server")...).Run()
		}
	})
	return h
}

func (h *host) command(op, id string, args ...string) *exec.Cmd {
	exe, err := os.Executable()
	if err != nil {
		h.t.Fatal(err)
	}
	return exec.Command(exe, "_remote", encode(h.t, op, h.dir, id, args...))
}

func (h *host) start(id string) *ptytest.Term {
	return ptytest.Start(h.t, h.command("start", id, "-n", "dev"), 100, 30)
}

// run runs an op without a terminal and returns its output after the marker.
func (h *host) run(op, id string) string {
	h.t.Helper()
	cmd := h.command(op, id)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		h.t.Fatalf("%s: %v: %s", op, err, stderr.String())
	}
	rest, ok := strings.CutPrefix(string(out), testMarker+"\n")
	if !ok {
		h.t.Fatalf("%s: no marker in %q", op, out)
	}
	return rest
}

func (h *host) session(id string) sessionJSON {
	h.t.Helper()
	var doc sessionsJSON
	if err := json.Unmarshal([]byte(h.run("sessions", "")), &doc); err != nil {
		h.t.Fatal(err)
	}
	for _, s := range doc.Sessions {
		if s.ID == id {
			return s
		}
	}
	h.t.Fatalf("no session %s in %+v", id, doc)
	return sessionJSON{}
}

// eventually waits for something that another process does.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not in time: " + what)
		}
	}
}

func TestSessionEndsWhileAttached(t *testing.T) {
	h := newHost(t, `pwd; echo "args: $*"; read x; echo "last words"; exit 7`)
	term := h.start("abcd1234")
	term.WaitFor("args: -n dev")
	term.WaitFor(h.dir)
	term.Type("\r")
	if code := term.Wait(); code != 7 {
		t.Errorf("exit %d, want 7", code)
	}
	if out := term.Output(); !strings.HasPrefix(out, testMarker+"\r\n") {
		t.Errorf("the output does not start with the marker: %q", out)
	} else if i := strings.LastIndex(out, "\x1b[?1049l"); i < 0 || !strings.Contains(out[i:], "last words") {
		t.Errorf("the last output is gone with tmux's screen: %q", out)
	}
	if s := h.session("abcd1234"); s.ExitCode == nil || *s.ExitCode != 7 || s.Attached {
		t.Errorf("%+v", s)
	}
	// Attaching later shows the end.
	again := ptytest.Start(t, h.command("attach", "abcd1234"), 80, 24)
	if code := again.Wait(); code != 7 {
		t.Errorf("attaching after the end: exit %d", code)
	}
	again.WaitFor("last words")
	h.run("forget", "abcd1234")
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(s.runtime); len(left) != 0 {
		t.Errorf("left in the runtime directory: %v", left)
	}
}

func TestSessionThatEndsAtOnce(t *testing.T) {
	h := newHost(t, `echo "refused: no trust"; exit 1`)
	term := h.start("abcd1234")
	if code := term.Wait(); code != 1 {
		t.Errorf("exit %d", code)
	}
	term.WaitFor("refused: no trust")
}

func TestDetachAndAttachAtAnotherSize(t *testing.T) {
	h := newHost(t, `stty size; trap 'stty size' WINCH; while :; do read x && echo "got $x"; done`)
	term := h.start("abcd1234")
	term.WaitFor("30 100")
	eventually(t, "attached", func() bool { return h.session("abcd1234").Attached })
	term.Close()
	eventually(t, "detached", func() bool { return !h.session("abcd1234").Attached })
	if s := h.session("abcd1234"); s.ExitCode != nil {
		t.Fatalf("the session ended with its terminal: %+v", s)
	}
	second := ptytest.Start(t, h.command("attach", "abcd1234"), 60, 20)
	second.WaitFor("30 100") // what the first terminal showed
	second.Type("ü\r")
	second.WaitFor("got ü")
	second.WaitFor("20 60")
	third := ptytest.Start(t, h.command("attach", "abcd1234"), 90, 25)
	third.WaitFor("got ü")
	third.Type("third\r")
	third.WaitFor("25 90")
	// A client that tmux detaches is not the end of the session.
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("tmux", s.clientArgs("abcd1234", "detach-client", "-a")...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if out, err := exec.Command("tmux", s.clientArgs("abcd1234", "detach-client", "-s", "asb")...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, c := range []*ptytest.Term{second, third} {
		if code := c.Wait(); code != 0 {
			t.Errorf("exit %d after a detach", code)
		}
	}
	if s := h.session("abcd1234"); s.ExitCode != nil {
		t.Errorf("the session ended: %+v", s)
	}
}

// The program in a session is the adversary: what it prints must not write the
// clipboard, run tmux commands or reach another session.
func TestHostileOutput(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "ran")
	osc52 := `\033]52;c;SEVJTA==\007`
	wrapped := `\033Ptmux;\033\033]52;c;SEVJTA==\007\033\\`
	format := `#(touch ` + mark + `)`
	h := newHost(t, `test "$2" = other && { echo other; exec sleep 600; }
		printf '`+osc52+wrapped+`\033]2;`+format+`\007\033k`+format+`\033\\'
		printf '\033[?1000h\033[?1006h'
		echo ready; while read x; do echo "got $x"; done`)
	other := ptytest.Start(t, h.command("start", "other0000", "-n", "other"), 80, 24)
	other.WaitFor("other")
	term := h.start("abcd1234")
	term.WaitFor("ready")
	// Every key that means something to tmux by default goes to the program.
	term.Type("\x02c\x02d\x02:kill-server\r")
	term.WaitFor("got ")
	term.Type("\x1b[<2;5;5M\x1b[<2;5;5m\r")
	term.Type("alive\r")
	term.WaitFor("alive")
	if out := term.Output(); strings.Contains(out, "]52;") || strings.Contains(out, "SEVJTA") || strings.Contains(out, "touch") {
		t.Errorf("the terminal got %q", out)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("tmux ran a command from the program's output")
	}
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"abcd1234", "other0000"} {
		out, err := exec.Command("tmux", s.clientArgs(id, "list-panes", "-a", "-F", "#{session_name}:#{window_index}")...).Output()
		if err != nil || strings.TrimSpace(string(out)) != "asb:0" {
			t.Errorf("%s has the panes %q, %v", id, out, err)
		}
	}
	if s := h.session("other0000"); s.ExitCode != nil || !s.Attached {
		t.Errorf("the other session: %+v", s)
	}
}

func TestWheelScrollsBack(t *testing.T) {
	h := newHost(t, `seq 1 500; echo ready; read x; echo "got $x"; sleep 600`)
	term := h.start("abcd1234")
	term.WaitFor("ready")
	before := len(term.Output())
	for range 3 {
		term.Type("\x1b[<64;5;5M")
	}
	eventually(t, "older lines", func() bool { return strings.Contains(term.Output()[before:], "465") })
	term.Type("x") // leaves the history
	time.Sleep(200 * time.Millisecond)
	term.Type("typed\r")
	term.WaitFor("got typed")
}

// The user's tmux configuration and server have no influence, and the options
// that confine the program are in effect.
func TestTmuxConfigIsOurs(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".tmux.conf"), []byte("set -s set-clipboard on\nset -g status on\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	h := newHost(t, `echo ready; sleep 600`)
	term := h.start("abcd1234")
	term.WaitFor("ready")
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	for option, want := range map[string]string{
		"set-clipboard": "off", "allow-passthrough": "off", "allow-rename": "0", "status": "off", "prefix": "None",
		"mouse": "1", "focus-events": "1", "window-size": "latest", "default-terminal": "tmux-256color",
	} {
		out, err := exec.Command("tmux", s.clientArgs("abcd1234", "display-message", "-p", "-t", "=asb:", fmt.Sprintf("#{%s}", option))...).Output()
		got := strings.TrimSpace(string(out))
		if option == "allow-passthrough" && got == "0" {
			got = "off" // tmux 3.3
		}
		if err != nil || got != want {
			t.Errorf("%s = %q, want %q (%v)", option, got, want, err)
		}
	}
	out, err := exec.Command("tmux", s.clientArgs("abcd1234", "list-keys")...).Output()
	if n := strings.Count(string(out), "\n"); err != nil || n != 4 {
		t.Errorf("%d key bindings, %v:\n%s", n, err, out)
	}
}

// A tmux that is killed takes the terminal away. The session still ends with a
// record.
func TestKilledTmux(t *testing.T) {
	h := newHost(t, `echo ready; read x; exit 5`)
	term := h.start("abcd1234")
	term.WaitFor("ready")
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("tmux", s.clientArgs("abcd1234", "kill-server")...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	eventually(t, "the end", func() bool { return h.session("abcd1234").ExitCode != nil })
	if code := term.Wait(); code == 0 {
		t.Error("exit 0 after tmux was killed")
	}
}

func TestWithoutTmux(t *testing.T) {
	setDirs(t)
	dir := t.TempDir()
	for _, tool := range []string{"sh", "true"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("ASB_FAKE_CLI", `echo direct; exit 4`)
	h := &host{t: t, dir: t.TempDir()}
	term := h.start("abcd1234")
	if code := term.Wait(); code != 4 {
		t.Errorf("exit %d, want 4", code)
	}
	term.WaitFor("direct")
	if s := h.session("abcd1234"); s.ExitCode == nil || *s.ExitCode != 4 {
		t.Errorf("%+v", s)
	}
	if got := h.run("check", ""); got != `{"version":1,"tmux":null,"userServices":false,"lingering":null}`+"\n" {
		t.Errorf("check = %s", got)
	}
}
