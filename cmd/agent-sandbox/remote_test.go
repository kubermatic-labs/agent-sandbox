package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"k8c.io/agent-sandbox/internal/app"
)

const remoteMarker = "abcdefghij0123456789"

func remoteWord(rest string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(`{"version":1,"marker":"` + remoteMarker + `",` + rest + `}`))
}

func TestRemoteRunsCommands(t *testing.T) {
	for rest, want := range map[string]string{
		`"op":"run","dir":"/","args":["status","--all","--json"]`:                         "status all=true json",
		`"op":"run","dir":"/","args":["stop","-n","dev"]`:                                 "stop name=dev all=false",
		`"op":"run","dir":"/","args":["worktree","rm","dev","--force"]`:                   "worktree rm dev force=true delete=false",
		`"op":"run","dir":"/","args":["trust","--json"]`:                                  "trust json",
		`"op":"run","dir":"/","args":["logs","-n","dev","--tail","5"]`:                    "logs name=dev tail=5",
		`"op":"run","dir":"/","args":["prune","state","--dry-run","--json"]`:              "prune {Containers:false Volumes:false Images:false State:true} scope=0 base=false force=false dry=true yes=false json",
		`"op":"run","dir":"/","args":["trust"]`:                                           "",
		`"op":"run","dir":"/","args":["prune","state","--yes"]`:                           "",
		`"op":"task","dir":"/","args":["trust"]`:                                          "", // the test has no terminal
		`"op":"start","dir":"/","id":"abcd1234","args":["-n","dev","--","sh","-c"]`:       "",
		`"op":"start","dir":"/","id":"abcd1234","args":["-n","dev","--","claude"]`:        "",
		`"op":"run","dir":"/","args":["_remote","` + remoteWord(`"op":"sessions"`) + `"]`: "",
	} {
		t.Chdir(t.TempDir())
		in := os.Stdin
		r := &recorder{}
		var stderr bytes.Buffer
		code := run([]string{"_remote", remoteWord(rest)}, &stderr, r.cmds())
		os.Stdin = in
		got := strings.Join(r.calls, ";")
		if got != want || (code == 0) != (want != "") || len(r.runs) != 0 || r.trusts != 0 {
			t.Errorf("%s: exit %d, calls %q, runs %v, trusts %d; want %q (stderr %q)", rest, code, got, r.runs, r.trusts, want, stderr.String())
		}
	}
	for _, args := range [][]string{{"_remote"}, {"_remote", "--help"}, {"_remote", remoteWord(`"op":"check"`), "x"}} {
		if code := run(args, &bytes.Buffer{}, (&recorder{}).cmds()); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
}

// The exit code of a remote session is recorded after the CLI returned, so a
// signal must not end the process there. During startup it acts as usual.
func TestRemoteSessionSignals(t *testing.T) {
	for _, mode := range []string{"session", "startup"} {
		cmd := exec.Command(os.Args[0], "-test.run=TestRemoteSessionSignalHelper")
		cmd.Env = append(os.Environ(), "ASB_REMOTE_HELPER="+mode)
		out, err := cmd.CombinedOutput()
		// runWithSignals ends itself with the signal, or with 1 if that takes
		// too long.
		if survived := cmd.ProcessState.ExitCode() == 42; survived != (mode == "session") {
			t.Errorf("%s: %v\n%s", mode, err, out)
		}
	}
}

func TestRemoteSessionSignalHelper(t *testing.T) {
	mode := os.Getenv("ASB_REMOTE_HELPER")
	if mode == "" {
		return
	}
	term := func() { _ = syscall.Kill(os.Getpid(), syscall.SIGTERM) }
	code := runRemote([]string{"-n", "dev"}, os.Stderr, commands{run: func(ctx context.Context, o app.RunOptions) (int, error) {
		if mode == "session" {
			o.OnSession()
		}
		term()
		<-ctx.Done()
		if mode == "startup" {
			term()
			select {} // the second signal ends it
		}
		return 42, nil
	}})
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT} {
		_ = syscall.Kill(os.Getpid(), sig)
	}
	time.Sleep(200 * time.Millisecond) // for the signals to arrive
	os.Exit(code)
}
