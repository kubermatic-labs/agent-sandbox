// Package cli runs the installed agent-sandbox CLI and decodes its JSON
// output. The app never imports the CLI's packages (desktop spec 2.1).
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// JSONVersion is the version of the CLI's JSON output the app understands.
const JSONVersion = 1

// queryTimeout bounds commands that only read state (desktop spec 7).
const queryTimeout = 15 * time.Second

// endTimeout is how long a cancelled command may take to end by itself.
const endTimeout = 3 * time.Second

// keychainTimeout leaves the user time to unlock the keychain.
const keychainTimeout = 2 * time.Minute

// ErrUnsupported means the CLI is too old or too new for this app.
var ErrUnsupported = errors.New("this agent-sandbox version does not work with the app")

// ErrNotFound means there is no CLI to run.
var ErrNotFound = errors.New("agent-sandbox was not found")

// nameRE is the CLI's pattern for sandbox and profile names.
var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)

// Sandbox is one entry of `status --json`. Pointers are nil if unknown.
type Sandbox struct {
	Name        string     `json:"name"`
	ProjectID   string     `json:"projectId"`
	ProjectRoot string     `json:"projectRoot"`
	ContainerID string     `json:"containerId"`
	State       string     `json:"state"`
	StartedAt   *time.Time `json:"startedAt"`
	ExitCode    *int       `json:"exitCode"`
	Sessions    *int       `json:"sessions"`
	Stale       bool       `json:"stale"`
	GitMode     string     `json:"gitMode"`
}

// Finding is a path the post-session scan reported.
type Finding struct {
	ProjectID string `json:"projectId"`
	Path      string `json:"path"`
	Reason    string `json:"reason"`
}

// Status is `status --json`, without the volumes. ProjectRoot is "" for
// `status --all`.
type Status struct {
	Version     int       `json:"version"`
	ProjectRoot string    `json:"projectRoot"`
	Sandboxes   []Sandbox `json:"sandboxes"`
	Findings    []Finding `json:"findings"`
}

// Client runs one agent-sandbox binary.
type Client struct {
	Path   string   // absolute, symlinks resolved
	Others []string // further CLIs in PATH, which the shell would not run
	Env    []string // the user's login shell environment
}

// Find returns the client for the configured path or, if that is "", for the
// first agent-sandbox in env's PATH, as the shell would pick it.
func Find(env []string, configured string) (*Client, error) {
	if configured != "" {
		p, ok := executable(configured)
		if !ok {
			return nil, fmt.Errorf("%w: %s, which is set in the settings, is not a program", ErrNotFound, configured)
		}
		return &Client{Path: p, Env: env}, nil
	}
	var found []string
	for _, dir := range filepath.SplitList(Lookup(env, "PATH")) {
		if !filepath.IsAbs(dir) {
			continue // relative entries depend on the directory
		}
		if p, ok := executable(filepath.Join(dir, "agent-sandbox")); ok && !slices.Contains(found, p) {
			found = append(found, p)
		}
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("%w in your PATH", ErrNotFound)
	}
	return &Client{Path: found[0], Others: found[1:], Env: env}, nil
}

// executable returns path with symlinks resolved if it is a program.
func executable(path string) (string, bool) {
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	fi, err := os.Stat(p)
	return p, err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0
}

