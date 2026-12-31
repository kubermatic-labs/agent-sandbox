package setup

import (
	"context"

	"k8c.io/agent-sandbox/desktop/internal/host"
)

// RemoteCLI is what the checks need of the CLI on a remote host.
type RemoteCLI interface {
	CLI
	CheckVersion(context.Context) (string, error)
}

// Remote returns the checks for a remote host, in order (desktop spec 5.7).
// There the app can only run the CLI, so the CLI's own check of podman covers
// the runtime. connect is why there is no connection, nil if there is one.
func Remote(ctx context.Context, connect error, c RemoteCLI, capabilities func(context.Context) (host.Capabilities, error)) []Check {
	if connect != nil {
		return append([]Check{{ID: "connection", State: Failed, Detail: connect.Error()}},
			skipped("cli"), skipped("sandboxes"), skipped("image"), skipped("tmux"), skipped("lingering"))
	}
	checks := []Check{{ID: "connection", State: OK, Detail: "The app is connected."}}
	version, err := c.CheckVersion(ctx)
	if err != nil {
		return append(checks, Check{ID: "cli", State: Failed, Detail: err.Error()},
			skipped("sandboxes"), skipped("image"), skipped("tmux"), skipped("lingering"))
	}
	if version == "" {
		version = "unknown version"
	}
	checks = append(checks, Check{ID: "cli", State: OK, Detail: version})
	checks = append(checks, sandboxes(ctx, c)...)
	can, err := capabilities(ctx)
	if err != nil {
		return append(checks, Check{ID: "tmux", State: Failed, Detail: err.Error()}, skipped("lingering"))
	}
	return append(checks, tmux(can), lingering(can))
}

func tmux(can host.Capabilities) Check {
	if can.Tmux == nil {
		return Check{ID: "tmux", State: Optional, Detail: "tmux is not installed, so a session ends when the connection does."}
	}
	return Check{ID: "tmux", State: OK, Detail: "tmux " + *can.Tmux}
}

func lingering(can host.Capabilities) Check {
	c := Check{ID: "lingering", State: Optional}
	switch {
	case !can.UserServices:
		c.Detail = "The host runs no systemd services for your user, so it may end your sessions when you log out."
	case can.Lingering == nil:
		c.Detail = "It is unknown whether the host ends your sessions when you log out."
	case !*can.Lingering:
		c.Detail, c.Fix = "The host ends your sessions when you log out.", "sudo loginctl enable-linger $USER"
	default:
		c.State, c.Detail = OK, "Sessions go on after you log out."
	}
	return c
}
