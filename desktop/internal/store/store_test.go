package store

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"k8c.io/agent-sandbox/desktop/internal/host"
)

func TestHosts(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	box, other := host.Target{Name: "box"}, host.Target{Name: "box", Port: 2222, KeyFile: "/keys/id"}
	for _, h := range []host.Target{box, other} {
		if err := s.AddHost(h); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range []host.Target{{Name: "box", KeyFile: "/other/key"}, {Name: "-oProxyCommand=x"}} {
		if err := s.AddHost(h); err == nil {
			t.Errorf("%+v: accepted", h)
		}
	}
	for i := range 10 {
		if err := s.AddHostProject(box.ID(), "/src/a", "/src/a/"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddHostProject(box.ID(), "/src/b", "/src/a/8"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveHostProject(box.ID(), "/src/a"); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	h := s.Hosts()
	if len(h) != 2 || h[0].Target != box || h[1].Target != other || !slices.Equal(h[0].Projects, []string{"/src/b"}) || len(s.Projects()) != 0 {
		t.Errorf("%+v", h)
	}
	if r := h[0].Recent; len(r) != maxRecent || r[0] != "/src/a/8" || r[1] != "/src/a/9" || r[2] != "/src/a/7" {
		t.Errorf("%q", r)
	}
	if err := s.RemoveHost(box.ID()); err != nil || len(s.Hosts()) != 1 {
		t.Errorf("%v, %+v", err, s.Hosts())
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"settings":{"theme":"dark","renderer":"dom"},"hosts":[{"name":"-x"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Error("accepted a host that starts with a hyphen")
	}
}

func TestRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "desktop")
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Settings() != (Settings{Theme: "system", Renderer: "dom", Tray: true}) {
		t.Errorf("defaults: %+v", s.Settings())
	}
	want := Settings{CLIPath: "/opt/agent-sandbox", Theme: "dark", Renderer: "webgl"}
	if err := s.SetSettings(want); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/src/a", "/src/b", "/src/a"} {
		if err := s.AddProject(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RemoveProject("/src/b"); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(dir); err != nil {
		t.Fatal(err)
	}
	if s.Settings() != want || !slices.Equal(s.Projects(), []string{"/src/a"}) {
		t.Errorf("%+v %q", s.Settings(), s.Projects())
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("left behind: %v, %v", entries, err)
	}
	if fi, err := entries[0].Info(); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", fi.Mode(), err)
	}
}

func TestRefusesBadSettings(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	before := s.Settings()
	for _, bad := range []Settings{
		{Theme: "dark", Renderer: "dom", CLIPath: "bin/agent-sandbox"},
		{Theme: "pink", Renderer: "dom"},
		{Theme: "dark"},
	} {
		if err := s.SetSettings(bad); err == nil || s.Settings() != before {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestOpenReportsABrokenFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Error("accepted")
	}
}

func TestFailedSaveKeepsTheSettings(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Store{path: filepath.Join(file, "settings.json"), data: data{Settings: defaults()}}
	if err := s.AddProject("/src/a"); err == nil || len(s.Projects()) != 0 {
		t.Errorf("%v, %q", err, s.Projects())
	}
}

func TestDir(t *testing.T) {
	for want, env := range map[string]map[string]string{
		"/home/j/.config/agent-sandbox/desktop": {},
		"/x/agent-sandbox/desktop":              {"XDG_CONFIG_HOME": "/x"},
		"/c/desktop":                            {"XDG_CONFIG_HOME": "/x", "AGENT_SANDBOX_CONFIG_DIR": "/c"},
	} {
		if got := Dir(func(k string) string { return env[k] }, "/home/j"); got != want {
			t.Errorf("%v: %s, want %s", env, got, want)
		}
	}
}
