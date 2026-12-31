//go:build integration

package test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"k8c.io/agent-sandbox/desktop/internal/cli"
	"k8c.io/agent-sandbox/desktop/internal/host"
	"k8c.io/agent-sandbox/desktop/internal/host/hosttest"
	"k8c.io/agent-sandbox/desktop/internal/terminal"
)

// TestRemoteSession uses a sandbox on another host as the app does: through a
// real sshd, with the CLI of this repository, tmux and the container engine.
func TestRemoteSession(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	ctx := context.Background()
	h := hosttest.NewHost(t)
	srv := h.Serve(t, "bash")
	srv.Know(t, false)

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
	root = filepath.Join(root, "it's a project")
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// podman needs the real home for its images; the CLI's own state is the test's.
	var profile strings.Builder
	profile.WriteString("echo welcome\n")
	for k, v := range map[string]string{
		"HOME": os.Getenv("HOME"), "PATH": bin + ":" + os.Getenv("PATH"), "XDG_RUNTIME_DIR": os.Getenv("XDG_RUNTIME_DIR"),
		"AGENT_SANDBOX_CONFIG_DIR": t.TempDir(), "AGENT_SANDBOX_DATA_DIR": t.TempDir(),
	} {
		fmt.Fprintf(&profile, "export %s='%s'\n", k, v)
	}
	h.Set(t, "home/.profile", profile.String())

	sshBin := t.TempDir()
	real, err := exec.LookPath("ssh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sshBin, "ssh"), []byte("#!/bin/sh\nexec "+real+" -F '"+srv.Config+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	client, err := host.NewSSH([]string{"PATH=" + sshBin + ":/usr/bin:/bin"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := client.Remote(host.Target{Name: "box"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.Disconnect(ctx)
		_ = client.Close()
	})
	c := &cli.Client{Host: r}
	if _, err := c.CheckVersion(ctx); err != nil {
		t.Fatal(err)
	}

	o := cli.PruneOptions{Scope: "project", Root: root, Containers: true, Volumes: true, Images: true, State: true}
	id := fmt.Sprintf("desktop%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_ = r.End(ctx, id)
		for range 100 {
			if s, err := r.Sessions(ctx); err != nil || len(s) == 0 || s[0].ExitCode != nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		_ = c.Stop(ctx, root, "app")
		plan, err := c.PlanPrune(ctx, o)
		if err != nil {
			t.Error(err)
			return
		}
		for _, i := range plan.Remove {
			if i.ProjectRoot != root {
				t.Errorf("the plan holds something of another project: %+v", i)
				return
			}
		}
		if err := c.Prune(ctx, o, plan.ID); err != nil {
			t.Error(err)
		}
	})

	open := func(q host.Request, cols, rows uint16) (*screen, string) {
		t.Helper()
		s := &screen{exit: make(chan int, 1)}
		s.m = terminal.NewManager(s)
		cmd, marker, err := r.Terminal(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		term, err := s.m.Start(cmd, terminal.Options{Cols: cols, Rows: rows, Detached: true, After: marker})
		if err != nil {
			t.Fatal(err)
		}
		return s, term
	}
	write := func(s *screen, term, text string) {
		t.Helper()
		if err := s.m.Write(term, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	exit := func(s *screen) int {
		t.Helper()
		select {
		case code := <-s.exit:
			return code
		case <-time.After(30 * time.Second):
			t.Fatal("the terminal did not end")
			return 0
		}
	}

	dir, args, err := c.TaskArgs(cli.Task{Kind: "session", Root: root, Name: "app", Session: id})
	if err != nil {
		t.Fatal(err)
	}
	s, term := open(host.Request{Op: "start", Dir: dir, Args: args, ID: id}, 90, 30)
	write(s, term, "x=$((40+2)); echo sum $x; stty size\r")
	s.waitFor(t, "sum 42")
	s.waitFor(t, "30 90")

	srv.Drop()
	if code := exit(s); code != 255 {
		t.Errorf("after the connection was lost: exit %d", code)
	}
	sessions, err := r.Sessions(ctx)
	if err != nil || len(sessions) != 1 || sessions[0].ID != id || sessions[0].Root != root || sessions[0].ExitCode != nil {
		t.Fatalf("%+v, %v", sessions, err)
	}
	s, term = open(host.Request{Op: "attach", ID: id}, 100, 40)
	write(s, term, "echo still $x; stty size\r")
	s.waitFor(t, "still 42")
	s.waitFor(t, "40 100")

	status, err := c.Status(ctx)
	if err != nil || len(status.Sandboxes) != 1 || status.Sandboxes[0].State != "running" || status.Sandboxes[0].ProjectRoot != root {
		t.Errorf("%+v, %v", status, err)
	}
	if log, err := c.Logs(ctx, root, "app"); err != nil || log == "" {
		t.Errorf("log %q, %v", log, err)
	}
	if can, err := r.Check(ctx); err != nil || can.Tmux == nil {
		t.Errorf("%+v, %v", can, err)
	}
	if err := r.End(ctx, id); err != nil {
		t.Fatal(err)
	}
	exit(s)
	if sessions, err = r.Sessions(ctx); err != nil || len(sessions) != 1 || sessions[0].ExitCode == nil || *sessions[0].ExitCode < 0 {
		t.Errorf("after the end: %+v, %v", sessions, err)
	}
	if err := r.Forget(ctx, id); err != nil {
		t.Error(err)
	}
	if err := c.Stop(ctx, root, "app"); err != nil {
		t.Error(err)
	}
}
