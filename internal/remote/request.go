// Package remote is the hidden `_remote` command (desktop design 5.7): the
// desktop app runs it over SSH to use the CLI on this host, including sessions
// that keep running in tmux after the connection ends.
//
// A request selects from a fixed list; no shell interprets any part of it.
package remote

import (
	"encoding/base64"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"k8c.io/agent-sandbox/internal/config"
	"k8c.io/agent-sandbox/internal/credstore"
	"k8c.io/agent-sandbox/internal/project"
)

// protocolVersion is the version of requests and of the JSON documents this
// package prints.
const protocolVersion = 1

// maxWord bounds a request; a path has at most 4096 bytes.
const maxWord = 64 << 10

// request is one decoded and validated WORD.
type request struct {
	Version int      `json:"version"`
	Marker  string   `json:"marker"`
	Op      string   `json:"op"`
	Dir     string   `json:"dir"`
	Args    []string `json:"args"`
	ID      string   `json:"id"`
}

var (
	wordRE   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	markerRE = regexp.MustCompile(`^[A-Za-z0-9]{16,64}$`)
	idRE     = regexp.MustCompile(`^[a-z0-9]{8,32}$`)
	planRE   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	tailRE   = regexp.MustCompile(`^[1-9][0-9]{0,6}$`)
)

// agents are the programs a session may start with; without one it runs the
// config's command or a shell.
var agents = []string{"claude", "opencode", "pi"}

// decode decodes and validates WORD. Everything in the result has the shape its
// op expects, so nothing in it can act as an option or another command.
func decode(word string) (request, error) {
	if len(word) > maxWord {
		return request{}, errors.New("the request is too long")
	}
	// The decoder skips line breaks, so check the alphabet first.
	if !wordRE.MatchString(word) {
		return request{}, errors.New("the request is not base64url")
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(word)
	if err != nil {
		return request{}, errors.New("the request is not base64url")
	}
	// The version first: a newer app may send fields unknown here.
	var v struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return request{}, fmt.Errorf("the request is not valid JSON: %w", err)
	}
	if v.Version != protocolVersion {
		return request{}, fmt.Errorf("request version %d is not supported; this agent-sandbox supports version %d", v.Version, protocolVersion)
	}
	var r request
	if err := json.Unmarshal(b, &r, json.RejectUnknownMembers(true)); err != nil {
		return request{}, fmt.Errorf("the request is not valid: %w", err)
	}
	return r, r.check()
}

func (r request) check() error {
	if !markerRE.MatchString(r.Marker) {
		return errors.New("invalid marker")
	}
	if r.Dir != "" && !filepath.IsAbs(r.Dir) {
		return fmt.Errorf("the directory %q is not absolute", r.Dir)
	}
	if strings.ContainsRune(r.Dir, 0) {
		return errors.New("the directory contains a NUL byte")
	}
	wantID := false
	switch r.Op {
	case "run":
		if err := checkRun(r.Args); err != nil {
			return err
		}
	case "task":
		if err := checkTask(r.Args); err != nil {
			return err
		}
	case "start":
		wantID = true
		if _, err := sessionName(r.Args); err != nil {
			return err
		}
	case "attach", "end", "forget":
		wantID = true
	case "sessions", "dirs", "check":
	default:
		return fmt.Errorf("unknown operation %q", r.Op)
	}
	if wantID && !idRE.MatchString(r.ID) {
		return errors.New("invalid session id")
	}
	if !wantID && r.ID != "" {
		return fmt.Errorf("%s takes no session id", r.Op)
	}
	switch r.Op {
	case "run", "task", "start":
	default:
		if len(r.Args) > 0 {
			return fmt.Errorf("%s takes no arguments", r.Op)
		}
	}
	return nil
}

func refused(args []string) error {
	return fmt.Errorf("the command %q is not allowed", args)
}

