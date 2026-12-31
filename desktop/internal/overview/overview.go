// Package overview merges what the CLI reports with the folders the user has
// opened in the app, which the CLI keeps no list of (desktop spec 5.2).
package overview

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"k8c.io/agent-sandbox/desktop/internal/cli"
)

// Project is a project folder with sandboxes or one the user has opened.
type Project struct {
	Root    string `json:"root"`
	Missing bool   `json:"missing"` // the folder is gone
	Opened  bool   `json:"opened"`  // in the app's own list
}

// Finding is a finding with its project's root, "" if that is unknown.
type Finding struct {
	cli.Finding
	ProjectRoot string `json:"projectRoot"`
}

// Overview is everything on one host.
type Overview struct {
	Projects  []Project     `json:"projects"` // by folder name
	Sandboxes []cli.Sandbox `json:"sandboxes"`
	Findings  []Finding     `json:"findings"`
}

// Missing reports whether a folder is gone. Any other error counts as there.
func Missing(root string) bool {
	_, err := os.Lstat(root)
	return errors.Is(err, fs.ErrNotExist)
}

// Make merges s with the opened folders.
func Make(s cli.Status, opened []string, missing func(string) bool) Overview {
	o := Overview{Projects: []Project{}, Sandboxes: append([]cli.Sandbox{}, s.Sandboxes...), Findings: []Finding{}}
	ids := map[string]string{}
	add := func(root string, isOpened bool) {
		if root == "" || slices.ContainsFunc(o.Projects, func(p Project) bool { return p.Root == root }) {
			return
		}
		o.Projects = append(o.Projects, Project{Root: root, Missing: missing(root), Opened: isOpened})
	}
	for _, root := range opened {
		add(root, true)
	}
	for _, sb := range s.Sandboxes {
		add(sb.ProjectRoot, false)
		ids[sb.ProjectID] = sb.ProjectRoot
	}
	slices.SortFunc(o.Projects, func(a, b Project) int {
		return cmp.Or(strings.Compare(filepath.Base(a.Root), filepath.Base(b.Root)), strings.Compare(a.Root, b.Root))
	})
	for _, f := range s.Findings {
		root := ids[f.ProjectID]
		if root == "" { // no sandbox left; the longest folder that holds the path
			for _, p := range o.Projects {
				if rel, err := filepath.Rel(p.Root, f.Path); err == nil && filepath.IsLocal(rel) && len(p.Root) > len(root) {
					root = p.Root
				}
			}
		}
		o.Findings = append(o.Findings, Finding{Finding: f, ProjectRoot: root})
	}
	return o
}
