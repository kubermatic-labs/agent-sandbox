// Package backend is what the app's window can call. It needs no display, so
// it can be tested without one.
package backend

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"sync"
	"time"

	"k8c.io/agent-sandbox/desktop/internal/cli"
	"k8c.io/agent-sandbox/desktop/internal/host"
	"k8c.io/agent-sandbox/desktop/internal/overview"
	"k8c.io/agent-sandbox/desktop/internal/setup"
	"k8c.io/agent-sandbox/desktop/internal/store"
	"k8c.io/agent-sandbox/desktop/internal/terminal"
)

// containerReleases is where Apple publishes container.
const containerReleases = "https://github.com/apple/container/releases"

// localHost names this machine. Every call names its host; remote ones have
// the IDs from Hosts.
const localHost = "local"

// quitTimeout is how long quitting waits for sessions and their scans.
const quitTimeout = 30 * time.Second

// Events sent to the window.
const (
	outputEvent = "terminal:output"
	exitEvent   = "terminal:exit"
	quitEvent   = "app:quit" // the user wants to quit while sessions run
)

// OutputData is outputEvent's data. Output is not always whole UTF-8
// characters, so it is sent as base64.
type OutputData struct {
	ID   string `json:"id"`
	Data string `json:"data"`
}

// ExitData is exitEvent's data.
type ExitData struct {
	ID   string `json:"id"`
	Code int    `json:"code"`
}

// Info is what the window needs to know at startup.
type Info struct {
	Platform string         `json:"platform"` // linux or darwin
	Settings store.Settings `json:"settings"`
	CLI      CLIInfo        `json:"cli"`
	// Problem says why the CLI cannot be used, "" if it can.
	Problem string `json:"problem"`
}

// CLIInfo describes the CLI in use.
type CLIInfo struct {
	Path    string   `json:"path"`
	Version string   `json:"version"`
	Others  []string `json:"others"` // further CLIs in PATH, not used
}

// UI is the desktop around the backend.
type UI interface {
	// Emit sends an event to the window.
	Emit(name string, data any)
	// PickFolder shows the system's folder dialog and returns "" if the user
	// chose none.
	PickFolder(title string) (string, error)
	// OpenURL opens a page in the user's browser.
	OpenURL(url string) error
	// SetTray shows a tray icon with a menu of these sandboxes, or hides it if
	// show is false.
	SetTray(show bool, running []TraySandbox)
	// Quit ends the app if MayQuit agrees.
	Quit()
}

// App is what the window can call. There is deliberately no method that runs
// a command of the window's choice.
type App struct {
	ui    UI
	terms *terminal.Manager

	mu       sync.Mutex
	running  map[string][]TraySandbox // by host
	home     string
	env      []string // the user's login shell environment
	store    *store.Store
	local    *host.Local
	file     fs.FileInfo // the local CLI's file when its version was checked
	ssh      *host.SSH   // nil until there is a remote host
	remotes  map[string]*remote
	quitting bool // the user agreed to end the sessions
	force    bool // and does not want to wait for them
}

// New returns the backend for ui.
func New(ui UI) *App {
	a := &App{ui: ui, running: map[string][]TraySandbox{}, remotes: map[string]*remote{}}
	a.terms = terminal.NewManager(events{a})
	return a
}

// Connect reads the user's environment and settings, and finds and checks the
// CLI. It can be repeated. A CLI that cannot be used is not an error but
// Info.Problem, since the window then helps to install it.
func (a *App) Connect(ctx context.Context) (Info, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Info{}, err
	}
	env, err := host.LoginEnv(ctx, os.Getenv("SHELL"), home)
	if err != nil {
		return Info{}, err
	}
	return a.connect(ctx, env, home)
}

