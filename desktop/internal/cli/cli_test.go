package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	c, err := Find([]string{"PATH=relative:/nonexistent:" + dir + ":/usr/bin:/bin"})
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
	} {
		if _, err := fakeCLI(t, script).CheckVersion(ctx); !errors.Is(err, ErrUnsupported) {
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

func TestStopRunsInTheProject(t *testing.T) {
	root := t.TempDir()
	c := fakeCLI(t, `echo "$PWD $*" > called`)
	if err := c.Stop(context.Background(), root, "dev"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "called")); string(b) != root+" stop -n dev\n" {
		t.Errorf("called %q", b)
	}
}

func TestSessionCommand(t *testing.T) {
	c := fakeCLI(t, "")
	root := t.TempDir()
	cmd, err := c.SessionCommand(Session{Root: root, Name: "dev", Profile: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{c.Path, "-n", "dev", "--profile", "claude"}; !slices.Equal(cmd.Args, want) || cmd.Dir != root {
		t.Errorf("%q in %s", cmd.Args, cmd.Dir)
	}
}

// Everything here comes from the window or a remote CLI, so it is checked
// before it reaches an argv.
func TestRefusedArguments(t *testing.T) {
	c := fakeCLI(t, "")
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Dir(c.Path), link); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]Session{
		"option as name":           {Root: root, Name: "--replace"},
		"no name":                  {Root: root},
		"option as profile":        {Root: root, Name: "dev", Profile: "--strict"},
		"relative root":            {Root: ".", Name: "dev"},
		"missing root":             {Root: root + "/gone", Name: "dev"},
		"file as root":             {Root: file, Name: "dev"},
		"CLI in the project":       {Root: filepath.Dir(c.Path), Name: "dev"},
		"CLI in the project, link": {Root: link, Name: "dev"},
	} {
		if _, err := c.SessionCommand(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestFindMissing(t *testing.T) {
	if _, err := Find([]string{"PATH=" + t.TempDir()}); err == nil {
		t.Error("found a CLI in an empty directory")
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
	if lookup(env, "PATH") != "/from/login:/usr/bin:/bin" || lookup(env, "MULTI") != "a\nb=c" {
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
