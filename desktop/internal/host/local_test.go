package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestFind(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c", "e"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	first, second := filepath.Join(dir, "b/agent-sandbox"), filepath.Join(dir, "c/agent-sandbox")
	for p, mode := range map[string]os.FileMode{filepath.Join(dir, "a/agent-sandbox"): 0o644, first: 0o755, second: 0o755} {
		if err := os.WriteFile(p, nil, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(first, filepath.Join(dir, "e/agent-sandbox")); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + dir + "/a:" + dir + "/e:" + dir + "/b:" + dir + "/c"}
	c, err := Find(env, "")
	if err != nil || c.Path != first || !slices.Equal(c.Others, []string{second}) {
		t.Errorf("%+v, %v", c, err)
	}
	if c, err := Find(env, second); err != nil || c.Path != second {
		t.Errorf("configured: %+v, %v", c, err)
	}
	for name, err := range map[string]error{
		"none in PATH":             func() error { _, err := Find([]string{"PATH=" + dir}, ""); return err }(),
		"configured, missing":      func() error { _, err := Find(env, dir+"/gone"); return err }(),
		"configured, no program":   func() error { _, err := Find(env, dir+"/a/agent-sandbox"); return err }(),
		"configured, is directory": func() error { _, err := Find(env, dir); return err }(),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLoginEnv(t *testing.T) {
	home := t.TempDir()
	shell := filepath.Join(home, "shell")
	write := func(s string) {
		if err := os.WriteFile(shell, []byte("#!/bin/sh\n"+s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("echo welcome\nexport PATH=/from/login:/usr/bin:/bin MULTI='a\nb=c'\nwhile [ \"$1\" != -c ]; do shift; done\neval \"$2\"\n")
	env, err := LoginEnv(context.Background(), shell, home)
	if err != nil {
		t.Fatal(err)
	}
	if Lookup(env, "PATH") != "/from/login:/usr/bin:/bin" || Lookup(env, "MULTI") != "a\nb=c" {
		t.Errorf("%q", env)
	}
	write("exit 1\n")
	if _, err := LoginEnv(context.Background(), shell, home); err == nil {
		t.Error("a failing shell was accepted")
	}
	write("sleep 20\n")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := LoginEnv(ctx, shell, home); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("hanging shell: %v", err)
	}
}

func TestCommandRunsInTheProject(t *testing.T) {
	root := t.TempDir()
	cmd := (&Local{Path: "/bin/true", Env: []string{"A=b"}}).Command(root, "build")
	if cmd.Dir != root || !slices.Contains(cmd.Env, "PWD="+root) || !slices.Contains(cmd.Env, "A=b") {
		t.Errorf("%s, %q", cmd.Dir, cmd.Env)
	}
}