func (a *App) connect(ctx context.Context, env []string, home string) (Info, error) {
	st, err := store.Open(store.Dir(func(k string) string { return host.Lookup(env, k) }, home))
	if err != nil {
		return Info{}, err
	}
	a.mu.Lock()
	a.home, a.env, a.store, a.local = home, env, st, nil
	a.mu.Unlock()
	info := Info{Platform: runtime.GOOS, Settings: st.Settings(), CLI: CLIInfo{Others: []string{}}}
	c, err := host.Find(env, info.Settings.CLIPath)
	if err != nil {
		info.Problem = err.Error()
		return info, nil
	}
	info.CLI.Path, info.CLI.Others = c.Path, append(info.CLI.Others, c.Others...)
	// Before the first run: an agent may have written it.
	if err := c.OutsideOf(st.Projects()...); err != nil {
		info.Problem = err.Error()
		return info, nil
	}
	file, err := os.Stat(c.Path)
	if err != nil {
		return Info{}, err
	}
	if info.CLI.Version, err = (&cli.Client{Host: c}).CheckVersion(ctx); err != nil {
		if ctx.Err() != nil {
			return Info{}, err
		}
		info.Problem = err.Error()
		return info, nil
	}
	a.mu.Lock()
	a.local, a.file = c, file
	a.mu.Unlock()
	return info, nil
}

// on returns the CLI of a host.
func (a *App) on(ctx context.Context, id string) (*cli.Client, error) {
	if id == localHost {
		l, err := a.localCLI(ctx)
		if err != nil {
			return nil, err
		}
		return &cli.Client{Host: l}, nil
	}
	r, err := a.remote(id)
	if err != nil {
		return nil, err
	}
	return r.cli, r.ready(ctx)
}

// localCLI returns the CLI on this machine. If its file has changed since its
// version was checked, the version is checked again.
func (a *App) localCLI(ctx context.Context) (*host.Local, error) {
	a.mu.Lock()
	l, checked := a.local, a.file
	a.mu.Unlock()
	if l == nil {
		return nil, errors.New("there is no usable agent-sandbox on this computer")
	}
	file, err := os.Stat(l.Path)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(file, checked) || file.Size() != checked.Size() || !file.ModTime().Equal(checked.ModTime()) {
		if _, err := (&cli.Client{Host: l}).CheckVersion(ctx); err != nil {
			return nil, err
		}
		a.mu.Lock()
		a.file = file
		a.mu.Unlock()
	}
	return l, nil
}

func (a *App) saved() (*store.Store, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.store == nil {
		return nil, errors.New("the settings have not been read yet")
	}
	return a.store, nil
}

// SaveSettings stores the settings. A new CLI path takes effect with the next
// Connect.
func (a *App) SaveSettings(s store.Settings) error {
	st, err := a.saved()
	if err != nil {
		return err
	}
	if s.CLIPath != "" && s.CLIPath != st.Settings().CLIPath {
		c, err := host.Find(nil, s.CLIPath)
		if err != nil {
			return err
		}
		if err := c.OutsideOf(st.Projects()...); err != nil {
			return err
		}
	}
	if err := st.SetSettings(s); err != nil {
		return err
	}
	a.updateTray()
	return nil
}

func (a *App) checker() setup.Checker {
	a.mu.Lock()
	defer a.mu.Unlock()
	return setup.Checker{GOOS: runtime.GOOS, Env: a.env, OSRelease: "/etc/os-release"}
}

// SetupChecks checks what sessions need. It changes nothing.
func (a *App) SetupChecks(ctx context.Context, host string) ([]setup.Check, error) {
	if host != localHost {
		return a.remoteChecks(ctx, host)
	}
	if _, err := a.saved(); err != nil {
		return nil, err
	}
	c, err := a.on(ctx, host)
	if err != nil {
		return a.checker().Run(ctx, nil), nil
	}
	return a.checker().Run(ctx, c), nil
}

// OpenContainerReleases opens the download page of Apple container.
func (a *App) OpenContainerReleases() error { return a.ui.OpenURL(containerReleases) }

// StartService starts Apple's container service on this machine in a new
// terminal and returns the terminal's ID.
func (a *App) StartService(cols, rows uint16) (string, error) {
	cmd, err := a.checker().StartService()
	if err != nil {
		return "", err
	}
	return a.terms.Start(cmd, terminal.Options{Cols: cols, Rows: rows})
}

