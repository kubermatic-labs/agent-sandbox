package main

import (
	_ "embed"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"k8c.io/agent-sandbox/desktop/internal/backend"
)

// icon is a placeholder until there is a logo.
//
//go:embed packaging/icon.png
var icon []byte

// tray is the optional icon in the system tray. Everything in its menu is also
// in the window, since not every desktop shows tray icons.
type tray struct {
	mu      sync.Mutex
	icon    *application.SystemTray
	running []backend.TraySandbox
	show    func()
	choose  func(action string, s backend.TraySandbox)
}

func (t *tray) set(show bool, running []backend.TraySandbox) {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Wails cannot take an icon out of a Linux tray, so it stays, up to date,
	// until the app ends.
	if !show && (t.icon == nil || runtime.GOOS != "linux") {
		if t.icon != nil {
			t.icon.Destroy()
			t.icon = nil
		}
		return
	}
	if t.icon != nil && slices.Equal(running, t.running) {
		return // replacing the menu would close it under the user's pointer
	}
	t.running = running
	menu := t.menu(running)
	if t.icon != nil {
		t.icon.SetMenu(menu)
		return
	}
	t.icon = application.Get().SystemTray.New()
	t.icon.SetIcon(icon).SetMenu(menu)
	t.icon.SetTooltip("agent-sandbox")
}

func (t *tray) menu(running []backend.TraySandbox) *application.Menu {
	m := application.NewMenu()
	m.Add("Show window").OnClick(func(*application.Context) { t.show() })
	m.AddSeparator()
	if len(running) == 0 {
		m.Add("No running sandboxes").SetEnabled(false)
	}
	for _, s := range running {
		sub := m.AddSubmenu(menuLabel(s.Label()))
		for _, c := range []struct{ label, action string }{{"Open session…", "open"}, {"Stop…", "stop"}} {
			sub.Add(c.label).OnClick(func(*application.Context) {
				t.show()
				t.choose(c.action, s)
			})
		}
	}
	m.AddSeparator()
	m.Add("Quit").OnClick(func(*application.Context) {
		t.show() // the window may ask first
		application.Get().Quit()
	})
	return m
}

// menuLabel escapes the character that marks a keyboard shortcut in Linux tray
// menus.
func menuLabel(s string) string {
	if runtime.GOOS == "linux" {
		return strings.ReplaceAll(s, "_", "__")
	}
	return s
}
