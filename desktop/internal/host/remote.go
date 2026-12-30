package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// protocol is the version of the requests to `agent-sandbox _remote` and
	// of its answers.
	protocol = 1
	// queryTimeout bounds requests that end at once.
	queryTimeout = 15 * time.Second
	// installTimeout bounds downloading the CLI.
	installTimeout = 5 * time.Minute
	// sshFailed is ssh's exit code for its own errors.
	sshFailed = 255
)

var sessionRE = regexp.MustCompile(`^[a-z0-9]{8,32}$`)

// Request is what `agent-sandbox _remote` does.
type Request struct {
	Op   string   // run, task, start, attach, sessions, end, forget, dirs or check
	Dir  string   // absolute, or "" for the home directory
	Args []string // for run, task and start
	ID   string   // of a session
}

// encode returns the command for the remote shell. Whatever it is, it sees one
// word without special characters. The login shell supplies the full PATH.
func (q Request) encode(marker string) (string, error) {
	if q.Dir != "" && (!path.IsAbs(q.Dir) || strings.ContainsRune(q.Dir, 0)) {
		return "", fmt.Errorf("folder %q is not an absolute path", q.Dir)
	}
	b, err := json.Marshal(struct {
		Version int      `json:"version"`
		Marker  string   `json:"marker"`
		Op      string   `json:"op"`
		Dir     string   `json:"dir,omitempty"`
		Args    []string `json:"args,omitempty"`
		ID      string   `json:"id,omitempty"`
	}{protocol, marker, q.Op, q.Dir, q.Args, q.ID})
	if err != nil {
		return "", err
	}
	return `exec "$SHELL" -l -c "agent-sandbox _remote ` + base64.RawURLEncoding.EncodeToString(b) + `"`, nil
}

// do sends a request over the shared connection and returns what the command
// printed. Startup files may print something too, which comes before the marker.
func (r *Remote) do(ctx context.Context, q Request) (result, error) {
	if _, err := r.Connect(ctx); err != nil {
		return result{}, err
	}
	marker := rand.Text()
	command, err := q.encode(marker)
	if err != nil {
		return result{}, err
	}
	cmd := r.command(ctx, r.client("-T", command)...)
	if q.Op == "run" {
		// The host ends the command when its input ends, so the pipe stays open
		// until ssh has ended. sshd sends no signal without a terminal.
		if _, err := cmd.StdinPipe(); err != nil {
			return result{}, err
		}
	}
	res, err := run(ctx, cmd, true)
	if errors.Is(err, context.DeadlineExceeded) {
		return result{}, &Error{Disconnected, r.Name + " did not answer in time"}
	}
	if err != nil {
		return result{}, err
	}
	_, out, ok := bytes.Cut(res.stdout, []byte(marker+"\n"))
	switch {
	case res.code == sshFailed:
		return result{}, connectError(r.Name, res)
	case !ok:
		return result{}, unsupported(r.Name, res)
	}
	res.stdout = out
	return res, nil
}

// client are the arguments for a command that uses the shared connection.
func (r *Remote) client(tty, command string) []string {
	o := append([]string{"ControlMaster=no", "SessionType=default"}, background...)
	return append(r.options(o...), tty, "--", r.Name, command)
}

// unsupported describes a CLI that did not even print the marker.
func unsupported(name string, res result) *Error {
	msg := "The agent-sandbox on " + name + " cannot be used by the app. It may be too old."
	switch res.code {
	case 127:
		msg = "agent-sandbox was not found on " + name + ", in the PATH of your login shell there."
	case 2: // it knows _remote, but not this request
		msg = "The agent-sandbox on " + name + " refused the app's request. The two may be too far apart in age."
	}
	if res.stderr != "" {
		msg += "\n" + res.stderr
	}
	return &Error{Setup, msg}
}

// CheckDir validates a project folder's path. Whether it exists, only the
// host knows.
func (r *Remote) CheckDir(root string) error {
	if !path.IsAbs(root) {
		return fmt.Errorf("project folder %q is not an absolute path", root)
	}
	return nil
}

// Read runs a CLI command that changes nothing. When ctx ends, the host ends
// the command and everything it started.
func (r *Remote) Read(ctx context.Context, dir string, args ...string) ([]byte, error) {
	res, err := r.do(ctx, Request{Op: "run", Dir: dir, Args: args})
	if err != nil {
		return nil, err
	}
	if res.code != 0 {
		return nil, failure(args[0], res)
	}
	return res.stdout, nil
}

// Change runs a CLI command that changes something. When ctx ends, it does not
// wait any longer; the host finishes the step under way and starts no other.
func (r *Remote) Change(ctx context.Context, dir string, args ...string) error {
	_, err := r.Read(ctx, dir, args...)
	return err
}