// Status lists all projects, sandboxes, findings and lasting sessions of a
// host. What is wrong with a remote host is the kind of a HostError.
func (a *App) Status(ctx context.Context, host string) (HostStatus, error) {
	var s HostStatus
	var err error
	if host == localHost {
		s, err = a.localStatus(ctx)
	} else {
		s, err = a.remoteStatus(ctx, host)
		err = withKind(err)
	}
	if ctx.Err() != nil {
		return HostStatus{}, ctx.Err()
	}
	if err == nil || host != localHost { // nothing can be done on a host that does not answer
		a.setRunning(host, &s.Overview)
	}
	return s, err
}

func (a *App) localStatus(ctx context.Context) (HostStatus, error) {
	l, err := a.localCLI(ctx)
	if err != nil {
		return HostStatus{}, err
	}
	st, err := a.saved()
	if err != nil {
		return HostStatus{}, err
	}
	s, err := (&cli.Client{Host: l}).Status(ctx)
	if err != nil {
		return HostStatus{}, err
	}
	o := overview.Make(s, st.Projects(), overview.Missing)
	for _, p := range o.Projects {
		if err := l.OutsideOf(p.Root); err != nil {
			return HostStatus{}, err
		}
	}
	return HostStatus{Overview: o, Sessions: []host.Session{}}, nil
}

// StopSandbox stops a sandbox and ends its sessions.
func (a *App) StopSandbox(ctx context.Context, host, root, name string) error {
	c, err := a.on(ctx, host)
	if err != nil {
		return err
	}
	return c.Stop(ctx, root, name)
}

// Logs returns the end of a sandbox's log.
func (a *App) Logs(ctx context.Context, host, root, name string) (string, error) {
	c, err := a.on(ctx, host)
	if err != nil {
		return "", err
	}
	return c.Logs(ctx, root, name)
}

// PickProject asks for a project folder on this machine, remembers its project and returns the
// project's root, or "" if none was chosen.
func (a *App) PickProject(ctx context.Context) (string, error) {
	dir, err := a.ui.PickFolder("Open project")
	if err != nil || dir == "" {
		return "", err
	}
	return a.addProject(ctx, dir)
}

func (a *App) addProject(ctx context.Context, dir string) (string, error) {
	l, err := a.localCLI(ctx)
	if err != nil {
		return "", err
	}
	st, err := a.saved()
	if err != nil {
		return "", err
	}
	s, err := (&cli.Client{Host: l}).ProjectStatus(ctx, dir)
	if err != nil {
		return "", err
	}
	if err := l.OutsideOf(s.ProjectRoot); err != nil {
		return "", err
	}
	return s.ProjectRoot, st.AddProject(s.ProjectRoot)
}

// ForgetProject removes a folder from the app's list. It deletes nothing.
func (a *App) ForgetProject(host, root string) error {
	st, err := a.saved()
	if err != nil {
		return err
	}
	if host != localHost {
		return st.RemoveHostProject(host, root)
	}
	return st.RemoveProject(root)
}

// ProjectFindings lists one project's findings.
func (a *App) ProjectFindings(ctx context.Context, host, root string) ([]cli.Finding, error) {
	c, err := a.on(ctx, host)
	if err != nil {
		return nil, err
	}
	s, err := c.ProjectStatus(ctx, root)
	return s.Findings, err
}

// Worktrees lists one project's worktrees.
func (a *App) Worktrees(ctx context.Context, host, root string) ([]cli.Worktree, error) {
	c, err := a.on(ctx, host)
	if err != nil {
		return nil, err
	}
	return c.Worktrees(ctx, root)
}

// RemoveWorktree removes a worktree; force discards uncommitted changes.
func (a *App) RemoveWorktree(ctx context.Context, host, root, name string, force, branch bool) error {
	c, err := a.on(ctx, host)
	if err != nil {
		return err
	}
	return c.RemoveWorktree(ctx, root, name, force, branch)
}

