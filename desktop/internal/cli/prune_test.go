package cli

import (
	"context"
	"strings"
	"testing"
)

func TestPlanPrune(t *testing.T) {
	if got := calls(t, "cat "+golden(t, "prune"), func(c *Client, root string) error {
		p, err := c.PlanPrune(context.Background(), PruneOptions{Scope: "project", Root: root, Containers: true, Volumes: true, Images: true, State: true})
		if p.ID != "PLAN-ID" || len(p.Remove) != 5 || p.Remove[0].Kind != "container" || len(p.Keep) != 1 || p.Keep[0].Reason == "" {
			t.Errorf("%+v", p)
		}
		return err
	}); got != "prune containers volumes images state --dry-run --json" {
		t.Error(got)
	}
}

func TestPruneRemovesOnlyThePlan(t *testing.T) {
	ctx := context.Background()
	for want, o := range map[string]PruneOptions{
		"prune containers volumes --orphaned --yes --expect-plan abc":                   {Scope: "orphaned", Containers: true, Volumes: true},
		"prune containers images --all-projects --base --force --yes --expect-plan abc": {Scope: "all", Containers: true, Images: true, Base: true, Force: true},
		// The CLI refuses --base without images; --force would do nothing.
		"prune state --all-projects --yes --expect-plan abc": {Scope: "all", State: true, Base: true, Force: true},
	} {
		c := fakeCLI(t, `[ "$*" = "`+want+`" ] || { echo "called $*" >&2; exit 1; }`)
		if err := c.Prune(ctx, o, "abc"); err != nil {
			t.Error(err)
		}
	}
	err := fakeCLI(t, `echo "nothing removed: what would be removed has changed" >&2; exit 1`).Prune(ctx, PruneOptions{Scope: "all", State: true}, "abc")
	if err == nil || !strings.Contains(err.Error(), "has changed") {
		t.Error(err)
	}
}

func TestPruneRefuses(t *testing.T) {
	c := fakeCLI(t, "")
	ctx := context.Background()
	all := PruneOptions{Scope: "all", State: true}
	for name, err := range map[string]error{
		"no plan":        c.Prune(ctx, all, ""),
		"option as plan": c.Prune(ctx, all, "--force"),
		"nothing chosen": c.Prune(ctx, PruneOptions{Scope: "all"}, "abc"),
		"no scope":       c.Prune(ctx, PruneOptions{State: true}, "abc"),
		"no project":     c.Prune(ctx, PruneOptions{Scope: "project", State: true}, "abc"),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
