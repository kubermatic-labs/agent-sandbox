// Package hosttest stands in for a remote host in tests: for the
// `agent-sandbox _remote` there, for ssh, and, with a real sshd, for the
// network between them.
package hosttest

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	modeEnv = "ASB_FAKE"
	dirEnv  = "ASB_FAKE_DIR"
)

// Main runs the tests, or one of the fakes if the test binary was started as
// one. Packages that use this one call it in TestMain.
func Main(m *testing.M) {
	h := Host{Dir: os.Getenv(dirEnv)}
	switch os.Getenv(modeEnv) {
	case "remote":
		os.Exit(h.remote(os.Args[1:]))
	case "session":
		os.Exit(h.hold(os.Args[1]))
	case "ssh":
		os.Exit(h.ssh(os.Args[1:]))
	}
	os.Exit(m.Run())
}

// Host is a fake remote host. Its files say how it behaves:
//
//	status.json, check.json, version.json   replace an answer
//	old        the CLI knows no _remote
//	slow       `status` waits for a process that takes that many seconds
//	steps      a changing command takes 20 steps of half a second
//	fail       `status` fails with this message
//	net        what ssh meets: refused, denied, unknown, changed or hang
type Host struct {
	Dir string
}

// NewHost returns a host whose login shell finds the fake CLI.
func NewHost(t *testing.T) Host {
	t.Helper()
	h := Host{Dir: t.TempDir()}
	h.program(t, filepath.Join(h.Dir, "bin", "agent-sandbox"), "remote")
	h.Set(t, "home/.profile", "echo welcome\nPATH=\""+h.Dir+"/bin:$PATH\"\n")
	return h
}

func (h Host) program(t *testing.T, path, mode string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\n%s=%s %s='%s' exec '%s' \"$@\"\n", modeEnv, mode, dirEnv, h.Dir, exe)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// Set writes one of the host's files.
func (h Host) Set(t *testing.T, name, content string) {
	t.Helper()
	p := filepath.Join(h.Dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Unset removes one of the host's files.
func (h Host) Unset(t *testing.T, name string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(h.Dir, name)); err != nil {
		t.Fatal(err)
	}
}

func (h Host) read(name string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(h.Dir, name))
	return strings.TrimSpace(string(b)), err == nil
}

