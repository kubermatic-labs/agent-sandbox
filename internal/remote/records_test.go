package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"k8c.io/agent-sandbox/internal/flock"
)

// setDirs points the CLI at directories of the test's own.
func setDirs(t *testing.T) {
	t.Helper()
	dir, err := os.MkdirTemp("", "r") // short: it holds sockets
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	t.Setenv("AGENT_SANDBOX_CONFIG_DIR", filepath.Join(dir, "config"))
	t.Setenv("AGENT_SANDBOX_DATA_DIR", filepath.Join(dir, "data"))
}

func testStore(t *testing.T) *store {
	t.Helper()
	setDirs(t)
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newRecord(s *store, id string) record {
	return record{ID: id, Root: "/p", Dir: "/", Name: "dev", Args: []string{"-n", "dev"}, StartedAt: s.now().UTC(), Tmux: true}
}

func TestRecordsArePrivate(t *testing.T) {
	s := testStore(t)
	if err := s.create(newRecord(s, "abcd1234")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{s.data, s.runtime} {
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v, %v", dir, fi.Mode(), err)
		}
	}
	if fi, err := os.Stat(s.recordPath("abcd1234")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("record: %v, %v", fi.Mode(), err)
	}
	if err := os.Chmod(s.runtime, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := openStore(); err == nil {
		t.Error("a runtime directory open to others is used")
	}
	if err := os.Remove(s.runtime); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), s.runtime); err != nil {
		t.Fatal(err)
	}
	if _, err := openStore(); err == nil {
		t.Error("a symlink is used as the runtime directory")
	}
}

func TestSessionRecordsExitCode(t *testing.T) {
	s := testStore(t)
	dir := t.TempDir()
	t.Chdir(dir)
	r := newRecord(s, "abcd1234")
	r.Dir, r.Tmux = dir, false
	if err := s.create(r); err != nil {
		t.Fatal(err)
	}
	if err := s.create(r); err == nil {
		t.Error("an id is used twice")
	}
	code, err := s.runSession(context.Background(), r.ID, func(args []string) int {
		if !slices.Equal(args, r.Args) {
			t.Errorf("args = %q", args)
		}
		if err := s.forget(r.ID); err == nil {
			t.Error("a running session is forgotten")
		}
		doc, err := s.sessions(context.Background(), io.Discard)
		if err != nil || len(doc.Sessions) != 1 || doc.Sessions[0].ExitCode != nil || !doc.Sessions[0].Attached {
			t.Errorf("while running: %+v, %v", doc, err)
		}
		return 7
	})
	if code != 7 || err != nil {
		t.Errorf("exit %d, %v", code, err)
	}
	if _, err := s.runSession(context.Background(), r.ID, func([]string) int { t.Error("it ran again"); return 0 }); err == nil {
		t.Error("a session runs twice")
	}
	if err := s.terminate(context.Background(), r.ID); err != nil {
		t.Errorf("ending an ended session: %v", err)
	}
	doc, err := s.sessions(context.Background(), io.Discard)
	if err != nil || len(doc.Sessions) != 1 || doc.Sessions[0].ExitCode == nil || *doc.Sessions[0].ExitCode != 7 {
		t.Fatalf("after the end: %+v, %v", doc, err)
	}
	for range 2 {
		if err := s.forget(r.ID); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(s.data)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), r.ID) {
			t.Errorf("%s is left", e.Name())
		}
	}
}

// After a crash or a reboot nothing holds the session's lock: it has ended.
func TestLostSessionCountsAsEnded(t *testing.T) {
	s := testStore(t)
	lost, starting, late, running := newRecord(s, "lost00000"), newRecord(s, "starting0"), newRecord(s, "late00000"), newRecord(s, "running00")
	lost.PID, running.PID = os.Getpid(), os.Getpid() // a pid that exists proves nothing
	late.StartedAt = late.StartedAt.Add(-startGrace)
	for _, r := range []record{lost, starting, late, running} {
		if err := s.create(r); err != nil {
			t.Fatal(err)
		}
	}
	unlock, err := flock.Lock(s.lockPath(running.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	doc, err := s.sessions(context.Background(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*int{}
	for _, x := range doc.Sessions {
		got[x.ID] = x.ExitCode
	}
	for id, ended := range map[string]bool{lost.ID: true, late.ID: true, starting.ID: false, running.ID: false} {
		if code := got[id]; (code != nil) != ended || ended && *code != exitUnknown {
			t.Errorf("%s: exit code %v, want ended = %v", id, code, ended)
		}
	}
	var out strings.Builder
	if code, err := s.attach(context.Background(), lost.ID, &out); code != 1 || err == nil {
		t.Errorf("attaching to a lost session: exit %d, %v", code, err)
	}
}

func TestEndedSessionsExpire(t *testing.T) {
	s := testStore(t)
	r := newRecord(s, "abcd1234")
	if err := s.create(r); err != nil {
		t.Fatal(err)
	}
	if err := s.end(&r, 0); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.now = func() time.Time { return now.Add(keepEnded - time.Hour) }
	if recs, err := s.list(); err != nil || len(recs) != 1 {
		t.Errorf("before: %v, %v", recs, err)
	}
	s.now = func() time.Time { return now.Add(keepEnded + time.Hour) }
	if recs, err := s.list(); err != nil || len(recs) != 0 {
		t.Errorf("after: %v, %v", recs, err)
	}
	if _, err := s.load(r.ID); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the record is still there: %v", err)
	}
}

func TestBadRecordDoesNotHideOthers(t *testing.T) {
	s := testStore(t)
	if err := s.create(newRecord(s, "abcd1234")); err != nil {
		t.Fatal(err)
	}
	evil := newRecord(s, "evil00000")
	evil.Args = []string{"--", "sh"}
	b, err := json.Marshal(evil)
	if err != nil {
		t.Fatal(err)
	}
	for id, content := range map[string]string{"evil00000": string(b), "empty0000": ""} {
		if err := os.WriteFile(s.recordPath(id), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var stderr strings.Builder
	doc, err := s.sessions(context.Background(), &stderr)
	if err != nil || len(doc.Sessions) != 1 || !strings.Contains(stderr.String(), "evil00000") || !strings.Contains(stderr.String(), "empty0000") {
		t.Errorf("%+v, %v, stderr %q", doc, err, stderr.String())
	}
	if _, err := s.runSession(context.Background(), "evil00000", func([]string) int { t.Error("it ran"); return 0 }); err == nil {
		t.Error("a record with other arguments runs")
	}
}

func TestSessionsJSON(t *testing.T) {
	s := testStore(t)
	s.now = func() time.Time { return time.Date(2026, 12, 30, 9, 12, 44, 0, time.UTC) }
	empty, err := s.sessions(context.Background(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	r := newRecord(s, "abcd1234")
	if err := s.create(r); err != nil {
		t.Fatal(err)
	}
	if err := s.end(&r, 7); err != nil {
		t.Fatal(err)
	}
	one, err := s.sessions(context.Background(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for want, doc := range map[string]sessionsJSON{
		`{"version":1,"sessions":[]}`: empty,
		`{"version":1,"sessions":[{"id":"abcd1234","root":"/p","name":"dev","args":["-n","dev"],"startedAt":"2026-12-30T09:12:44Z","attached":false,"exitCode":7}]}`: one,
	} {
		var b strings.Builder
		if err := writeJSON(&b, doc); err != nil || b.String() != want+"\n" {
			t.Errorf("got %s want %s (%v)", b.String(), want, err)
		}
	}
}
