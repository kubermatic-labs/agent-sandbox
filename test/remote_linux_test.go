//go:build integration && linux

package test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"k8c.io/agent-sandbox/internal/ptytest"
)

const remoteMarker = "abcdefghij0123456789"

type remoteSession struct {
	ID       string   `json:"id"`
	Root     string   `json:"root"`
	Name     string   `json:"name"`
	Args     []string `json:"args"`
	Attached bool     `json:"attached"`
	ExitCode *int     `json:"exitCode"`
}

// remoteHost runs _remote requests, directly or through SSH.
type remoteHost struct {
	*sandboxEnv
	ssh []string // the ssh command line up to the host; nil for none
}

func requireTmux(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
}

// newRemoteHost has a project whose sessions run command, which the config
// sets: a request can only name an agent.
func newRemoteHost(t *testing.T, command string) *remoteHost {
	t.Helper()
	requireTmux(t)
	b, err := json.Marshal([]string{"sh", "-c", command}) // also valid TOML
	if err != nil {
		t.Fatal(err)
	}
	h := &remoteHost{sandboxEnv: newProject(t, openNetwork+"command = "+string(b)+"\n")}
	t.Cleanup(func() {
		for _, s := range h.sessions() {
			if s.ExitCode == nil {
				h.op("end", s.ID)
				h.waitEnd(s.ID)
			}
			h.op("forget", s.ID)
		}
	})
	return h
}

func (h *remoteHost) command(op, id string, args ...string) *exec.Cmd {
	h.t.Helper()
	req, err := json.Marshal(map[string]any{"version": 1, "marker": remoteMarker, "op": op, "dir": h.root, "id": id, "args": args})
	if err != nil {
		h.t.Fatal(err)
	}
	word := base64.RawURLEncoding.EncodeToString(req)
	if h.ssh == nil {
		cmd := exec.Command(bin, "_remote", word)
		cmd.Env = h.environ()
		return cmd
	}
	argv := h.ssh
	if op == "start" || op == "attach" || op == "task" {
		argv = append([]string{argv[0], "-tt"}, argv[1:]...)
	}
	return exec.Command(argv[0], append(argv[1:], bin+" _remote "+word)...)
}

func (h *remoteHost) terminal(cols, rows int, op, id string, args ...string) *ptytest.Term {
	h.t.Helper()
	return ptytest.Start(h.t, h.command(op, id, args...), cols, rows)
}

// op runs a request without a terminal and returns its output after the marker.
func (h *remoteHost) op(op, id string, args ...string) string {
	h.t.Helper()
	cmd := h.command(op, id, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if op == "run" { // the command ends with its input
		in, err := cmd.StdinPipe()
		if err != nil {
			h.t.Fatal(err)
		}
		defer func() { _ = in.Close() }()
	}
	out, err := cmd.Output()
	if err != nil {
		h.t.Errorf("%s %q: %v\n%s", op, args, err, stderr.String())
	}
	_, rest, ok := strings.Cut(string(out), remoteMarker+"\n")
	if !ok {
		h.t.Errorf("%s %q: no marker in %q", op, args, out)
	}
	return rest
}

func (h *remoteHost) sessions() []remoteSession {
	h.t.Helper()
	var doc struct {
		Sessions []remoteSession `json:"sessions"`
	}
	if out := h.op("sessions", ""); json.Unmarshal([]byte(out), &doc) != nil {
		h.t.Fatalf("sessions: %q", out)
	}
	return doc.Sessions
}

func (h *remoteHost) session(id string) remoteSession {
	h.t.Helper()
	for _, s := range h.sessions() {
		if s.ID == id {
			return s
		}
	}
	h.t.Fatalf("session %s is not listed", id)
	return remoteSession{}
}

func (h *remoteHost) wait(what string, ok func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(60 * time.Second); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			h.t.Fatal("not in time: " + what)
		}
	}
}

func (h *remoteHost) waitEnd(id string) int {
	h.t.Helper()
	h.wait("the end of session "+id, func() bool { return h.session(id).ExitCode != nil })
	return *h.session(id).ExitCode
}

// The ticks go to a file of the project, so the host sees whether the command
// in the sandbox runs.
const tickAndShell = `stty size; trap 'stty size' WINCH
	(while :; do date +%N > tick; sleep 0.1; done) &
	while read x; do case $x in exit*) mkdir -p sub/.git; $x;; *) echo "got $x";; esac; done`

