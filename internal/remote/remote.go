package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"k8c.io/agent-sandbox/internal/flock"
	"k8c.io/agent-sandbox/internal/fspath"
	"k8c.io/agent-sandbox/internal/project"

	"golang.org/x/term"
)

// SessionCommand is the hidden subcommand that is a session's process in tmux.
const SessionCommand = "_remote-session"

// badRequest is the exit code for a WORD that is refused before the marker.
const badRequest = 2

// maxDirs bounds the dirs listing, and maxEntries the entries read for it.
const (
	maxDirs    = 2000
	maxEntries = 100_000
)

// Main runs `_remote WORD` and returns the exit code. execCLI runs one of the
// CLI's own commands in this process, with the signal handling the command has
// when started from a shell.
func Main(ctx context.Context, argv []string, stdout, stderr io.Writer, execCLI func(args []string) int) int {
	fail := func(err error) int {
		fmt.Fprintf(stderr, "agent-sandbox: %v\n", err)
		return 1
	}
	if len(argv) != 1 {
		fail(errors.New("_remote takes one request"))
		return badRequest
	}
	r, err := decode(argv[0])
	if err != nil {
		fail(err)
		return badRequest
	}
	if _, err := fmt.Fprintln(stdout, r.Marker); err != nil {
		return fail(err)
	}
	if r.Dir == "" {
		if r.Dir, err = os.UserHomeDir(); err != nil {
			return fail(err)
		}
	}
	switch r.Op {
	case "run", "task", "start", "dirs":
		// The others do not use the directory, which may be gone.
		if err := chdir(r.Dir); err != nil {
			return fail(err)
		}
	}
	switch r.Op {
	case "task", "start", "attach":
		// Prompts, above all the one for trust, need a person (main spec 3.4).
		for _, f := range []*os.File{os.Stdin, os.Stdout, os.Stderr} {
			if !term.IsTerminal(int(f.Fd())) {
				return fail(fmt.Errorf("%s needs a terminal", r.Op))
			}
		}
	}

	switch r.Op {
	case "run":
		// These commands never ask; without input none can start to.
		null, err := os.Open(os.DevNull)
		if err != nil {
			return fail(err)
		}
		stop, err := lifeline(os.Stdin, changes(r.Args))
		if err != nil {
			return fail(err)
		}
		defer stop()
		os.Stdin = null
		return execCLI(r.Args)
	case "task":
		return execCLI(r.Args)
	case "dirs":
		doc, err := listDirs(r.Dir)
		if err != nil {
			return fail(err)
		}
		err = writeJSON(stdout, doc)
		if err != nil {
			return fail(err)
		}
		return 0
	case "check":
		if err := writeJSON(stdout, check(ctx)); err != nil {
			return fail(err)
		}
		return 0
	}

	s, err := openStore()
	if err != nil {
		return fail(err)
	}
	code := 0
	switch r.Op {
	case "start":
		code, err = s.start(ctx, r, stdout, execCLI)
	case "attach":
		code, err = s.attach(ctx, r.ID, stdout)
	case "sessions":
		var doc sessionsJSON
		if doc, err = s.sessions(ctx, stderr); err == nil {
			err = writeJSON(stdout, doc)
		}
	case "end":
		err = s.terminate(ctx, r.ID)
	case "forget":
		err = s.forget(r.ID)
	}
	if err != nil {
		return fail(err)
	}
	return code
}

func writeJSON(out io.Writer, v any) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func chdir(dir string) error {
	if err := os.Chdir(dir); err != nil {
		return err
	}
	return os.Setenv("PWD", dir)
}

// start starts a new session and attaches to it.
func (s *store) start(ctx context.Context, r request, stdout io.Writer, execCLI func([]string) int) (int, error) {
	if runtime.GOOS != "linux" {
		return 1, errors.New("remote sessions are only supported on Linux hosts")
	}
	name, err := sessionName(r.Args)
	if err != nil {
		return 1, err
	}
	real, err := filepath.EvalSymlinks(r.Dir)
	if err != nil {
		return 1, err
	}
	bin, _ := findTmux(ctx)
	rec := record{
		ID: r.ID, Root: fspath.Canonical(project.Resolve(real).Root), Dir: r.Dir, Name: name, Args: r.Args,
		StartedAt: s.now().UTC(), Tmux: bin != "",
	}
	if err := s.create(rec); err != nil {
		return 1, err
	}
	if !rec.Tmux {
		return s.runSession(ctx, r.ID, execCLI)
	}
	cols, rows, err := term.GetSize(int(os.Stdin.Fd()))
	if err != nil || cols < 1 || rows < 1 {
		cols, rows = 80, 24
	}
	if err := s.startTmux(ctx, bin, r.ID, cols, rows); err != nil {
		return 1, errors.Join(err, s.discard(r.ID))
	}
	return s.attachTmux(ctx, bin, r.ID, stdout)
}

