package remote

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testMarker = "abcdefghij0123456789"

func word(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

// encode encodes a request as the app does.
func encode(t *testing.T, op, dir, id string, args ...string) string {
	t.Helper()
	b, err := json.Marshal(request{Version: 1, Marker: testMarker, Op: op, Dir: dir, ID: id, Args: args})
	if err != nil {
		t.Fatal(err)
	}
	return word(string(b))
}

func TestDecodeRefuses(t *testing.T) {
	good := `{"version":1,"marker":"` + testMarker + `","op":"sessions"}`
	if _, err := decode(word(good)); err != nil {
		t.Fatal(err)
	}
	for name, w := range map[string]string{
		"empty":           "",
		"padding":         base64.URLEncoding.EncodeToString([]byte(good + " ")),
		"line break":      word(good)[:8] + "\n" + word(good)[8:],
		"standard base64": "+/" + word(good),
		"option":          "--help",
		"too long":        strings.Repeat("A", maxWord+1),
		"not JSON":        word("status"),
		"two objects":     word(good + good),
		"unknown field":   word(strings.Replace(good, `"op"`, `"env":[],"op"`, 1)),
		"field case":      word(strings.Replace(good, `"op"`, `"Op"`, 1)),
		"duplicate field": word(strings.Replace(good, `"op"`, `"op":"run","op"`, 1)),
		"version 2":       word(strings.Replace(good, `:1`, `:2`, 1)),
		"no version":      word(strings.Replace(good, `"version":1,`, ``, 1)),
		"short marker":    word(strings.Replace(good, testMarker, "abc", 1)),
		"marker newline":  word(strings.Replace(good, testMarker, testMarker+`\n`, 1)),
		"unknown op":      word(strings.Replace(good, `sessions`, `exec`, 1)),
		"no op":           word(strings.Replace(good, `sessions`, ``, 1)),
		"relative dir":    word(strings.Replace(good, `"op"`, `"dir":"src","op"`, 1)),
		"option as dir":   word(strings.Replace(good, `"op"`, `"dir":"-x","op"`, 1)),
		"NUL in dir":      word(strings.Replace(good, `"op"`, `"dir":"/a\u0000","op"`, 1)),
		"unexpected args": word(strings.Replace(good, `"op"`, `"args":["x"],"op"`, 1)),
		"unexpected id":   word(strings.Replace(good, `"op"`, `"id":"abcdefgh","op"`, 1)),
	} {
		if r, err := decode(w); err == nil {
			t.Errorf("%s: accepted as %+v", name, r)
		}
	}
}

func TestDecodeKeepsOddPaths(t *testing.T) {
	for _, dir := range []string{"/a b/c'\"$(id)`x`;&|", "/new\nline/#{x}/ü"} {
		r, err := decode(encode(t, "dirs", dir, ""))
		if err != nil || r.Dir != dir {
			t.Errorf("%q: got %q, %v", dir, r.Dir, err)
		}
	}
}

func TestSessionIDs(t *testing.T) {
	for _, op := range []string{"attach", "end", "forget"} {
		if _, err := decode(encode(t, op, "", "abcd1234")); err != nil {
			t.Errorf("%s: %v", op, err)
		}
		for _, id := range []string{"", "short", "../../etc", "ABCDEFGH", "-abcdefgh", "abcdefgh\n", "abcd=efgh", strings.Repeat("a", 33)} {
			if _, err := decode(encode(t, op, "", id)); err == nil {
				t.Errorf("%s accepts the id %q", op, id)
			}
		}
	}
}

func TestCommandList(t *testing.T) {
	plan := strings.Repeat("0a", 32)
	type tc struct {
		op   string
		args string // separated by spaces
	}
	allowed := []tc{
		{"run", "version --json"},
		{"run", "status --all --json"},
		{"run", "status --json"},
		{"run", "stop -n dev"},
		{"run", "logs -n dev --tail 500"},
		{"run", "worktree list --json"},
		{"run", "worktree rm dev"},
		{"run", "worktree rm dev --delete-branch --force"},
		{"run", "trust --json"},
		{"run", "profiles --json"},
		{"run", "logout claude"},
		{"run", "prune all --dry-run --json"},
		{"run", "prune containers images --orphaned --base --force --dry-run --json"},
		{"run", "prune volumes --all-projects --yes --expect-plan " + plan},
		{"task", "build"},
		{"task", "init"},
		{"task", "trust"},
		{"task", "login claude"},
		{"task", "login work --preset claude"},
		{"start", "-n dev"},
		{"start", "-n dev --git worktree --profile work -- claude"},
		{"start", "-n dev --git ro -- pi"},
	}
	refused := []tc{
		{"run", ""},
		{"run", "version"},
		{"run", "status"},
		{"run", "stop --all"},
		{"run", "stop -n --all"},
		{"run", "stop -n Dev"},
		{"run", "logs -n dev --tail -1"},
		{"run", "logs -n dev --tail 0"},
		{"run", "logs -n --tail --tail 5"},
		{"run", "worktree rm --force"},
		{"run", "worktree rm dev --force --force"},
		{"run", "worktree rm dev other"},
		{"run", "trust"},
		{"run", "trust --json --json"},
		{"run", "build"},
		{"run", "init"},
		{"run", "login claude"},
		{"run", "logout --help"},
		{"run", "-n dev"},
		{"run", "-- sh"},
		{"run", "_init"},
		{"run", "_remote x"},
		{"run", "prune"},
		{"run", "prune all"},
		{"run", "prune --dry-run --json"},
		{"run", "prune all --yes"},
		{"run", "prune all -y"},
		{"run", "prune all --yes --expect-plan"},
		{"run", "prune all --yes --expect-plan abc"},
		{"run", "prune all --expect-plan " + plan},
		{"run", "prune all --yes --expect-plan --force"},
		{"run", "prune all --dry-run"},
		{"run", "prune all --dry-run --json --yes --expect-plan " + plan},
		{"run", "prune everything --dry-run --json"},
		{"task", ""},
		{"task", "trust --json"},
		{"task", "build --pull"},
		{"task", "login"},
		{"task", "login --yes"},
		{"task", "login claude --yes"},
		{"task", "login claude --preset other"},
		{"task", "status --json"},
		{"task", "-n dev"},
		{"start", ""},
		{"start", "-n"},
		{"start", "-n -x"},
		{"start", "-- claude"},
		{"start", "-n dev --replace"},
		{"start", "-n dev --git other"},
		{"start", "-n dev --git"},
		{"start", "-n dev --profile --strict"},
		{"start", "-n dev --profile work --git ro"},
		{"start", "-n dev --"},
		{"start", "-n dev -- sh"},
		{"start", "-n dev -- claude --dangerous"},
		{"start", "-n dev claude"},
	}
	try := func(c tc, args []string) error {
		id := ""
		if c.op == "start" {
			id = "abcd1234"
		}
		_, err := decode(encode(t, c.op, "/", id, args...))
		return err
	}
	for _, c := range allowed {
		if err := try(c, strings.Fields(c.args)); err != nil {
			t.Errorf("%s %q: %v", c.op, c.args, err)
		}
	}
	for _, c := range refused {
		if err := try(c, strings.Fields(c.args)); err == nil {
			t.Errorf("%s %q is accepted", c.op, c.args)
		}
	}
	for _, args := range [][]string{{"stop", "-n", "dev\n"}, {"logout", ""}, {"stop", "-n", ""}, {"logs", "-n", "dev", "--tail", "5\n"}} {
		if err := try(tc{op: "run"}, args); err == nil {
			t.Errorf("run %q is accepted", args)
		}
	}
}

// remoteMain runs Main without a terminal and records what it runs.
func remoteMain(t *testing.T, w string) (code int, stdout, stderr string, ran [][]string) {
	t.Helper()
	t.Chdir(t.TempDir()) // restores the directory Main changes
	// Input that stays open, since the command would end with it.
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	in := os.Stdin
	os.Stdin = pr
	defer func() {
		os.Stdin = in
		_, _ = pw.Close(), pr.Close()
	}()
	var out, errb bytes.Buffer
	code = Main(context.Background(), []string{w}, &out, &errb, func(args []string) int {
		ran = append(ran, args)
		if b, err := io.ReadAll(os.Stdin); err != nil || len(b) != 0 {
			t.Errorf("the command can read input: %q, %v", b, err)
		}
		return 3
	})
	return code, out.String(), errb.String(), ran
}

func TestMarkerComesFirst(t *testing.T) {
	code, stdout, stderr, ran := remoteMain(t, encode(t, "run", "/", "", "version", "--json"))
	if code != 3 || stdout != testMarker+"\n" || stderr != "" || len(ran) != 1 || !slices.Equal(ran[0], []string{"version", "--json"}) {
		t.Errorf("exit %d, stdout %q, stderr %q, ran %q", code, stdout, stderr, ran)
	}
	code, stdout, stderr, ran = remoteMain(t, "bad!")
	if code != 2 || stdout != "" || stderr == "" || len(ran) != 0 {
		t.Errorf("bad word: exit %d, stdout %q, stderr %q, ran %q", code, stdout, stderr, ran)
	}
	code, stdout, stderr, ran = remoteMain(t, encode(t, "run", "/no/such/dir", "", "version", "--json"))
	if code != 1 || stdout != testMarker+"\n" || !strings.Contains(stderr, "/no/such/dir") || len(ran) != 0 {
		t.Errorf("missing directory: exit %d, stdout %q, stderr %q, ran %q", code, stdout, stderr, ran)
	}
}

// Without a terminal nothing that could ask starts, above all not trust.
func TestTerminalIsRequired(t *testing.T) {
	setDirs(t)
	for _, w := range []string{
		encode(t, "task", "/", "", "trust"),
		encode(t, "start", "/", "abcd1234", "-n", "dev"),
		encode(t, "attach", "/", "abcd1234"),
	} {
		code, _, stderr, ran := remoteMain(t, w)
		if code != 1 || !strings.Contains(stderr, "needs a terminal") || len(ran) != 0 {
			t.Errorf("exit %d, stderr %q, ran %q", code, stderr, ran)
		}
	}
}

func TestListDirs(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"b", "a \"quoted\"\nname", ".hidden", "bad\xff"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil {
			t.Skip(err) // not every file system stores such names
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"link": "b", "filelink": "file", "broken": "none"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := listDirs(dir + "/.")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".hidden", "a \"quoted\"\nname", "b", "link"}; !slices.Equal(doc.Dirs, want) || doc.Truncated {
		t.Errorf("dirs = %q, truncated %v; want %q", doc.Dirs, doc.Truncated, want)
	}
	if doc.Dir != dir || doc.Parent == nil || *doc.Parent != filepath.Dir(dir) {
		t.Errorf("dir %q, parent %v", doc.Dir, doc.Parent)
	}
	if doc, err := listDirs("/"); err != nil || doc.Parent != nil {
		t.Errorf("parent of /: %v, %v", doc.Parent, err)
	}
	if _, err := listDirs(filepath.Join(dir, "none")); err == nil {
		t.Error("a missing directory is listed")
	}
}

func TestListDirsTruncates(t *testing.T) {
	dir := t.TempDir()
	for i := range maxDirs + 1 {
		if err := os.Mkdir(filepath.Join(dir, "d"+string(rune('a'+i%26))+strings.Repeat("x", i/26)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if doc, err := listDirs(dir); err != nil || len(doc.Dirs) != maxDirs || !doc.Truncated {
		t.Errorf("%d dirs, truncated %v, %v", len(doc.Dirs), doc.Truncated, err)
	}
}
