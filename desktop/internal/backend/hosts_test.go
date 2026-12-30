package backend

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"k8c.io/agent-sandbox/desktop/internal/cli"
	"k8c.io/agent-sandbox/desktop/internal/host"
	"k8c.io/agent-sandbox/desktop/internal/host/hosttest"
	"k8c.io/agent-sandbox/desktop/internal/setup"
)

func TestMain(m *testing.M) { hosttest.Main(m) }

const session1 = "abcdefgh12345678"

// remoteWorld is an app with a fake local CLI and one remote host. Everything
// it calls ssh leads to that host.
func remoteWorld(t *testing.T) (*App, hosttest.Host, string) {
	t.Helper()
	a, env, home, _ := world(t, noStatus)
	h := hosttest.NewHost(t)
	env[0] = strings.Replace(env[0], "PATH=", "PATH="+h.SSH(t)+":", 1)
	if _, err := a.connect(context.Background(), env, home); err != nil {
		t.Fatal(err)
	}
	id, err := a.AddHost(host.Target{Name: "box"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.ServiceShutdown() })
	return a, h, id
}

func kindOf(err error) host.Kind {
	var e *HostError
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

func waitUntil(t *testing.T, what string, f func() bool) {
	t.Helper()
	for range 500 {
		if f() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(what)
}

func TestRemoteProjects(t *testing.T) {
	ctx := context.Background()
	a, h, id := remoteWorld(t)
	// The folder does not exist on this machine; nothing may look for it here.
	h.Set(t, "status.json", `{"version":1,"findings":[],"sandboxes":[
 {"name":"default","projectId":"a","projectRoot":"/only/there","state":"running"},
 {"name":"dev","projectId":"b","projectRoot":"`+h.Dir+`","state":"running"}]}`)
	folder := filepath.Join(h.Dir, "home", "my 'project'")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := a.Folders(ctx, id, "")
	if err != nil || !slices.Equal(d.Dirs, []string{"my 'project'"}) {
		t.Fatalf("%+v, %v", d, err)
	}
	if root, err := a.OpenFolder(ctx, id, d.Dir+"/"+d.Dirs[0]); err != nil || root != folder {
		t.Fatalf("%q, %v", root, err)
	}
	s, err := a.Status(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	missing := map[string]bool{}
	for _, p := range s.Projects {
		missing[p.Root] = p.Missing
	}
	if len(missing) != 3 || !missing["/only/there"] || missing[folder] || missing[h.Dir] || s.Sessions == nil {
		t.Errorf("%+v", s)
	}
	if want := "true [{" + id + " box " + h.Dir + " dev}]"; a.ui.(*fakeUI).tray != want {
		t.Errorf("%s, want %s", a.ui.(*fakeUI).tray, want)
	}
	// The hosts keep their lists apart.
	if local, err := a.Status(ctx, localHost); err != nil || len(local.Projects) != 0 || local.Sessions == nil {
		t.Errorf("%+v, %v", local, err)
	}
	if hosts, err := a.Hosts(); err != nil || len(hosts) != 1 || hosts[0].Name != "box" || !slices.Equal(hosts[0].Recent, []string{folder}) {
		t.Errorf("%+v, %v", hosts, err)
	}
	if err := a.ForgetProject(id, folder); err != nil {
		t.Fatal(err)
	}
	if s, err := a.Status(ctx, id); err != nil || len(s.Projects) != 2 {
		t.Errorf("%+v, %v", s, err)
	}
	if n := strings.Count(strings.Join(h.Log(), "\n"), "connect"); n != 1 {
		t.Errorf("connected %d times", n)
	}
}

func TestRemoteCommands(t *testing.T) {
	ctx := context.Background()
	a, h, id := remoteWorld(t)
	for _, err := range []error{
		a.StopSandbox(ctx, id, "/src/a b", "dev"),
		a.RemoveWorktree(ctx, id, "/src/a b", "dev", true, true),
		a.Logout(ctx, id, "team"),
		a.Prune(ctx, id, cli.PruneOptions{Scope: "all", State: true}, "abc"),
	} {
		if err != nil && !strings.Contains(err.Error(), "no such file") { // the fake runs them in the folder
			t.Error(err)
		}
	}
	log := strings.Join(h.Log(), "\n")
	for _, want := range []string{
		`run "/src/a b" ["stop" "-n" "dev"]`,
		`run "/src/a b" ["worktree" "rm" "dev" "--force" "--delete-branch"]`,
		`run "" ["logout" "team"]`,
		`run "" ["prune" "state" "--all-projects" "--yes" "--expect-plan" "abc"]`,
	} {
		if !strings.Contains(log, want) {
			t.Errorf("no %s in\n%s", want, log)
		}
	}
	if s, err := a.Logs(ctx, id, h.Dir, "dev"); err != nil || s != "a log\n" {
		t.Errorf("%q, %v", s, err)
	}
	if _, err := a.Profiles(ctx, id); err != nil {
		t.Error(err)
	}
	if s, err := a.TrustState(ctx, id, h.Dir); err != nil || s != "absent" {
		t.Errorf("%q, %v", s, err)
	}
	if err := a.StopSandbox(ctx, id, "relative", "dev"); err == nil {
		t.Error("relative folder accepted")
	}
	if err := a.StopSandbox(ctx, "ssh:other#0", "/src", "dev"); err == nil || !strings.Contains(err.Error(), "unknown host") {
		t.Error(err)
	}
}

func TestHostStates(t *testing.T) {
	ctx := context.Background()
	a, h, id := remoteWorld(t)
	status := func() host.Kind { _, err := a.Status(ctx, id); return kindOf(err) }

	h.Set(t, "status.json", `{"version":1,"findings":[],"sandboxes":[{"name":"dev","projectRoot":"`+h.Dir+`","state":"running"}]}`)
	if k := status(); k != "" || !strings.Contains(a.ui.(*fakeUI).tray, "dev") {
		t.Errorf("%q, tray %s", k, a.ui.(*fakeUI).tray)
	}
	h.Set(t, "net", "refused")
	if k := status(); k != host.Disconnected || strings.Contains(a.ui.(*fakeUI).tray, "dev") {
		t.Errorf("%q, tray %s", k, a.ui.(*fakeUI).tray)
	}
	h.Unset(t, "net") // it comes back by itself
	if k := status(); k != "" {
		t.Error(k)
	}
	if err := a.DisconnectHost(ctx, id); err != nil {
		t.Fatal(err)
	}
	if k := status(); k != host.Off {
		t.Error(k)
	}
	if err := a.ConnectHost(ctx, id); err != nil {
		t.Fatal(err)
	}
	// A CLI without `_remote`, and one whose output is too new.
	h.Set(t, "old", "")
	if err := a.DisconnectHost(ctx, id); err != nil {
		t.Fatal(err)
	}
	if k := kindOf(a.ConnectHost(ctx, id)); k != host.Setup {
		t.Error(k)
	}
	h.Unset(t, "old")
	h.Set(t, "version.json", `{"version":2,"cliVersion":"v9"}`)
	if k := status(); k != host.Setup {
		t.Error(k)
	}
	h.Unset(t, "version.json")
	if k := status(); k != "" {
		t.Error(k)
	}
	// The window sees the kind.
	h.Set(t, "status.json", `{"version":3}`)
	_, err := a.Status(ctx, id)
	if b, _ := json.Marshal(&err); string(b) != `{"kind":"setup"}` {
		t.Errorf("%s", b)
	}
	if err := a.RemoveHost(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Status(ctx, id); err == nil {
		t.Error("the host is still there")
	}
}

// Failed logins must not add up until the host locks the user out.
func TestLogin(t *testing.T) {
	ctx := context.Background()
	a, h, id := remoteWorld(t)
	h.Set(t, "net", "login")
	for range 5 {
		if _, err := a.Status(ctx, id); kindOf(err) != host.Login {
			t.Error(err)
		}
	}
	if got := h.Log(); !slices.Equal(got, []string{"denied"}) {
		t.Errorf("%q", got)
	}
	ui := a.ui.(*fakeUI)
	if _, err := a.OpenTask(ctx, id, cli.Task{Kind: "connect"}, 80, 24); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the login did not end", func() bool { return ui.seen(exitEvent + " 0") })
	if _, err := a.Status(ctx, id); err != nil {
		t.Error(err)
	}
	// A login that fails leaves the host as it was.
	if err := a.DisconnectHost(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.Set(t, "net", "denied")
	if k := kindOf(a.ConnectHost(ctx, id)); k != host.Login {
		t.Error(k)
	}
	if _, err := a.OpenTask(ctx, id, cli.Task{Kind: "connect"}, 80, 24); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the login did not end", func() bool { return ui.seen(exitEvent + " 255") })
	if _, err := a.Status(ctx, id); kindOf(err) != host.Login {
		t.Error(err)
	}
}

// Quitting leaves lasting sessions alone, does not ask, and ends the
// connection. A new app finds the session and attaches.
func TestLastingSession(t *testing.T) {
	ctx := context.Background()
	a, h, id := remoteWorld(t)
	task := cli.Task{Kind: "session", Root: h.Dir, Name: "dev", Agent: "claude", Session: session1}
	if _, err := a.OpenTask(ctx, id, cli.Task{Kind: "session", Root: h.Dir, Name: "dev"}, 80, 24); err == nil {
		t.Error("started without an ID")
	}
	if _, err := a.OpenTask(ctx, id, task, 80, 24); err != nil {
		t.Fatal(err)
	}
	find := func(a *App) *host.Session {
		s, err := a.Status(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Sessions) == 0 {
			return nil
		}
		return &s.Sessions[0]
	}
	waitUntil(t, "no session", func() bool { return find(a) != nil })
	if !MayQuit(a) {
		t.Error("asks about a session that goes on")
	}
	begin := time.Now()
	if err := a.ServiceShutdown(); err != nil || time.Since(begin) > 2*time.Second {
		t.Errorf("%v after %s", err, time.Since(begin))
	}
	if log := h.Log(); log[len(log)-1] != "disconnect" {
		t.Errorf("%q", log)
	}

	a2 := New(&fakeUI{})
	if _, err := a2.connect(ctx, a.env, a.home); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a2.ServiceShutdown() })
	if s := find(a2); s == nil || s.ID != session1 || s.Name != "dev" || s.ExitCode != nil {
		t.Fatalf("%+v", s)
	}
	if _, err := a2.OpenTask(ctx, id, cli.Task{Kind: "attach", Session: session1}, 80, 24); err != nil {
		t.Fatal(err)
	}
	if err := a2.EndSession(ctx, id, session1); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the terminal did not end", func() bool { return a2.ui.(*fakeUI).seen(exitEvent + " 143") })
	if s := find(a2); s == nil || s.ExitCode == nil || *s.ExitCode != 143 {
		t.Errorf("%+v", s)
	}
	if err := a2.ForgetSession(ctx, id, session1); err != nil || find(a2) != nil {
		t.Errorf("%v", err)
	}
}

// Without tmux the session ends with the app, so quitting asks.
func TestSessionWithoutTmux(t *testing.T) {
	ctx := context.Background()
	a, h, id := remoteWorld(t)
	h.Set(t, "check.json", `{"version":1,"tmux":null,"userServices":false,"lingering":null}`)
	if c, err := a.HostCapabilities(ctx, id); err != nil || c.Tmux != nil || c.Lingering != nil {
		t.Errorf("%+v, %v", c, err)
	}
	if _, err := a.OpenTask(ctx, id, cli.Task{Kind: "session", Root: h.Dir, Name: "dev", Session: session1}, 80, 24); err != nil {
		t.Fatal(err)
	}
	if MayQuit(a) {
		t.Error("does not ask")
	}
}

func TestRemoteTask(t *testing.T) {
	ctx := context.Background()
	a, h, id := remoteWorld(t)
	out := &outputUI{}
	a.ui = out
	if _, err := a.OpenTask(ctx, id, cli.Task{Kind: "login", Profile: "team", Preset: "claude"}, 80, 24); err != nil {
		t.Fatal(err)
	}
	want := "task login team --preset claude in " + h.Dir + "/home, xterm-256color\r\n"
	waitUntil(t, "no output", func() bool { return out.seen(exitEvent + " 0") })
	if got := out.text(); got != want { // nothing of what startup files print
		t.Errorf("%q, want %q", got, want)
	}
	if _, err := a.OpenTask(ctx, id, cli.Task{Kind: "service"}, 80, 24); err == nil {
		t.Error("unknown task accepted")
	}
}

type outputUI struct {
	fakeUI
	out strings.Builder
}

func (u *outputUI) Emit(name string, data any) {
	if d, ok := data.(OutputData); ok {
		b, _ := base64.StdEncoding.DecodeString(d.Data)
		u.mu.Lock()
		u.out.Write(b)
		u.mu.Unlock()
	}
	u.fakeUI.Emit(name, data)
}

func (u *outputUI) text() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.out.String()
}

func TestRemoteSetupChecks(t *testing.T) {
	ctx := context.Background()
	a, h, id := remoteWorld(t)
	states := func() string {
		checks, err := a.SetupChecks(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range checks {
			out = append(out, c.ID+"="+c.State)
		}
		return strings.Join(out, " ")
	}
	if got := states(); !strings.Contains(got, "cli=ok sandboxes=ok image=optional tmux=ok lingering=ok") {
		t.Error(got)
	}
	h.Set(t, "fail", "podman was not found")
	if got := states(); !strings.Contains(got, "sandboxes="+setup.Failed) {
		t.Error(got)
	}
	h.Set(t, "old", "")
	if got := states(); !strings.Contains(got, "connection=ok cli=failed") {
		t.Error(got)
	}
	h.Set(t, "net", "refused")
	if got := states(); !strings.Contains(got, "connection=failed") {
		t.Error(got)
	}
}

func TestAddHostChecksItsInput(t *testing.T) {
	a, _, _ := remoteWorld(t)
	key := filepath.Join(a.home, "key")
	if err := os.WriteFile(key, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []host.Target{{Name: "-x"}, {Name: "box"}, {Name: "b", KeyFile: "~/gone"}, {Name: "b", KeyFile: a.home}} {
		if _, err := a.AddHost(bad); err == nil {
			t.Errorf("%+v: accepted", bad)
		}
	}
	if _, err := a.AddHost(host.Target{Name: "jane@b", Port: 22, KeyFile: "~/key"}); err != nil {
		t.Fatal(err)
	}
	hosts, err := a.Hosts()
	if err != nil || hosts[1].KeyFile != key || hosts[1].ID == hosts[0].ID {
		t.Errorf("%+v, %v", hosts, err)
	}
}

// A slow host must not delay this one.
func TestSlowHostDoesNotDelayOthers(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	a, h, id := remoteWorld(t)
	h.Set(t, "slow", "10")
	done := make(chan error, 1)
	go func() { _, err := a.Status(ctx, id); done <- err }()
	time.Sleep(200 * time.Millisecond)
	begin := time.Now()
	if _, err := a.Status(context.Background(), localHost); err != nil || time.Since(begin) > 2*time.Second {
		t.Errorf("%v after %s", err, time.Since(begin))
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestWithoutSSH(t *testing.T) {
	ctx := context.Background()
	a, _, home, bin := world(t, noStatus)
	if _, err := a.connect(ctx, []string{"PATH=" + bin}, home); err != nil {
		t.Fatal(err)
	}
	id, err := a.AddHost(host.Target{Name: "box"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Status(ctx, id); kindOf(err) != host.Disconnected || !strings.Contains(err.Error(), "ssh was not found") {
		t.Error(err)
	}
	if err := a.RemoveHost(ctx, id); err != nil {
		t.Error(err)
	}
}
