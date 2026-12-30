package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime/debug"
	"time"

	"k8c.io/agent-sandbox/internal/engine"
	"k8c.io/agent-sandbox/internal/prune"
	"k8c.io/agent-sandbox/internal/scan"
)

// jsonVersion is the version of every --json output. Adding a field keeps it;
// removing one or changing its meaning increments it (spec 2.3).
const jsonVersion = 1

// writeJSON prints v, one of the *JSON documents below, as the only thing on
// out.
func writeJSON(out io.Writer, v any) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// orNull returns nil, which encodes as null, for an unknown (empty) string.
func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type statusJSON struct {
	Version int `json:"version"`
	// ProjectID and ProjectRoot name the current project; absent with --all.
	ProjectID   string        `json:"projectId,omitzero"`
	ProjectRoot string        `json:"projectRoot,omitzero"`
	Sandboxes   []sandboxJSON `json:"sandboxes"`
	// Volumes is only present with --all; omitzero keeps an empty list.
	Volumes  []volumesJSON `json:"volumes,omitzero"`
	Findings []findingJSON `json:"findings"`
}

type sandboxJSON struct {
	Name        string     `json:"name"`
	ProjectID   string     `json:"projectId"`
	ProjectRoot *string    `json:"projectRoot"`
	ContainerID string     `json:"containerId"`
	State       string     `json:"state"`
	StartedAt   *time.Time `json:"startedAt"`
	ExitCode    *int       `json:"exitCode"`
	Sessions    *int       `json:"sessions"`
	Stale       bool       `json:"stale"`
	GitMode     *string    `json:"gitMode"`
}

type volumesJSON struct {
	ProjectID string   `json:"projectId"`
	Names     []string `json:"names"`
}

type findingJSON struct {
	ProjectID string `json:"projectId"`
	Path      string `json:"path"`
	Reason    string `json:"reason"`
}

type worktreesJSON struct {
	Version   int            `json:"version"`
	Worktrees []worktreeJSON `json:"worktrees"`
}

type worktreeJSON struct {
	Name    string `json:"name"`
	Branch  string `json:"branch"`
	Ahead   *int   `json:"ahead"`
	Dirty   *bool  `json:"dirty"`
	Running *bool  `json:"running"`
	Path    string `json:"path"`
}

type profilesJSON struct {
	Version  int           `json:"version"`
	Profiles []profileJSON `json:"profiles"`
}

// profileJSON carries variable names only, never values (spec 3.6).
type profileJSON struct {
	Name      string   `json:"name"`
	Variables []string `json:"variables"`
	Invalid   bool     `json:"invalid"`
}

type trustJSON struct {
	Version int     `json:"version"`
	State   string  `json:"state"`   // trusted, untrusted or absent
	Diff    *string `json:"diff"`    // only when untrusted
	Summary *string `json:"summary"` // only when untrusted
}

type versionJSON struct {
	Version    int     `json:"version"`
	CLIVersion *string `json:"cliVersion"`
}

type pruneJSON struct {
	Version         int               `json:"version"`
	PlanID          string            `json:"planId"`
	Remove          []pruneRemoveJSON `json:"remove"`
	Keep            []pruneKeepJSON   `json:"keep"`
	UnknownProjects []string          `json:"unknownProjects"`
}

type pruneItemJSON struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// ProjectID is null for base images, which all projects share.
	ProjectID   *string `json:"projectId"`
	ProjectRoot *string `json:"projectRoot"`
}

type pruneRemoveJSON struct {
	pruneItemJSON
	Stop bool `json:"stop"` // a running sandbox is stopped first
}

type pruneKeepJSON struct {
	pruneItemJSON
	Reason string `json:"reason"`
}

func newPruneJSON(p prune.Plan) pruneJSON {
	item := func(it prune.Item) pruneItemJSON {
		return pruneItemJSON{
			Kind: string(it.Kind), Name: it.Name,
			ProjectID: orNull(it.ProjectID), ProjectRoot: orNull(it.Project),
		}
	}
	doc := pruneJSON{
		Version: jsonVersion, PlanID: p.ID(),
		Remove: []pruneRemoveJSON{}, Keep: []pruneKeepJSON{},
		UnknownProjects: append([]string{}, p.Unknown...),
	}
	for _, it := range p.Remove {
		doc.Remove = append(doc.Remove, pruneRemoveJSON{item(it), it.Stop})
	}
	for _, it := range p.Keep {
		doc.Keep = append(doc.Keep, pruneKeepJSON{item(it), it.Reason})
	}
	return doc
}

// startedAt is when c started, nil if it never did or the engine cannot tell.
func startedAt(c engine.Container) *time.Time {
	if c.StartedAt <= 0 {
		return nil
	}
	t := time.Unix(c.StartedAt, 0).UTC()
	return &t
}

// exitCode is a stopped sandbox's exit code, nil while it runs, before it ran,
// or when the engine cannot tell.
func exitCode(c engine.Container) *int {
	if (c.State != "exited" && c.State != "stopped") || c.ExitCode == engine.ExitUnknown {
		return nil
	}
	return &c.ExitCode
}

// findings returns the recorded post-session findings whose path still
// exists, of this project or, with all, of every project (spec 7).
func (e *env) findings(all bool) ([]findingJSON, error) {
	ids := []string{e.proj.ID}
	if all {
		ids = nil
		entries, err := os.ReadDir(scan.StatesDir(e.paths.DataDir))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, ent := range entries {
			if ent.IsDir() {
				ids = append(ids, ent.Name())
			}
		}
	}
	out := []findingJSON{}
	for _, id := range ids {
		recorded, err := scan.Load(scan.StatePath(e.paths.DataDir, id))
		if err != nil {
			return nil, err
		}
		for _, f := range scan.StillPresent(recorded) {
			out = append(out, findingJSON{ProjectID: id, Path: f.Path, Reason: f.Reason})
		}
	}
	return out, nil
}

// Version prints the CLI's version: the release tag, or a pseudo-version for
// other builds.
func Version(asJSON bool, out io.Writer) error {
	v := ""
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "(devel)" {
		v = bi.Main.Version
	}
	return printVersion(v, asJSON, out)
}

func printVersion(v string, asJSON bool, out io.Writer) error {
	if asJSON {
		return writeJSON(out, versionJSON{Version: jsonVersion, CLIVersion: orNull(v)})
	}
	if v == "" {
		v = "unknown"
	}
	_, err := fmt.Fprintf(out, "agent-sandbox %s\n", v)
	return err
}
