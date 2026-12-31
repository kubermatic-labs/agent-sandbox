package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"k8c.io/agent-sandbox/internal/engine"
	"k8c.io/agent-sandbox/internal/labels"
	"k8c.io/agent-sandbox/internal/paths"
	"k8c.io/agent-sandbox/internal/podman"
	"k8c.io/agent-sandbox/internal/podman/podmantest"
	"k8c.io/agent-sandbox/internal/project"
	"k8c.io/agent-sandbox/internal/prune"
	"k8c.io/agent-sandbox/internal/scan"
	"k8c.io/agent-sandbox/internal/trust"

	"github.com/google/go-cmp/cmp"
)

var update = flag.Bool("update", false, "rewrite golden files")

// goldenJSON compares one JSON document with testdata/<name>.golden after
// replacing the test's temporary paths, given as old, new pairs.
func goldenJSON(t *testing.T, name, got string, replace ...string) {
	t.Helper()
	if !json.Valid([]byte(got)) {
		t.Fatalf("%s: not exactly one JSON document:\n%s", name, got)
	}
	got = strings.NewReplacer(replace...).Replace(got)
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(string(want), got); diff != "" {
		t.Errorf("%s mismatch (-want +got):\n%s", path, diff)
	}
}

// statusWorld has a running and an exited sandbox in one project, a sandbox
// whose session count fails in another, and findings in both.
func statusWorld(t *testing.T) (*env, string) {
	t.Helper()
	dir := pruneTempDir(t)
	shop := project.Project{Root: "/src/shop", ID: "shop-11111111"}
	blog := project.Project{Root: "/src/blog", ID: "blog-22222222"}
	container := func(id string, p project.Project, name, state string, started int64, exit int) string {
		l, err := json.Marshal(labels.Container(p, name, "ro", "img1", "old-binary"))
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf(`{"Id":%q,"Names":[%q],"State":%q,"StartedAt":%d,"ExitCode":%d,"Labels":%s}`,
			id, project.ContainerName(p.ID, name), state, started, exit, l)
	}
	shopRows := container("c1c1c1c1c1c1c1c1", shop, "default", "running", 1798622000, 0) + "," +
		container("c2c2c2c2c2c2c2c2", shop, "dev", "exited", 1798622000, 3)
	blogRow := container("c3c3c3c3c3c3c3c3", blog, "default", "running", 0, 0)
	f := &podmantest.Fake{Handler: func(args []string) podmantest.Result {
		switch args[0] {
		case "ps":
			if strings.Contains(strings.Join(args, " "), shop.ID) {
				return podmantest.Result{Out: "[" + shopRows + "]"}
			}
			return podmantest.Result{Out: "[" + shopRows + "," + blogRow + "]"}
		case "top":
			if args[1] == "c3c3c3c3c3c3c3c3" {
				return podmantest.Result{Code: 125}
			}
			return podmantest.Result{Out: "PID COMMAND\n1 agent-sandbox\n7 bash\n"}
		case "volume":
			l, _ := json.Marshal(labels.Volume(shop))
			return podmantest.Result{Out: fmt.Sprintf(`[{"Name":"asb-%[1]s-home","Labels":%[2]s},{"Name":"asb-%[1]s-go-build","Labels":%[2]s}]`, shop.ID, l)}
		}
		return podmantest.Result{}
	}}
	for _, id := range []string{shop.ID, blog.ID} {
		envrc := filepath.Join(dir, id, ".envrc")
		if err := os.MkdirAll(filepath.Dir(envrc), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(envrc, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := scan.Save(scan.StatePath(dir, id), []scan.Finding{
			{Path: envrc, Reason: "planted <file>"},
			{Path: filepath.Join(dir, "deleted"), Reason: "gone"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	return &env{paths: paths.Paths{DataDir: dir, RuntimeDir: t.TempDir()}, proj: shop, pm: podman.Client{R: f}}, dir
}

func TestStatusJSON(t *testing.T) {
	for name, all := range map[string]bool{"status": false, "status-all": true} {
		t.Run(name, func(t *testing.T) {
			e, dir := statusWorld(t)
			if all {
				e.proj = project.Project{} // resolveHost: no project
			}
			var out bytes.Buffer
			if err := e.status(context.Background(), StatusOptions{All: all, JSON: true}, &out); err != nil {
				t.Fatal(err)
			}
			goldenJSON(t, name, out.String(), dir, "/data")
		})
	}
}

// With nothing to list, every list is [] and volumes appears only with --all.
func TestStatusJSONEmpty(t *testing.T) {
	for all, want := range map[bool]string{
		false: `{"version":1,"projectId":"p-1","projectRoot":"/p","sandboxes":[],"findings":[]}`,
		true:  `{"version":1,"sandboxes":[],"volumes":[],"findings":[]}`,
	} {
		f := &podmantest.Fake{Handler: func([]string) podmantest.Result { return podmantest.Result{Out: "[]"} }}
		e := &env{paths: paths.Paths{DataDir: t.TempDir()}, proj: project.Project{Root: "/p", ID: "p-1"}, pm: podman.Client{R: f}}
		var out, got bytes.Buffer
		if err := e.status(context.Background(), StatusOptions{All: all, JSON: true}, &out); err != nil {
			t.Fatal(err)
		}
		if err := json.Compact(&got, out.Bytes()); err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(got.String()) != want {
			t.Errorf("all=%v: %s, want %s", all, got.String(), want)
		}
	}
}

func TestExitCodeUnknown(t *testing.T) {
	for _, c := range []engine.Container{
		{State: "running"}, {State: "created"}, {State: "stopped", ExitCode: engine.ExitUnknown},
	} {
		if got := exitCode(c); got != nil {
			t.Errorf("exitCode(%+v) = %d, want nil", c, *got)
		}
	}
	if got := exitCode(engine.Container{State: "exited"}); got == nil || *got != 0 {
		t.Errorf("clean exit = %v, want 0", got)
	}
}

func TestWorktreeListJSON(t *testing.T) {
	root := pruneTempDir(t)
	dir := filepath.Join(root, "worktrees")
	wt := filepath.Join(dir, "dev")
	repo := filepath.Join(root, "repo")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", repo)
	git("-C", repo, "commit", "-q", "--allow-empty", "-m", "one")
	git("-C", repo, "worktree", "add", "-q", "-b", "asb/dev", wt)
	git("-C", wt, "commit", "-q", "--allow-empty", "-m", "two")
	if err := os.WriteFile(filepath.Join(wt, "new"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Not a worktree: git cannot answer, so its fields are null.
	if err := os.Mkdir(filepath.Join(dir, "broken"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := &podmantest.Fake{Handler: func(args []string) podmantest.Result {
		if strings.Contains(strings.Join(args, " "), "=broken") {
			return podmantest.Result{Err: errors.New("engine failed")}
		}
		return podmantest.Result{Out: `[{"Id":"c1","State":"running"}]`}
	}}
	e := &env{proj: project.Project{Root: repo, ID: "repo-1"}, pm: podman.Client{R: f}}
	var out bytes.Buffer
	if err := e.worktreeList(context.Background(), []string{dir}, true, &out); err != nil {
		t.Fatal(err)
	}
	goldenJSON(t, "worktree-list", out.String(), root, "/data")

	out.Reset()
	if err := e.worktreeList(context.Background(), []string{dir}, false, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || strings.Join(strings.Fields(lines[1])[2:5], " ") != "? ? no" || strings.Join(strings.Fields(lines[2])[2:5], " ") != "1 yes yes" {
		t.Errorf("text output:\n%s", out.String())
	}
}

func TestProfilesJSON(t *testing.T) {
	st := memStore()
	ctx := context.Background()
	var out bytes.Buffer
	if err := listProfiles(ctx, st, true, &out); err != nil {
		t.Fatal(err)
	}
	goldenJSON(t, "profiles-empty", out.String())
	if err := st.Set(ctx, "claude", map[string]string{"B_TOKEN": "secret-value", "A_KEY": "secret-value"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := listProfiles(ctx, st, true, &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "secret-value") {
		t.Fatalf("a secret value was printed: %s", out.String())
	}
	goldenJSON(t, "profiles", out.String())
}

func TestVersion(t *testing.T) {
	var out bytes.Buffer
	if err := printVersion("v1.2.3", true, &out); err != nil {
		t.Fatal(err)
	}
	goldenJSON(t, "version", out.String())
	for _, tt := range []struct {
		v    string
		json bool
		want string
	}{
		{"v1.2.3", false, "agent-sandbox v1.2.3\n"},
		{"", false, "agent-sandbox unknown\n"},
		{"", true, "{\n  \"version\": 1,\n  \"cliVersion\": null\n}\n"},
	} {
		out.Reset()
		if err := printVersion(tt.v, tt.json, &out); err != nil || out.String() != tt.want {
			t.Errorf("version %q json=%v = %q, %v", tt.v, tt.json, out.String(), err)
		}
	}
}

func TestPruneJSON(t *testing.T) {
	w := newPruneWorld(t, "exited")
	o := pruneAll
	o.DryRun, o.JSON = true, true
	var out bytes.Buffer
	if err := w.e.prune(context.Background(), o, &out, &out, nil); err != nil {
		t.Fatal(err)
	}
	if r := w.removals(); len(r) != 0 {
		t.Errorf("dry run removed %q", r)
	}
	var doc pruneJSON
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.PlanID) != 64 {
		t.Errorf("planId = %q", doc.PlanID)
	}
	// The ID covers the temporary data dir's paths.
	goldenJSON(t, "prune", out.String(), doc.PlanID, "PLAN-ID", w.e.paths.DataDir, "/data")
}

func TestPruneExpectPlan(t *testing.T) {
	yes := func(int) (bool, error) { return true, nil }
	planID := func(t *testing.T, w *pruneWorld, o PruneOptions) string {
		t.Helper()
		o.DryRun, o.JSON = true, true
		var out bytes.Buffer
		if err := w.e.prune(context.Background(), o, &out, &out, nil); err != nil {
			t.Fatal(err)
		}
		var doc pruneJSON
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		return doc.PlanID
	}
	force := pruneAll
	force.Force = true
	for _, tt := range []struct {
		name   string
		opts   PruneOptions
		states []string // dry run, listing, listing under the lock
		ok     bool
	}{
		{"unchanged", pruneAll, []string{"exited"}, true},
		{"changed before the listing", pruneAll, []string{"exited", "running"}, false},
		{"changed under the lock", pruneAll, []string{"exited", "exited", "running"}, false},
		// Same items, but a session would now end.
		{"started, with --force", force, []string{"exited", "exited", "running"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newPruneWorld(t, tt.states...)
			o := tt.opts
			o.Yes, o.ExpectPlan = true, planID(t, w, tt.opts)
			var out bytes.Buffer
			err := w.e.prune(context.Background(), o, &out, &out, yes)
			if tt.ok {
				if err != nil || len(w.removals()) == 0 {
					t.Errorf("err %v, removals %q", err, w.removals())
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "changed since the dry run") {
				t.Errorf("err = %v", err)
			}
			if r := w.removals(); len(r) != 0 {
				t.Errorf("removed %q", r)
			}
			if _, err := os.Stat(trust.NewStore(w.e.paths.DataDir, w.e.proj.ID).Dir()); err != nil {
				t.Errorf("trust record removed: %v", err)
			}
		})
	}
}

func TestPruneFlagCombinations(t *testing.T) {
	kinds := prune.Kinds{State: true}
	for _, o := range []PruneOptions{
		{Kinds: kinds, JSON: true, Yes: true},
		{Kinds: kinds, ExpectPlan: "x"},
		{Kinds: kinds, ExpectPlan: "x", Yes: true, DryRun: true},
	} {
		if err := Prune(context.Background(), o, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), " needs --") {
			t.Errorf("%+v: err = %v", o, err)
		}
	}
}

// trust --json reports every state and leaves the trust record alone; it does
// not even create one.
func TestTrustReport(t *testing.T) {
	root, data := pruneTempDir(t), pruneTempDir(t)
	e := &env{
		paths: paths.Paths{Home: root, DataDir: data, ConfigDir: filepath.Join(data, "cfg"), RuntimeDir: t.TempDir()},
		proj:  project.Project{Root: root, ID: "p-1"},
	}
	report := func(golden string) {
		t.Helper()
		var out bytes.Buffer
		if err := e.trustReport(&out); err != nil {
			t.Fatal(err)
		}
		goldenJSON(t, golden, out.String())
		if left, _ := os.ReadDir(e.paths.RuntimeDir); len(left) != 0 {
			t.Errorf("%s: staged copy left behind: %v", golden, left)
		}
	}
	report("trust-absent")
	dir := filepath.Join(root, trust.DirName)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfg, []byte("network = \"open\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	report("trust-untrusted")
	if _, err := os.Stat(trust.StoresDir(data)); !os.IsNotExist(err) {
		t.Errorf("trust --json created a trust record: %v", err)
	}
	c, err := trust.Evaluate(root, e.trustStore())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Approve(); err != nil {
		t.Fatal(err)
	}
	report("trust-trusted")
}
