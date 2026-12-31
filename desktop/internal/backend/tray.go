package backend

import (
	"path/filepath"
	"strings"
	"unicode"

	"k8c.io/agent-sandbox/desktop/internal/overview"
)

// trayEvent carries a TrayAction to the window.
const trayEvent = "app:tray"

// TraySandbox is a running sandbox in the tray menu.
type TraySandbox struct {
	Root string `json:"root"`
	Name string `json:"name"`
}

// TrayAction is what the user chose in the tray menu. The window asks before
// it does anything, as for its own buttons.
type TrayAction struct {
	Action string `json:"action"` // open or stop
	TraySandbox
}

// Label names the sandbox, without characters that could disguise it.
func (s TraySandbox) Label() string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return unicode.ReplacementChar
		}
		return r
	}, filepath.Base(s.Root)+" · "+s.Name)
}

// ChooseInTray passes a choice in the tray menu to the window.
func ChooseInTray(a *App, action string, s TraySandbox) {
	a.ui.Emit(trayEvent, TrayAction{Action: action, TraySandbox: s})
}

// updateTray shows the sandboxes of o, or those of the last call if o is nil.
func (a *App) updateTray(show bool, o *overview.Overview) {
	a.mu.Lock()
	if o != nil {
		missing := map[string]bool{}
		for _, p := range o.Projects {
			missing[p.Root] = p.Missing
		}
		a.running = nil
		for _, s := range o.Sandboxes {
			if s.State == "running" && !missing[s.ProjectRoot] {
				a.running = append(a.running, TraySandbox{Root: s.ProjectRoot, Name: s.Name})
			}
		}
	}
	running := a.running
	a.mu.Unlock()
	a.ui.SetTray(show, running)
}