// checkRun allows the commands of the run op: they never ask, and none of them
// can approve trust.
func checkRun(args []string) error {
	for _, exact := range [][]string{
		{"version", "--json"},
		{"status", "--all", "--json"},
		{"status", "--json"},
		{"worktree", "list", "--json"},
		{"trust", "--json"},
		{"profiles", "--json"},
	} {
		if slices.Equal(args, exact) {
			return nil
		}
	}
	switch {
	case len(args) == 3 && args[0] == "stop" && args[1] == "-n":
		return project.ValidateName(args[2])
	case len(args) == 5 && args[0] == "logs" && args[1] == "-n" && args[3] == "--tail":
		if !tailRE.MatchString(args[4]) {
			return refused(args)
		}
		return project.ValidateName(args[2])
	case len(args) >= 3 && args[0] == "worktree" && args[1] == "rm":
		if err := project.ValidateName(args[2]); err != nil {
			return err
		}
		if !distinct(args[3:], "--force", "--delete-branch") {
			return refused(args)
		}
		return nil
	case len(args) == 2 && args[0] == "logout":
		return credstore.ValidateName(args[1])
	case len(args) > 1 && args[0] == "prune":
		return checkPrune(args)
	}
	return refused(args)
}

// checkPrune allows a dry run, or removing exactly the plan of an earlier one.
func checkPrune(args []string) error {
	kinds, rest := 0, []string(nil)
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "containers", "volumes", "images", "state", "all":
			kinds++
		case "--expect-plan":
			i++
			if i == len(args) || !planRE.MatchString(args[i]) {
				return errors.New("invalid plan ID")
			}
			rest = append(rest, "--expect-plan")
		default:
			rest = append(rest, args[i])
		}
	}
	switch {
	case kinds == 0,
		!distinct(rest, "--orphaned", "--all-projects", "--base", "--force", "--dry-run", "--json", "--yes", "--expect-plan"):
		return refused(args)
	}
	has := func(flag string) bool { return slices.Contains(rest, flag) }
	dry := has("--dry-run") && has("--json") && !has("--yes") && !has("--expect-plan")
	confirmed := has("--yes") && has("--expect-plan") && !has("--dry-run") && !has("--json")
	if !dry && !confirmed {
		return errors.New("prune needs --dry-run --json, or --yes with --expect-plan")
	}
	return nil
}

// checkTask allows the commands of the task op, which may ask on the terminal.
func checkTask(args []string) error {
	switch {
	case len(args) == 1 && slices.Contains([]string{"build", "init", "trust"}, args[0]):
		return nil
	case (len(args) == 2 || len(args) == 4) && args[0] == "login":
		if len(args) == 4 && (args[2] != "--preset" || !slices.Contains(credstore.PresetNames(), args[3])) {
			return refused(args)
		}
		return credstore.ValidateName(args[1])
	}
	return refused(args)
}

// sessionName checks a session's arguments, `-n NAME [--git M] [--profile P]
// [-- AGENT]`, and returns NAME.
func sessionName(args []string) (string, error) {
	if len(args) < 2 || args[0] != "-n" {
		return "", errors.New("a session needs -n NAME")
	}
	name := args[1]
	if err := project.ValidateName(name); err != nil {
		return "", err
	}
	rest := args[2:]
	if len(rest) >= 2 && rest[0] == "--git" {
		if err := config.CheckGitMode(rest[1]); err != nil {
			return "", err
		}
		rest = rest[2:]
	}
	if len(rest) >= 2 && rest[0] == "--profile" {
		if err := credstore.ValidateName(rest[1]); err != nil {
			return "", err
		}
		rest = rest[2:]
	}
	if len(rest) == 0 || len(rest) == 2 && rest[0] == "--" && slices.Contains(agents, rest[1]) {
		return name, nil
	}
	return "", refused(args)
}

// distinct reports whether args are all in allowed, each at most once.
func distinct(args []string, allowed ...string) bool {
	for i, a := range args {
		if !slices.Contains(allowed, a) || slices.Contains(args[:i], a) {
			return false
		}
	}
	return true
}