func (h *remoteHost) ticking() bool {
	read := func() string { b, _ := os.ReadFile(filepath.Join(h.root, "tick")); return string(b) }
	old := read()
	time.Sleep(500 * time.Millisecond)
	return read() != old
}

func (h *remoteHost) findings() string {
	h.t.Helper()
	return h.op("run", "", "status", "--json")
}

func testRemoteSession(t *testing.T, h *remoteHost) {
	id := "a" + strconv.FormatInt(time.Now().UnixNano(), 36)
	first := h.terminal(100, 30, "start", id, "-n", "dev")
	first.WaitFor("30 100")
	h.wait("the first terminal", func() bool { return h.session(id).Attached })
	if s := h.session(id); s.Root != h.root || s.Name != "dev" || strings.Join(s.Args, " ") != "-n dev" || s.ExitCode != nil {
		t.Errorf("%+v", s)
	}
	// The connection breaks: the client is killed without a chance to detach.
	_ = first.Cmd.Process.Kill()
	first.Close()
	h.wait("the detach", func() bool { return !h.session(id).Attached })
	if !h.ticking() || h.session(id).ExitCode != nil {
		t.Fatal("the session ended with its terminal")
	}
	second := h.terminal(70, 20, "attach", id)
	second.WaitFor("30 100") // the screen is still there
	second.Type("grüße\r")
	second.WaitFor("got grüße")
	second.WaitFor("20 70") // bash runs the trap after read
	second.Type("exit 7\r")
	if code := second.Wait(); code != 7 {
		t.Errorf("exit %d, want 7", code)
	}
	second.WaitFor("sub/.git") // the scan's warning, after tmux's screen is gone
	if code := h.waitEnd(id); code != 7 {
		t.Errorf("recorded exit code %d", code)
	}
	if !strings.Contains(h.findings(), "sub/.git") {
		t.Error("the finding is not recorded")
	}
	if h.op("forget", id); len(h.sessions()) != 0 {
		t.Error("a forgotten session is listed")
	}
}

func TestRemoteSession(t *testing.T) {
	testRemoteSession(t, newRemoteHost(t, tickAndShell))
}

// end acts like SIGTERM in a shell: the command in the sandbox ends and the
// scan runs, with nobody attached. The other session goes on.
func TestRemoteEnd(t *testing.T) {
	h := newRemoteHost(t, `mkdir -p "$ASB_SESSION/.git"; echo ready; while :; do date +%N > "$ASB_SESSION/tick"; sleep 0.1; done`)
	ids := []string{"one00000", "two00000"}
	for i, id := range ids {
		ids[i] = id + strconv.FormatInt(time.Now().UnixNano(), 36)
		term := h.terminal(80, 24, "start", ids[i], "-n", "dev")
		term.WaitFor("ready")
		term.Close()
	}
	ticking := func() (n int) {
		files, _ := filepath.Glob(filepath.Join(h.root, "*", "tick"))
		old := map[string]string{}
		for range 2 {
			n = 0
			for _, f := range files {
				b, _ := os.ReadFile(f)
				if string(b) != old[f] {
					n++
				}
				old[f] = string(b)
			}
			time.Sleep(500 * time.Millisecond)
		}
		return n
	}
	if n := ticking(); n != 2 {
		t.Fatalf("%d sessions work, want 2", n)
	}
	if strings.Contains(h.findings(), "/.git") {
		t.Error("a scan ran before the end")
	}
	h.op("end", ids[0])
	if code := h.waitEnd(ids[0]); code == 0 {
		t.Error("an ended session has exit code 0")
	}
	if !strings.Contains(h.findings(), "/.git") {
		t.Error("ending a session skipped the scan")
	}
	if n := ticking(); n != 1 {
		t.Errorf("%d sessions work after ending one of two, want 1", n)
	}
	if s := h.session(ids[1]); s.ExitCode != nil {
		t.Errorf("the other session: %+v", s)
	}
}