// discard removes the record of a session that failed to start.
func (s *store) discard(id string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if r, err := s.settle(id); err != nil || r.PID != 0 {
		return err // it did start
	}
	return s.remove(id)
}

func (s *store) attach(ctx context.Context, id string, stdout io.Writer) (int, error) {
	r, err := s.session(id)
	if err != nil {
		return 1, err
	}
	if r.ended() {
		return s.showEnd(r, stdout)
	}
	if !r.Tmux {
		return 1, fmt.Errorf("session %s does not run in tmux", id)
	}
	bin, _ := findTmux(ctx)
	if bin == "" {
		return 1, errors.New("tmux 3.3 or newer is not installed")
	}
	return s.attachTmux(ctx, bin, id, stdout)
}

// attachTmux shows session id in this terminal until it ends or the client is
// detached. It returns the session's exit code, or 0 after a detach.
func (s *store) attachTmux(ctx context.Context, bin, id string, stdout io.Writer) (int, error) {
	cmd := exec.CommandContext(ctx, bin, s.attachArgs(id)...)
	cmd.Env = tmuxEnv()
	cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
	var stderr strings.Builder
	cmd.Stderr = &stderr
	attachErr := cmd.Run()
	// The session records its end before its tmux does, so there is no race.
	r, err := s.session(id)
	if err != nil {
		return 1, err
	}
	if r.ended() {
		return s.showEnd(r, stdout)
	}
	if attachErr != nil {
		return 1, fmt.Errorf("attaching to the session: %w: %s", attachErr, strings.TrimSpace(stderr.String()))
	}
	return 0, nil
}

// showEnd prints what was last on an ended session's screen and returns its
// exit code.
func (s *store) showEnd(r record, stdout io.Writer) (int, error) {
	if b, err := os.ReadFile(s.lastPath(r.ID)); err == nil {
		if _, err := fmt.Fprintf(stdout, "%s\x1b[0m\n", b); err != nil {
			return 1, err
		}
	}
	if *r.ExitCode < 0 {
		return 1, fmt.Errorf("session %s ended without an exit code: it was killed or the host restarted", r.ID)
	}
	return *r.ExitCode, nil
}

// SessionMain is the hidden `_remote-session ID` subcommand: the process of a
// session in tmux. execCLI is as for Main.
func SessionMain(ctx context.Context, id string, stderr io.Writer, execCLI func(args []string) int) int {
	code, err := 1, errors.New("invalid session id")
	if idRE.MatchString(id) {
		var s *store
		if s, err = openStore(); err == nil {
			code, err = s.runSession(ctx, id, execCLI)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "agent-sandbox: %v\n", err)
	}
	return code
}

// runSession is a session: it runs the CLI in this process, so signals and the
// terminal reach the CLI as in a shell, and records the exit code.
func (s *store) runSession(ctx context.Context, id string, execCLI func([]string) int) (int, error) {
	unlock, err := flock.Lock(s.lockPath(id))
	if err != nil {
		return 1, err
	}
	defer unlock()
	r, err := s.load(id)
	if err != nil {
		return 1, err
	}
	if r.PID != 0 || r.ended() {
		return 1, fmt.Errorf("session %s was started already", id)
	}
	// A signal can arrive as soon as the pid is known. Until the CLI handles
	// signals itself, one ends this process, and there is nothing to clean up.
	r.PID = os.Getpid()
	if err := s.save(r); err != nil {
		return 1, err
	}
	code := 1
	if err := chdir(r.Dir); err != nil {
		fmt.Fprintf(os.Stderr, "agent-sandbox: %v\n", err)
	} else {
		if os.Getenv("COLORTERM") == "" {
			_ = os.Setenv("COLORTERM", "truecolor")
		}
		code = execCLI(slices.Clone(r.Args))
	}
	if r.Tmux {
		// Only cosmetic: a tmux that was killed has no screen left.
		if bin, _ := findTmux(ctx); bin != "" {
			_ = s.saveLast(ctx, bin, id)
		}
	}
	return code, s.end(&r, code)
}

