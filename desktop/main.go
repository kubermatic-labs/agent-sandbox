// Command agent-sandbox-desktop is the desktop app for agent-sandbox
// (docs/specs/2026-12-30-desktop-ui-design.md).
package main

import (
	"embed"
	"io/fs"
	"log"
	"net/http"

	"github.com/wailsapp/wails/v3/pkg/application"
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
	app := application.New(application.Options{
		Name:     "agent-sandbox",
		Services: []application.Service{application.NewService(newApp(windowEvents{}))},
		Assets: application.AssetOptions{
			Handler:        application.AssetFileServerFS(dist),
			Middleware:     withPolicy,
			DisableLogging: true,
		},
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:                      "agent-sandbox",
		Width:                      1200,
		Height:                     800,
		MinWidth:                   800,
		MinHeight:                  500,
		URL:                        "/",
		DefaultContextMenuDisabled: true,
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