// A project config that nobody approved is asked about in the session's
// terminal, never accepted without one.
func TestRemoteTrust(t *testing.T) {
	h := newRemoteHost(t, "echo started; exit 3")
	if err := os.Mkdir(filepath.Join(h.root, ".agent-sandbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.root, ".agent-sandbox", "config.toml"), []byte("strict = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := h.op("run", "", "trust", "--json"); !strings.Contains(out, `"untrusted"`) {
		t.Errorf("trust --json: %s", out)
	}
	if out, err := h.command("task", "", "trust").CombinedOutput(); err == nil {
		t.Errorf("trust without a terminal: %s", out)
	}
	// Ending a session that waits at the question ends it, without approval.
	id := "ended" + strconv.FormatInt(time.Now().UnixNano(), 36)
	term := h.terminal(80, 24, "start", id, "-n", "dev")
	term.WaitFor("[y/N]")
	h.op("end", id)
	if code := h.waitEnd(id); code != 1 {
		t.Errorf("ended at the question: exit %d\n%q", code, term.Output())
	}
	term.Wait()
	if out := h.op("run", "", "trust", "--json"); !strings.Contains(out, `"untrusted"`) {
		t.Errorf("after ending: %s", out)
	}
	for i, tt := range []struct {
		answer string
		code   int
	}{{"n", 1}, {"y", 3}} {
		term := h.terminal(80, 24, "start", "trust"+strconv.Itoa(i)+strconv.FormatInt(time.Now().UnixNano(), 36), "-n", "dev")
		term.WaitFor("[y/N]")
		term.Type(tt.answer + "\r")
		if code := term.Wait(); code != tt.code {
			t.Errorf("answer %s: exit %d, want %d\n%q", tt.answer, code, tt.code, term.Output())
		}
	}
}

// testRemoteDisconnect: sshd sends no signal to a command without a terminal,
// so a query has to notice itself that the client is gone.
func testRemoteDisconnect(t *testing.T, h *remoteHost) {
	t.Helper()
	fake, pids := t.TempDir(), filepath.Join(t.TempDir(), "pids")
	script := "#!/bin/sh\necho $$ >>'" + pids + "'\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(fake, "podman"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := h.command("run", "", "status", "--all", "--json")
	cmd.Args[len(cmd.Args)-1] = "PATH='" + fake + "':$PATH " + cmd.Args[len(cmd.Args)-1]
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var podman []byte
	h.wait("podman", func() bool { podman, _ = os.ReadFile(pids); return len(podman) > 0 })
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	h.wait("the end of podman", func() bool {
		_, err := os.Stat("/proc/" + strings.TrimSpace(string(podman)))
		return errors.Is(err, os.ErrNotExist)
	})
}

// TestRemoteOverSSH does the same through an sshd of its own, with its own keys
// and configuration, on a loopback port.
func TestRemoteOverSSH(t *testing.T) {
	h := newRemoteHost(t, tickAndShell)
	sshd, err := exec.LookPath("sshd")
	if err != nil {
		if sshd = "/usr/sbin/sshd"; exec.Command("test", "-x", sshd).Run() != nil {
			t.Skip("no sshd")
		}
	}
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	for _, key := range []string{"host", "user"} {
		if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", path(key)).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	var env []string
	for _, kv := range h.environ() {
		// Not the test's own terminal and SSH variables.
		if k, _, _ := strings.Cut(kv, "="); k == "PATH" || k == "XDG_RUNTIME_DIR" || strings.HasPrefix(k, "AGENT_SANDBOX_") {
			env = append(env, `"`+kv+`"`)
		}
	}
	write := func(name, content string) {
		if err := os.WriteFile(path(name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pub, err := os.ReadFile(path("user.pub"))
	if err != nil {
		t.Fatal(err)
	}
	write("authorized", string(pub))
	write("config", strings.Join([]string{
		"ListenAddress 127.0.0.1:" + port, "HostKey " + path("host"), "AuthorizedKeysFile " + path("authorized"),
		"PidFile none", "UsePAM no", "StrictModes no", "PasswordAuthentication no", "KbdInteractiveAuthentication no",
		"SetEnv " + strings.Join(env, " "),
	}, "\n")+"\n")
	server := exec.Command(sshd, "-D", "-e", "-f", path("config"))
	var log bytes.Buffer
	server.Stderr = &log
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = server.Process.Kill()
		_ = server.Wait()
		if t.Failed() {
			t.Log(log.String())
		}
	})
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	h.ssh = []string{
		"ssh", "-F", "none", "-p", port, "-i", path("user"), "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none", "-o", "BatchMode=yes",
		"-o", "UserKnownHostsFile=" + path("known"), "-o", "GlobalKnownHostsFile=none", "-o", "StrictHostKeyChecking=accept-new", "-o", "LogLevel=ERROR",
		"--", me.Username + "@127.0.0.1",
	}
	h.wait("sshd", func() bool {
		c, err := net.Dial("tcp", "127.0.0.1:"+port)
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	})
	t.Cleanup(func() { h.ssh = nil }) // sshd is gone when the project's cleanup runs
	testRemoteSession(t, h)
	testRemoteDisconnect(t, h)
}
