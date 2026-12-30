package podman

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"golang.org/x/sys/unix"

	"k8c.io/agent-sandbox/internal/engine"
	"k8c.io/agent-sandbox/internal/hostfs"
	"k8c.io/agent-sandbox/internal/labels"
)

// EnsureVolumeDirs makes dirs (clean paths relative to the volume root)
// exist in an initialized volume and belong to the session user (spec 3.5).
// Podman creates the missing parents of a nested mount as container root, so
// without this the session cannot write to ~/.cache if the project lies
// below it.
//
// Missing directories are created on the volume's host mountpoint: under
// keep-id the host user is the session user. Directories that podman created
// in an earlier start belong to a subordinate uid, which the host user cannot
// chown, so a one-shot container does it.
func (c Client) EnsureVolumeDirs(ctx context.Context, volume string, dirs []string, uid, gid int, image string, l map[string]string) error {
	out, err := c.R.Output(ctx, "volume", "inspect", "--format", "{{.Mountpoint}}", volume)
	if err != nil {
		return err
	}
	mp := strings.TrimSpace(string(out))
	if mp == "" {
		return fmt.Errorf("volume %s has no mountpoint", volume)
	}
	foreign, err := makeVolumeDirs(mp, dirs, uid)
	if err != nil || len(foreign) == 0 {
		return err
	}
	if err := c.Run(ctx, engine.RunSpec{Args: VolumeChownArgs(volume, foreign, uid, gid, image, l)}); err != nil {
		return err
	}
	// Directories below a foreign one could not be created before.
	_, err = makeVolumeDirs(mp, dirs, uid)
	return err
}

// makeVolumeDirs creates the missing dirs below root and returns the existing
// ones that do not belong to uid. A session controls the volume and may be
// running, so the walk is fd-relative and follows no symlink. What a session
// put in the way (a symlink, a file, an unreadable directory) is left alone.
func makeVolumeDirs(root string, dirs []string, uid int) (foreign []string, err error) {
	top, err := hostfs.OpenDirTrusted(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = top.Close() }()
	seen := map[string]bool{}
	for _, dir := range dirs {
		comps, err := hostfs.RelComponents(dir)
		if err != nil {
			return nil, err
		}
		found, err := makeVolumeDir(top, comps, uid)
		if err != nil {
			return nil, fmt.Errorf("creating %s in %s: %w", dir, root, err)
		}
		for _, f := range found {
			if !seen[f] {
				seen[f] = true
				foreign = append(foreign, f)
			}
		}
	}
	return foreign, nil
}

func makeVolumeDir(top *hostfs.Dir, comps []string, uid int) (foreign []string, err error) {
	cur, parentForeign := top, false
	defer func() {
		if cur != top {
			_ = cur.Close()
		}
	}()
	for i, comp := range comps {
		next, err := cur.OpenDir(comp)
		if errors.Is(err, fs.ErrNotExist) {
			if parentForeign {
				return foreign, nil
			}
			if err := unix.Mkdirat(int(cur.Fd()), comp, 0o755); err != nil && !errors.Is(err, unix.EEXIST) {
				return nil, err
			}
			next, err = cur.OpenDir(comp)
		}
		switch {
		case errors.Is(err, hostfs.ErrSymlink), errors.Is(err, hostfs.ErrNotDir), errors.Is(err, fs.ErrPermission):
			return foreign, nil
		case err != nil:
			return nil, err
		}
		if cur != top {
			_ = cur.Close()
		}
		cur = next
		var st unix.Stat_t
		if err := unix.Fstat(int(cur.Fd()), &st); err != nil {
			return nil, err
		}
		if parentForeign = int(st.Uid) != uid; parentForeign {
			foreign = append(foreign, strings.Join(comps[:i+1], "/"))
		}
	}
	return foreign, nil
}

// VolumeChownArgs returns the one-shot podman run that gives existing
// directories of a volume to the session user, not recursively. It runs as
// container root with only the capabilities to change owners and to reach
// directories below a private one. A symlink that a running session swaps in
// resolves inside this container, so it cannot reach host files.
func VolumeChownArgs(volume string, dirs []string, uid, gid int, image string, l map[string]string) []string {
	args := append([]string{"run", "--rm"}, labels.Args(l)...)
	args = append(args,
		"--userns=keep-id", "--user", "0:0",
		"--network", "none", "--cap-drop=all", "--cap-add=CHOWN,DAC_READ_SEARCH", "--security-opt", "no-new-privileges",
		"-v", volume+":/v",
		image, "chown", "-h", fmt.Sprintf("%d:%d", uid, gid), "--",
	)
	for _, d := range dirs {
		args = append(args, "/v/"+d)
	}
	return args
}