// query sends a request and decodes its answer.
func (r *Remote) query(ctx context.Context, q Request, out any) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	res, err := r.do(ctx, q)
	if err != nil {
		return err
	}
	if res.code != 0 {
		return failure("_remote "+q.Op, res)
	}
	var v struct {
		Version int `json:"version"`
	}
	if err = json.Unmarshal(res.stdout, &v); err == nil && v.Version != protocol {
		return &Error{Setup, fmt.Sprintf("The agent-sandbox on %s answers in version %d, but the app needs %d.", r.Name, v.Version, protocol)}
	}
	if err == nil {
		err = json.Unmarshal(res.stdout, out)
	}
	if err != nil {
		return fmt.Errorf("agent-sandbox _remote %s: unreadable output: %w", q.Op, err)
	}
	return nil
}

// Session is a session that keeps running on the host without the app.
type Session struct {
	ID        string    `json:"id"`
	Root      string    `json:"root"`
	Name      string    `json:"name"` // of the sandbox
	Args      []string  `json:"args"`
	StartedAt time.Time `json:"startedAt"`
	Attached  bool      `json:"attached"`
	ExitCode  *int      `json:"exitCode"` // nil while it runs
}

// Sessions lists the host's sessions.
func (r *Remote) Sessions(ctx context.Context) ([]Session, error) {
	var out struct {
		Sessions []Session `json:"sessions"`
	}
	if err := r.query(ctx, Request{Op: "sessions"}, &out); err != nil {
		return nil, err
	}
	sessions := []Session{}
	for _, s := range out.Sessions {
		if sessionRE.MatchString(s.ID) {
			s.Args = append([]string{}, s.Args...)
			sessions = append(sessions, s)
		}
	}
	return sessions, nil
}

func checkSession(id string) error {
	if !sessionRE.MatchString(id) {
		return fmt.Errorf("invalid session ID %q", id)
	}
	return nil
}

// End asks a session to end. Its CLI then checks the project as usual.
func (r *Remote) End(ctx context.Context, id string) error { return r.session(ctx, "end", id) }

// Forget removes an ended session from the list.
func (r *Remote) Forget(ctx context.Context, id string) error { return r.session(ctx, "forget", id) }

func (r *Remote) session(ctx context.Context, op, id string) error {
	if err := checkSession(id); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	res, err := r.do(ctx, Request{Op: op, ID: id})
	if err == nil && res.code != 0 {
		err = failure("_remote "+op, res)
	}
	return err
}

// Dirs are the folders in a folder.
type Dirs struct {
	Dir       string   `json:"dir"`
	Parent    *string  `json:"parent"` // nil for /
	Dirs      []string `json:"dirs"`
	Truncated bool     `json:"truncated"`
}

// Dirs lists the folders in dir, or in the home directory if that is "".
func (r *Remote) Dirs(ctx context.Context, dir string) (Dirs, error) {
	var d Dirs
	if err := r.query(ctx, Request{Op: "dirs", Dir: dir}, &d); err != nil {
		return Dirs{}, err
	}
	if !path.IsAbs(d.Dir) || d.Parent != nil && !path.IsAbs(*d.Parent) {
		return Dirs{}, fmt.Errorf("agent-sandbox _remote dirs: %q is not an absolute path", d.Dir)
	}
	d.Dirs = slices.DeleteFunc(append([]string{}, d.Dirs...), func(name string) bool {
		return name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00")
	})
	return d, nil
}

// Missing reports whether a folder is gone. Any other error counts as there.
func (r *Remote) Missing(ctx context.Context, dir string) bool {
	_, err := r.Dirs(ctx, dir)
	// Go's own text for ENOENT, in every language.
	return err != nil && KindOf(err) == "" && strings.Contains(err.Error(), "no such file or directory")
}

// Capabilities is what keeps sessions running without the app.
type Capabilities struct {
	Tmux         *string `json:"tmux"`         // its version, nil if there is none
	UserServices bool    `json:"userServices"` // systemd runs services of the user
	Lingering    *bool   `json:"lingering"`    // they outlive the last login; nil if unknown
}

// Check returns the host's capabilities.
func (r *Remote) Check(ctx context.Context) (Capabilities, error) {
	var c Capabilities
	err := r.query(ctx, Request{Op: "check"}, &c)
	return c, err
}

// Terminal returns the unstarted command for an interactive request: task,
// start or attach. Its output starts after the marker.
func (r *Remote) Terminal(ctx context.Context, q Request) (cmd *exec.Cmd, marker string, err error) {
	if q.Op != "task" {
		if err := checkSession(q.ID); err != nil {
			return nil, "", err
		}
	}
	if _, err := r.Connect(ctx); err != nil {
		return nil, "", err
	}
	marker = rand.Text()
	command, err := q.encode(marker)
	if err != nil {
		return nil, "", err
	}
	cmd = exec.Command(r.ssh.program, r.client("-tt", command)...)
	cmd.Dir = noProject()
	cmd.Env = append(terminalEnv(r.ssh.env, cmd.Dir), "SSH_ASKPASS_REQUIRE=never")
	return cmd, marker, nil
}
