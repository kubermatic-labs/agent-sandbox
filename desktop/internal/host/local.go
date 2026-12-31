package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
)

// ErrNotFound means there is no CLI on this machine.
var ErrNotFound = errors.New("agent-sandbox was not found")

// Local is the CLI on this machine.
type Local struct {
	Path   string   // absolute, symlinks resolved
	Others []string // further CLIs in PATH, which the shell would not run
	Env    []string // the user's login shell environment
}

// Find returns the CLI at the configured path or, if that is "", the first
// agent-sandbox in env's PATH, as the shell would pick it.
func Find(env []string, configured string) (*Local, error) {
	if configured != "" {
		p, ok := executable(configured)
		if !ok {
			return nil, fmt.Errorf("%w: %s, which is set in the settings, is not a program", ErrNotFound, configured)
		}
		return &Local{Path: p, Env: env}, nil
	}
	found := inPath(env, "agent-sandbox")
	if len(found) == 0 {
		return nil, fmt.Errorf("%w in your PATH", ErrNotFound)
	}
	return &Local{Path: found[0], Others: found[1:], Env: env}, nil
}

// inPath lists the programs of this name in env's PATH.
func inPath(env []string, name string) []string {
	var found []string
	for _, dir := range filepath.SplitList(Lookup(env, "PATH")) {
		if !filepath.IsAbs(dir) {
			continue // relative entries depend on the directory
		}
		if p, ok := executable(filepath.Join(dir, name)); ok && !slices.Contains(found, p) {
			found = append(found, p)
		}
	}
	return found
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

// OutsideOf refuses a CLI that is inside one of the project folders, since an
// agent could have written that file (desktop spec 2.3).
func (l *Local) OutsideOf(roots ...string) error {
	for _, root := range roots {
		real, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue // a deleted folder contains nothing
		}
		if rel, err := filepath.Rel(real, l.Path); err == nil && filepath.IsLocal(rel) {
			return fmt.Errorf("refusing to use %s: it is inside the project %s, where an agent could change it", l.Path, root)
		}
	}
	return nil
}

// CheckDir validates a project folder.
func (l *Local) CheckDir(root string) error {
	if !filepath.IsAbs(root) {
		return fmt.Errorf("project folder %q is not an absolute path", root)
	}
	if fi, err := os.Stat(root); err != nil {
		return err
	} else if !fi.IsDir() {
		return fmt.Errorf("%q is not a folder", root)
	}
	return l.OutsideOf(root)
}

// Read runs a command that changes nothing in dir, or outside of any project
// if that is "". When ctx ends, so do the CLI and everything it started: it
// gets SIGTERM, on which it ends the engine's commands, and SIGKILL if it hangs.
func (l *Local) Read(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return l.run(ctx, dir, true, args...)
}

// Change runs a command that changes something. When ctx ends, only the CLI
// gets SIGTERM and starts no further step; the engine or git command under way
// is finished, not cut off.
func (l *Local) Change(ctx context.Context, dir string, args ...string) error {
	_, err := l.run(ctx, dir, false, args...)
	return err
}

func (l *Local) run(ctx context.Context, dir string, group bool, args ...string) ([]byte, error) {
	if dir == "" {
		dir = noProject()
	}
	cmd := exec.CommandContext(ctx, l.Path, args...)
	cmd.Dir, cmd.Env = dir, append(slices.Clone(l.Env), "PWD="+dir)
	r, err := run(ctx, cmd, group)
	if err != nil {
		return nil, fmt.Errorf("agent-sandbox %s: %w", args[0], err)
	}
	if r.code != 0 {
		return nil, failure(args[0], r)
	}
	return r.stdout, nil
}

// Command returns an unstarted command for a terminal.
func (l *Local) Command(dir string, args ...string) *exec.Cmd {
	if dir == "" {
		dir = noProject()
	}
	cmd := exec.Command(l.Path, args...)
	cmd.Dir, cmd.Env = dir, terminalEnv(l.Env, dir)
	return cmd
}
