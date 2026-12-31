// Package store keeps the app's settings, the remote hosts and the folders the
// user has opened, inside the CLI's config directory (desktop spec 5.6). The CLI refuses
// projects that overlap this directory, so an agent cannot change the file.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"k8c.io/agent-sandbox/desktop/internal/host"
)

// maxRecent is how many recent folders are kept per host.
const maxRecent = 8

// Settings are what the user can change in the app.
type Settings struct {
	CLIPath  string `json:"cliPath"`  // "" means the first in PATH
	Theme    string `json:"theme"`    // system, light or dark
	Renderer string `json:"renderer"` // dom or webgl
	Tray     bool   `json:"tray"`
}

func defaults() Settings { return Settings{Theme: "system", Renderer: "dom", Tray: true} }

func (s Settings) validate() error {
	if s.CLIPath != "" && !filepath.IsAbs(s.CLIPath) {
		return fmt.Errorf("the CLI path %q is not absolute", s.CLIPath)
	}
	if !slices.Contains([]string{"system", "light", "dark"}, s.Theme) {
		return fmt.Errorf("unknown theme %q", s.Theme)
	}
	if !slices.Contains([]string{"dom", "webgl"}, s.Renderer) {
		return fmt.Errorf("unknown renderer %q", s.Renderer)
	}
	return nil
}

// Host is a remote host. Its paths mean nothing on this machine.
type Host struct {
	host.Target
	Projects []string `json:"projects"` // roots of opened folders
	Recent   []string `json:"recent"`   // folders chosen before, newest first
}

type data struct {
	Settings Settings `json:"settings"`
	Projects []string `json:"projects"` // roots of opened folders
	Hosts    []Host   `json:"hosts,omitempty"`
}

// Store is the app's file. Its methods can be called concurrently.
type Store struct {
	path string
	mu   sync.Mutex
	data data
}

// Dir returns the app's directory for the user's environment, which lookup
// reads. It follows the CLI's rules.
func Dir(lookup func(string) string, home string) string {
	if d := lookup("AGENT_SANDBOX_CONFIG_DIR"); filepath.IsAbs(d) {
		return filepath.Join(d, "desktop")
	}
	base := lookup("XDG_CONFIG_HOME")
	if !filepath.IsAbs(base) {
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "agent-sandbox", "desktop")
}

// Open reads the app's file in dir. A missing file means the defaults.
func Open(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "settings.json"), data: data{Settings: defaults()}}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.path, err)
	}
	if err := s.data.Settings.validate(); err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.path, err)
	}
	for _, h := range s.data.Hosts {
		if err := h.Validate(); err != nil {
			return nil, fmt.Errorf("reading %s: %w", s.path, err)
		}
	}
	return s, nil
}

// Settings returns the current settings.
func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.Settings
}

// SetSettings saves n.
func (s *Store) SetSettings(n Settings) error {
	if err := n.validate(); err != nil {
		return err
	}
	return s.change(func(d *data) { d.Settings = n })
}

// Projects returns the folders the user has opened.
func (s *Store) Projects() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.data.Projects)
}

// AddProject remembers a folder.
func (s *Store) AddProject(root string) error {
	return s.change(func(d *data) {
		if !slices.Contains(d.Projects, root) {
			d.Projects = append(slices.Clone(d.Projects), root)
		}
	})
}

// RemoveProject forgets a folder. It deletes nothing else.
func (s *Store) RemoveProject(root string) error {
	return s.change(func(d *data) {
		d.Projects = slices.DeleteFunc(slices.Clone(d.Projects), func(p string) bool { return p == root })
	})
}

// Hosts returns the remote hosts.
func (s *Store) Hosts() []Host {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.data.Hosts) // changes replace a host's lists as a whole
}

// AddHost remembers a remote host.
func (s *Store) AddHost(t host.Target) error {
	if err := t.Validate(); err != nil {
		return err
	}
	for _, h := range s.Hosts() {
		if h.ID() == t.ID() {
			return fmt.Errorf("%s is already in the list", t.Name)
		}
	}
	return s.change(func(d *data) { d.Hosts = append(slices.Clone(d.Hosts), Host{Target: t}) })
}

// RemoveHost forgets a remote host and its folders.
func (s *Store) RemoveHost(id string) error {
	return s.change(func(d *data) {
		d.Hosts = slices.DeleteFunc(slices.Clone(d.Hosts), func(h Host) bool { return h.ID() == id })
	})
}

func (s *Store) changeHost(id string, f func(*Host)) error {
	return s.change(func(d *data) {
		d.Hosts = slices.Clone(d.Hosts)
		for i := range d.Hosts {
			if d.Hosts[i].ID() == id {
				f(&d.Hosts[i])
			}
		}
	})
}

// AddHostProject remembers a project on a remote host, and the folder the user
// chose to open it.
func (s *Store) AddHostProject(id, root, folder string) error {
	return s.changeHost(id, func(h *Host) {
		if !slices.Contains(h.Projects, root) {
			h.Projects = append(slices.Clone(h.Projects), root)
		}
		recent := append([]string{folder}, slices.DeleteFunc(slices.Clone(h.Recent), func(p string) bool { return p == folder })...)
		h.Recent = recent[:min(len(recent), maxRecent)]
	})
}

// RemoveHostProject forgets a project on a remote host. It stays among the
// recent folders.
func (s *Store) RemoveHostProject(id, root string) error {
	return s.changeHost(id, func(h *Host) {
		h.Projects = slices.DeleteFunc(slices.Clone(h.Projects), func(p string) bool { return p == root })
	})
}

// change applies f and replaces the file in one step.
func (s *Store) change(f func(*data)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.data
	f(&next)
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "settings-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone once renamed
	_, err = tmp.Write(append(b, '\n'))
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return err
	}
	s.data = next
	return nil
}
