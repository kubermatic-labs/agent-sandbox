package cli

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// planTimeout bounds listing everything that could be removed.
const planTimeout = time.Minute

var planIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)

// PruneOptions select what to remove.
type PruneOptions struct {
	Scope      string `json:"scope"` // project, orphaned or all
	Root       string `json:"root"`  // for scope project
	Containers bool   `json:"containers"`
	Volumes    bool   `json:"volumes"`
	Images     bool   `json:"images"`
	State      bool   `json:"state"`
	Base       bool   `json:"base"`  // with Images: also the shared base images
	Force      bool   `json:"force"` // with Containers: also running sandboxes
}

// PruneItem is something to remove or keep. ProjectID and ProjectRoot are ""
// if unknown or shared by all projects.
type PruneItem struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	ProjectID   string `json:"projectId"`
	ProjectRoot string `json:"projectRoot"`
	Stop        bool   `json:"stop"`   // to remove: a running sandbox, stopped first
	Reason      string `json:"reason"` // to keep: why
}

// PrunePlan is what a prune would do.
type PrunePlan struct {
	ID              string      `json:"planId"`
	Remove          []PruneItem `json:"remove"`
	Keep            []PruneItem `json:"keep"`
	UnknownProjects []string    `json:"unknownProjects"`
}

// args returns the folder to run in and the arguments.
func (c *Client) pruneArgs(o PruneOptions) (dir string, args []string, err error) {
	args = []string{"prune"}
	for _, k := range []struct {
		on   bool
		name string
	}{{o.Containers, "containers"}, {o.Volumes, "volumes"}, {o.Images, "images"}, {o.State, "state"}} {
		if k.on {
			args = append(args, k.name)
		}
	}
	if len(args) == 1 {
		return "", nil, errors.New("choose what to clean up")
	}
	switch o.Scope {
	case "project":
		if err := c.Host.CheckDir(o.Root); err != nil {
			return "", nil, err
		}
		dir = o.Root
	case "orphaned":
		args = append(args, "--orphaned")
	case "all":
		args = append(args, "--all-projects")
	default:
		return "", nil, fmt.Errorf("unknown scope %q", o.Scope)
	}
	if o.Base && o.Images {
		args = append(args, "--base")
	}
	if o.Force && o.Containers {
		args = append(args, "--force")
	}
	return dir, args, nil
}

// PlanPrune lists what Prune would remove. It changes nothing.
func (c *Client) PlanPrune(ctx context.Context, o PruneOptions) (PrunePlan, error) {
	dir, args, err := c.pruneArgs(o)
	if err != nil {
		return PrunePlan{}, err
	}
	var p PrunePlan
	if err := c.queryFor(ctx, planTimeout, dir, &p, append(args, "--dry-run", "--json")...); err != nil {
		return PrunePlan{}, err
	}
	p.Remove, p.Keep, p.UnknownProjects = list(p.Remove), list(p.Keep), list(p.UnknownProjects)
	return p, nil
}

// Prune removes exactly what the plan with this ID listed. If something else
// would be removed by now, it removes nothing and fails (desktop spec 4.3).
func (c *Client) Prune(ctx context.Context, o PruneOptions, planID string) error {
	if !planIDRE.MatchString(planID) {
		return fmt.Errorf("invalid plan ID %q", planID)
	}
	dir, args, err := c.pruneArgs(o)
	if err != nil {
		return err
	}
	return c.Host.Change(ctx, dir, append(args, "--yes", "--expect-plan", planID)...)
}