func (h Host) log(format string, args ...any) {
	f, err := os.OpenFile(filepath.Join(h.Dir, "log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		_, _ = fmt.Fprintf(f, format+"\n", args...)
		_ = f.Close()
	}
}

// Log returns what the host was asked to do, one line each.
func (h Host) Log() []string {
	s, _ := h.read("log")
	return strings.Split(s, "\n")
}

// Eventually waits up to five seconds for something on the host.
func Eventually(ok func() bool) bool {
	for range 100 {
		if ok() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return ok()
}

type request struct {
	Version int      `json:"version"`
	Marker  string   `json:"marker"`
	Op      string   `json:"op"`
	Dir     string   `json:"dir"`
	Args    []string `json:"args"`
	ID      string   `json:"id"`
}

var (
	markerRE  = regexp.MustCompile(`^[A-Za-z0-9]{16,64}$`)
	sessionRE = regexp.MustCompile(`^[a-z0-9]{8,32}$`)
	// allowed are the commands of each op, their arguments joined with NUL.
	allowed = map[string]*regexp.Regexp{
		"run": commands(`version --json`, `status --all --json`, `status --json`, `stop -n NAME`, `logs -n NAME --tail [0-9]+`,
			`worktree list --json`, `worktree rm NAME( --force)?( --delete-branch)?`, `trust --json`, `profiles --json`,
			`logout NAME`, `prune [a-z -]*(--dry-run --json|--yes --expect-plan [A-Za-z0-9-]+)`),
		"task":  commands(`build`, `init`, `trust`, `login NAME( --preset [a-z]+)?`),
		"start": commands(`-n NAME( --git [a-z]+)?( --profile NAME)?( -- [a-z]+)?`),
	}
)

func commands(all ...string) *regexp.Regexp {
	return regexp.MustCompile("^(" + strings.NewReplacer(" ", "\x00", "NAME", `[a-z0-9][a-z0-9-]{0,30}`, "[a-z -]", "[a-z\x00-]").Replace(strings.Join(all, "|")) + ")$")
}

// remote is `agent-sandbox` on the host.
func (h Host) remote(args []string) int {
	fail := func(code int, format string, a ...any) int {
		_, _ = fmt.Fprintf(os.Stderr, format+"\n", a...)
		return code
	}
	if _, old := h.read("old"); old || len(args) != 2 || args[0] != "_remote" {
		return fail(1, "Error: unknown command %q for \"agent-sandbox\"", args[0])
	}
	b, err := base64.RawURLEncoding.DecodeString(args[1])
	if err != nil {
		return fail(2, "%v", err)
	}
	var q request
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&q); err != nil || q.Version != 1 || !markerRE.MatchString(q.Marker) || q.Dir != "" && !filepath.IsAbs(q.Dir) {
		return fail(2, "bad request %s: %v", b, err)
	}
	fmt.Println(q.Marker)
	h.log("%s %q %q %s", q.Op, q.Dir, q.Args, q.ID)
	if q.Dir == "" {
		q.Dir = os.Getenv("HOME")
	}
	if err := os.Chdir(q.Dir); err != nil {
		return fail(1, "%v", err)
	}
	if re := allowed[q.Op]; re == nil && len(q.Args) > 0 || re != nil && !re.MatchString(strings.Join(q.Args, "\x00")) {
		return fail(2, "refused: %s %q", q.Op, q.Args)
	}
	answer := func(name, text string) int {
		if s, ok := h.read(name); ok {
			text = s
		}
		fmt.Println(text)
		return 0
	}
	switch q.Op {
	case "run":
		return h.run(q, answer, fail)
	case "task":
		fmt.Printf("task %s in %s, %s\n", strings.Join(q.Args, " "), q.Dir, os.Getenv("TERM"))
		return 0
	case "check":
		return answer("check.json", `{"version":1,"tmux":"3.6","userServices":true,"lingering":true}`)
	case "dirs":
		return dirs(q.Dir)
	case "sessions":
		return h.sessions()
	}
	if !sessionRE.MatchString(q.ID) {
		return fail(2, "bad session %q", q.ID)
	}
	dir := filepath.Join(h.Dir, "sessions", q.ID)
	switch q.Op {
	case "start":
		if s, ok := h.read("check.json"); ok && strings.Contains(s, `"tmux":null`) {
			fmt.Println("session without tmux")
			_, _ = io.Copy(io.Discard, os.Stdin)
			return 0
		}
		if err := h.start(q, dir); err != nil {
			return fail(1, "%v", err)
		}
		return attach(dir)
	case "attach":
		if _, err := os.Stat(dir); err != nil {
			return fail(1, "no session %s", q.ID)
		}
		return attach(dir)
	case "end":
		pid, _ := os.ReadFile(filepath.Join(dir, "pid"))
		n, err := strconv.Atoi(string(pid))
		if err != nil {
			return fail(1, "no session %s", q.ID)
		}
		_ = syscall.Kill(n, syscall.SIGTERM)
		return 0
	case "forget":
		_ = os.RemoveAll(dir)
		return 0
	}
	return fail(2, "unknown op %q", q.Op)
}

func (h Host) run(q request, answer func(name, text string) int, fail func(int, string, ...any) int) int {
	// As the real one, it ends a command when its input ends: a query at once,
	// with what it started, and a change after the step under way.
	ended := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, os.Stdin); close(ended) }()
	switch strings.Join(q.Args, " ") {
	case "version --json":
		return answer("version.json", `{"version":1,"cliVersion":"v1.2.3"}`)
	case "status --all --json":
		if s, ok := h.read("slow"); ok {
			engine := exec.Command("sleep", s) // a hanging podman
			if err := engine.Start(); err != nil {
				return fail(1, "%v", err)
			}
			h.log("engine %d", engine.Process.Pid)
			done := make(chan struct{})
			go func() { _ = engine.Wait(); close(done) }()
			select {
			case <-done:
			case <-ended:
				_ = engine.Process.Kill()
				<-done
				h.log("query ended")
				return 143
			}
		}
		if s, ok := h.read("fail"); ok {
			return fail(1, "%s", s)
		}
		return answer("status.json", `{"version":1,"sandboxes":[],"findings":[]}`)
	case "status --json":
		b, _ := json.Marshal(map[string]any{"version": 1, "projectRoot": q.Dir, "sandboxes": []any{}, "findings": []any{}})
		fmt.Println(string(b))
		return 0
	case "trust --json":
		return answer("trust.json", `{"version":1,"state":"absent"}`)
	case "worktree list --json":
		return answer("worktrees.json", `{"version":1,"worktrees":[]}`)
	case "profiles --json":
		return answer("profiles.json", `{"version":1,"profiles":[]}`)
	}
	if q.Args[0] == "prune" && slices.Contains(q.Args, "--dry-run") {
		return answer("prune.json", `{"version":1,"planId":"PLAN","remove":[],"keep":[],"unknownProjects":[]}`)
	}
	if q.Args[0] == "logs" {
		return answer("logs", "a log")
	}
	if _, ok := h.read("steps"); ok {
		for i := range 20 {
			h.log("step %d", i)
			time.Sleep(500 * time.Millisecond)
			h.log("did %d", i)
			select {
			case <-ended:
				h.log("change ended")
				return 143
			default:
			}
		}
	}
	return 0
}

