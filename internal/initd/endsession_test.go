package initd

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeProcs is a procDir whose processes end when a signal they do not
// survive arrives.
type fakeProcs struct {
	t        *testing.T
	dir      string
	survives map[int]syscall.Signal // pid to the signal it ignores
	got      map[int][]syscall.Signal
}

func newFakeProcs(t *testing.T) *fakeProcs {
	return &fakeProcs{t: t, dir: t.TempDir(), survives: map[int]syscall.Signal{}, got: map[int][]syscall.Signal{}}
}

func (f *fakeProcs) add(pid, ppid, sid int, state, session string) {
	f.t.Helper()
	d := filepath.Join(f.dir, strconv.Itoa(pid))
	if err := os.MkdirAll(d, 0o755); err != nil {
		f.t.Fatal(err)
	}
	stat := fmt.Sprintf("%d (a) b) %s %d %d %d %s 77 0\n", pid, state, ppid, pid, sid, strings.TrimSpace(strings.Repeat("0 ", 15)))
	for name, content := range map[string]string{"stat": stat, "environ": "A=1\x00" + SessionKey + "=" + session + "\x00"} {
		if err := os.WriteFile(filepath.Join(d, name), []byte(content), 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *fakeProcs) kill(pid int, sig syscall.Signal) error {
	if sig == syscall.SIGCONT {
		return nil
	}
	f.got[pid] = append(f.got[pid], sig)
	if f.survives[pid] == sig {
		return nil
	}
	return os.RemoveAll(filepath.Join(f.dir, strconv.Itoa(pid)))
}

func (f *fakeProcs) ender() sessionEnder {
	return sessionEnder{procDir: f.dir, kill: f.kill, grace: 120 * time.Millisecond, killWait: 120 * time.Millisecond}
}

func (f *fakeProcs) signalled() []int {
	var pids []int
	for pid := range f.got {
		pids = append(pids, pid)
	}
	slices.Sort(pids)
	return pids
}

func TestEndSession(t *testing.T) {
	f := newFakeProcs(t)
	f.add(1, 0, 1, "S", "mine")    // _init
	f.add(10, 0, 10, "S", "mine")  // the command
	f.add(11, 10, 10, "S", "mine") // its child
	f.add(12, 11, 12, "S", "")     // a grandchild in its own session, cleared env
	f.add(13, 1, 10, "S", "mine")  // orphaned, still in the command's session
	f.add(14, 1, 14, "S", "mine")  // a daemon
	f.add(15, 14, 14, "S", "mine") // its child
	f.add(16, 10, 10, "Z", "mine") // already dead
	f.add(20, 0, 20, "S", "other") // another session
	f.add(21, 20, 20, "S", "mine") // claims to be this one
	if err := f.ender().end("mine"); err != nil {
		t.Fatal(err)
	}
	if got := f.signalled(); !slices.Equal(got, []int{10, 11, 12, 13}) {
		t.Errorf("signalled %v", got)
	}
}

// Without a terminal the command may keep a session leader outside the PID
// namespace, which shows as 0, as _init's or another session's may.
func TestEndSessionIgnoresForeignSessionID(t *testing.T) {
	f := newFakeProcs(t)
	f.add(10, 0, 0, "S", "mine")
	f.add(20, 0, 0, "S", "other")
	if err := f.ender().end("mine"); err != nil {
		t.Fatal(err)
	}
	if got := f.signalled(); !slices.Equal(got, []int{10}) {
		t.Errorf("signalled %v", got)
	}
}

// The signal may have killed the command, but not a child that ignores it,
// before _end-session runs.
func TestEndSessionCommandAlreadyDead(t *testing.T) {
	for name, tc := range map[string]struct {
		sid    int
		zombie bool
	}{
		"reaped":         {sid: 10},
		"zombie":         {sid: 10, zombie: true},
		"foreign leader": {sid: 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeProcs(t)
			f.add(1, 0, 1, "S", "")
			if tc.zombie {
				f.add(10, 0, 10, "Z", "mine")
			}
			f.add(11, 1, tc.sid, "S", "mine") // left behind
			f.add(12, 11, tc.sid, "S", "")    // its child
			f.add(14, 1, 14, "S", "mine")     // a daemon
			f.add(15, 14, 14, "S", "mine")    // its child
			f.add(16, 1, 14, "S", "mine")     // an orphan in the daemon's session
			f.add(20, 0, 20, "S", "other")    // another session
			f.add(21, 20, 20, "S", "mine")    // claims to be this one
			f.add(22, 1, 0, "S", "other")     // left behind by another session
			f.survives[11] = syscall.SIGHUP
			if err := f.ender().end("mine"); err != nil {
				t.Fatal(err)
			}
			if got := f.signalled(); !slices.Equal(got, []int{11, 12}) {
				t.Errorf("signalled %v", got)
			}
			if got := f.got[11]; !slices.Contains(got, syscall.SIGKILL) {
				t.Errorf("signals %v", got)
			}
		})
	}
}

func TestEndSessionKillsAfterGrace(t *testing.T) {
	f := newFakeProcs(t)
	f.add(10, 0, 10, "S", "mine")
	f.survives[10] = syscall.SIGHUP
	e := f.ender()
	e.killWait = time.Minute // a busy machine may take long to get to the kill
	if err := e.end("mine"); err != nil {
		t.Fatal(err)
	}
	if got := f.got[10]; !slices.Equal(got, []syscall.Signal{syscall.SIGHUP, syscall.SIGKILL}) {
		t.Errorf("signals %v", got)
	}
}

func TestEndSessionReportsSurvivors(t *testing.T) {
	f := newFakeProcs(t)
	f.add(10, 0, 10, "D", "mine")
	e := f.ender()
	e.kill = func(int, syscall.Signal) error { return nil }
	if err := e.end("mine"); err == nil || !strings.Contains(err.Error(), "1 processes") {
		t.Errorf("err = %v", err)
	}
}

func TestEndSessionNothingToEnd(t *testing.T) {
	f := newFakeProcs(t)
	f.add(20, 0, 20, "S", "")
	if err := f.ender().end("mine"); err != nil {
		t.Error(err)
	}
	if err := f.ender().end(""); err == nil {
		t.Error("an empty session was accepted")
	}
	if len(f.got) != 0 {
		t.Errorf("signalled %v", f.got)
	}
}
