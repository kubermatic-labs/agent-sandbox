package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// goldens are the CLI's own examples, so a breaking change fails here.
const goldens = "../../../internal/app/testdata/"

// fakeCLI is a client for a script that stands in for the CLI.
func fakeCLI(t *testing.T, script string) *Client {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent-sandbox"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c, err := Find([]string{"PATH=relative:/nonexistent:" + dir + ":/usr/bin:/bin"}, "")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func golden(t *testing.T, name string) string {
	t.Helper()
	p, err := filepath.Abs(goldens + name + ".golden")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStatusReadsTheCLIsGolden(t *testing.T) {
	c := fakeCLI(t, `[ "$*" = "status --all --json" ] && cat `+golden(t, "status-all"))
	s, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Sandboxes) != 3 || len(s.Findings) != 2 {
		t.Fatalf("%+v", s)
	}
	blog, shop, dev := s.Sandboxes[0], s.Sandboxes[1], s.Sandboxes[2]
	if blog.Sessions != nil || blog.StartedAt != nil || !blog.Stale {
		t.Errorf("unknown values: %+v", blog)
	}
	if shop.ProjectRoot != "/src/shop" || *shop.Sessions != 1 || shop.StartedAt.Year() != 2026 {
		t.Errorf("%+v", shop)
	}
	if dev.State != "exited" || *dev.ExitCode != 3 {
		t.Errorf("%+v", dev)
	}
}

func TestCheckVersion(t *testing.T) {
	ctx := context.Background()
	if v, err := fakeCLI(t, "cat "+golden(t, "version")).CheckVersion(ctx); err != nil || v != "v1.2.3" {
		t.Errorf("%q, %v", v, err)
	}
	for name, script := range map[string]string{
		"newer format":       `echo '{"version": 2, "cliVersion": "v9"}'`,
		"no version command": `echo 'unknown command "version"' >&2; exit 1`,
		"not JSON":           `echo v1`,
		"no version":         `echo '{}'`,
	} {
		if _, err := fakeCLI(t, script).CheckVersion(ctx); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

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

func TestErrorsCarryTheCLIsMessage(t *testing.T) {
	_, err := fakeCLI(t, "echo podman is not running >&2; exit 1").Status(context.Background())
	if err == nil || !strings.Contains(err.Error(), "podman is not running") {
		t.Error(err)
	}
}

func TestQueryEndsWithContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	begin := time.Now()
	_, err := fakeCLI(t, "sleep 20").Status(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(begin) > 5*time.Second {
		t.Errorf("%v after %s", err, time.Since(begin))
	}
}

// waitGone fails if the process whose ID is in file does not end soon.
func waitGone(t *testing.T, file string) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Errorf("process %d is still running", pid)
}

func TestTimeoutEndsChildrenToo(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	child := filepath.Join(t.TempDir(), "child")
	c := fakeCLI(t, `sleep 30 & echo $! > `+child+`; wait`)
	if _, err := c.Status(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	waitGone(t, child)
}

func TestCancelledChangeFinishesItsStep(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	done := filepath.Join(t.TempDir(), "done")
	c := fakeCLI(t, `(sleep 1; echo first >> `+done+`) >/dev/null 2>&1 & wait; echo second >> `+done)
	if err := c.Stop(ctx, t.TempDir(), "dev"); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	time.Sleep(1200 * time.Millisecond)
	if b, _ := os.ReadFile(done); string(b) != "first\n" {
		t.Errorf("%q", b)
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
