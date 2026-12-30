package backend

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"k8c.io/agent-sandbox/desktop/internal/cli"
	"k8c.io/agent-sandbox/desktop/internal/setup"
	"k8c.io/agent-sandbox/desktop/internal/store"
)

// fakeUI stands in for the desktop.
type fakeUI struct {
	mu     sync.Mutex
	events []string
	folder string
	url    string
	quits  int
	tray   string
}

func (u *fakeUI) Emit(name string, data any) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if d, ok := data.(ExitData); ok {
		name = fmt.Sprintf("%s %d", name, d.Code)
	}
	if name != outputEvent {
		u.events = append(u.events, name)
	}
}

func (u *fakeUI) seen(name string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Contains(u.events, name)
}

func (u *fakeUI) PickFolder(string) (string, error) { return u.folder, nil }
func (u *fakeUI) OpenURL(url string) error          { u.url = url; return nil }
func (u *fakeUI) SetTray(show bool, running []TraySandbox) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.tray = fmt.Sprint(show, running)
}
func (u *fakeUI) Quit() { u.quits++ }

// world has a fake CLI in PATH and returns what connect needs.
func world(t *testing.T, script string) (a *App, env []string, home, bin string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, bin = filepath.Join(dir, "home"), filepath.Join(dir, "bin")
	for _, d := range []string{home, bin} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeCLI(t, bin, script)
	return New(&fakeUI{}), []string{"PATH=" + bin + ":/usr/bin:/bin"}, home, bin
}