// Lookup returns a variable's value in env, or "".
func Lookup(env []string, key string) string {
	for _, kv := range slices.Backward(env) {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

// CheckVersion returns the CLI's version, or ErrUnsupported.
func (c *Client) CheckVersion(ctx context.Context) (string, error) {
	var v struct {
		CLIVersion string `json:"cliVersion"`
	}
	if err := c.query(ctx, &v, "version", "--json"); err != nil {
		if ctx.Err() != nil || errors.Is(err, ErrUnsupported) {
			return "", err
		}
		return "", fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	return v.CLIVersion, nil
}

// OutsideOf refuses a CLI that is inside one of the project folders, since an
// agent could have written that file (desktop spec 2.3).
func (c *Client) OutsideOf(roots ...string) error {
	for _, root := range roots {
		real, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue // a deleted folder contains nothing
		}
		if rel, err := filepath.Rel(real, c.Path); err == nil && filepath.IsLocal(rel) {
			return fmt.Errorf("refusing to use %s: it is inside the project %s, where an agent could change it", c.Path, root)
		}
	}
	return nil
}

// checkRoot validates a project folder.
func (c *Client) checkRoot(root string) error {
	if !filepath.IsAbs(root) {
		return fmt.Errorf("project folder %q is not an absolute path", root)
	}
	if fi, err := os.Stat(root); err != nil {
		return err
	} else if !fi.IsDir() {
		return fmt.Errorf("%q is not a folder", root)
	}
	return c.OutsideOf(root)
}

func checkName(what, name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid %s name %q", what, name)
	}
	return nil
}

// check validates a project folder and a sandbox name.
func (c *Client) check(root, name string) error {
	if err := checkName("sandbox", name); err != nil {
		return err
	}
	return c.checkRoot(root)
}

// queryAt runs a command that only reads state in dir and decodes its JSON.
func (c *Client) queryAt(ctx context.Context, dir string, out any, args ...string) error {
	return c.queryFor(ctx, queryTimeout, dir, out, args...)
}

func (c *Client) queryFor(ctx context.Context, timeout time.Duration, dir string, out any, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	b, err := c.read(ctx, dir, args...)
	if err != nil {
		return err
	}
	var v struct {
		Version int `json:"version"`
	}
	err = json.Unmarshal(b, &v)
	if err == nil && v.Version != JSONVersion {
		return fmt.Errorf("%w: agent-sandbox %s uses output version %d, the app needs %d", ErrUnsupported, args[0], v.Version, JSONVersion)
	}
	if err == nil {
		err = json.Unmarshal(b, out)
	}
	if err != nil {
		return fmt.Errorf("agent-sandbox %s: unreadable output, the app needs version %d: %w", args[0], JSONVersion, err)
	}
	return nil
}

func (c *Client) query(ctx context.Context, out any, args ...string) error {
	return c.queryAt(ctx, os.TempDir(), out, args...)
}

// read runs a command that changes nothing. When ctx ends, so do the CLI and
// everything it started: it gets SIGTERM, on which it ends the engine's
// commands, and SIGKILL if it hangs.
func (c *Client) read(ctx context.Context, dir string, args ...string) ([]byte, error) {
	b, pid, err := c.run(ctx, dir, func(p *os.Process) error { return syscall.Kill(-p.Pid, syscall.SIGTERM) }, args...)
	if ctx.Err() != nil && pid > 0 {
		_ = syscall.Kill(-pid, syscall.SIGKILL) // what ignored SIGTERM, if anything
	}
	return b, err
}

// change runs a command that changes something. When ctx ends, only the CLI
// gets SIGTERM and starts no further step; the engine or git command under way
// is finished, not cut off.
func (c *Client) change(ctx context.Context, dir string, args ...string) error {
	_, _, err := c.run(ctx, dir, func(p *os.Process) error { return p.Signal(syscall.SIGTERM) }, args...)
	return err
}

func (c *Client) run(ctx context.Context, dir string, end func(*os.Process) error, args ...string) (out []byte, pid int, err error) {
	cmd := exec.CommandContext(ctx, c.Path, args...)
	cmd.Dir, cmd.Env = dir, append(slices.Clone(c.Env), "PWD="+dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return end(cmd.Process) }
	cmd.WaitDelay = endTimeout
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	if err == nil {
		return stdout.Bytes(), pid, nil
	}
	if ctx.Err() != nil {
		return nil, pid, fmt.Errorf("agent-sandbox %s: %w", args[0], ctx.Err())
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return nil, pid, fmt.Errorf("agent-sandbox %s: %s", args[0], msg)
	}
	return nil, pid, fmt.Errorf("agent-sandbox %s: %w", args[0], err)
}
