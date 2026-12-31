package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// Status lists every project's sandboxes and findings.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	err := c.query(ctx, &s, "status", "--all", "--json")
	return s, err
}

// ProjectStatus lists the sandboxes and findings of the project that contains
// dir, and names its root.
func (c *Client) ProjectStatus(ctx context.Context, dir string) (Status, error) {
	if err := c.Host.CheckDir(dir); err != nil {
		return Status{}, err
	}
	var s Status
	if err := c.queryAt(ctx, dir, &s, "status", "--json"); err != nil {
		return Status{}, err
	}
	if s.ProjectRoot == "" { // a CLI from before the field
		s.ProjectRoot = dir
	}
	return s, nil
}

// Stop stops one sandbox and ends its sessions. Like every command that
// changes something, it has no timeout of its own, but ctx can cancel it.
func (c *Client) Stop(ctx context.Context, root, name string) error {
	if err := c.check(root, name); err != nil {
		return err
	}
	return c.Host.Change(ctx, root, "stop", "-n", name)
}

// logLines is how much of a log the app shows.
const logLines = "2000"

// Logs returns the end of a sandbox's log.
func (c *Client) Logs(ctx context.Context, root, name string) (string, error) {
	if err := c.check(root, name); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	b, err := c.Host.Read(ctx, root, "logs", "-n", name, "--tail", logLines)
	return string(b), err
}

// Worktree is one entry of `worktree list --json`. Pointers are nil if unknown.
type Worktree struct {
	Name    string `json:"name"`
	Branch  string `json:"branch"`
	Ahead   *int   `json:"ahead"`
	Dirty   *bool  `json:"dirty"`
	Running *bool  `json:"running"`
	Path    string `json:"path"`
}

// Worktrees lists the project's worktrees.
func (c *Client) Worktrees(ctx context.Context, root string) ([]Worktree, error) {
	if err := c.Host.CheckDir(root); err != nil {
		return nil, err
	}
	var out struct {
		Worktrees []Worktree `json:"worktrees"`
	}
	err := c.queryAt(ctx, root, &out, "worktree", "list", "--json")
	return list(out.Worktrees), err
}

// RemoveWorktree removes a worktree. force stops its sandbox and discards
// uncommitted changes; branch also deletes its branch.
func (c *Client) RemoveWorktree(ctx context.Context, root, name string, force, branch bool) error {
	if err := c.check(root, name); err != nil {
		return err
	}
	args := []string{"worktree", "rm", name}
	if force {
		args = append(args, "--force")
	}
	if branch {
		args = append(args, "--delete-branch")
	}
	return c.Host.Change(ctx, root, args...)
}

// TrustState returns trusted, untrusted or absent. It never approves anything.
func (c *Client) TrustState(ctx context.Context, root string) (string, error) {
	if err := c.Host.CheckDir(root); err != nil {
		return "", err
	}
	var out struct {
		State string `json:"state"`
	}
	if err := c.queryAt(ctx, root, &out, "trust", "--json"); err != nil {
		return "", err
	}
	if !slices.Contains([]string{"trusted", "untrusted", "absent"}, out.State) {
		return "", fmt.Errorf("agent-sandbox trust: unknown state %q", out.State)
	}
	return out.State, nil
}

// Profile is one entry of `profiles --json`. The CLI never reports values.
type Profile struct {
	Name      string   `json:"name"`
	Variables []string `json:"variables"`
	Invalid   bool     `json:"invalid"`
}

// Profiles lists the credential profiles in the keychain.
func (c *Client) Profiles(ctx context.Context) ([]Profile, error) {
	var out struct {
		Profiles []Profile `json:"profiles"`
	}
	err := c.queryFor(ctx, keychainTimeout, "", &out, "profiles", "--json")
	for i := range out.Profiles {
		out.Profiles[i].Variables = list(out.Profiles[i].Variables)
	}
	return list(out.Profiles), err
}

// Logout removes a credential profile from the keychain.
func (c *Client) Logout(ctx context.Context, name string) error {
	if err := checkName("profile", name); err != nil {
		return err
	}
	return c.Host.Change(ctx, "", "logout", name)
}

// Presets are the CLI's login presets; "" asks for variable names too.
var Presets = []string{"", "claude", "opencode"}

// Agents are the programs a session can start with; "" is a shell.
var Agents = []string{"", "claude", "opencode", "pi"}

// Task is a command that runs in a terminal tab.
type Task struct {
	Kind    string `json:"kind"`    // session, build, init, trust or login; on a remote host also connect or attach
	Root    string `json:"root"`    // project; not for login
	Name    string `json:"name"`    // sandbox
	Git     string `json:"git"`     // "" for the config's mode, ro or worktree
	Profile string `json:"profile"` // "" for the config's
	Agent   string `json:"agent"`   // one of Agents
	Preset  string `json:"preset"`  // for login: one of Presets
	Session string `json:"session"` // on a remote host: the ID of a session or attach
}

// TaskArgs returns the folder and the arguments for t.
func (c *Client) TaskArgs(t Task) (dir string, args []string, err error) {
	switch t.Kind {
	case "session":
		if err := checkName("sandbox", t.Name); err != nil {
			return "", nil, err
		}
		args = []string{"-n", t.Name}
		if t.Git != "" {
			if t.Git != "ro" && t.Git != "worktree" {
				return "", nil, fmt.Errorf("unknown git mode %q", t.Git)
			}
			args = append(args, "--git", t.Git)
		}
		if t.Profile != "" {
			if err := checkName("profile", t.Profile); err != nil {
				return "", nil, err
			}
			args = append(args, "--profile", t.Profile)
		}
		if !slices.Contains(Agents, t.Agent) {
			return "", nil, fmt.Errorf("unknown agent %q", t.Agent)
		}
		if t.Agent != "" {
			args = append(args, "--", t.Agent)
		}
	case "build", "init", "trust":
		args = []string{t.Kind}
	case "login":
		// Values go from the terminal to the CLI's hidden prompt.
		if err := checkName("profile", t.Profile); err != nil {
			return "", nil, err
		}
		if !slices.Contains(Presets, t.Preset) {
			return "", nil, fmt.Errorf("unknown preset %q", t.Preset)
		}
		args = []string{"login", t.Profile}
		if t.Preset != "" {
			args = append(args, "--preset", t.Preset)
		}
		return "", args, nil
	default:
		return "", nil, errors.New("unknown task")
	}
	if err := c.Host.CheckDir(t.Root); err != nil {
		return "", nil, err
	}
	return t.Root, args, nil
}
