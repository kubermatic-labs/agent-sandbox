package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"k8c.io/agent-sandbox/internal/flock"
	"k8c.io/agent-sandbox/internal/paths"
)

const (
	// keepEnded is how long an ended session stays listed.
	keepEnded = 7 * 24 * time.Hour
	// startGrace is how long a session may take from its record to its process.
	startGrace = 30 * time.Second
	// exitUnknown is the exit code of a session that ended without recording
	// one: it was killed, or the host went down.
	exitUnknown = -1
)

// record is one session. Its process holds the session's lock file as long as
// it lives, so a crash or a reboot cannot leave a session that looks alive.
type record struct {
	ID        string    `json:"id"`
	Root      string    `json:"root"` // project root, as status reports it
	Dir       string    `json:"dir"`  // working directory
	Name      string    `json:"name"`
	Args      []string  `json:"args"`
	StartedAt time.Time `json:"startedAt"`
	Tmux      bool      `json:"tmux"` // false: runs in the terminal that started it
	PID       int       `json:"pid"`  // 0 until its process runs
	ExitCode  *int      `json:"exitCode"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
}

func (r record) ended() bool { return r.ExitCode != nil }

// store keeps the records in the data directory, which survives a reboot, and
// the tmux sockets in the runtime directory. Both are protected: no sandbox can
// mount them (main spec 3.1).
type store struct {
	data, runtime string
	now           func() time.Time
}

func openStore() (*store, error) {
	p, err := paths.FromEnv(os.Getenv)
	if err != nil {
		return nil, err
	}
	s := &store{data: filepath.Join(p.DataDir, "remote"), runtime: filepath.Join(p.RuntimeDir, "remote"), now: time.Now}
	for _, dir := range []string{s.data, s.runtime} {
		if err := privateDir(dir); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// privateDir creates dir and refuses one that others could use.
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || !fi.IsDir() || int(st.Uid) != os.Getuid() || fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s must be a directory that only you can access", dir)
	}
	return nil
}

func (s *store) recordPath(id string) string { return filepath.Join(s.data, id+".json") }
func (s *store) lockPath(id string) string   { return filepath.Join(s.data, id+".lock") }
func (s *store) socket(id string) string     { return filepath.Join(s.runtime, id+".sock") }
func (s *store) confPath(id string) string   { return filepath.Join(s.runtime, id+".conf") }
func (s *store) lastPath(id string) string   { return filepath.Join(s.runtime, id+".last") }

// lock serializes the commands that inspect or remove records, so one that
// tries a session's lock is not taken for the session.
func (s *store) lock() (func(), error) {
	return flock.Lock(filepath.Join(s.data, "records.lock"))
}

func (s *store) load(id string) (record, error) {
	b, err := os.ReadFile(s.recordPath(id))
	if errors.Is(err, fs.ErrNotExist) {
		return record{}, fmt.Errorf("there is no session %s: %w", id, fs.ErrNotExist)
	}
	if err != nil {
		return record{}, err
	}
	var r record
	if err := json.Unmarshal(b, &r); err != nil {
		return record{}, fmt.Errorf("the record of session %s: %w", id, err)
	}
	name, err := sessionName(r.Args)
	if err != nil || r.ID != id || r.Name != name || !filepath.IsAbs(r.Dir) {
		return record{}, fmt.Errorf("the record of session %s is not valid", id)
	}
	return r, nil
}

// create writes the record of a new session and refuses an id in use.
func (s *store) create(r record) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := os.Lstat(s.recordPath(r.ID)); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(fmt.Errorf("session %s exists already", r.ID), err)
	}
	return s.save(r)
}

// save replaces the record atomically, so a reader never sees half of it.
func (s *store) save(r record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.data, r.ID+".tmp-") // mode 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(b)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), s.recordPath(r.ID))
}

// settle loads the record and marks it as ended if its process is gone. The
// caller holds the store's lock.
func (s *store) settle(id string) (record, error) {
	r, err := s.load(id)
	if err != nil || r.ended() {
		return r, err
	}
	unlock, free, err := flock.TryLock(s.lockPath(id))
	if err != nil || !free {
		return r, err
	}
	defer unlock()
	// The process may have recorded its end since.
	if r, err = s.load(id); err != nil || r.ended() {
		return r, err
	}
	if age := s.now().Sub(r.StartedAt); r.PID == 0 && age >= 0 && age < startGrace {
		return r, nil
	}
	return r, s.end(&r, exitUnknown)
}

func (s *store) end(r *record, code int) error {
	r.ExitCode, r.EndedAt = &code, s.now().UTC()
	return s.save(*r)
}

// session is settle for callers without the store's lock.
func (s *store) session(id string) (record, error) {
	unlock, err := s.lock()
	if err != nil {
		return record{}, err
	}
	defer unlock()
	return s.settle(id)
}

// list returns all sessions, oldest first, after removing those that ended long
// ago. A record that cannot be read is reported in the error and left out.
func (s *store) list() ([]record, error) {
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	entries, err := os.ReadDir(s.data)
	if err != nil {
		return nil, err
	}
	out := []record{}
	var errs []error
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !idRE.MatchString(id) {
			continue
		}
		r, err := s.settle(id)
		switch {
		case err != nil:
			errs = append(errs, err)
		case r.ended() && s.now().Sub(r.EndedAt) > keepEnded:
			errs = append(errs, s.remove(id))
		default:
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b record) int { return a.StartedAt.Compare(b.StartedAt) })
	return out, errors.Join(errs...)
}

// forget removes an ended session's record. One that is gone is no error.
func (s *store) forget(id string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	r, err := s.settle(id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !r.ended() {
		return fmt.Errorf("session %s is still running", id)
	}
	return s.remove(id)
}

// remove deletes everything kept for a session, the record last, so that a
// failure can be repeated. The caller holds the store's lock.
func (s *store) remove(id string) error {
	for _, p := range []string{s.socket(id), s.confPath(id), s.lastPath(id), s.lockPath(id), s.recordPath(id)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
