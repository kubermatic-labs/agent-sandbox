package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// connectSeconds bounds reaching a host, connectTimeout also logging in.
	connectSeconds = 10
	connectTimeout = 20 * time.Second
	// persistSeconds is how long a connection without any command stays open.
	// The app polls more often, so this only ends connections it left behind.
	persistSeconds = 300
	// controlTimeout bounds talking to a connection's own ssh process.
	controlTimeout = 3 * time.Second
	// maxSocketPath is what macOS allows, minus the suffix ssh appends while it
	// creates the socket.
	maxSocketPath = 104 - 18
)

// destinationRE allows names from the SSH config and user@host. Neither part
// can start with a hyphen.
var destinationRE = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9._+@-]*@)?[A-Za-z0-9_:][A-Za-z0-9._:-]*$`)

// Target says how to reach a remote host. Everything else belongs in the
// user's SSH config.
type Target struct {
	Name    string `json:"name"`    // from the SSH config, or user@host
	Port    int    `json:"port"`    // 0 for the SSH config's
	KeyFile string `json:"keyFile"` // "" for the SSH config's
}

// Validate refuses what ssh could take for something else.
func (t Target) Validate() error {
	if len(t.Name) > 255 || !destinationRE.MatchString(t.Name) {
		return fmt.Errorf("%q is neither a host name nor user@host", t.Name)
	}
	if t.Port < 0 || t.Port > 65535 {
		return fmt.Errorf("port %d is not between 1 and 65535", t.Port)
	}
	if t.KeyFile != "" && !filepath.IsAbs(t.KeyFile) {
		return fmt.Errorf("the key file %q is not an absolute path", t.KeyFile)
	}
	if strings.ContainsAny(t.KeyFile, "%$\x00\n") { // ssh would expand it
		return errors.New("a key file whose path contains % or $ has to be set in the SSH config")
	}
	return nil
}

// ID identifies the host in the app. It is never "local".
func (t Target) ID() string { return "ssh:" + t.Name + "#" + strconv.Itoa(t.Port) }

// SSH runs the system's ssh. It holds the directory with the sockets of the
// shared connections.
type SSH struct {
	program string
	env     []string
	dir     string
	config  string // an SSH config instead of the user's; only tests set it

	mu   sync.Mutex
	next int
}

// NewSSH finds ssh in the PATH of env and creates the directory for sockets.
func NewSSH(env []string) (*SSH, error) {
	found := inPath(env, "ssh")
	if len(found) == 0 {
		return nil, errors.New("ssh was not found in your PATH")
	}
	// The CLI never mounts the first two into a sandbox. The path of a Unix
	// socket is short, so /tmp is the last resort.
	for _, parent := range []string{Lookup(env, "XDG_RUNTIME_DIR"), os.TempDir(), "/tmp"} {
		if !filepath.IsAbs(parent) || strings.ContainsAny(parent, "%$\"\\") {
			continue
		}
		dir, err := os.MkdirTemp(parent, "asb-ssh-") // mode 0700
		if err != nil {
			continue
		}
		if len(dir)+len("/9999") <= maxSocketPath {
			return &SSH{program: found[0], env: env, dir: dir}, nil
		}
		_ = os.Remove(dir)
	}
	return nil, errors.New("there is no directory for the sockets of ssh")
}

// Close removes the directory. All hosts have to be disconnected before.
func (s *SSH) Close() error { return os.RemoveAll(s.dir) }

// Remote is another machine. All its commands share one connection.
type Remote struct {
	Target
	ssh    *SSH
	socket string
	gate   chan struct{} // held while connecting, so there is one attempt at a time

	mu      sync.Mutex
	blocked *Error // why the app does not connect by itself, nil if it does
}

// Remote returns the host for t, which is not connected yet.
func (s *SSH) Remote(t Target) (*Remote, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	return &Remote{Target: t, ssh: s, socket: filepath.Join(s.dir, strconv.Itoa(s.next)), gate: make(chan struct{}, 1)}, nil
}

// options are for every ssh command. They win over the user's SSH config. The
// remote host gets no way back to this machine (desktop spec 5.7).
func (r *Remote) options(more ...string) []string {
	var args []string
	if r.ssh.config != "" {
		args = append(args, "-F", r.ssh.config)
	}
	for _, o := range append([]string{
		`ControlPath="` + r.socket + `"`,
		"ForwardAgent=no", "ForwardX11=no", "ClearAllForwardings=yes", "Tunnel=no",
		"PermitLocalCommand=no", "RemoteCommand=none",
		"EscapeChar=none", // or ~C could open a forwarding
		"ForkAfterAuthentication=no", "StdinNull=no",
		"ConnectTimeout=" + strconv.Itoa(connectSeconds),
		"ServerAliveInterval=10", "ServerAliveCountMax=3",
	}, more...) {
		args = append(args, "-o", o)
	}
	if r.Port != 0 {
		args = append(args, "-p", strconv.Itoa(r.Port))
	}
	if r.KeyFile != "" {
		args = append(args, "-o", "IdentitiesOnly=yes", "-i", r.KeyFile)
	}
	return args
}

// background are the options for commands the user does not see: ssh fails
// instead of asking, and prints errors only.
var background = []string{"BatchMode=yes", "StrictHostKeyChecking=yes", "UpdateHostKeys=no", "LogLevel=ERROR"}

func (r *Remote) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.ssh.program, args...)
	cmd.Dir = noProject()
	cmd.Env = append(slices.Clone(r.ssh.env), "SSH_ASKPASS_REQUIRE=never")
	// The shared connection's process has the command's output open, too, and
	// keeps it until the remote command ends, even if this one is gone.
	cmd.WaitDelay = time.Second
	return cmd
}

// control talks to the shared connection's ssh process on this machine.
func (r *Remote) control(ctx context.Context, action string) bool {
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	args := append(r.options(background...), "-O", action, "--", r.Name)
	res, err := run(ctx, r.command(ctx, args...), true)
	return err == nil && res.code == 0
}

// Connected reports whether the shared connection exists.
func (r *Remote) Connected(ctx context.Context) bool {
	if _, err := os.Lstat(r.socket); err != nil {
		return false
	}
	return r.control(ctx, "check")
}

func (r *Remote) block(e *Error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.blocked = e
}

func (r *Remote) blockedBy() *Error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.blocked
}

// Connect opens the shared connection unless it exists, and reports whether it
// is new. It never asks the user anything. If ssh would have to, it fails with
// the kind Login or HostKey and does not try again until Unblock, since
// repeated failed logins can lock the user out.
func (r *Remote) Connect(ctx context.Context) (fresh bool, err error) {
	select {
	case r.gate <- struct{}{}:
		defer func() { <-r.gate }()
	case <-ctx.Done():
		return false, ctx.Err()
	}
	if e := r.blockedBy(); e != nil {
		return false, e
	}
	if r.Connected(ctx) {
		return false, nil
	}
	_ = os.Remove(r.socket) // left by a connection that was killed
	limit, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	res, err := run(limit, r.command(limit, r.master(background...)...), true)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		return false, &Error{Disconnected, fmt.Sprintf("%s did not answer in time", r.Name)}
	}
	if res.code == 0 {
		return true, nil
	}
	e := connectError(r.Name, res)
	if e.Kind != Disconnected {
		r.block(e)
	}
	return false, e
}

// master are the arguments that open the shared connection. ssh goes to the
// background once the user is logged in.
func (r *Remote) master(more ...string) []string {
	o := append([]string{"ControlMaster=yes", "ControlPersist=" + strconv.Itoa(persistSeconds)}, more...)
	return append(r.options(o...), "-N", "--", r.Name)
}

func connectError(name string, res result) *Error {
	msg := res.stderr
	if msg == "" {
		msg = fmt.Sprintf("ssh to %s ended with status %d", name, res.code)
	}
	for _, k := range []struct {
		text string
		kind Kind
	}{
		{"REMOTE HOST IDENTIFICATION HAS CHANGED", HostKey},
		{"REVOKED HOST KEY", HostKey},
		{"Host key verification failed", Login},
		{"Permission denied", Login},
		{"Too many authentication failures", Login},
	} {
		if strings.Contains(msg, k.text) {
			return &Error{k.kind, msg}
		}
	}
	return &Error{Disconnected, msg}
}

// LoginCommand returns the unstarted command that connects in a terminal tab,
// where ssh itself asks for host keys, passwords and codes. Meanwhile the app
// does not try to connect. The caller calls LoggedIn when the command ended.
func (r *Remote) LoginCommand(ctx context.Context) (*exec.Cmd, error) {
	select {
	case r.gate <- struct{}{}:
		defer func() { <-r.gate }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	args := append(r.options(), "-O", "check", "--", r.Name) // nothing left to ask
	if !r.Connected(ctx) {
		_ = os.Remove(r.socket)
		args = r.master("StrictHostKeyChecking=ask")
	}
	r.block(&Error{Login, "Log in to " + r.Name + " in its terminal tab."})
	cmd := exec.Command(r.ssh.program, args...)
	cmd.Dir = noProject()
	cmd.Env = append(terminalEnv(r.ssh.env, cmd.Dir), "SSH_ASKPASS_REQUIRE=never")
	return cmd, nil
}

// LoggedIn reports how LoginCommand ended.
func (r *Remote) LoggedIn(ok bool) {
	if ok {
		r.block(nil)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blocked != nil && r.blocked.Kind == Login { // not disconnected meanwhile
		r.blocked = &Error{Login, "You are not logged in to " + r.Name + "."}
	}
}

// Unblock lets the app connect again after Disconnect or a failed login.
func (r *Remote) Unblock() { r.block(nil) }

// Disconnect ends the shared connection, and with it every command and
// terminal that uses it. The app does not connect again until Unblock.
func (r *Remote) Disconnect(ctx context.Context) {
	r.block(&Error{Off, "You disconnected " + r.Name + "."})
	select { // a connection attempt under way
	case r.gate <- struct{}{}:
		defer func() { <-r.gate }()
	case <-ctx.Done():
	}
	if _, err := os.Lstat(r.socket); err == nil {
		r.control(ctx, "exit")
	}
}
