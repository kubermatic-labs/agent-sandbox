package podman_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8c.io/agent-sandbox/internal/podman"

	"github.com/google/go-cmp/cmp"
)

// volumeClient returns a client whose volumes are all mounted at mp, and a
// function returning the argv of the one-shot containers it ran.
func volumeClient(t *testing.T, mp string) (podman.Client, func() string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "runs")
	c := podman.Client{R: fakeBin(t, `if [ "$1" = volume ]; then echo '`+mp+`'; else echo "$*" >> '`+log+`'; fi`)}
	return c, func() string {
		b, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(b)
	}
}

func TestEnsureVolumeDirs(t *testing.T) {
	mp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(mp, ".cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	c, runs := volumeClient(t, mp)
	for range 2 {
		if err := c.EnsureVolumeDirs(context.Background(), "vol", []string{".cache", ".cache/x", "src"}, os.Getuid(), os.Getgid(), "img", nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{".cache/x", "src"} {
		if fi, err := os.Lstat(filepath.Join(mp, d)); err != nil || !fi.IsDir() {
			t.Errorf("%s: %v, %v", d, fi, err)
		}
	}
	if fi, err := os.Stat(filepath.Join(mp, ".cache")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the mode of an existing directory changed: %v, %v", fi, err)
	}
	if got := runs(); got != "" {
		t.Errorf("ran a container although every directory has the right owner: %s", got)
	}
}

// Directories with another owner are handed to the session user, and nothing
// is created below them before that.
func TestEnsureVolumeDirsForeignOwner(t *testing.T) {
	mp := t.TempDir()
	if err := os.Mkdir(filepath.Join(mp, ".cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	c, runs := volumeClient(t, mp)
	uid := os.Getuid() + 1 // so that the test's own directory is foreign
	if err := c.EnsureVolumeDirs(context.Background(), "vol", []string{".cache", ".cache/x"}, uid, 7, "img", nil); err != nil {
		t.Fatal(err)
	}
	if got := runs(); strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, " -- /v/.cache\n") {
		t.Errorf("runs = %q", got)
	}
	if _, err := os.Lstat(filepath.Join(mp, ".cache/x")); !os.IsNotExist(err) {
		t.Errorf("created a directory below a foreign one: %v", err)
	}
}

// A session can plant anything in its home. The host-side walk must not
// follow a symlink out of the volume.
func TestEnsureVolumeDirsPlantedEntries(t *testing.T) {
	mp, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(mp, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mp, "file"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, runs := volumeClient(t, mp)
	if err := c.EnsureVolumeDirs(context.Background(), "vol", []string{"file", "file/x", "link", "link/x", "ok"}, os.Getuid(), os.Getgid(), "img", nil); err != nil {
		t.Fatal(err)
	}
	if es, err := os.ReadDir(outside); err != nil || len(es) != 0 {
		t.Errorf("wrote outside the volume: %v, %v", es, err)
	}
	if b, err := os.ReadFile(filepath.Join(mp, "file")); err != nil || string(b) != "keep" {
		t.Errorf("file = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(mp, "ok")); err != nil {
		t.Error(err)
	}
	if got := runs(); got != "" {
		t.Errorf("runs = %q", got)
	}
	if err := c.EnsureVolumeDirs(context.Background(), "vol", []string{"../x"}, os.Getuid(), os.Getgid(), "img", nil); err == nil {
		t.Error("accepted a path outside the volume")
	}
}

func TestVolumeChownArgs(t *testing.T) {
	want := []string{
		"run", "--rm", "--label", "k=v", "--userns=keep-id", "--user", "0:0", "--network", "none",
		"--cap-drop=all", "--cap-add=CHOWN,DAC_READ_SEARCH", "--security-opt", "no-new-privileges",
		"-v", "vol:/v", "img", "chown", "-h", "1000:1001", "--", "/v/.cache", "/v/.cache/x",
	}
	got := podman.VolumeChownArgs("vol", []string{".cache", ".cache/x"}, 1000, 1001, "img", map[string]string{"k": "v"})
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}
}
