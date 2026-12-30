package app

import (
	"context"
	"fmt"
	"io"

	"k8c.io/agent-sandbox/internal/labels"
	"k8c.io/agent-sandbox/internal/project"
)

// LogsOptions are the logs command's arguments.
type LogsOptions struct {
	Name string // sandbox name
	Tail int    // only the last Tail lines; 0 means all
}

// Logs prints a sandbox's container log: the network rules, the allowlist
// proxy's denials and why _init stopped (spec 2.3).
func Logs(ctx context.Context, o LogsOptions, out io.Writer) error {
	if err := project.ValidateName(o.Name); err != nil {
		return err
	}
	e, err := resolve()
	if err != nil {
		return err
	}
	if err := e.prepare(ctx); err != nil {
		return err
	}
	return e.logs(ctx, o, out)
}

func (e *env) logs(ctx context.Context, o LogsOptions, out io.Writer) error {
	cs, err := e.pm.ListContainers(ctx, labels.Lookup(e.proj.ID, o.Name))
	if err != nil {
		return err
	}
	cs = sandboxContainers(cs)
	if len(cs) == 0 {
		return fmt.Errorf("no sandbox %s in this project", o.Name)
	}
	return e.pm.Logs(ctx, cs[0].ID, o.Tail, &printable{w: out})
}

// printable drops control characters other than newline and tab: the agent
// chooses the host names in the proxy's denials, and must not reach the
// user's terminal with escape sequences. That covers C0, DEL and the C1
// characters in their UTF-8 form (0xC2 0x80-0x9F), also when split across
// writes.
type printable struct {
	w  io.Writer
	c2 bool // a 0xC2 is held back until the next byte
}

func (p *printable) Write(b []byte) (int, error) {
	out := make([]byte, 0, len(b)+1)
	for _, c := range b {
		if p.c2 {
			p.c2 = false
			if c >= 0x80 && c <= 0x9f {
				continue
			}
			out = append(out, 0xc2)
		}
		switch {
		case c == 0xc2:
			p.c2 = true
		case c == '\n' || c == '\t' || (c >= 0x20 && c != 0x7f):
			out = append(out, c)
		}
	}
	if _, err := p.w.Write(out); err != nil {
		return 0, err
	}
	return len(b), nil
}
