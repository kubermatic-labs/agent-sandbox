// Command agent-sandbox-desktop is the desktop app for agent-sandbox
// (docs/specs/2026-12-30-desktop-ui-design.md).
package main

import (
	"embed"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"k8c.io/agent-sandbox/desktop/internal/backend"
)

//go:embed all:frontend/dist
var assets embed.FS

// contentSecurityPolicy allows only the app's own files. xterm.js and the UI
// kit need inline styles.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"font-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func main() {
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		log.Fatal(err)
	}
	service := backend.New(desktop{})
	app := application.New(application.Options{
		Name:     "agent-sandbox",
		Services: []application.Service{application.NewService(service)},
		Assets: application.AssetOptions{
			Handler:        application.AssetFileServerFS(dist),
			Middleware:     withPolicy,
			DisableLogging: true,
		},
		Mac:        application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		ShouldQuit: func() bool { return backend.MayQuit(service) },
		// A signal, for example at logout, cannot wait for an answer.
		DisableDefaultSignalHandler: true,
	})
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-signals
		signal.Stop(signals) // a second one ends the app at once
		service.Quit(false)
	}()
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:                      "agent-sandbox",
		Width:                      1200,
		Height:                     800,
		MinWidth:                   800,
		MinHeight:                  500,
		URL:                        "/",
		DefaultContextMenuDisabled: true,
	})
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !backend.MayQuit(service) {
			e.Cancel()
		}
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

func withPolicy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// desktop is the backend's UI.
type desktop struct{}

func (desktop) Emit(name string, data any) { application.Get().Event.Emit(name, data) }

func (desktop) PickFolder(title string) (string, error) {
	return application.Get().Dialog.OpenFile().SetTitle(title).
		CanChooseFiles(false).CanChooseDirectories(true).PromptForSingleSelection()
}

func (desktop) OpenURL(url string) error { return application.Get().Browser.OpenURL(url) }

func (desktop) Quit() { application.Get().Quit() }