// TrustState tells whether the project's config is approved.
func (a *App) TrustState(ctx context.Context, host, root string) (string, error) {
	c, err := a.on(ctx, host)
	if err != nil {
		return "", err
	}
	return c.TrustState(ctx, root)
}

// Profiles lists the credential profiles: names of profiles and variables,
// never values.
func (a *App) Profiles(ctx context.Context, host string) ([]cli.Profile, error) {
	c, err := a.on(ctx, host)
	if err != nil {
		return nil, err
	}
	return c.Profiles(ctx)
}

// Logout removes a credential profile from the keychain.
func (a *App) Logout(ctx context.Context, host, name string) error {
	c, err := a.on(ctx, host)
	if err != nil {
		return err
	}
	return c.Logout(ctx, name)
}

// PlanPrune lists what Prune would remove.
func (a *App) PlanPrune(ctx context.Context, host string, o cli.PruneOptions) (cli.PrunePlan, error) {
	c, err := a.on(ctx, host)
	if err != nil {
		return cli.PrunePlan{}, err
	}
	return c.PlanPrune(ctx, o)
}

// Prune removes exactly what the plan with this ID listed, or nothing.
func (a *App) Prune(ctx context.Context, host string, o cli.PruneOptions, planID string) error {
	c, err := a.on(ctx, host)
	if err != nil {
		return err
	}
	return c.Prune(ctx, o, planID)
}

// OpenTask starts a session or another interactive command in a new terminal
// and returns the terminal's ID.
func (a *App) OpenTask(ctx context.Context, host string, t cli.Task, cols, rows uint16) (string, error) {
	o := terminal.Options{Cols: cols, Rows: rows}
	if host != localHost {
		return a.openRemote(ctx, host, t, o)
	}
	l, err := a.localCLI(ctx)
	if err != nil {
		return "", err
	}
	dir, args, err := (&cli.Client{Host: l}).TaskArgs(t)
	if err != nil {
		return "", err
	}
	return a.terms.Start(l.Command(dir, args...), o)
}

// WriteTerminal sends keyboard input.
func (a *App) WriteTerminal(id, data string) error { return a.terms.Write(id, []byte(data)) }

// ResizeTerminal sets a terminal's size.
func (a *App) ResizeTerminal(id string, cols, rows uint16) error {
	return a.terms.Resize(id, cols, rows)
}

// AckTerminal reports that n bytes of output have been drawn.
func (a *App) AckTerminal(id string, n int) error { return a.terms.Ack(id, n) }

// CloseTask ends a terminal's command. exitEvent follows once a session's
// scan is done. A lasting session on a remote host is not ended, only left.
func (a *App) CloseTask(id string) error { return a.terms.Close(id) }

// Quit ends the app after the user agreed to end the sessions. With force it
// does not wait for them, so their scans may not finish.
func (a *App) Quit(force bool) {
	a.mu.Lock()
	a.quitting, a.force = true, a.force || force // a normal quit does not take back a forced one
	a.mu.Unlock()
	a.ui.Quit()
}

// MayQuit reports whether the app can quit without asking. If not, it makes the
// window ask. Lasting sessions on remote hosts go on, so they do not count.
func MayQuit(a *App) bool {
	a.mu.Lock()
	quitting := a.quitting
	a.mu.Unlock()
	if quitting || a.terms.Busy() == 0 {
		return true
	}
	a.ui.Emit(quitEvent, nil)
	return false
}

// ServiceShutdown ends all sessions and connections when the app quits.
func (a *App) ServiceShutdown() error {
	a.mu.Lock()
	timeout := quitTimeout
	if a.force {
		timeout = 0
	}
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return errors.Join(a.terms.CloseAll(ctx), a.disconnectAll())
}

// events sends terminal output to the window.
type events struct{ a *App }

func (e events) Output(id string, data []byte) {
	e.a.ui.Emit(outputEvent, OutputData{ID: id, Data: base64.StdEncoding.EncodeToString(data)})
}

func (e events) Exited(id string, code int) {
	e.a.exited(id, code)
	e.a.ui.Emit(exitEvent, ExitData{ID: id, Code: code})
}
