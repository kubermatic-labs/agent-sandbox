package backend

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"k8c.io/agent-sandbox/desktop/internal/cli"
	"k8c.io/agent-sandbox/desktop/internal/host"
	"k8c.io/agent-sandbox/desktop/internal/overview"
	"k8c.io/agent-sandbox/desktop/internal/setup"
	"k8c.io/agent-sandbox/desktop/internal/store"
	"k8c.io/agent-sandbox/desktop/internal/terminal"
)

const (
	// goneTTL is how long the app believes that a remote folder exists or not.
	goneTTL = time.Minute
	// goneTimeout bounds asking for all of a host's folders.
	goneTimeout = 15 * time.Second
	// disconnectTimeout bounds ending a connection.
	disconnectTimeout = 3 * time.Second
)

// HostError is an error that the window does not only show. Wails passes its
// fields on as the error's cause.
type HostError struct {
	Kind host.Kind `json:"kind"`
	err  error
}

func (e *HostError) Error() string { return e.err.Error() }
func (e *HostError) Unwrap() error { return e.err }

// withKind adds what has to happen before the host can be used, if anything.
func withKind(err error) error {
	kind := host.KindOf(err)
	if kind == "" && errors.Is(err, cli.ErrUnsupported) {
		kind = host.Setup
	}
	if kind == "" {
		return err
	}
	return &HostError{Kind: kind, err: err}
}

// Host is a remote host in the window's list.
type Host struct {
	ID string `json:"id"`
	host.Target
	Recent []string `json:"recent"` // folders chosen before
}

// HostStatus is everything on one host.
type HostStatus struct {
	overview.Overview
	// Sessions keep running without the app. This machine has none.
	Sessions []host.Session `json:"sessions"`
}

// remote is a remote host and what is known about it.
type remote struct {
	*host.Remote
	cli *cli.Client

	mu      sync.Mutex
	checked bool               // the CLI's version, since the app connected
	can     *host.Capabilities // nil until asked
	gone    map[string]folder
	login   string // the terminal that is logging in
}

type folder struct {
	gone bool
	at   time.Time
}

// ready connects and checks the CLI's version once per connection.
func (r *remote) ready(ctx context.Context) error {
	fresh, err := r.Connect(ctx)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if fresh {
		r.checked, r.can = false, nil
	}
	checked := r.checked
	r.mu.Unlock()
	if checked {
		return nil
	}
	if _, err := r.cli.CheckVersion(ctx); err != nil {
		return err
	}
	r.mu.Lock()
	r.checked = true
	r.mu.Unlock()
	return nil
}

func (r *remote) capabilities(ctx context.Context, cached bool) (host.Capabilities, error) {
	r.mu.Lock()
	can := r.can
	r.mu.Unlock()
	if cached && can != nil {
		return *can, nil
	}
	c, err := r.Check(ctx)
	if err != nil {
		return c, err
	}
	r.mu.Lock()
	r.can = &c
	r.mu.Unlock()
	return c, nil
}

// missing says which folders are gone. Only the host can tell, so the app asks
// for each folder once a minute.
func (r *remote) missing(ctx context.Context, roots []string) map[string]bool {
	ctx, cancel := context.WithTimeout(ctx, goneTimeout)
	defer cancel()
	var wg sync.WaitGroup
	slots := make(chan struct{}, 3) // sshd allows ten commands per connection
	r.mu.Lock()
	known := maps.Clone(r.gone)
	r.mu.Unlock()
	now := time.Now()
	for _, root := range roots {
		if f, ok := known[root]; ok && now.Sub(f.at) < goneTTL {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if ctx.Err() != nil {
				return
			}
			gone := r.Missing(ctx, root)
			r.mu.Lock()
			r.gone[root] = folder{gone, now}
			r.mu.Unlock()
		})
	}
	wg.Wait()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]bool{}
	for _, root := range roots {
		out[root] = r.gone[root].gone
	}
	return out
}

// remote returns a remote host of the user's list.
func (a *App) remote(id string) (*remote, error) {
	h, err := a.savedHost(id)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if r, ok := a.remotes[id]; ok {
		return r, nil
	}
	if a.ssh == nil {
		if a.ssh, err = host.NewSSH(a.env); err != nil {
			return nil, &host.Error{Kind: host.Disconnected, Msg: err.Error()}
		}
	}
	hr, err := a.ssh.Remote(h.Target)
	if err != nil {
		return nil, err
	}
	r := &remote{Remote: hr, cli: &cli.Client{Host: hr}, gone: map[string]folder{}}
	a.remotes[id] = r
	return r, nil
}

