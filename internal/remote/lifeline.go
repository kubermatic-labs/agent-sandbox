package remote

import (
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"
)

// endTimeout is how long a query may take to end by itself.
const endTimeout = 3 * time.Second

// changes reports whether the run op's command changes something. Its step
// under way must be finished, so only the CLI itself is ended.
func changes(args []string) bool {
	switch args[0] {
	case "stop", "logout":
		return true
	case "worktree":
		return args[1] == "rm"
	case "prune":
		return !slices.Contains(args, "--dry-run")
	}
	return false
}

// lifeline ends the command in this process when in ends: without a terminal,
// sshd does not signal a command whose connection is gone, so a query on a
// hanging engine would stay behind with every poll. It makes this process the
// leader of a process group, so that a query's children can be ended with it.
// The returned function ends the watch.
func lifeline(in io.Reader, change bool) (func(), error) {
	pid := os.Getpid()
	if syscall.Getpgrp() != pid {
		if err := syscall.Setpgid(0, 0); err != nil {
			return nil, fmt.Errorf("creating a process group: %w", err)
		}
	}
	var mu sync.Mutex
	done := false
	kill := func(pid int, sig syscall.Signal) {
		mu.Lock()
		defer mu.Unlock()
		if !done {
			_ = syscall.Kill(pid, sig)
		}
	}
	go func() {
		_, _ = io.Copy(io.Discard, in)
		if change {
			kill(pid, syscall.SIGTERM)
			return
		}
		kill(-pid, syscall.SIGTERM)
		time.Sleep(endTimeout)
		kill(-pid, syscall.SIGKILL)
	}()
	return func() {
		mu.Lock()
		defer mu.Unlock()
		done = true
	}, nil
}
