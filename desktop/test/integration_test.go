//go:build integration

// Package test runs the app's backend against a real sandbox. It needs the
// container engine but no display.
package test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"k8c.io/agent-sandbox/desktop/internal/cli"
	"k8c.io/agent-sandbox/desktop/internal/host"
	"k8c.io/agent-sandbox/desktop/internal/terminal"
)

type screen struct {
	m    *terminal.Manager
	mu   sync.Mutex
	out  bytes.Buffer
	exit chan int
}

func (s *screen) Output(id string, data []byte) {
	s.mu.Lock()
	s.out.Write(data)
	s.mu.Unlock()
	_ = s.m.Ack(id, len(data))
}

func (s *screen) Exited(_ string, code int) { s.exit <- code }

func (s *screen) waitFor(t *testing.T, text string) {
	t.Helper()
	for range 1200 {
		s.mu.Lock()
		out := s.out.String()
		s.mu.Unlock()
		if strings.Contains(out, text) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no %q in:\n%s", text, s.out.String())
}

func TestSession(t *testing.T) {
	ctx := context.Background()
	bin := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(bin, "agent-sandbox"), "./cmd/agent-sandbox")
	build.Dir, build.Env = "../..", append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	local, err := host.Find(append(os.Environ(),
		"PATH="+bin+":"+os.Getenv("PATH"),
		"AGENT_SANDBOX_CONFIG_DIR="+t.TempDir(), "AGENT_SANDBOX_DATA_DIR="+t.TempDir()), "")
	if err != nil {
		t.Fatal(err)
	}
	c := cli.Client{Host: local}
	if v, err := c.CheckVersion(ctx); err != nil || v == "" {
		t.Fatalf("%q, %v", v, err)
	}
	t.Cleanup(func() {
		cmd := exec.Command(local.Path, "prune", "all", "--force", "--yes")
		cmd.Dir, cmd.Env = root, local.Env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%v\n%s", err, out)
		}
	})

	s := &screen{exit: make(chan int, 1)}
	s.m = terminal.NewManager(s)
	dir, args, err := c.TaskArgs(cli.Task{Kind: "session", Root: root, Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.m.Start(local.Command(dir, args...), terminal.Options{Cols: 90, Rows: 30})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.m.Write(id, []byte("echo sum $((40+2)) in $PWD; stty size\r")); err != nil {
		t.Fatal(err)
	}
	s.waitFor(t, "sum 42 in "+root)
	s.waitFor(t, "30 90")

	find := func() *cli.Sandbox {
		status, err := c.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, sb := range status.Sandboxes {
			if sb.ProjectRoot == root && sb.Name == "app" {
				return &sb
			}
		}
		return nil
	}
	if sb := find(); sb == nil || sb.State != "running" || sb.Sessions == nil || *sb.Sessions == 0 || sb.Stale {
		t.Errorf("while the session runs: %+v", sb)
	}
	// A command still running when the user closes the session must end too.
	if err := s.m.Write(id, []byte("echo busy $((1+1)); sleep 600\r")); err != nil {
		t.Fatal(err)
	}
	s.waitFor(t, "busy 2")
	if err := s.m.Close(id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.exit:
	case <-time.After(30 * time.Second):
		t.Fatal("the session did not end")
	}
	if sb := find(); sb == nil || sb.State != "running" || sb.Sessions == nil || *sb.Sessions != 0 {
		t.Errorf("after closing the session: %+v", sb)
	}
	if log, err := c.Logs(ctx, root, "app"); err != nil || log == "" {
		t.Errorf("log %q, %v", log, err)
	}
	if state, err := c.TrustState(ctx, root); err != nil || state != "absent" {
		t.Errorf("trust %q, %v", state, err)
	}
	if ps, err := c.ProjectStatus(ctx, root); err != nil || ps.ProjectRoot != root || len(ps.Sandboxes) != 1 {
		t.Errorf("project status %+v, %v", ps, err)
	}

	// The sandbox stops between the plan and the cleanup, so the plan is outdated.
	o := cli.PruneOptions{Scope: "project", Root: root, Containers: true, Volumes: true, Images: true, State: true}
	old, err := c.PlanPrune(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Stop(ctx, root, "app"); err != nil {
		t.Error(err)
	}
	if sb := find(); sb != nil && sb.State == "running" {
		t.Errorf("after stop: %+v", sb)
	}
	if err := c.Prune(ctx, o, old.ID); err == nil {
		t.Error("pruned with an outdated plan")
	}
	plan, err := c.PlanPrune(ctx, o)
	if err != nil || len(plan.Remove) == 0 {
		t.Fatalf("%+v, %v", plan, err)
	}
	for _, i := range plan.Remove {
		if i.ProjectRoot != root {
			t.Fatalf("the plan holds something of another project: %+v", i)
		}
	}
	if err := c.Prune(ctx, o, plan.ID); err != nil {
		t.Error(err)
	}
	if plan, err = c.PlanPrune(ctx, o); err != nil || len(plan.Remove) != 0 {
		t.Errorf("after the cleanup: %+v, %v", plan, err)
	}
}
