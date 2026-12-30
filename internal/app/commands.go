package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"k8c.io/agent-sandbox/internal/image"
	"k8c.io/agent-sandbox/internal/trust"
)

// Build force-builds the base image and, if the project has a trusted
// Containerfile, the project image.
func Build(ctx context.Context, opts image.BuildOptions) error {
	e, err := resolve()
	if err != nil {
		return err
	}
	release, err := e.holdPruneLock()
	if err != nil {
		return err
	}
	defer release()
	state, err := e.checkTrust(ctx)
	if err != nil {
		return err
	}
	cfg, err := e.loadConfig(state)
	if err != nil {
		return err
	}
	if err := e.prepare(ctx); err != nil {
		return err
	}
	_, err = e.ensureImages(ctx, state, cfg.Base, opts, true)
	return err
}

// Trust shows the project's .agent-sandbox/ against the last approved
// snapshot and asks for approval (spec 3.4). With asJSON it only reports the
// state on out: it never asks, approves or changes the trust record, and an
// untrusted config is not an error.
func Trust(ctx context.Context, asJSON bool, out io.Writer) error {
	e, err := resolve()
	if err != nil {
		return err
	}
	release, err := e.holdPruneLock()
	if err != nil {
		return err
	}
	defer release()
	if asJSON {
		return e.trustReport(out)
	}
	dir := filepath.Join(e.proj.Root, trust.DirName)
	c, err := trust.Evaluate(e.proj.Root, e.trustStore())
	if err != nil {
		return err
	}
	defer c.Discard()
	switch c.State {
	case trust.Implicit:
		fmt.Fprintf(os.Stderr, "agent-sandbox: %s does not exist; only the global config applies\n", dir)
		return nil
	case trust.Trusted:
		fmt.Fprintf(os.Stderr, "agent-sandbox: %s is trusted\n", dir)
		return nil
	}
	if !interactive() {
		return fmt.Errorf("approving %s needs a terminal", dir)
	}
	ok, err := trust.PromptContext(ctx, c, e.proj.Root, e.trustPromptContext(), os.Stdin, os.Stderr)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%s not trusted", dir)
	}
	if err := c.Approve(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "agent-sandbox: %s is trusted\n", dir)
	return nil
}

func (e *env) trustReport(out io.Writer) error {
	c, err := trust.Inspect(e.proj.Root, e.trustStore(), e.paths.RuntimeDir)
	if err != nil {
		return err
	}
	defer c.Discard()
	doc := trustJSON{Version: jsonVersion}
	switch c.State {
	case trust.Implicit:
		doc.State = "absent"
	case trust.Trusted:
		doc.State = "trusted"
	case trust.Untrusted:
		doc.State = "untrusted"
		diff, err := c.Diff()
		if err != nil {
			return err
		}
		summary := c.Summary() + e.trustPromptContext()
		doc.Diff, doc.Summary = &diff, &summary
	default:
		return fmt.Errorf("unknown trust state %d", c.State)
	}
	return writeJSON(out, doc)
}