func (a *App) savedHost(id string) (store.Host, error) {
	st, err := a.saved()
	if err != nil {
		return store.Host{}, err
	}
	for _, h := range st.Hosts() {
		if h.ID() == id {
			return h, nil
		}
	}
	return store.Host{}, fmt.Errorf("unknown host %q", id)
}

// Hosts lists the remote hosts.
func (a *App) Hosts() ([]Host, error) {
	st, err := a.saved()
	if err != nil {
		return nil, err
	}
	hosts := []Host{}
	for _, h := range st.Hosts() {
		hosts = append(hosts, Host{ID: h.ID(), Target: h.Target, Recent: append([]string{}, h.Recent...)})
	}
	return hosts, nil
}

// AddHost adds a remote host to the list and returns its ID. It does not
// connect.
func (a *App) AddHost(t host.Target) (string, error) {
	st, err := a.saved()
	if err != nil {
		return "", err
	}
	if rest, ok := strings.CutPrefix(t.KeyFile, "~/"); ok {
		a.mu.Lock()
		t.KeyFile = filepath.Join(a.home, rest)
		a.mu.Unlock()
	}
	if err := t.Validate(); err != nil {
		return "", err
	}
	if t.KeyFile != "" {
		if fi, err := os.Stat(t.KeyFile); err != nil {
			return "", err
		} else if !fi.Mode().IsRegular() {
			return "", fmt.Errorf("%q is not a key file", t.KeyFile)
		}
	}
	return t.ID(), st.AddHost(t)
}

// RemoveHost disconnects a host and forgets it. It deletes nothing there, and
// sessions that keep running go on.
func (a *App) RemoveHost(ctx context.Context, id string) error {
	_ = a.DisconnectHost(ctx, id) // without ssh there is no connection
	st, err := a.saved()
	if err != nil {
		return err
	}
	a.mu.Lock()
	delete(a.remotes, id)
	a.mu.Unlock()
	return st.RemoveHost(id)
}

// ConnectHost connects without asking anything. If ssh has to ask, it fails
// with the kind login; a task of the kind connect then lets it.
func (a *App) ConnectHost(ctx context.Context, id string) error {
	r, err := a.remote(id)
	if err != nil {
		return withKind(err)
	}
	r.Unblock()
	return withKind(r.ready(ctx))
}

// DisconnectHost ends a host's connection until ConnectHost.
func (a *App) DisconnectHost(ctx context.Context, id string) error {
	r, err := a.remote(id)
	if err != nil {
		return err
	}
	r.mu.Lock()
	login := r.login
	r.mu.Unlock()
	if login != "" {
		_ = a.terms.Close(login) // it ended meanwhile
	}
	ctx, cancel := context.WithTimeout(ctx, disconnectTimeout)
	defer cancel()
	r.Disconnect(ctx)
	a.setRunning(id, nil)
	return nil
}

// login opens a terminal in which ssh logs in to a host.
func (a *App) login(ctx context.Context, r *remote, o terminal.Options) (string, error) {
	cmd, err := r.LoginCommand(ctx)
	if err != nil {
		return "", err
	}
	o.Detached = true // nothing is lost if it ends
	r.mu.Lock()       // exited waits until the ID is known
	defer r.mu.Unlock()
	term, err := a.terms.Start(cmd, o)
	if err != nil {
		r.LoggedIn(false)
		return "", err
	}
	r.login = term
	return term, nil
}

// exited is told about each terminal that ended.
func (a *App) exited(term string, code int) {
	a.mu.Lock()
	remotes := slices.Collect(maps.Values(a.remotes))
	a.mu.Unlock()
	for _, r := range remotes {
		r.mu.Lock()
		if r.login == term {
			r.login = ""
			r.LoggedIn(code == 0)
		}
		r.mu.Unlock()
	}
}

// openRemote starts an interactive command on a remote host.
func (a *App) openRemote(ctx context.Context, id string, t cli.Task, o terminal.Options) (string, error) {
	r, err := a.remote(id)
	if err != nil {
		return "", err
	}
	if t.Kind == "connect" {
		return a.login(ctx, r, o)
	}
	if err := r.ready(ctx); err != nil {
		return "", err
	}
	q := host.Request{Op: "attach", ID: t.Session}
	o.Detached = true
	if t.Kind != "attach" {
		q.Op, q.ID = "task", ""
		if q.Dir, q.Args, err = r.cli.TaskArgs(t); err != nil {
			return "", err
		}
		o.Detached = false
	}
	if t.Kind == "session" {
		q.Op, q.ID = "start", t.Session
		can, err := r.capabilities(ctx, true)
		if err != nil {
			return "", err
		}
		o.Detached = can.Tmux != nil
	}
	cmd, marker, err := r.Terminal(ctx, q)
	if err != nil {
		return "", err
	}
	o.After = marker
	return a.terms.Start(cmd, o)
}

