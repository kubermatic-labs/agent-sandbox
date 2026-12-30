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
	"time"
)

// JSONVersion is the version of the CLI's JSON output the app understands.
const JSONVersion = 1

// queryTimeout bounds commands that only read state (desktop spec 7).
const queryTimeout = 15 * time.Second

// ErrUnsupported means the CLI is too old or too new for this app.
var ErrUnsupported = errors.New("this agent-sandbox version does not work with the app")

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

// Status is `status --all --json`, without the volumes.
type Status struct {
	Version   int       `json:"version"`
	Sandboxes []Sandbox `json:"sandboxes"`
	Findings  []Finding `json:"findings"`
}

// Client runs one agent-sandbox binary.
type Client struct {
	Path string   // absolute, symlinks resolved
	Env  []string // the user's login shell environment
}

// Find returns the client for the first agent-sandbox in env's PATH, as the
// shell would pick it.
func Find(env []string) (*Client, error) {
	for _, dir := range filepath.SplitList(lookup(env, "PATH")) {
		if !filepath.IsAbs(dir) {
			continue // relative entries depend on the directory
		}
		p, err := filepath.EvalSymlinks(filepath.Join(dir, "agent-sandbox"))
		if err != nil {
			continue
		}
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return &Client{Path: p, Env: env}, nil
		}
	}
	return nil, errors.New("agent-sandbox was not found in your PATH")
}

func lookup(env []string, key string) string {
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
		Version    int    `json:"version"`
		CLIVersion string `json:"cliVersion"`
	}
	if err := c.query(ctx, &v, "version", "--json"); err != nil {
		if ctx.Err() != nil {
			return "", err
		}
		return "", fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	if v.Version != JSONVersion {
		return "", fmt.Errorf("%w: it uses output version %d, the app needs %d", ErrUnsupported, v.Version, JSONVersion)
	}
	return v.CLIVersion, nil
}

// Status lists every project's sandboxes and findings.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	if err := c.query(ctx, &s, "status", "--all", "--json"); err != nil {
		return Status{}, err
	}
	if s.Version != JSONVersion {
		return Status{}, fmt.Errorf("%w: output version %d", ErrUnsupported, s.Version)
	}
	return s, nil
}

// Stop stops one sandbox and ends its sessions. Like every command that
// changes something, it has no timeout of its own.
func (c *Client) Stop(ctx context.Context, root, name string) error {
	if err := c.check(root, name); err != nil {
		return err
	}
	_, err := c.run(ctx, root, "stop", "-n", name)
	return err
}

// Session describes a session to open.
type Session struct {
	Root    string
	Name    string // sandbox
	Profile string // "" for the config's
}

// SessionCommand returns the unstarted command for an interactive session.
func (c *Client) SessionCommand(s Session) (*exec.Cmd, error) {
	if err := c.check(s.Root, s.Name); err != nil {
		return nil, err
	}
	args := []string{"-n", s.Name}
	if s.Profile != "" {
		if !nameRE.MatchString(s.Profile) {
			return nil, fmt.Errorf("invalid profile name %q", s.Profile)
		}
		args = append(args, "--profile", s.Profile)
	}
	cmd := exec.Command(c.Path, args...)
	cmd.Dir = s.Root
	cmd.Env = append(slices.Clone(c.Env), "PWD="+s.Root, "TERM=xterm-256color", "COLORTERM=truecolor")
	return cmd, nil
}

// check validates a project folder and a sandbox name. It refuses a project
// that contains the CLI itself, since an agent could have written that file.
func (c *Client) check(root, name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid sandbox name %q", name)
	}
	if !filepath.IsAbs(root) {
		return fmt.Errorf("project folder %q is not an absolute path", root)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(real); err != nil {
		return err
	} else if !fi.IsDir() {
		return fmt.Errorf("%q is not a folder", root)
	}
	if rel, err := filepath.Rel(real, c.Path); err == nil && filepath.IsLocal(rel) {
		return fmt.Errorf("refusing to use %s: it is inside the project %s, where an agent could change it", c.Path, root)
	}
	return nil
}

func (c *Client) query(ctx context.Context, out any, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	b, err := c.run(ctx, os.TempDir(), args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("agent-sandbox %s: unreadable output: %w", args[0], err)
	}
	return nil
}

func (c *Client) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.Path, args...)
	cmd.Dir, cmd.Env = dir, append(slices.Clone(c.Env), "PWD="+dir)
	cmd.WaitDelay = time.Second // an engine child may hold the pipes open
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("agent-sandbox %s: %w", args[0], ctx.Err())
	}
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("agent-sandbox %s: %s", args[0], msg)
		}
		return nil, fmt.Errorf("agent-sandbox %s: %w", args[0], err)
	}
	return stdout.Bytes(), nil
}
