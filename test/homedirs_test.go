//go:build integration && linux

package test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"k8c.io/agent-sandbox/internal/mounts"
)

// The directories between $HOME and a mount nested in it (a project below
// ~/.cache, for example) belong to the session user, also in a home volume
// where an earlier version let podman create them as root.
func TestHomeMountParentsAreWritable(t *testing.T) {
	src := t.TempDir()
	e := newProject(t, "[[mounts]]\nsrc = \""+src+"\"\ndst = \"~/.asb-it/a/b\"\nro = true\n")
	const check = `set -e; stat -c %u ~/.asb-it ~/.asb-it/a; echo hi >> ~/.asb-it/a/file; cat ~/.asb-it/a/file; id -u`
	out := strings.Fields(e.mustRun(e.root, "", "--", "sh", "-c", check))
	if len(out) != 4 || out[0] != out[3] || out[1] != out[3] {
		t.Fatalf("owners, file and uid = %q", out)
	}

	e.mustRun(e.root, "", "stop")
	mp, err := exec.Command("podman", "volume", "inspect", "--format", "{{.Mountpoint}}", mounts.VolumeName(e.id, "home")).Output()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(strings.TrimSpace(string(mp)), ".asb-it")
	// Uid 1 in podman's user namespace is container root under keep-id.
	if out, err := exec.Command("podman", "unshare", "chown", "1:1", dir, filepath.Join(dir, "a")).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	out = strings.Fields(e.mustRun(e.root, "", "--", "sh", "-c", check))
	if len(out) != 5 || out[0] != out[4] || out[1] != out[4] || out[2] != "hi" {
		t.Errorf("after the repair: owners, file and uid = %q", out)
	}
}
