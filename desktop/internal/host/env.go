package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

// envTimeout bounds the user's shell startup files.
const envTimeout = 10 * time.Second

// LoginEnv returns the environment of the user's login shell. An app started
// from the desktop often has a shorter PATH, which would weaken the CLI's
// mount checks (desktop spec 5.5), so there is no fallback to the app's own.
func LoginEnv(ctx context.Context, shell, home string) ([]string, error) {
	if shell == "" {
		shell = "/bin/sh"
	}
	ctx, cancel := context.WithTimeout(ctx, envTimeout)
	defer cancel()
	// Startup files may print something, so the output starts after a marker.
	marker := rand.Text()
	cmd := exec.CommandContext(ctx, shell, "-l", "-i", "-c", "echo "+marker+"; /usr/bin/env -0")
	cmd.Dir = home
	cmd.Env = os.Environ()
	// An interactive shell must not take over a terminal the app was started from.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("reading the environment from %s: %w", shell, ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("reading the environment from %s: %w", shell, err)
	}
	_, vars, ok := bytes.Cut(out, []byte(marker+"\n"))
	if !ok {
		return nil, fmt.Errorf("reading the environment from %s: no output", shell)
	}
	var env []string
	for kv := range strings.SplitSeq(string(vars), "\x00") {
		if key, _, ok := strings.Cut(kv, "="); ok && key != "" {
			env = append(env, kv)
		}
	}
	if Lookup(env, "PATH") == "" {
		return nil, errors.New("your login shell sets no PATH")
	}
	return env, nil
}

// Lookup returns a variable's value in env, or "".
func Lookup(env []string, key string) string {
	for _, kv := range slices.Backward(env) {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}