func dirs(dir string) int {
	names := []string{}
	entries, err := os.ReadDir(".")
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return 1
	}
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	out := map[string]any{"version": 1, "dir": dir, "parent": filepath.Dir(dir), "dirs": names, "truncated": false}
	if dir == "/" {
		out["parent"] = nil
	}
	b, _ := json.Marshal(out)
	fmt.Println(string(b))
	return 0
}

type session struct {
	ID        string    `json:"id"`
	Root      string    `json:"root"`
	Name      string    `json:"name"`
	Args      []string  `json:"args"`
	StartedAt time.Time `json:"startedAt"`
	Attached  bool      `json:"attached"`
	ExitCode  *int      `json:"exitCode"`
}

// start runs a session that outlives this process, as tmux would.
func (h Host) start(q request, dir string) error {
	if len(q.Args) < 2 || q.Args[0] != "-n" {
		return fmt.Errorf("bad session arguments %q", q.Args)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(session{ID: q.ID, Root: q.Dir, Name: q.Args[1], Args: q.Args, StartedAt: time.Now()})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "session.json"), b, 0o644); err != nil {
		return err
	}
	out, err := os.Create(filepath.Join(dir, "out"))
	if err != nil {
		return err
	}
	cmd := exec.Command(os.Args[0], q.ID)
	cmd.Env = append(os.Environ(), modeEnv+"=session")
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o644)
}

// hold is the session: it counts until it gets SIGTERM, then scans.
func (h Host) hold(id string) int {
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	for i := 1; i < 1200; i++ {
		fmt.Printf("tick %d\n", i)
		select {
		case <-term:
			fmt.Println("scanned")
			_ = os.WriteFile(filepath.Join(h.Dir, "sessions", id, "code"), []byte("143"), 0o644)
			return 143
		case <-time.After(100 * time.Millisecond):
		}
	}
	return 1
}

// attach shows a session's output until it ends.
func attach(dir string) int {
	f, err := os.Open(filepath.Join(dir, "out"))
	if err != nil {
		return 1
	}
	for {
		_, _ = io.Copy(os.Stdout, f)
		if b, err := os.ReadFile(filepath.Join(dir, "code")); err == nil {
			_, _ = io.Copy(os.Stdout, f)
			code, _ := strconv.Atoi(string(b))
			return code
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (h Host) sessions() int {
	if s, ok := h.read("sessions.json"); ok {
		fmt.Println(s)
		return 0
	}
	all := []session{}
	entries, _ := os.ReadDir(filepath.Join(h.Dir, "sessions"))
	for _, e := range entries {
		var s session
		dir := filepath.Join(h.Dir, "sessions", e.Name())
		b, err := os.ReadFile(filepath.Join(dir, "session.json"))
		if errors.Join(err, json.Unmarshal(b, &s)) != nil {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(dir, "code")); err == nil {
			n, _ := strconv.Atoi(string(b))
			s.ExitCode = &n
		}
		all = append(all, s)
	}
	b, _ := json.Marshal(map[string]any{"version": 1, "sessions": all})
	fmt.Println(string(b))
	return 0
}
