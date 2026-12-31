package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"k8c.io/agent-sandbox/desktop/internal/host"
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
	c, err := host.Find([]string{"PATH=relative:/nonexistent:" + dir + ":/usr/bin:/bin"}, "")
	if err != nil {
		t.Fatal(err)
	}
	return &Client{Host: c}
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

// Remote hosts are updated at their own pace.
func TestSupportedVersions(t *testing.T) {
	for _, tt := range []struct {
		v, current int
		want       bool
	}{{1, 1, true}, {2, 1, false}, {0, 1, false}, {2, 3, true}, {1, 3, false}, {4, 3, false}} {
		if supported(tt.v, tt.current) != tt.want {
			t.Errorf("%+v", tt)
		}
	}
}

func TestListsAreNeverNull(t *testing.T) {
	ctx := context.Background()
	if p, err := fakeCLI(t, `echo '{"version":1,"profiles":[{"name":"a","variables":null}]}'`).Profiles(ctx); err != nil || p[0].Variables == nil {
		t.Errorf("%+v, %v", p, err)
	}
	if p, err := fakeCLI(t, `echo '{"version":1}'`).PlanPrune(ctx, PruneOptions{Scope: "all", State: true}); err != nil || p.Remove == nil || p.Keep == nil || p.UnknownProjects == nil {
		t.Errorf("%+v, %v", p, err)
	}
}
