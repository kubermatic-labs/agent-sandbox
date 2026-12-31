//go:build integration

package test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"k8c.io/agent-sandbox/desktop/internal/backend"
	"k8c.io/agent-sandbox/desktop/internal/cli"
	"k8c.io/agent-sandbox/desktop/internal/host"
)

// vm is the machine that vm/vm.sh started, and the app that uses it. The app
// logs in as dev; root looks from outside, without a login of dev.
type vm struct {
	t       *testing.T
	dir     string        // of vm.sh
	timeout time.Duration // of one step
	secrets []string      // must not get into a log
	app     *backend.App
	window  *window
	host    string // its ID in the app
}

// newVM returns the VM as the app's only host, with the name it has in
// vm.sh's ssh_config.
func newVM(t *testing.T, name string) *vm {
	t.Helper()
	dir := os.Getenv("ASB_VM")
	if dir == "" {
		if os.Getenv("ASB_REQUIRE_VM") != "" {
			t.Fatal("ASB_VM does not name the directory of a VM")
		}
		t.Skip("no VM: ASB_VM is not set, see vm/vm.sh")
	}
	v := &vm{t: t, dir: dir, timeout: 5 * time.Minute, window: &window{tabs: map[string]*tab{}}}
	if s := os.Getenv("ASB_VM_TIMEOUT"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		v.timeout = time.Duration(n) * time.Second
	}
	v.secrets = strings.Fields(v.read("secrets"))

	// The app reads the environment of a login shell, whose home is the
	// test's. ssh would still use the user's own config, so -F names another.
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{
		"bin/ssh":  "#!/bin/sh\nexec " + ssh + " -F '" + v.path("ssh_config") + "' \"$@\"\n",
		".profile": "export PATH='" + bin + "':/usr/bin:/bin\n",
	} {
		if err := os.WriteFile(filepath.Join(home, file), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("AGENT_SANDBOX_CONFIG_DIR", filepath.Join(home, "config"))
	env, err := host.LoginEnv(t.Context(), "/bin/sh", home)
	if err != nil || !strings.HasPrefix(host.Lookup(env, "PATH"), bin+":") {
		t.Fatalf("the app would not use the test's ssh: %v", err)
	}

	v.wait("the VM", func() bool { return v.bootID() != "" }) // the last test may have restarted it

	v.app = backend.New(v.window)
	v.window.app = v.app
	if _, err := v.app.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if v.host, err = v.app.AddHost(host.Target{Name: name}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := v.app.ServiceShutdown(); err != nil {
			t.Error(err)
		}
	})
	return v
}

func (v *vm) path(name string) string { return filepath.Join(v.dir, name) }

func (v *vm) read(name string) string {
	v.t.Helper()
	b, err := os.ReadFile(v.path(name))
	if err != nil {
		v.t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// secret makes a value that vm.sh keeps out of the logs.
func (v *vm) secret(name string) string {
	v.t.Helper()
	s := fmt.Sprintf("%s-%x", name, time.Now().UnixNano())
	f, err := os.OpenFile(v.path("secrets"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		v.t.Fatal(err)
	}
	if _, err := fmt.Fprintln(f, s); err != nil {
		v.t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		v.t.Fatal(err)
	}
	v.secrets = append(v.secrets, s)
	return s
}

func (v *vm) redact(s string) string {
	for _, secret := range v.secrets {
		s = strings.ReplaceAll(s, secret, "[secret]")
	}
	return s
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// run runs a script in the VM, outside of the app.
func (v *vm) run(user, stdin, script string) (string, error) {
	command := "exec bash -c " + quote(script)
	if user == "admin" {
		command = "exec sudo bash -c " + quote(script)
	}
	ctx, cancel := context.WithTimeout(context.Background(), v.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-F", v.path("ssh_config"), "-o", "ConnectTimeout=10", user, command)
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("%w: %s", err, v.redact(stderr.String()))
	}
	return strings.TrimSpace(string(out)), err
}

func (v *vm) root(script string) string {
	v.t.Helper()
	out, err := v.run("admin", "", script)
	if err != nil {
		v.t.Fatalf("%s: %v", script, err)
	}
	return out
}

// dev adds a short login to those of the app.
func (v *vm) dev(stdin, script string) string {
	v.t.Helper()
	out, err := v.run("vm", stdin, script)
	if err != nil {
		v.t.Fatalf("%s: %v", script, err)
	}
	return out
}

func (v *vm) wait(what string, ok func() bool) {
	v.t.Helper()
	for end := time.Now().Add(v.timeout); !ok(); time.Sleep(time.Second) {
		if time.Now().After(end) {
			v.t.Fatalf("not within %s: %s", v.timeout, what)
		}
	}
}

func (v *vm) lingering(on bool) {
	v.t.Helper()
	v.root("loginctl " + map[bool]string{true: "enable", false: "disable"}[on] + "-linger dev")
}

// qmp sends a command to QEMU.
func (v *vm) qmp(command string, args map[string]any) {
	v.t.Helper()
	c, err := net.Dial("unix", v.path("qmp.sock"))
	if err != nil {
		v.t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if err := c.SetDeadline(time.Now().Add(v.timeout)); err != nil {
		v.t.Fatal(err)
	}
	in := bufio.NewReader(c)
	if _, err := in.ReadBytes('\n'); err != nil { // the greeting
		v.t.Fatal(err)
	}
	for _, m := range []map[string]any{{"execute": "qmp_capabilities"}, {"execute": command, "arguments": args}} {
		if err := json.NewEncoder(c).Encode(m); err != nil {
			v.t.Fatal(err)
		}
		for {
			line, err := in.ReadBytes('\n')
			if err != nil {
				v.t.Fatal(err)
			}
			if bytes.Contains(line, []byte(`"error"`)) {
				v.t.Fatalf("%s: %s", command, line)
			}
			if bytes.Contains(line, []byte(`"return"`)) { // and not an event
				break
			}
		}
	}
}

// network plugs the VM's network cable in or out.
func (v *vm) network(on bool) {
	v.t.Helper()
	v.qmp("set_link", map[string]any{"name": "nic", "up": on})
}

func (v *vm) bootID() string {
	out, err := v.run("admin", "", "cat /proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return out
}

// connect connects the app, which must not have to ask anything.
func (v *vm) connect() {
	v.t.Helper()
	v.wait("a connection", func() bool {
		err := v.app.ConnectHost(context.Background(), v.host)
		if kind := kindOf(err); err != nil && kind != host.Disconnected {
			v.t.Fatalf("%q: %v", kind, err)
		}
		return err == nil
	})
}

func kindOf(err error) host.Kind {
	var e *backend.HostError
	if errors.As(err, &e) {
		return e.Kind
	}
	return host.KindOf(err)
}

// status asks again if the VM did not answer in time, as the app's window does.
func (v *vm) status() (s backend.HostStatus) {
	v.t.Helper()
	v.wait("the status", func() bool {
		var err error
		s, err = v.app.Status(context.Background(), v.host)
		if err != nil && kindOf(err) != host.Disconnected {
			v.t.Fatal(err)
		}
		if err != nil {
			v.t.Log(err)
		}
		return err == nil
	})
	return s
}

// session returns a session as the app lists it, or nil.
func (v *vm) session(id string) *host.Session {
	v.t.Helper()
	for _, s := range v.status().Sessions {
		if s.ID == id {
			return &s
		}
	}
	return nil
}

// project makes a project in the VM and connects the app. At the end, nothing
// of it may be left.
func (v *vm) project() string {
	v.t.Helper()
	root := fmt.Sprintf("/home/dev/it's project %d", time.Now().UnixNano())
	v.root("cd / && runuser -u dev -- git init -q " + quote(root))
	v.connect()
	v.t.Cleanup(func() {
		v.network(true)
		v.connect()
		v.clean(root)
		v.root("rm -rf " + quote(root))
	})
	return root
}

func (v *vm) clean(root string) {
	v.t.Helper()
	ctx := context.Background()
	for _, s := range v.status().Sessions {
		if s.ExitCode == nil {
			v.end(s.ID)
		}
		if err := v.app.ForgetSession(ctx, v.host, s.ID); err != nil {
			v.t.Error(err)
		}
	}
	for _, s := range v.status().Sandboxes {
		if s.State == "running" {
			if err := v.app.StopSandbox(ctx, v.host, s.ProjectRoot, s.Name); err != nil {
				v.t.Error(err)
			}
		}
	}
	o := cli.PruneOptions{Scope: "project", Root: root, Containers: true, Volumes: true, Images: true, State: true}
	plan, err := v.app.PlanPrune(ctx, v.host, o)
	if err != nil {
		v.t.Fatal(err)
	}
	if err := v.app.Prune(ctx, v.host, o, plan.ID); err != nil {
		v.t.Fatal(err)
	}
	if s := v.status(); len(s.Sessions) != 0 || len(s.Sandboxes) != 0 {
		v.t.Errorf("still listed: %+v", s)
	}
	left := v.dev("", `podman ps -aq; podman volume ls -q
		find ~/.local/share/agent-sandbox/remote $XDG_RUNTIME_DIR/agent-sandbox/remote ! -type d ! -name records.lock`)
	left += v.root(`pgrep -u dev -a 'tmux|conmon|agent-sandbox|pasta' || true`)
	if left != "" {
		v.t.Errorf("left behind:\n%s", left)
	}
}

// end ends a session and waits until its record says so.
func (v *vm) end(id string) {
	v.t.Helper()
	if err := v.app.EndSession(context.Background(), v.host, id); err != nil {
		v.t.Fatal(err)
	}
	v.wait("the end of session "+id, func() bool { return v.session(id).ExitCode != nil })
}

// start starts a session in a new tab.
func (v *vm) start(root, agent, profile string) (*tab, string) {
	v.t.Helper()
	id := fmt.Sprintf("vm%d", time.Now().UnixNano())
	return v.open(cli.Task{Kind: "session", Root: root, Name: "app", Session: id, Agent: agent, Profile: profile}), id
}

func (v *vm) open(task cli.Task) *tab {
	v.t.Helper()
	id, err := v.app.OpenTask(context.Background(), v.host, task, 90, 30)
	if err != nil {
		v.t.Fatal(err)
	}
	return v.window.tab(id)
}

func (v *vm) write(b *tab, text string) {
	v.t.Helper()
	if err := v.app.WriteTerminal(b.id, text); err != nil {
		v.t.Fatal(err)
	}
}

func (v *vm) waitFor(b *tab, text string) {
	v.t.Helper()
	for end := time.Now().Add(v.timeout); ; time.Sleep(50 * time.Millisecond) {
		out, exit := b.state()
		if strings.Contains(out, text) {
			return
		}
		if exit != nil || time.Now().After(end) {
			v.t.Fatalf("no %q in:\n%s", text, v.redact(out))
		}
	}
}

func (v *vm) exit(b *tab) int {
	v.t.Helper()
	var code *int
	v.wait("the end of the terminal", func() bool { _, code = b.state(); return code != nil })
	return *code
}

// window is what the app shows.
type window struct {
	app  *backend.App
	mu   sync.Mutex
	tabs map[string]*tab
}

type tab struct {
	id   string
	mu   sync.Mutex
	out  bytes.Buffer
	code *int
}

func (b *tab) state() (string, *int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.out.String(), b.code
}

func (w *window) tab(id string) *tab {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.tabs[id] == nil {
		w.tabs[id] = &tab{id: id}
	}
	return w.tabs[id]
}

// Emit shows output and the end of a terminal.
func (w *window) Emit(_ string, data any) {
	switch d := data.(type) {
	case backend.OutputData:
		text, _ := base64.StdEncoding.DecodeString(d.Data)
		b := w.tab(d.ID)
		b.mu.Lock()
		b.out.Write(text)
		b.mu.Unlock()
		_ = w.app.AckTerminal(d.ID, len(text))
	case backend.ExitData:
		b := w.tab(d.ID)
		b.mu.Lock()
		b.code = &d.Code
		b.mu.Unlock()
	}
}

func (w *window) PickFolder(string) (string, error)   { return "", nil }
func (w *window) OpenURL(string) error                { return nil }
func (w *window) SetTray(bool, []backend.TraySandbox) {}
func (w *window) Quit()                               {}