// terminate sends SIGTERM to the session's CLI, which ends the session as in a
// shell, scan included. A session that has ended needs none.
func (s *store) terminate(ctx context.Context, id string) error {
	for deadline := s.now().Add(5 * time.Second); ; {
		r, err := s.session(id)
		if err != nil || r.ended() {
			return err
		}
		if r.PID != 0 {
			return s.signal(id)
		}
		if s.now().After(deadline) {
			return fmt.Errorf("session %s is still starting", id)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// signal sends SIGTERM to the session's process. The handle is opened before
// the check that the session still runs, so a reused pid is never hit.
func (s *store) signal(id string) error {
	r, err := s.load(id)
	if err != nil {
		return err
	}
	p, err := os.FindProcess(r.PID)
	if err != nil {
		return err
	}
	defer func() { _ = p.Release() }()
	if r, err = s.session(id); err != nil || r.ended() {
		return err
	}
	if err := p.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

type sessionsJSON struct {
	Version  int           `json:"version"`
	Sessions []sessionJSON `json:"sessions"`
}

type sessionJSON struct {
	ID        string    `json:"id"`
	Root      string    `json:"root"`
	Name      string    `json:"name"`
	Args      []string  `json:"args"`
	StartedAt time.Time `json:"startedAt"`
	Attached  bool      `json:"attached"`
	ExitCode  *int      `json:"exitCode"` // null while it runs, -1 if unknown
}

func (s *store) sessions(ctx context.Context, stderr io.Writer) (sessionsJSON, error) {
	recs, err := s.list()
	if err != nil {
		if recs == nil {
			return sessionsJSON{}, err
		}
		// One bad record must not hide the sessions that run.
		fmt.Fprintf(stderr, "agent-sandbox: %v\n", err)
	}
	bin, _ := findTmux(ctx)
	doc := sessionsJSON{Version: protocolVersion, Sessions: make([]sessionJSON, len(recs))}
	var wg sync.WaitGroup
	for i, r := range recs {
		doc.Sessions[i] = sessionJSON{ID: r.ID, Root: r.Root, Name: r.Name, Args: r.Args, StartedAt: r.StartedAt, ExitCode: r.ExitCode}
		switch {
		case r.ended():
		case !r.Tmux:
			doc.Sessions[i].Attached = true
		case bin != "":
			wg.Go(func() { doc.Sessions[i].Attached = s.attached(ctx, bin, r.ID) })
		}
	}
	wg.Wait()
	return doc, nil
}

type dirsJSON struct {
	Version   int      `json:"version"`
	Dir       string   `json:"dir"`
	Parent    *string  `json:"parent"`
	Dirs      []string `json:"dirs"`
	Truncated bool     `json:"truncated"`
}

// listDirs lists the directories in dir and the links to directories. Names
// that are not UTF-8 are left out: no request could name them.
func listDirs(dir string) (dirsJSON, error) {
	dir = filepath.Clean(dir)
	doc := dirsJSON{Version: protocolVersion, Dir: dir, Dirs: []string{}}
	if parent := filepath.Dir(dir); parent != dir {
		doc.Parent = &parent
	}
	f, err := os.Open(dir)
	if err != nil {
		return dirsJSON{}, err
	}
	defer func() { _ = f.Close() }()
	entries, err := f.ReadDir(maxEntries)
	if err != nil && !errors.Is(err, io.EOF) {
		return dirsJSON{}, err
	}
	doc.Truncated = len(entries) == maxEntries
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, e := range entries {
		isDir := e.IsDir()
		if e.Type()&fs.ModeSymlink != 0 {
			fi, err := os.Stat(filepath.Join(dir, e.Name()))
			isDir = err == nil && fi.IsDir()
		}
		if !isDir || strings.ToValidUTF8(e.Name(), "") != e.Name() {
			continue
		}
		if len(doc.Dirs) == maxDirs {
			doc.Truncated = true
			break
		}
		doc.Dirs = append(doc.Dirs, e.Name())
	}
	return doc, nil
}

type checkJSON struct {
	Version int `json:"version"`
	// Tmux is null without a usable tmux.
	Tmux         *string `json:"tmux"`
	UserServices bool    `json:"userServices"`
	Lingering    *bool   `json:"lingering"`
}

// check reports what sessions that outlive the connection need.
func check(ctx context.Context) checkJSON {
	doc := checkJSON{Version: protocolVersion}
	if runtime.GOOS != "linux" {
		return doc // no sessions there yet
	}
	if _, v := findTmux(ctx); v != "" {
		doc.Tmux = &v
	}
	// The real thing: a manager that cannot start units is of no use.
	_, err := output(ctx, "systemd-run", "--user", "--scope", "--quiet", "--collect", "--", "true")
	doc.UserServices = err == nil
	out, err := output(ctx, "loginctl", "show-user", strconv.Itoa(os.Getuid()), "--property=Linger", "--value")
	if v := strings.TrimSpace(string(out)); err == nil && (v == "yes" || v == "no") {
		lingering := v == "yes"
		doc.Lingering = &lingering
	}
	return doc
}
