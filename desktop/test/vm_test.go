//go:build integration

package test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"k8c.io/agent-sandbox/desktop/internal/cli"
	"k8c.io/agent-sandbox/desktop/internal/host"
	"k8c.io/agent-sandbox/desktop/internal/setup"
)

// ticking is typed into a session's shell. The file it writes shows from
// outside whether the sandbox runs, and x that it is still the same shell.
const ticking = "x=$((40+2)); (while :; do date +%s >>ticks; sleep 1; done) & echo sum $x\r"

// ticks are the times in the file, in seconds.
func (v *vm) ticks(root string) (all []int) {
	v.t.Helper()
	for _, s := range strings.Fields(v.root("cat " + quote(root+"/ticks"))) {
		n, err := strconv.Atoi(s)
		if err != nil {
			continue // cut off by a power loss
		}
		all = append(all, n)
	}
	return all
}

func (v *vm) now() int {
	v.t.Helper()
	n, err := strconv.Atoi(v.root("date +%s"))
	if err != nil {
		v.t.Fatal(err)
	}
	return n
}

// checkTicks fails if the sandbox did not run all the time between two moments.
func (v *vm) checkTicks(root string, from, to int) {
	v.t.Helper()
	const pause = 20 // a slow VM is late now and then
	last := from
	for _, n := range append(v.ticks(root), to) {
		if n < from || n > to {
			continue
		}
		if n-last > pause {
			v.t.Errorf("the sandbox did nothing for %d seconds", n-last)
		}
		last = n
	}
}

// ended checks that the app lists a session as ended and returns its exit code.
func (v *vm) ended(id string) int {
	v.t.Helper()
	s := v.session(id)
	if s == nil || s.ExitCode == nil {
		v.t.Fatalf("the session is not listed as ended: %+v", s)
	}
	return *s.ExitCode
}

// startsAgain checks that the project's sandbox still works.
func (v *vm) startsAgain(root string) {
	v.t.Helper()
	b, id := v.start(root, "", "")
	v.write(b, "echo new $((50+5))\r")
	v.waitFor(b, "new 55")
	v.end(id)
	v.exit(b)
}

// TestVMNetworkCut unplugs the network while a session runs.
func TestVMNetworkCut(t *testing.T) {
	ctx := context.Background()
	v := newVM(t, "vm")
	if b, err := os.ReadFile("/proc/sys/kernel/random/boot_id"); err == nil && strings.TrimSpace(string(b)) == v.bootID() {
		t.Fatal("the host is this machine")
	}
	v.lingering(true)
	root := v.project()
	checks, err := v.app.SetupChecks(ctx, v.host)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range checks {
		// The first session builds the image.
		if c.State != setup.OK && (c.ID != "image" || c.State == setup.Failed) {
			t.Errorf("%+v", c)
		}
	}

	b, id := v.start(root, "", "")
	v.write(b, ticking)
	v.waitFor(b, "sum 42")
	v.waitFor(b, "\n") // and the loop runs
	from := v.now()

	v.network(false)
	cut := time.Now()
	if code := v.exit(b); code != 255 {
		t.Errorf("without a network: exit %d", code)
	}
	t.Logf("the app noticed after %s", time.Since(cut).Round(time.Second))
	if _, err := v.app.Status(ctx, v.host); kindOf(err) != host.Disconnected {
		t.Errorf("without a network: %v", err)
	}
	v.network(true)
	v.connect()

	if s := v.session(id); s == nil || s.Root != root || s.ExitCode != nil {
		t.Fatalf("%+v", s)
	}
	b = v.open(cli.Task{Kind: "attach", Session: id})
	v.write(b, "echo still $x\r")
	v.waitFor(b, "still 42")
	v.checkTicks(root, from, v.now())

	v.end(id)
	v.exit(b)
	if code := v.ended(id); code < 0 {
		t.Errorf("exit code %d after a regular end", code)
	}
}