func writeCLI(t *testing.T, bin, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(bin, "agent-sandbox"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

const (
	version1 = `[ "$1" = version ] && { echo '{"version":1,"cliVersion":"v1"}'; exit; }`
	noStatus = version1 + "\n" + `echo '{"version":1,"sandboxes":[],"findings":[]}'`
)

func TestConnect(t *testing.T) {
	ctx := context.Background()
	a, env, home, bin := world(t, noStatus)
	info, err := a.connect(ctx, env, home)
	if err != nil || info.Problem != "" || info.CLI.Version != "v1" || info.CLI.Path != bin+"/agent-sandbox" {
		t.Fatalf("%+v, %v", info, err)
	}
	if _, err := a.Status(ctx, "elsewhere"); err == nil {
		t.Error("unknown host accepted")
	}

	// The CLI is replaced by an incompatible one while the app runs.
	writeCLI(t, bin, `echo '{"version":2}' # a different size`)
	if _, err := a.Status(ctx, localHost); err == nil || !strings.Contains(err.Error(), "does not work with the app") {
		t.Error(err)
	}
	if info, err := a.connect(ctx, env, home); err != nil || info.Problem == "" {
		t.Errorf("%+v, %v", info, err)
	}
	if _, err := a.Status(ctx, localHost); err == nil {
		t.Error("the incompatible CLI is still in use")
	}
	if info, err := a.connect(ctx, []string{"PATH=/nonexistent"}, home); err != nil || info.Problem == "" {
		t.Errorf("no CLI: %+v, %v", info, err)
	}
}

// An agent may have written a CLI that is inside a project, so it must not
// even be asked for its version.
func TestCLIInAProjectIsNotRun(t *testing.T) {
	ctx := context.Background()
	a, env, home, bin := world(t, "touch "+filepath.Join(t.TempDir(), "ran"))
	st, err := store.Open(store.Dir(func(string) string { return "" }, home))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddProject(filepath.Dir(bin)); err != nil {
		t.Fatal(err)
	}
	ran := filepath.Join(home, "ran")
	writeCLI(t, bin, "touch "+ran)
	if info, err := a.connect(ctx, env, home); err != nil || !strings.Contains(info.Problem, "refusing to use") {
		t.Errorf("%+v, %v", info, err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the CLI was run")
	}
}

func TestStatusRefusesACLIInAReportedProject(t *testing.T) {
	ctx := context.Background()
	a, env, home, bin := world(t, "")
	writeCLI(t, bin, version1+"\n"+`echo '{"version":1,"sandboxes":[{"name":"default","projectRoot":"`+filepath.Dir(bin)+`"}],"findings":[]}'`)
	if _, err := a.connect(ctx, env, home); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Status(ctx, localHost); err == nil || !strings.Contains(err.Error(), "refusing to use") {
		t.Error(err)
	}
}

func TestOpenedProjects(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	a, env, home, _ := world(t, version1+"\n"+`echo '{"version":1,"projectRoot":"`+root+`","sandboxes":[],"findings":[]}'`)
	if _, err := a.connect(ctx, env, home); err != nil {
		t.Fatal(err)
	}
	// Opening a subfolder opens its project, once.
	for _, dir := range []string{sub, root} {
		a.ui.(*fakeUI).folder = dir
		if got, err := a.PickProject(ctx); err != nil || got != root {
			t.Fatalf("%q, %v", got, err)
		}
	}
	roots := func() (out []string) {
		o, err := a.Status(ctx, localHost)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range o.Projects {
			out = append(out, p.Root)
		}
		return out
	}
	if got := roots(); !slices.Equal(got, []string{root}) {
		t.Errorf("%q", got)
	}
	if err := a.ForgetProject(localHost, root); err != nil {
		t.Fatal(err)
	}
	if got := roots(); len(got) != 0 {
		t.Errorf("%q", got)
	}
	if _, err := os.Stat(sub); err != nil {
		t.Error("forgetting a project touched its folder")
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	a, env, home, bin := world(t, noStatus)
	s := store.Settings{Theme: "dark", Renderer: "dom"}
	if err := a.SaveSettings(s); err == nil {
		t.Error("saved before the settings were read")
	}
	if _, err := a.connect(ctx, env, home); err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	writeCLI(t, project, noStatus)
	if err := a.store.AddProject(project); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"missing": bin + "/gone", "a folder": bin, "in a project": project + "/agent-sandbox"} {
		s.CLIPath = path
		if err := a.SaveSettings(s); err == nil {
			t.Errorf("CLI path that is %s: accepted", name)
		}
	}
	other := t.TempDir()
	writeCLI(t, other, strings.Replace(noStatus, `"v1"`, `"v2"`, 1))
	s.CLIPath = other + "/agent-sandbox"
	if err := a.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	info, err := a.connect(ctx, env, home)
	if err != nil || info.Settings != s || info.CLI.Version != "v2" {
		t.Errorf("%+v, %v", info, err)
	}
}

// The setup page has to work without a CLI, too.
func TestSetupChecksWithoutACLI(t *testing.T) {
	ctx := context.Background()
	a, _, home, _ := world(t, "")
	if _, err := a.SetupChecks(ctx, localHost); err == nil {
		t.Error("checked before the environment was read")
	}
	if _, err := a.connect(ctx, []string{"PATH=/nonexistent"}, home); err != nil {
		t.Fatal(err)
	}
	checks, err := a.SetupChecks(ctx, localHost)
	if err != nil || len(checks) < 3 || checks[0].State != setup.Failed {
		t.Errorf("%+v, %v", checks, err)
	}
	if err := a.OpenContainerReleases(); err != nil || !strings.HasPrefix(a.ui.(*fakeUI).url, "https://github.com/apple/container/") {
		t.Errorf("%v, %q", err, a.ui.(*fakeUI).url)
	}
}

func TestQuit(t *testing.T) {
	ctx := context.Background()
	a, env, home, _ := world(t, version1+"\n"+`trap 'exit 7' TERM; while :; do sleep 0.1; done`)
	ui := a.ui.(*fakeUI)
	if !MayQuit(a) || ui.seen(quitEvent) {
		t.Error("asks without a session")
	}
	if _, err := a.connect(ctx, env, home); err != nil {
		t.Fatal(err)
	}
	if _, err := a.OpenTask(ctx, localHost, cli.Task{Kind: "session", Root: t.TempDir(), Name: "dev"}, 80, 24); err != nil {
		t.Fatal(err)
	}
	if MayQuit(a) || !ui.seen(quitEvent) {
		t.Error("does not ask while a session runs")
	}
	a.Quit(false)
	if ui.quits != 1 || !MayQuit(a) {
		t.Error("does not quit after the user agreed")
	}
	if err := a.ServiceShutdown(); err != nil || a.terms.Busy() > 1 {
		t.Errorf("shutdown: %v", err)
	}
}

func TestForcedQuitDoesNotWait(t *testing.T) {
	ctx := context.Background()
	a, env, home, _ := world(t, version1+"\n"+`trap '' TERM; sleep 5`)
	if _, err := a.connect(ctx, env, home); err != nil {
		t.Fatal(err)
	}
	if _, err := a.OpenTask(ctx, localHost, cli.Task{Kind: "session", Root: t.TempDir(), Name: "dev"}, 80, 24); err != nil {
		t.Fatal(err)
	}
	a.Quit(true)
	a.Quit(false) // the last session ended meanwhile
	begin := time.Now()
	if err := a.ServiceShutdown(); err == nil || time.Since(begin) > 2*time.Second {
		t.Errorf("%v after %s", err, time.Since(begin))
	}
}
