package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8c.io/agent-sandbox/desktop/internal/cli"
)

type fakeCLI struct {
	err  error
	plan cli.PrunePlan
}

func (f fakeCLI) Status(context.Context) (cli.Status, error) { return cli.Status{}, f.err }
func (f fakeCLI) PlanPrune(context.Context, cli.PruneOptions) (cli.PrunePlan, error) {
	return f.plan, nil
}

// checker has a runtime that is the given script; "" means none.
func checker(t *testing.T, goos, name, script string) Checker {
	t.Helper()
	dir := t.TempDir()
	if script != "" {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	release := filepath.Join(dir, "os-release")
	if err := os.WriteFile(release, []byte("NAME=x\nID=ubuntu\nID_LIKE=\"debian\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return Checker{GOOS: goos, Env: []string{"PATH=" + dir}, OSRelease: release}
}

func states(cs []Check) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.ID+"="+c.State)
	}
	return strings.Join(out, " ")
}

const (
	appleVersion = `[ "$2" = version ] && echo '[{"appName":"container","version":"1.8.0"}]' && exit;`
	appleRunning = `echo '{"status":"running"}'`
)

func TestRun(t *testing.T) {
	base := fakeCLI{plan: cli.PrunePlan{Keep: []cli.PruneItem{{Kind: "image"}}}}
	project := fakeCLI{plan: cli.PrunePlan{Remove: []cli.PruneItem{{Kind: "image", ProjectID: "p-1"}, {Kind: "volume"}}}}
	for name, tt := range map[string]struct {
		goos, runtime, script string
		cli                   CLI
		want                  string
	}{
		"all fine":         {"linux", "podman", "echo podman version 5.7.0", base, "runtime=ok sandboxes=ok image=ok"},
		"no base image":    {"linux", "podman", "echo podman version 6.0", project, "runtime=ok sandboxes=ok image=optional"},
		"old podman":       {"linux", "podman", "echo podman version 4.9.3", base, "runtime=failed sandboxes=unknown image=unknown"},
		"no podman":        {"linux", "podman", "", base, "runtime=failed sandboxes=unknown image=unknown"},
		"rootless broken":  {"linux", "podman", "echo podman version 5.0.0-dev", fakeCLI{err: errors.New("no subuid ranges")}, "runtime=ok sandboxes=failed image=unknown"},
		"no CLI":           {"linux", "podman", "echo podman version 5.7.0", nil, "runtime=ok sandboxes=unknown image=unknown"},
		"mac":              {"darwin", "container", appleVersion + appleRunning, base, "runtime=ok service=ok sandboxes=ok image=ok"},
		"mac, stopped":     {"darwin", "container", appleVersion + "exit 1", base, "runtime=ok service=failed sandboxes=unknown image=unknown"},
		"mac, old":         {"darwin", "container", `echo '[{"appName":"container","version":"1.7.1"}]'`, base, "runtime=failed service=unknown sandboxes=unknown image=unknown"},
		"mac, not a list":  {"darwin", "container", `echo '{}'`, base, "runtime=failed service=unknown sandboxes=unknown image=unknown"},
		"runtime crashing": {"linux", "podman", "echo broken >&2; exit 2", base, "runtime=failed sandboxes=unknown image=unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			got := checker(t, tt.goos, tt.runtime, tt.script).Run(context.Background(), tt.cli)
			if states(got) != tt.want {
				t.Errorf("%s, want %s\n%+v", states(got), tt.want, got)
			}
		})
	}
}

func TestDetailsAndFixes(t *testing.T) {
	ctx := context.Background()
	c := checker(t, "linux", "podman", "").Run(ctx, nil)[0]
	if c.Fix != "sudo apt install podman" || c.Detail != "podman is not installed." {
		t.Errorf("%+v", c)
	}
	if c := checker(t, "linux", "podman", "echo podman version 4.9.3").Run(ctx, nil)[0]; !strings.Contains(c.Detail, "4.9.3 is too old") || c.Fix != "" {
		t.Errorf("%+v", c)
	}
	if c := checker(t, "linux", "podman", "echo broken >&2; exit 2").Run(ctx, nil)[0]; !strings.Contains(c.Detail, "broken") || c.Fix != "" {
		t.Errorf("%+v", c)
	}
	if c := checker(t, "linux", "podman", "echo podman version 5.1").Run(ctx, fakeCLI{err: errors.New("no subuid ranges")})[1]; c.Detail != "no subuid ranges" {
		t.Errorf("%+v", c)
	}
}

func TestStartService(t *testing.T) {
	cmd, err := checker(t, "darwin", "container", "true").StartService()
	if err != nil || strings.Join(cmd.Args[1:], " ") != "system start" {
		t.Errorf("%v, %v", cmd, err)
	}
	if _, err := checker(t, "darwin", "container", "").StartService(); err == nil {
		t.Error("started without container")
	}
	if _, err := checker(t, "linux", "container", "true").StartService(); err == nil {
		t.Error("started on Linux")
	}
}

func TestAtLeast(t *testing.T) {
	for v, want := range map[string]bool{"5.0": true, "5": true, "5.0.0": true, "10.1": true, "5.0-rc1": true, "4.9": false, "": false, "x": false} {
		if atLeast(v, "5.0") != want {
			t.Errorf("%q", v)
		}
	}
	if atLeast("1.8", "1.8.1") || !atLeast("1.8.1", "1.8.0") {
		t.Error("patch versions")
	}
}