// TestVMPassword logs in through PAM, in the app's terminal.
func TestVMPassword(t *testing.T) {
	ctx := context.Background()
	v := newVM(t, "vm-password")
	if err := os.Remove(v.path("known_hosts_password")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	password := v.read("password")
	logins := func() string {
		return v.root(`journalctl -q -b -o cat | grep -c '^Accepted password for dev ' || true`)
	}
	before, err := strconv.Atoi(logins())
	if err != nil {
		t.Fatal(err)
	}
	if err := v.app.ConnectHost(ctx, v.host); kindOf(err) != host.Login {
		t.Fatalf("before the login: %v", err)
	}

	fingerprint := strings.Fields(v.root("ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub"))[1]
	b := v.open(cli.Task{Kind: "connect"})
	v.waitFor(b, "continue connecting")
	v.waitFor(b, fingerprint)
	v.write(b, "yes\r")
	v.waitFor(b, "password: ")
	v.write(b, "wrong\r")
	v.waitFor(b, "try again")
	v.write(b, password+"\r")
	if code := v.exit(b); code != 0 {
		out, _ := b.state()
		t.Fatalf("exit %d:\n%s", code, v.redact(out))
	}
	if out, _ := b.state(); strings.Contains(out, password) {
		t.Error("the terminal shows the password")
	}

	root := v.project() // connects, which fails if ssh had to ask
	for range 3 {
		v.status()
	}
	if d, err := v.app.Folders(ctx, v.host, ""); err != nil || d.Dir != "/home/dev" {
		t.Errorf("%+v, %v", d, err)
	}
	v.startsAgain(root)
	if got := logins(); got != strconv.Itoa(before+1) {
		t.Errorf("%d password logins before and %s after", before, got)
	}
	v.clean(root)

	// The app does not keep the password.
	if err := v.app.DisconnectHost(ctx, v.host); err != nil {
		t.Fatal(err)
	}
	if err := v.app.ConnectHost(ctx, v.host); kindOf(err) != host.Login {
		t.Errorf("after disconnecting: %v", err)
	}
	b = v.open(cli.Task{Kind: "connect"}) // for the cleanup
	v.waitFor(b, "password: ")
	v.write(b, password+"\r")
	if code := v.exit(b); code != 0 {
		t.Errorf("second login: exit %d", code)
	}
}

// userState is what logind says about dev: active, lingering or closing, or ""
// if it has stopped everything of dev.
func (v *vm) userState() string {
	v.t.Helper()
	return v.root("loginctl show-user dev --property=State --value 2>/dev/null || true")
}

// loggedOut waits until all logins of dev have ended. Now and then systemd-logind
// keeps a session whose processes and scope are gone, and the user with it. That
// is a race in logind, so it is started again to notice.
func (v *vm) loggedOut() {
	v.t.Helper()
	v.wait("the end of the logins", func() bool { return v.root("pgrep -u dev sshd-session || true") == "" })
	time.Sleep(2 * time.Second)
	kept := v.root(`for s in $(loginctl list-sessions --no-legend | awk '$3 == "dev" {print $1}'); do
		[ "$(loginctl show-session $s --property=Class --value)" != user ] || loginctl show-session $s --property=Id --property=State --property=Scope
	done`)
	if kept != "" {
		v.t.Logf("logind keeps a session that has ended:\n%s", kept)
		v.root("systemctl restart systemd-logind")
	}
}

// TestVMLogout ends all of the user's logins while a session runs.
func TestVMLogout(t *testing.T) {
	ctx := context.Background()
	for _, lingering := range []bool{true, false} {
		t.Run(fmt.Sprintf("lingering=%t", lingering), func(t *testing.T) {
			v := newVM(t, "vm")
			v.lingering(lingering)
			root := v.project()
			can, err := v.app.HostCapabilities(ctx, v.host)
			if err != nil || can.Tmux == nil || !can.UserServices || can.Lingering == nil || *can.Lingering != lingering {
				t.Fatalf("%+v, %v", can, err)
			}
			b, id := v.start(root, "", "")
			v.write(b, ticking)
			v.waitFor(b, "sum 42")
			from := v.now()
			if err := v.app.DisconnectHost(ctx, v.host); err != nil {
				t.Fatal(err)
			}
			v.exit(b)
			logout := time.Now()
			v.loggedOut()

			if !lingering {
				// logind waits 10 seconds, then stops the user's service manager.
				v.wait("the end of the user's processes", func() bool { return v.userState() == "" })
				t.Logf("logind had stopped everything after %s", time.Since(logout).Round(time.Second))
				if left := v.root("pgrep -u dev -a || true"); left != "" {
					t.Errorf("left behind:\n%s", left)
				}
				v.connect()
				t.Logf("the session ended with exit code %d", v.ended(id))
				v.startsAgain(root)
				return
			}
			v.wait("the logout", func() bool { return v.userState() == "lingering" })
			time.Sleep(time.Minute)
			if state := v.userState(); state != "lingering" {
				t.Errorf("the user is %q a minute after the logout", state)
			}
			v.checkTicks(root, from, v.now())
			v.connect()
			if s := v.session(id); s == nil || s.ExitCode != nil {
				t.Fatalf("%+v", s)
			}
			b = v.open(cli.Task{Kind: "attach", Session: id})
			v.write(b, "echo still $x\r")
			v.waitFor(b, "still 42")
		})
	}
}

// TestVMRestart restarts the VM while a session runs, once in order and once
// as if the power had failed.
func TestVMRestart(t *testing.T) {
	for name, restart := range map[string]func(*vm){
		"reboot": func(v *vm) { _, _ = v.run("admin", "", "systemctl reboot") }, // which ends the login
		"power loss": func(v *vm) {
			v.root("sync") // the new project would be lost, too
			v.qmp("system_reset", map[string]any{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			v := newVM(t, "vm")
			v.lingering(true)
			root := v.project()
			b, id := v.start(root, "", "")
			v.write(b, ticking)
			v.waitFor(b, "sum 42")
			boot := v.bootID()
			restart(v)
			if code := v.exit(b); code != 255 {
				t.Errorf("after the restart: exit %d", code)
			}
			v.wait("the restart", func() bool { id := v.bootID(); return id != "" && id != boot })
			v.connect()

			code := v.ended(id)
			t.Logf("the session ended with exit code %d", code)
			if name == "power loss" && code != -1 {
				t.Errorf("exit code %d after a power loss, want -1", code)
			}
			b = v.open(cli.Task{Kind: "attach", Session: id})
			if got := v.exit(b); got == 0 && code != 0 {
				t.Errorf("showing the ended session: exit %d", got)
			}
			if out, _ := b.state(); code == -1 && !strings.Contains(out, "ended without an exit code") {
				t.Errorf("showing the ended session:\n%s", out)
			}
			v.startsAgain(root)
		})
	}
}

// leaks looks for a value in the VM and returns the places that have it. It
// reads the value from stdin, so it does not find itself.
const leaks = `read -r value; uid=$(id -u dev); cd /
	has() { grep -qaF -f <(printf %s "$value"); }
	dev() { runuser -u dev -- env XDG_RUNTIME_DIR=/run/user/$uid podman "$@"; }
	cat /proc/[0-9]*/environ 2>/dev/null | has && echo environment
	cat /proc/[0-9]*/cmdline 2>/dev/null | has && echo arguments
	journalctl -q | has && echo journal
	for c in $(dev ps -aq); do
		dev inspect $c | has && echo "container config"
		dev logs $c 2>&1 | has && echo "container log"
	done
	grep -rlaF -D skip -f <(printf %s "$value") /home/dev /run/user/$uid /var/log /tmp 2>/dev/null
	true`

// TestVMAgent runs a stand-in for an agent with a credential from the VM's own
// keychain.
func TestVMAgent(t *testing.T) {
	ctx := context.Background()
	v := newVM(t, "vm")
	v.lingering(true)
	root := v.project()
	v.dev(v.secret("keyring"), "gnome-keyring-daemon --unlock --components=secrets --daemonize >/dev/null 2>&1")
	t.Cleanup(func() {
		v.root("pkill -u dev gnome-keyring; rm -rf /home/dev/.local/share/keyrings")
	})
	token := v.secret("token")
	find := func() []string {
		t.Helper()
		out, err := v.run("admin", token+"\n", leaks)
		if err != nil {
			t.Fatal(err)
		}
		return strings.FieldsFunc(out, func(r rune) bool { return r == '\n' })
	}

	b := v.open(cli.Task{Kind: "login", Profile: "claude", Preset: "claude"})
	v.waitFor(b, "CLAUDE_CODE_OAUTH_TOKEN (")
	v.write(b, token+"\r")
	v.waitFor(b, "ANTHROPIC_API_KEY (")
	v.write(b, "\r")
	v.waitFor(b, "Additional variable name")
	v.write(b, "\r")
	if code := v.exit(b); code != 0 {
		out, _ := b.state()
		t.Fatalf("exit %d:\n%s", code, v.redact(out))
	}
	if out, _ := b.state(); strings.Contains(out, token) {
		t.Error("the terminal shows the credential")
	}
	if p, err := v.app.Profiles(ctx, v.host); err != nil || len(p) != 1 || p[0].Name != "claude" || !slices.Equal(p[0].Variables, []string{"CLAUDE_CODE_OAUTH_TOKEN"}) {
		t.Errorf("%+v, %v", p, err)
	}

	sum := fmt.Sprintf("token %x", sha256.Sum256([]byte(token)))
	b, id := v.start(root, "claude", "claude")
	v.waitFor(b, "stand-in agent")
	v.waitFor(b, "ready ✓")
	if out, _ := b.state(); !strings.Contains(out, "38;2;10;200;30m") {
		t.Errorf("no true colour in %q", out)
	}
	v.write(b, "size\r")
	v.waitFor(b, "30 90")
	if err := v.app.ResizeTerminal(b.id, 100, 40); err != nil {
		t.Fatal(err)
	}
	v.wait("the new size", func() bool { // it takes a moment to reach the sandbox
		v.write(b, "size\r")
		time.Sleep(time.Second)
		out, _ := b.state()
		return strings.Contains(out, "40 100")
	})
	v.write(b, "grüße\r")
	v.waitFor(b, "you said: grüße")
	v.write(b, "token\r")
	v.waitFor(b, sum)
	// podman may keep the environment of a session in its database while it runs.
	places := slices.DeleteFunc(find(), func(s string) bool { return strings.Contains(s, "/containers/storage/") })
	if !slices.Equal(places, []string{"environment"}) {
		t.Errorf("while the agent runs, its credential is in %q", places)
	}

	if err := v.app.CloseTask(b.id); err != nil { // only detaches
		t.Fatal(err)
	}
	v.exit(b)
	b = v.open(cli.Task{Kind: "attach", Session: id})
	v.waitFor(b, "stand-in agent") // the screen is drawn again
	v.write(b, "exit\r")
	if code := v.exit(b); code != 7 {
		t.Errorf("exit %d, want the agent's 7", code)
	}
	if code := v.ended(id); code != 7 {
		t.Errorf("exit code %d, want 7", code)
	}
	if places := find(); len(places) != 0 {
		t.Errorf("after the agent has ended, its credential is in %q", places)
	}
	if err := v.app.Logout(ctx, v.host, "claude"); err != nil {
		t.Error(err)
	}
}
