// Package setup checks what a session needs besides the CLI (desktop spec
// 9.4). It only looks: nothing is installed or started.
package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"k8c.io/agent-sandbox/desktop/internal/cli"
	"k8c.io/agent-sandbox/desktop/internal/host"
)

const timeout = 15 * time.Second

// States of a Check.
const (
	OK       = "ok"
	Failed   = "failed"
	Optional = "optional" // missing, but sessions work without it
	Unknown  = "unknown"  // an earlier check failed
)

// Check is the result of one check.
type Check struct {
	ID     string `json:"id"` // runtime, service, sandboxes or image; see also Remote
	State  string `json:"state"`
	Detail string `json:"detail"`
	// Fix is a command for the user to run, "" if there is none.
	Fix string `json:"fix"`
}

// Checker runs the checks on one operating system.
type Checker struct {
	GOOS      string
	Env       []string
	OSRelease string // path of os-release
}

// CLI is what the checks need of the agent-sandbox CLI.
type CLI interface {
	Status(context.Context) (cli.Status, error)
	PlanPrune(context.Context, cli.PruneOptions) (cli.PrunePlan, error)
}

// Run returns the checks in order. c is nil if there is no usable CLI.
func (k Checker) Run(ctx context.Context, c CLI) []Check {
	runtime := k.runtime(ctx)
	checks := []Check{runtime}
	ok := runtime.State == OK
	if k.GOOS == "darwin" {
		service := skipped("service")
		if ok {
			service = k.service(ctx)
		}
		checks = append(checks, service)
		ok = service.State == OK
	}
	if !ok || c == nil {
		return append(checks, skipped("sandboxes"), skipped("image"))
	}
	return append(checks, sandboxes(ctx, c)...)
}

func skipped(id string) Check {
	return Check{ID: id, State: Unknown, Detail: "Not checked, because an earlier check failed."}
}

func sandboxes(ctx context.Context, c CLI) []Check {
	// The CLI runs its own checks before it lists anything.
	if _, err := c.Status(ctx); err != nil {
		return []Check{{ID: "sandboxes", State: Failed, Detail: err.Error()}, skipped("image")}
	}
	return []Check{{ID: "sandboxes", State: OK, Detail: "agent-sandbox can list its sandboxes."}, image(ctx, c)}
}

func (k Checker) runtime(ctx context.Context) Check {
	name, need := "podman", "5.0"
	args := []string{"--version"} // unlike `podman version`, it works without rootless support, which a later check covers
	if k.GOOS == "darwin" {
		name, need = "container", "1.8.0"
		args = []string{"system", "version", "--format", "json"}
	}
	c := Check{ID: "runtime", State: Failed, Fix: k.install()}
	out, err := k.output(ctx, name, args...)
	if errors.Is(err, exec.ErrNotFound) {
		c.Detail = name + " is not installed."
		return c
	}
	if err != nil {
		c.Detail, c.Fix = err.Error(), ""
		return c
	}
	version := strings.TrimPrefix(strings.TrimSpace(string(out)), "podman version ")
	if k.GOOS == "darwin" {
		version = containerVersion(out)
	}
	if !atLeast(version, need) {
		c.Detail = fmt.Sprintf("%s %s is too old or unknown; agent-sandbox needs %s or newer.", name, version, need)
		c.Fix = "brew upgrade container"
		if k.GOOS != "darwin" {
			// Installing it again gives the same version if that is all the distribution has.
			c.Detail += " Distributions with an older podman are not supported."
			c.Fix = ""
		}
		return c
	}
	return Check{ID: "runtime", State: OK, Detail: name + " " + version}
}

// install is the command that installs the runtime. The app does not run it,
// since it needs administrator rights.
func (k Checker) install() string {
	if k.GOOS == "darwin" {
		return "brew install container"
	}
	b, _ := os.ReadFile(k.OSRelease)
	var ids []string
	for line := range strings.Lines(string(b)) {
		key, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		if key == "ID" || key == "ID_LIKE" {
			ids = append(ids, strings.Fields(strings.Trim(v, `"'`))...)
		}
	}
	switch {
	case slices.Contains(ids, "fedora"):
		return "sudo dnf install podman"
	case slices.Contains(ids, "debian"):
		return "sudo apt install podman"
	}
	return ""
}

func (k Checker) service(ctx context.Context) Check {
	out, err := k.output(ctx, "container", "system", "status", "--format", "json")
	var s struct {
		Status string `json:"status"`
	}
	if err == nil {
		err = json.Unmarshal(out, &s)
	}
	if err != nil || s.Status != "running" {
		return Check{ID: "service", State: Failed, Detail: "The container service is not running."}
	}
	return Check{ID: "service", State: OK, Detail: "The container service is running."}
}

// StartService returns the unstarted command that starts the container service
// on macOS. On its first start it asks whether to install its Linux kernel.
func (k Checker) StartService() (*exec.Cmd, error) {
	if k.GOOS != "darwin" {
		return nil, errors.New("only macOS has a container service")
	}
	p, err := k.find("container")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(p, "system", "start")
	cmd.Env = append(slices.Clone(k.Env), "TERM=xterm-256color")
	return cmd, nil
}

// image looks for a base image. Only the CLI knows its name, and only prune
// lists it: images that belong to no project are base images.
func image(ctx context.Context, c CLI) Check {
	p, err := c.PlanPrune(ctx, cli.PruneOptions{Scope: "orphaned", Images: true, Base: true})
	if err != nil {
		return Check{ID: "image", State: Unknown, Detail: err.Error()}
	}
	if slices.ContainsFunc(slices.Concat(p.Remove, p.Keep), func(i cli.PruneItem) bool { return i.Kind == "image" && i.ProjectID == "" }) {
		return Check{ID: "image", State: OK, Detail: "A base image has been built."}
	}
	return Check{ID: "image", State: Optional, Detail: "The first session builds it, which takes a few minutes."}
}

// output runs a runtime command from the user's PATH.
func (k Checker) output(ctx context.Context, name string, args ...string) ([]byte, error) {
	p, err := k.find(name)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, p, args...)
	cmd.Env, cmd.WaitDelay = k.Env, time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s: %w", name, ctx.Err())
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		return nil, fmt.Errorf("%s: %s", name, strings.TrimSpace(string(ee.Stderr)))
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return out, nil
}

func (k Checker) find(name string) (string, error) {
	for _, dir := range filepath.SplitList(host.Lookup(k.Env, "PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s: %w", name, exec.ErrNotFound)
}

// containerVersion reads `container system version --format json`.
func containerVersion(out []byte) string {
	var versions []struct {
		AppName string `json:"appName"`
		Version string `json:"version"`
	}
	_ = json.Unmarshal(out, &versions) // "" is reported as unknown
	for _, v := range versions {
		if v.AppName == "container" {
			return v.Version
		}
	}
	return ""
}

// atLeast compares the leading numbers of dotted versions.
func atLeast(version, need string) bool {
	have := strings.Split(version, ".")
	for i, n := range strings.Split(need, ".") {
		want, _ := strconv.Atoi(n)
		if i >= len(have) {
			return want == 0 && i > 0
		}
		digits := strings.IndexFunc(have[i], func(r rune) bool { return r < '0' || r > '9' })
		if digits < 0 {
			digits = len(have[i])
		}
		got, err := strconv.Atoi(have[i][:digits])
		if err != nil {
			return false
		}
		if got != want {
			return got > want
		}
	}
	return true
}
