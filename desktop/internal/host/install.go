package host

import (
	"context"
	_ "embed"
	"errors"
	"strings"
)

// InstallScript installs the newest released CLI in ~/.local/bin of a remote
// host. It needs no rights beyond the user's.
//
//go:embed install.sh
var InstallScript string

// Install runs InstallScript on the host and returns what it printed.
func (r *Remote) Install(ctx context.Context) (string, error) {
	if _, err := r.Connect(ctx); err != nil {
		return "", err
	}
	limit, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	cmd := r.command(limit, r.client("-T", "sh -s")...)
	cmd.Stdin = strings.NewReader(InstallScript) // so no shell has to parse it as an argument
	res, err := run(limit, cmd, true)
	if errors.Is(err, context.DeadlineExceeded) {
		return "", errors.New("the installation takes too long; it may still finish on the host")
	}
	if err != nil {
		return "", err
	}
	if res.code == sshFailed {
		return "", connectError(r.Name, res)
	}
	if res.code != 0 {
		return "", errors.New(strings.TrimSpace(res.stderr + "\n" + string(res.stdout)))
	}
	return strings.TrimSpace(string(res.stdout)), nil
}
