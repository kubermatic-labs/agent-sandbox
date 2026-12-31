package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"k8c.io/agent-sandbox/desktop/internal/host/hosttest"
)

func TestMain(m *testing.M) { hosttest.Main(m) }

// newSSH uses the ssh of this machine, or the one in dir.
func newSSH(t *testing.T, dir string) *SSH {
	t.Helper()
	s, err := NewSSH([]string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func newRemote(t *testing.T, s *SSH, target Target) *Remote {
	t.Helper()
	r, err := s.Remote(target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Disconnect(context.Background()) })
	return r
}

// served is a host behind a real sshd.
func served(t *testing.T, shell string) (hosttest.Host, *hosttest.Server, *Remote) {
	t.Helper()
	h := hosttest.NewHost(t)
	server := h.Serve(t, shell)
	server.Know(t, false)
	s := newSSH(t, "")
	s.config = server.Config
	return h, server, newRemote(t, s, Target{Name: "box"})
}

// processes lists the ssh processes that use r's connection.
func processes(t *testing.T, r *Remote) (all []string) {
	t.Helper()
	out, err := exec.Command("ps", "-eo", "args").Output()
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(out)) {
		if strings.Contains(line, r.socket) {
			all = append(all, strings.TrimSpace(line))
		}
	}
	return all
}

const oddName = "it's \"$(touch pwned)\" `x` \\ & a\nnew line; -rf * ünï"

func TestRealSSH(t *testing.T) {
	for _, shell := range []string{"bash", "dash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			ctx := context.Background()
			h, server, r := served(t, shell)
			for _, f := range []string{".bash_profile", ".zprofile"} {
				h.Set(t, "home/"+f, "printf 'no newline at the end'; echo noise >&2; . ~/.profile\n")
			}
			h.Set(t, "home/.config/fish/config.fish", "echo '{\"version\":1}'\nset -gx PATH "+h.Dir+"/bin $PATH\n")
			dir := filepath.Join(h.Dir, "home", oddName)
			if err := os.MkdirAll(filepath.Join(dir, "sub\n'"), 0o755); err != nil {
				t.Fatal(err)
			}
			out, err := r.Read(ctx, dir, "status", "--json")
			if err != nil {
				t.Fatal(err)
			}
			var status struct {
				ProjectRoot string `json:"projectRoot"`
			}
			if err := json.Unmarshal(out, &status); err != nil || status.ProjectRoot != dir {
				t.Errorf("%q, %v", out, err)
			}
			d, err := r.Dirs(ctx, dir)
			if err != nil || d.Dir != dir || *d.Parent != filepath.Dir(dir) || !slices.Equal(d.Dirs, []string{"sub\n'"}) {
				t.Errorf("%+v, %v", d, err)
			}
			if c, err := r.Check(ctx); err != nil || *c.Tmux != "3.6" || !c.UserServices || !*c.Lingering {
				t.Errorf("%+v, %v", c, err)
			}
			if r.Missing(ctx, dir) || !r.Missing(ctx, dir+"/gone") {
				t.Error("missing folders")
			}
			if n := server.Connections(); n != 1 {
				t.Errorf("%d connections", n)
			}
			for _, f := range []string{"local-command", "users-own", "forwarded"} {
				if _, err := os.Lstat(server.Path(f)); err == nil {
					t.Errorf("the user's SSH config was not overridden: %s exists", f)
				}
			}
			r.Disconnect(ctx)
			if p := processes(t, r); len(p) != 0 {
				t.Errorf("left behind: %q", p)
			}
			if _, err := r.Connect(ctx); KindOf(err) != Off {
				t.Error(err)
			}
		})
	}
}

// screen runs a command in a PTY and collects its output.
type screen struct {
	cmd *exec.Cmd
	tty *os.File
	mu  sync.Mutex
	out bytes.Buffer
}

func show(t *testing.T, cmd *exec.Cmd) *screen {
	t.Helper()
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	s := &screen{cmd: cmd, tty: tty}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = tty.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := tty.Read(buf)
			s.mu.Lock()
			s.out.Write(buf[:n])
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return s
}

