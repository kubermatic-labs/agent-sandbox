//go:build integration && linux

package test

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A signal that ends the wrapper's session, such as a closed terminal's
// SIGHUP, ends the command in the sandbox too, before the post-session scan.
// Other sessions and programs that detached themselves keep running.
func TestSignalEndsSessionInSandbox(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			e := newProject(t, openNetwork)
			tick := func(name string) string { return "while :; do date +%N > " + name + "; sleep 0.05; done" }
			start := func(script string) (*exec.Cmd, *bytes.Buffer, io.Closer) {
				cmd := exec.Command(bin, "--", "sh", "-c", script)
				cmd.Dir, cmd.Env = e.root, e.environ()
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				in, err := cmd.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				return cmd, &stderr, in
			}
			read := func(name string) string {
				b, _ := os.ReadFile(filepath.Join(e.root, name))
				return string(b)
			}
			// writing reports whether name changes; the ticks are 50 ms apart.
			writing := func(name string) bool {
				old := read(name)
				for range 40 {
					time.Sleep(50 * time.Millisecond)
					if now := read(name); now != "" && now != old {
						return true
					}
				}
				return false
			}
			waitWriting := func(name string, stderr *bytes.Buffer) {
				t.Helper()
				for range 60 {
					if writing(name) {
						return
					}
				}
				t.Fatalf("%s is not written\n%s", name, stderr)
			}

			other, otherErr, otherIn := start(tick("other"))
			defer func() {
				_ = otherIn.Close()
				_ = other.Process.Signal(syscall.SIGTERM)
				_ = other.Wait()
			}()
			waitWriting("other", otherErr)

			cmd, stderr, in := start(`(setsid sh -c '` + tick("daemon") + `' &)
				sh -c 'trap "" HUP; ` + tick("stubborn") + `' &
				` + tick("command"))
			defer func() { _ = in.Close() }()
			for _, name := range []string{"command", "stubborn", "daemon"} {
				waitWriting(name, stderr)
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			if strings.Contains(stderr.String(), "could not end") {
				t.Error(stderr.String())
			}
			for name, want := range map[string]bool{"command": false, "stubborn": false, "daemon": true, "other": true} {
				if got := writing(name); got != want {
					t.Errorf("%s still written = %v, want %v\n%s", name, got, want, stderr)
				}
			}
		})
	}
}
