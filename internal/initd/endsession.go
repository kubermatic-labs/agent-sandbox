package initd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// SessionKey is the variable that names a session inside the sandbox, so
// _end-session can find its processes (spec 4.3).
const SessionKey = "ASB_SESSION"

const (
	endGrace = 5 * time.Second // from SIGHUP to SIGKILL
	endKill  = 2 * time.Second // from SIGKILL to giving up
	endPoll  = 50 * time.Millisecond
)

// EndSessionMain is the hidden `_end-session` subcommand. The wrapper runs it
// in the sandbox, as the session user, when a signal ended the engine's exec
// client: the client does not take the command down with it.
func EndSessionMain(procDir, session string, log io.Writer) int {
	e := sessionEnder{procDir: procDir, kill: syscall.Kill, grace: endGrace, killWait: endKill}
	if err := e.end(session); err != nil {
		fmt.Fprintf(log, "agent-sandbox _end-session: %v\n", err)
		return 1
	}
	return 0
}

type sessionEnder struct {
	procDir         string
	kill            func(pid int, sig syscall.Signal) error
	grace, killWait time.Duration
}

// procInfo is what end needs from /proc/<pid>/stat. The start time tells a
// process from a later one with the same pid.
type procInfo struct {
	state     byte
	ppid, sid int
	start     string
}

// end hangs up the session's processes, kills those that remain after the
// grace period, and returns once none is left. They are the command the
// engine started, the processes in its POSIX session, and all their
// descendants. A process that had already detached from them (a daemon) stays,
// as it does when a session ends normally. If the command is already dead, the
// processes it left in its POSIX session take its place.
func (e sessionEnder) end(session string) error {
	if session == "" {
		return errors.New("no session")
	}
	procs, err := readProcs(e.procDir)
	if err != nil {
		return err
	}
	roots, targets := e.find(procs, session)
	if len(targets) == 0 {
		// The command may have died while it was looked at. Look again, now
		// for what it left behind.
		time.Sleep(endPoll)
		if procs, err = readProcs(e.procDir); err != nil {
			return err
		}
		roots, targets = e.find(procs, session)
	}
	begin := time.Now()
	hungUp := map[int]string{}
	for {
		for pid, start := range targets {
			if p, ok := procs[pid]; !ok || p.start != start || p.state == 'Z' {
				delete(targets, pid)
			}
		}
		for grown := true; grown; {
			grown = false
			for pid, p := range procs {
				if _, ok := targets[pid]; ok || pid == 1 || p.state == 'Z' {
					continue
				}
				if _, child := targets[p.ppid]; child || roots[p.sid] {
					targets[pid] = p.start
					grown = true
				}
			}
		}
		if len(targets) == 0 {
			return nil
		}
		elapsed := time.Since(begin)
		if elapsed >= e.grace+e.killWait {
			return fmt.Errorf("%d processes of the session are still running", len(targets))
		}
		for pid, start := range targets {
			switch {
			case elapsed >= e.grace:
				_ = e.kill(pid, syscall.SIGKILL)
			case hungUp[pid] != start:
				hungUp[pid] = start
				_ = e.kill(pid, syscall.SIGHUP)
				_ = e.kill(pid, syscall.SIGCONT) // a stopped process handles it only then
			}
		}
		time.Sleep(endPoll)
		if procs, err = readProcs(e.procDir); err != nil {
			return err
		}
	}
}

// find returns the POSIX sessions to end, by their leader's pid, and the first
// processes to end, as pid to start time.
func (e sessionEnder) find(procs map[int]procInfo, session string) (roots map[int]bool, targets map[int]string) {
	roots, targets = map[int]bool{}, map[int]string{}
	kv := SessionKey + "=" + session
	// The engine starts the command from outside the PID namespace, so its
	// parent is 0. Nothing started inside the sandbox can look like that,
	// even with a copied SessionKey.
	for pid, p := range procs {
		if pid != 1 && p.ppid == 0 && p.state != 'Z' && hasEnv(e.procDir, pid, kv) {
			roots[pid] = true
			targets[pid] = p.start
		}
	}
	if len(targets) > 0 {
		return roots, targets
	}
	// The signal can reach the command before _end-session runs, and kill it
	// but not a child that ignores it. Such a child is an orphan whose session
	// leader is dead, or outside the PID namespace (0). A daemon that called
	// setsid leads its own session or has a living leader; one that forked
	// again after setsid cannot be told apart and ends too.
	for pid, p := range procs {
		if pid == 1 || p.ppid != 1 || p.state == 'Z' {
			continue
		}
		if leader, ok := procs[p.sid]; ok && leader.state != 'Z' {
			continue
		}
		if hasEnv(e.procDir, pid, kv) {
			if p.sid != 0 {
				roots[p.sid] = true
			}
			targets[pid] = p.start
		}
	}
	return roots, targets
}

// readProcs returns the processes in procDir. One that vanishes during the
// scan is left out.
func readProcs(procDir string) (map[int]procInfo, error) {
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return nil, err
	}
	procs := map[int]procInfo{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(procDir, entry.Name(), "stat"))
		if err != nil {
			continue
		}
		if p, ok := parseStat(b); ok {
			procs[pid] = p
		}
	}
	return procs, nil
}

// parseStat parses "pid (comm) state ppid pgrp session ... starttime ...".
// comm may contain spaces and parens, so the fields start after the last ')'.
func parseStat(b []byte) (procInfo, bool) {
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	if len(f) < 20 || len(f[0]) != 1 {
		return procInfo{}, false
	}
	ppid, err1 := strconv.Atoi(f[1])
	sid, err2 := strconv.Atoi(f[3])
	if err1 != nil || err2 != nil {
		return procInfo{}, false
	}
	return procInfo{state: f[0][0], ppid: ppid, sid: sid, start: f[19]}, true
}

// hasEnv reports whether a process was started with the variable kv.
func hasEnv(procDir string, pid int, kv string) bool {
	b, err := os.ReadFile(filepath.Join(procDir, strconv.Itoa(pid), "environ"))
	if err != nil {
		return false
	}
	for v := range bytes.SplitSeq(b, []byte{0}) {
		if string(v) == kv {
			return true
		}
	}
	return false
}