func (s *screen) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out.String()
}

func (s *screen) waitFor(t *testing.T, text string) {
	t.Helper()
	for range 500 {
		if strings.Contains(s.text(), text) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no %q in %q", text, s.text())
}

func (s *screen) exit(t *testing.T) int {
	t.Helper()
	done := make(chan struct{})
	go func() { _ = s.cmd.Wait(); close(done) }()
	select {
	case <-done:
		return s.cmd.ProcessState.ExitCode()
	case <-time.After(20 * time.Second):
		t.Fatalf("still running: %q", s.text())
		return 0
	}
}

const sessionID = "abcdefgh12345678"

func start(ctx context.Context, t *testing.T, r *Remote, q Request) *screen {
	t.Helper()
	cmd, marker, err := r.Terminal(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	s := show(t, cmd)
	s.waitFor(t, marker+"\r\n")
	return s
}

// A session outlives a dropped connection; the app connects again, attaches,
// and can end it.
func TestSessionSurvivesADroppedConnection(t *testing.T) {
	ctx := context.Background()
	h, server, r := served(t, "bash")
	root := filepath.Join(h.Dir, "home")
	s := start(ctx, t, r, Request{Op: "start", Dir: root, ID: sessionID, Args: []string{"-n", "dev", "--", "claude"}})
	s.waitFor(t, "tick 2")
	server.Drop()
	if code := s.exit(t); code != sshFailed {
		t.Errorf("exit %d", code)
	}
	sessions, err := r.Sessions(ctx) // connects by itself
	if err != nil || len(sessions) != 1 || sessions[0].ID != sessionID || sessions[0].Root != root || sessions[0].Name != "dev" || sessions[0].ExitCode != nil {
		t.Fatalf("%+v, %v", sessions, err)
	}
	s = start(ctx, t, r, Request{Op: "attach", ID: sessionID})
	s.waitFor(t, "tick 5")
	if err := r.End(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	s.waitFor(t, "scanned")
	if code := s.exit(t); code != 143 {
		t.Errorf("exit %d", code)
	}
	if sessions, err := r.Sessions(ctx); err != nil || *sessions[0].ExitCode != 143 {
		t.Errorf("%+v, %v", sessions, err)
	}
	if err := r.Forget(ctx, sessionID); err != nil {
		t.Error(err)
	}
	if sessions, err := r.Sessions(ctx); err != nil || len(sessions) != 0 {
		t.Errorf("%+v, %v", sessions, err)
	}
	if n := server.Connections(); n != 2 {
		t.Errorf("%d connections", n)
	}
}

// Closing a tab detaches.
func TestEndingTheTerminalKeepsTheSession(t *testing.T) {
	ctx := context.Background()
	h, _, r := served(t, "bash")
	s := start(ctx, t, r, Request{Op: "start", Dir: h.Dir, ID: sessionID, Args: []string{"-n", "dev"}})
	s.waitFor(t, "tick 1")
	_ = s.cmd.Process.Signal(syscall.SIGTERM)
	s.exit(t)
	if sessions, err := r.Sessions(ctx); err != nil || len(sessions) != 1 || sessions[0].ExitCode != nil {
		t.Errorf("%+v, %v", sessions, err)
	}
	_ = r.End(ctx, sessionID)
}

// A cancelled command must leave no ssh behind, and must not end the
// connection the others use.
func TestCancelKeepsTheConnection(t *testing.T) {
	h, server, r := served(t, "bash")
	h.Set(t, "slow", "20")
	other := start(context.Background(), t, r, Request{Op: "start", Dir: h.Dir, ID: sessionID, Args: []string{"-n", "dev"}})
	for name, end := range map[string]func() (context.Context, context.CancelFunc){
		"cancel": func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) },
		"timeout": func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), time.Second)
		},
	} {
		ctx, cancel := end()
		if name == "cancel" {
			time.AfterFunc(time.Second, cancel)
		}
		begin := time.Now()
		_, err := r.Read(ctx, "", "status", "--all", "--json")
		cancel()
		if err == nil || time.Since(begin) > 5*time.Second {
			t.Errorf("%s: %v after %s", name, err, time.Since(begin))
		}
		if name == "cancel" && !errors.Is(err, context.Canceled) || name == "timeout" && KindOf(err) != Disconnected {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Nothing of the queries is left on the host.
	if !hosttest.Eventually(func() bool { return strings.Count(strings.Join(h.Log(), "\n"), "query ended") == 2 }) {
		t.Errorf("%q", h.Log())
	}
	engines := 0
	for _, l := range h.Log() {
		var pid int
		if n, _ := fmt.Sscanf(l, "engine %d", &pid); n == 1 {
			engines++
			if syscall.Kill(pid, 0) == nil {
				t.Errorf("%q still runs", l)
			}
		}
	}
	if engines != 2 {
		t.Errorf("%q", h.Log())
	}

	// A change finishes its step.
	h.Set(t, "steps", "")
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	if err := r.Change(ctx, "", "stop", "-n", "dev"); err == nil {
		t.Error("the change was not cancelled")
	}
	if !hosttest.Eventually(func() bool { return slices.Contains(h.Log(), "change ended") }) {
		t.Errorf("%q", h.Log())
	}
	if all := strings.Join(h.Log(), "\n"); strings.Count(all, "step ") != strings.Count(all, "did ") || strings.Contains(all, "step 19") {
		t.Errorf("%q", h.Log())
	}
	if p := processes(t, r); len(p) != 2 { // the connection and the session
		t.Errorf("%q", p)
	}
	n := strings.Count(other.text(), "tick")
	time.Sleep(500 * time.Millisecond)
	if strings.Count(other.text(), "tick") <= n || server.Connections() != 1 {
		t.Error("the other terminal lost its connection")
	}
	_ = r.End(context.Background(), sessionID)
}

// The network hangs without closing anything.
func TestFrozenNetwork(t *testing.T) {
	_, server, r := served(t, "bash")
	if _, err := r.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	server.Freeze()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if _, err := r.Read(ctx, "", "status", "--all", "--json"); KindOf(err) != Disconnected {
		t.Error(err)
	}
	server.Thaw()
	if _, err := r.Check(context.Background()); err != nil {
		t.Errorf("after the network came back: %v", err)
	}
	// A server that accepts connections and never says anything.
	r.Disconnect(context.Background())
	server.Freeze()
	r.Unblock()
	ctx, cancel = context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if _, err := r.Connect(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	if p := processes(t, r); len(p) != 0 {
		t.Errorf("left behind: %q", p)
	}
}

func TestUnreachableHost(t *testing.T) {
	_, server, r := served(t, "bash")
	server.Stop()
	for range 2 { // it is tried again each time
		if _, err := r.Read(context.Background(), "", "version", "--json"); KindOf(err) != Disconnected || !strings.Contains(err.Error(), "Connection refused") {
			t.Error(err)
		}
	}
}

func TestHostKeys(t *testing.T) {
	ctx := context.Background()
	_, server, r := served(t, "bash")
	server.Know(t, true)
	if _, err := r.Connect(ctx); KindOf(err) != HostKey || !strings.Contains(err.Error(), "IDENTIFICATION HAS CHANGED") || strings.Contains(err.Error(), "\r") {
		t.Error(err)
	}
	// Not even the login in a terminal accepts another key.
	r.Unblock()
	cmd, err := r.LoginCommand(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s := show(t, cmd)
	if code := s.exit(t); code != sshFailed {
		t.Errorf("exit %d: %s", code, s.text())
	}
	r.LoggedIn(false)

	// An unknown key is refused in the background, whatever the user's config
	// says, and asked for in the terminal.
	if err := os.Remove(server.Path("known_hosts")); err != nil {
		t.Fatal(err)
	}
	r.Unblock()
	n := server.Connections()
	for range 3 {
		if _, err := r.Connect(ctx); KindOf(err) != Login {
			t.Error(err)
		}
	}
	if got := server.Connections() - n; got != 1 {
		t.Errorf("tried %d times", got)
	}
	if cmd, err = r.LoginCommand(ctx); err != nil {
		t.Fatal(err)
	}
	s = show(t, cmd)
	s.waitFor(t, "Are you sure you want to continue connecting")
	if _, err := r.Connect(ctx); KindOf(err) != Login { // not a second attempt meanwhile
		t.Error(err)
	}
	_, _ = s.tty.WriteString("yes\r")
	if code := s.exit(t); code != 0 {
		t.Errorf("exit %d: %s", code, s.text())
	}
	r.LoggedIn(true)
	if fresh, err := r.Connect(ctx); fresh || err != nil {
		t.Errorf("%v, %v", fresh, err)
	}
	if _, err := r.Check(ctx); err != nil {
		t.Error(err)
	}
	if n := len(processes(t, r)); n != 1 {
		t.Errorf("%d processes", n)
	}
}

func TestUnusableCLI(t *testing.T) {
	ctx := context.Background()
	h, _, r := served(t, "bash")
	h.Set(t, "old", "")
	if _, err := r.Read(ctx, "", "version", "--json"); KindOf(err) != Setup || !strings.Contains(err.Error(), "too old") {
		t.Error(err)
	}
	h.Unset(t, "bin/agent-sandbox")
	if _, err := r.Read(ctx, "", "version", "--json"); KindOf(err) != Setup || !strings.Contains(err.Error(), "not found on box") {
		t.Error(err)
	}
	// What the terminal shows then is up to the shell, but it ends.
	cmd, _, err := r.Terminal(ctx, Request{Op: "task", Args: []string{"build"}})
	if err != nil {
		t.Fatal(err)
	}
	if code := show(t, cmd).exit(t); code != 127 {
		t.Errorf("exit %d", code)
	}
}

func TestInstall(t *testing.T) {
	ctx := context.Background()
	h, _, r := served(t, "dash")
	installed := filepath.Join(h.Dir, "home/.local/bin/agent-sandbox")
	if runtime.GOOS != "linux" { // the host is this machine, and remote hosts are Linux only
		if _, err := r.Install(ctx); err == nil || !strings.Contains(err.Error(), "There is no release for") {
			t.Error(err)
		}
		if _, err := os.Stat(filepath.Dir(installed)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("left behind: %v", err)
		}
		return
	}
	// A release as goreleaser makes it.
	release := filepath.Join(h.Dir, "release")
	h.Set(t, "release/README.md", "")
	pack := func(script string) {
		h.Set(t, "release/agent-sandbox", "#!/bin/sh\n"+script+"\n")
		cmd := exec.Command("sh", "-c", `chmod 755 agent-sandbox; arch=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
f=agent-sandbox_0.9.0_linux_$arch.tar.gz; tar -czf $f README.md agent-sandbox
{ sha256sum $f; echo "$(printf %064d 0)  $f.sbom.json"; echo "$(printf %064d 0)  agent-sandbox_0.9.0_darwin_arm64.tar.gz"; } > checksums.txt`)
		cmd.Dir = release
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	// curl -fsSL -o FILE URL
	h.Set(t, "home/.profile", "PATH=\"$HOME/.local/bin:$PATH\"\n")
	h.Set(t, "bin/curl", "#!/bin/sh\n[ \"$1 $2\" = '-fsSL -o' ] && exec cp '"+release+"'/\"${4##*/}\" \"$3\"\n")
	script := strings.Replace(InstallScript, "main() {", "PATH='"+h.Dir+"/bin':$PATH\nmain() {", 1)
	if err := os.Chmod(filepath.Join(h.Dir, "bin/curl"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := InstallScript
	InstallScript = script
	t.Cleanup(func() { InstallScript = old })

	pack(`echo 'unknown command "_remote"' >&2; exit 1`)
	if _, err := r.Install(ctx); err == nil || !strings.Contains(err.Error(), "0.9.0_linux") || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Error(err)
	}
	pack(`[ "$1" = _remote ] && echo AgentSandboxInstall && echo '{"version":1}'`)
	sums, err := os.ReadFile(filepath.Join(release, "checksums.txt"))
	if err != nil {
		t.Fatal(err)
	}
	flip := map[byte]string{'0': "1"}[sums[0]]
	if flip == "" {
		flip = "0"
	}
	h.Set(t, "release/checksums.txt", flip+string(sums[1:]))
	if _, err := r.Install(ctx); err == nil || !strings.Contains(err.Error(), "FAILED") {
		t.Errorf("wrong checksum: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(installed)); len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
	h.Set(t, "release/checksums.txt", string(sums))
	out, err := r.Install(ctx)
	if err != nil || !strings.Contains(out, "Installed "+installed) {
		t.Errorf("%q, %v", out, err)
	}
	if fi, err := os.Stat(installed); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("%v, %v", fi, err)
	}
}

func TestTargets(t *testing.T) {
	for _, name := range []string{"box", "jane@box", "jane.doe@10.0.0.1", "corp+jane@x@jump.example.com", "::1", "_x"} {
		if err := (Target{Name: name}).Validate(); err != nil {
			t.Error(err)
		}
	}
	for _, bad := range []Target{
		{}, {Name: "-oProxyCommand=x"}, {Name: "jane@-oProxyCommand=x"}, {Name: "-jane@box"}, {Name: "a b"}, {Name: "a\nb"}, {Name: "$(x)"},
		{Name: "a;b"}, {Name: "ssh://box"}, {Name: "@box"}, {Name: "jane@"}, {Name: strings.Repeat("a", 256)},
		{Name: "box", Port: -1}, {Name: "box", Port: 65536}, {Name: "box", KeyFile: "key"}, {Name: "box", KeyFile: "/a/%d"}, {Name: "box", KeyFile: "/${HOME}/x"},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v: accepted", bad)
		}
	}
}

func TestPortAndKeyFile(t *testing.T) {
	s := newSSH(t, "")
	r := newRemote(t, s, Target{Name: "box", Port: 2222, KeyFile: "/keys/my key"})
	got := strings.Join(r.client("-T", "x"), "|")
	if !strings.Contains(got, "|-p|2222|-o|IdentitiesOnly=yes|-i|/keys/my key|-T|--|box|x") {
		t.Error(got)
	}
	if fi, err := os.Stat(s.dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("%v, %v", fi, err)
	}
}

// The path of a socket must stay short, however long TMPDIR is.
func TestSocketFolder(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("long", 20))
	if err := os.Mkdir(long, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", long)
	s, err := NewSSH([]string{"PATH=/usr/bin:/bin", "XDG_RUNTIME_DIR=" + long})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if filepath.Dir(s.dir) != "/tmp" {
		t.Error(s.dir)
	}
	if entries, _ := os.ReadDir(long); len(entries) != 0 {
		t.Errorf("left behind: %v", entries)
	}
}

// Everything a remote host sends is untrusted.
func TestHostileAnswers(t *testing.T) {
	ctx := context.Background()
	h := hosttest.NewHost(t)
	r := newRemote(t, newSSH(t, h.SSH(t)), Target{Name: "box"})
	h.Set(t, "sessions.json", `{"version":1,"sessions":[{"id":"../../etc"},{"id":"abcdefgh","args":null},{"id":"-n"}]}`)
	if s, err := r.Sessions(ctx); err != nil || len(s) != 1 || s[0].Args == nil {
		t.Errorf("%+v, %v", s, err)
	}
	h.Set(t, "sessions.json", `{"version":2,"sessions":[]}`)
	if _, err := r.Sessions(ctx); KindOf(err) != Setup {
		t.Error(err)
	}
	h.Set(t, "sessions.json", `{"version":1,"sessions":`)
	if _, err := r.Sessions(ctx); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Error(err)
	}
	h.Set(t, "logs", strings.Repeat("x", maxOutput+1))
	if _, err := r.Read(ctx, "", "logs", "-n", "dev", "--tail", "1"); err == nil {
		t.Error("accepted output without end")
	}
	for _, id := range []string{"", "short", "../../etc/passwd", "ABCDEFGH"} {
		if err := r.End(ctx, id); err == nil {
			t.Errorf("%q accepted", id)
		}
	}
	if _, err := r.Read(ctx, "relative", "status", "--json"); err == nil {
		t.Error("relative folder accepted")
	}
}
