// Package cli runs the installed agent-sandbox CLI and decodes its JSON
// output. The app never imports the CLI's packages (desktop spec 2.1).
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"k8c.io/agent-sandbox/desktop/internal/host"
)

// JSONVersion is the newest version of the CLI's JSON output the app
// understands. It also reads the one before, since remote hosts are updated at
// their own pace (desktop spec 4.4).
const JSONVersion = 1

// supported reports whether an app made for the current version can read v.
func supported(v, current int) bool { return v >= 1 && (v == current || v == current-1) }

// queryTimeout bounds commands that only read state (desktop spec 7).
const queryTimeout = 15 * time.Second

// keychainTimeout leaves the user time to unlock the keychain.
const keychainTimeout = 2 * time.Minute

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

// Status is `status --json`, without the volumes. ProjectRoot is "" for
// `status --all`.
type Status struct {
	Version     int       `json:"version"`
	ProjectRoot string    `json:"projectRoot"`
	Sandboxes   []Sandbox `json:"sandboxes"`
	Findings    []Finding `json:"findings"`
}

// Host is a place where the CLI runs (package host).
type Host interface {
	// CheckDir validates a project folder.
	CheckDir(root string) error
	// Read runs a command that changes nothing in dir, or outside of any
	// project if that is "".
	Read(ctx context.Context, dir string, args ...string) ([]byte, error)
	// Change runs a command that changes something.
	Change(ctx context.Context, dir string, args ...string) error
}

// Client is the agent-sandbox CLI on one host.
type Client struct{ Host Host }

// CheckVersion returns the CLI's version, or ErrUnsupported.
func (c *Client) CheckVersion(ctx context.Context) (string, error) {
	var v struct {
		CLIVersion string `json:"cliVersion"`
	}
	if err := c.query(ctx, &v, "version", "--json"); err != nil {
		if ctx.Err() != nil || errors.Is(err, ErrUnsupported) || host.KindOf(err) != "" {
			return "", err
		}
		return "", fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	return v.CLIVersion, nil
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
	return c.Host.CheckDir(root)
}

// queryAt runs a command that only reads state in dir and decodes its JSON.
func (c *Client) queryAt(ctx context.Context, dir string, out any, args ...string) error {
	return c.queryFor(ctx, queryTimeout, dir, out, args...)
}

func (c *Client) queryFor(ctx context.Context, timeout time.Duration, dir string, out any, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	b, err := c.Host.Read(ctx, dir, args...)
	if err != nil {
		return err
	}
	var v struct {
		Version int `json:"version"`
	}
	err = json.Unmarshal(b, &v)
	if err == nil && !supported(v.Version, JSONVersion) {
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
	return c.queryAt(ctx, "", out, args...)
}

// list returns s, or an empty list instead of nil: the window relies on lists,
// and a remote host could send null.
func list[T any](s []T) []T { return append([]T{}, s...) }
