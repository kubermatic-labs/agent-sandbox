package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// calls runs f against a CLI that records its folder and arguments, and
// returns them.
func calls(t *testing.T, output string, f func(c *Client, root string) error) string {
	t.Helper()
	root := t.TempDir()
	log := filepath.Join(t.TempDir(), "log")
	c := fakeCLI(t, `[ "$PWD" = `+root+` ] && echo "$*" >> `+log+"\n"+output)
	if err := f(c, root); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	return strings.TrimSpace(string(b))
}

func TestCommandsRunInTheProject(t *testing.T) {
	ctx := context.Background()
	for want, f := range map[string]func(c *Client, root string) error{
		"stop -n dev":     func(c *Client, r string) error { return c.Stop(ctx, r, "dev") },
		"worktree rm dev": func(c *Client, r string) error { return c.RemoveWorktree(ctx, r, "dev", false, false) },
		"worktree rm dev --force --delete-branch": func(c *Client, r string) error { return c.RemoveWorktree(ctx, r, "dev", true, true) },
	} {
		if got := calls(t, "", f); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

func TestProjectQueriesReadTheCLIsGoldens(t *testing.T) {
	ctx := context.Background()
	if got := calls(t, "cat "+golden(t, "status"), func(c *Client, root string) error {
		s, err := c.ProjectStatus(ctx, root)
		if s.ProjectRoot != "/src/shop" || len(s.Findings) != 1 {
			t.Errorf("%+v", s)
		}
		return err
	}); got != "status --json" {
		t.Error(got)
	}
	if got := calls(t, "cat "+golden(t, "worktree-list"), func(c *Client, root string) error {
		w, err := c.Worktrees(ctx, root)
		if len(w) != 2 || w[0].Ahead != nil || w[0].Dirty != nil || !*w[1].Dirty || *w[1].Ahead != 1 {
			t.Errorf("%+v", w)
		}
		return err
	}); got != "worktree list --json" {
		t.Error(got)
	}
	for _, state := range []string{"trusted", "untrusted", "absent"} {
		if got := calls(t, "cat "+golden(t, "trust-"+state), func(c *Client, root string) error {
			s, err := c.TrustState(ctx, root)
			if s != state {
				t.Errorf("%q, want %q", s, state)
			}
			return err
		}); got != "trust --json" {
			t.Error(got)
		}
	}
}

func TestLogs(t *testing.T) {
	if got := calls(t, "echo denied", func(c *Client, root string) error {
		s, err := c.Logs(context.Background(), root, "dev")
		if s != "denied\n" {
			t.Errorf("%q", s)
		}
		return err
	}); got != "logs -n dev --tail 2000" {
		t.Error(got)
	}
}

func TestProfiles(t *testing.T) {
	ctx := context.Background()
	p, err := fakeCLI(t, `[ "$*" = "profiles --json" ] && cat `+golden(t, "profiles")).Profiles(ctx)
	if err != nil || len(p) != 1 || p[0].Name != "claude" || !slices.Equal(p[0].Variables, []string{"A_KEY", "B_TOKEN"}) {
		t.Errorf("%+v, %v", p, err)
	}
	if p, err := fakeCLI(t, "cat "+golden(t, "profiles-empty")).Profiles(ctx); err != nil || p == nil || len(p) != 0 {
		t.Errorf("%+v, %v", p, err)
	}
	c := fakeCLI(t, `[ "$*" = "logout team" ] || { echo "called $*" >&2; exit 1; }`)
	if err := c.Logout(ctx, "team"); err != nil {
		t.Error(err)
	}
	if err := c.Logout(ctx, "--help"); err == nil {
		t.Error("option accepted as name")
	}
}

func TestLoginCommand(t *testing.T) {
	c := fakeCLI(t, "")
	for want, task := range map[string]Task{
		"login team":                 {Kind: "login", Profile: "team"},
		"login work --preset claude": {Kind: "login", Profile: "work", Preset: "claude"},
	} {
		cmd, err := c.TaskCommand(task)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(cmd.Args[1:], " "); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	for _, task := range []Task{{Kind: "login"}, {Kind: "login", Profile: "--yes"}, {Kind: "login", Profile: "team", Preset: "--yes"}} {
		if _, err := c.TaskCommand(task); err == nil {
			t.Errorf("%+v: accepted", task)
		}
	}
}

func TestOldCLIWithoutProjectRoot(t *testing.T) {
	root := t.TempDir()
	s, err := fakeCLI(t, `echo '{"version":1,"sandboxes":[],"findings":[]}'`).ProjectStatus(context.Background(), root)
	if err != nil || s.ProjectRoot != root {
		t.Errorf("%+v, %v", s, err)
	}
}

func TestQueriesRefuseWhatTheyDoNotKnow(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	if s, err := fakeCLI(t, `echo '{"version":1,"state":"fine"}'`).TrustState(ctx, root); err == nil {
		t.Errorf("trust state %q", s)
	}
	for _, out := range []string{`{"version":2,"worktrees":[]}`, `{"worktrees":[]}`} {
		if _, err := fakeCLI(t, "echo '"+out+"'").Worktrees(ctx, root); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v", out, err)
		}
	}
	if _, err := fakeCLI(t, `echo '{"version":1,"worktrees":3}'`).Worktrees(ctx, root); err == nil || !strings.Contains(err.Error(), "worktree") {
		t.Error(err)
	}
}

func TestTaskCommand(t *testing.T) {
	c := fakeCLI(t, "")
	root := t.TempDir()
	for want, task := range map[string]Task{
		"-n dev": {Kind: "session", Name: "dev"},
		"-n dev --git worktree --profile claude -- claude": {Kind: "session", Name: "dev", Git: "worktree", Profile: "claude", Agent: "claude"},
		"build": {Kind: "build"},
		"init":  {Kind: "init"},
		"trust": {Kind: "trust"},
	} {
		task.Root = root
		cmd, err := c.TaskCommand(task)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(cmd.Args[1:], " "); got != want || cmd.Path != c.Path || cmd.Dir != root {
			t.Errorf("%q in %s, want %q", got, cmd.Dir, want)
		}
		if !slices.Contains(cmd.Env, "PWD="+root) {
			t.Error("PWD is not the project")
		}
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
	for name, task := range map[string]Task{
		"no kind":                  {Root: root, Name: "dev"},
		"unknown kind":             {Kind: "prune", Root: root},
		"option as name":           {Kind: "session", Root: root, Name: "--replace"},
		"no name":                  {Kind: "session", Root: root},
		"option as profile":        {Kind: "session", Root: root, Name: "dev", Profile: "--strict"},
		"unknown git mode":         {Kind: "session", Root: root, Name: "dev", Git: "rw"},
		"unknown agent":            {Kind: "session", Root: root, Name: "dev", Agent: "sh"},
		"relative root":            {Kind: "build", Root: "."},
		"missing root":             {Kind: "build", Root: root + "/gone"},
		"file as root":             {Kind: "trust", Root: file},
		"CLI in the project":       {Kind: "session", Root: filepath.Dir(c.Path), Name: "dev"},
		"CLI in the project, link": {Kind: "init", Root: link},
	} {
		if _, err := c.TaskCommand(task); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	ctx := context.Background()
	for name, err := range map[string]error{
		"stop":     c.Stop(ctx, root, "-x"),
		"worktree": c.RemoveWorktree(ctx, root, "--force", false, false),
	} {
		if err == nil {
			t.Errorf("%s: option accepted as name", name)
		}
	}
}