func (a *App) remoteStatus(ctx context.Context, id string) (HostStatus, error) {
	r, err := a.remote(id)
	if err != nil {
		return HostStatus{}, err
	}
	if err := r.ready(ctx); err != nil {
		return HostStatus{}, err
	}
	var sessions []host.Session
	var sessionsErr error
	var wg sync.WaitGroup
	wg.Go(func() { sessions, sessionsErr = r.Sessions(ctx) })
	s, err := r.cli.Status(ctx)
	wg.Wait()
	if err := errors.Join(err, sessionsErr); err != nil {
		return HostStatus{}, err
	}
	h, err := a.savedHost(id) // removed meanwhile?
	if err != nil {
		return HostStatus{}, err
	}
	roots := slices.Clone(h.Projects)
	for _, sb := range s.Sandboxes {
		if sb.ProjectRoot != "" && !slices.Contains(roots, sb.ProjectRoot) {
			roots = append(roots, sb.ProjectRoot)
		}
	}
	gone := r.missing(ctx, roots)
	return HostStatus{Overview: overview.Make(s, h.Projects, func(root string) bool { return gone[root] }), Sessions: sessions}, nil
}

// EndSession asks a session on a remote host to end. Its terminal, if one is
// open, ends once the CLI has checked the project.
func (a *App) EndSession(ctx context.Context, id, session string) error {
	r, err := a.remote(id)
	if err != nil {
		return err
	}
	return r.End(ctx, session)
}

// ForgetSession removes an ended session from a host's list.
func (a *App) ForgetSession(ctx context.Context, id, session string) error {
	r, err := a.remote(id)
	if err != nil {
		return err
	}
	return r.Forget(ctx, session)
}

// HostCapabilities says whether sessions on a host go on without the app.
func (a *App) HostCapabilities(ctx context.Context, id string) (host.Capabilities, error) {
	r, err := a.remote(id)
	if err != nil {
		return host.Capabilities{}, err
	}
	return r.capabilities(ctx, false)
}

// Folders lists the folders in a folder on a remote host, or in the home
// directory if dir is "".
func (a *App) Folders(ctx context.Context, id, dir string) (host.Dirs, error) {
	r, err := a.remote(id)
	if err != nil {
		return host.Dirs{}, err
	}
	return r.Dirs(ctx, dir)
}

// OpenFolder remembers the project that a folder on a remote host belongs to,
// and returns its root.
func (a *App) OpenFolder(ctx context.Context, id, dir string) (string, error) {
	c, err := a.on(ctx, id)
	if err != nil {
		return "", err
	}
	st, err := a.saved()
	if err != nil {
		return "", err
	}
	s, err := c.ProjectStatus(ctx, dir)
	if err != nil {
		return "", err
	}
	if err := c.Host.CheckDir(s.ProjectRoot); err != nil {
		return "", err
	}
	return s.ProjectRoot, st.AddHostProject(id, s.ProjectRoot, dir)
}

func (a *App) remoteChecks(ctx context.Context, id string) ([]setup.Check, error) {
	r, err := a.remote(id)
	if err != nil {
		return nil, err
	}
	_, err = r.Connect(ctx)
	r.mu.Lock()
	r.checked = false // the CLI may be another one by now
	r.mu.Unlock()
	return setup.Remote(ctx, err, r.cli, func(ctx context.Context) (host.Capabilities, error) { return r.capabilities(ctx, false) }), nil
}

// InstallScript is what InstallCLI runs.
func (a *App) InstallScript() string { return host.InstallScript }

// InstallCLI installs the newest CLI for the user on a remote host and returns
// what the script printed.
func (a *App) InstallCLI(ctx context.Context, id string) (string, error) {
	r, err := a.remote(id)
	if err != nil {
		return "", err
	}
	return r.Install(ctx)
}

// disconnectAll ends the connections when the app quits.
func (a *App) disconnectAll() error {
	a.mu.Lock()
	remotes, ssh := slices.Collect(maps.Values(a.remotes)), a.ssh
	a.mu.Unlock()
	if ssh == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), disconnectTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, r := range remotes {
		wg.Go(func() { r.Disconnect(ctx) })
	}
	wg.Wait()
	return ssh.Close()
}
