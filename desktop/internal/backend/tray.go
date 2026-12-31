package backend

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"k8c.io/agent-sandbox/desktop/internal/overview"
)

// trayEvent carries a TrayAction to the window.
const trayEvent = "app:tray"

// TraySandbox is a running sandbox in the tray menu.
type TraySandbox struct {
	Host     string `json:"host"`
	HostName string `json:"-"` // "" for this machine
	Root     string `json:"root"`
	Name     string `json:"name"`
}

// TrayAction is what the user chose in the tray menu. The window asks before
// it does anything, as for its own buttons.
type TrayAction struct {
	Action string `json:"action"` // open or stop
	TraySandbox
}

// Label names the sandbox, without characters that could disguise it.
func (s TraySandbox) Label() string {
	label := filepath.Base(s.Root) + " · " + s.Name
	if s.HostName != "" {
		label = s.HostName + ": " + label
	}
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return unicode.ReplacementChar
		}
		return r
	}, label)
}

// ChooseInTray passes a choice in the tray menu to the window.
func ChooseInTray(a *App, action string, s TraySandbox) {
	a.ui.Emit(trayEvent, TrayAction{Action: action, TraySandbox: s})
}

// setRunning remembers the running sandboxes of a host, none if o is nil.
func (a *App) setRunning(host string, o *overview.Overview) {
	name := ""
	if h, err := a.savedHost(host); err == nil {
		name = h.Name
	} else if host != localHost {
		o = nil // removed meanwhile
	}
	var running []TraySandbox
	if o != nil {
		missing := map[string]bool{}
		for _, p := range o.Projects {
			missing[p.Root] = p.Missing
		}
		for _, s := range o.Sandboxes {
			if s.State == "running" && !missing[s.ProjectRoot] {
				running = append(running, TraySandbox{Host: host, HostName: name, Root: s.ProjectRoot, Name: s.Name})
			}
		}
	}
	a.mu.Lock()
	a.running[host] = running
	a.mu.Unlock()
	a.updateTray()
}

// updateTray shows the running sandboxes, this machine's first.
func (a *App) updateTray() {
	st, err := a.saved()
	if err != nil {
		return
	}
	a.mu.Lock()
	all := slices.Clone(a.running[localHost])
	for _, h := range st.Hosts() {
		all = append(all, a.running[h.ID()]...)
	}
	a.mu.Unlock()
	a.ui.SetTray(st.Settings().Tray, all)
}
