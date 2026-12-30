package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"k8c.io/agent-sandbox/desktop/internal/cli"
	"k8c.io/agent-sandbox/desktop/internal/terminal"
)

// localHost names this machine. Every call names its host, so that remote
// hosts need no new interface (desktop spec 3).
const localHost = "local"

// quitTimeout is how long quitting waits for sessions and their scans.
const quitTimeout = 30 * time.Second

// Events sent to the window.
const (
	outputEvent = "terminal:output"
	exitEvent   = "terminal:exit"
)

// OutputData is outputEvent's data. Output is not always whole UTF-8
// characters, so it is sent as base64.
type OutputData struct {
	ID   string `json:"id"`
	Data string `json:"data"`
}

// ExitData is exitEvent's data.
type ExitData struct {
	ID   string `json:"id"`
	Code int    `json:"code"`
}

// CLIInfo describes the CLI in use.
type CLIInfo struct {
	Path    string `json:"path"`
	Version string `json:"version"`
}

// App is what the window can call. There is deliberately no method that runs
// a command of the window's choice.
type App struct {
	terms *terminal.Manager

	mu     sync.Mutex
	client *cli.Client
}

func newApp(h terminal.Handler) *App {
	return &App{terms: terminal.NewManager(h)}
}

// Connect finds the CLI and checks its version. It can be repeated.
func (a *App) Connect(ctx context.Context) (CLIInfo, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return CLIInfo{}, err
	}
	env, err := cli.LoginEnv(ctx, os.Getenv("SHELL"), home)
	if err != nil {
		return CLIInfo{}, err
	}
	c, err := cli.Find(env)
	if err != nil {
		return CLIInfo{}, err
	}
	v, err := c.CheckVersion(ctx)
	if err != nil {
		return CLIInfo{}, err
	}
	a.mu.Lock()
	a.client = c
	a.mu.Unlock()
	return CLIInfo{Path: c.Path, Version: v}, nil
}

func (a *App) on(host string) (*cli.Client, error) {
	if host != localHost {
		return nil, fmt.Errorf("unknown host %q", host)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.client == nil {
		return nil, errors.New("not connected to agent-sandbox")
	}
	return a.client, nil
}

// Status lists all sandboxes and findings.
func (a *App) Status(ctx context.Context, host string) (cli.Status, error) {
	c, err := a.on(host)
	if err != nil {
		return cli.Status{}, err
	}
	return c.Status(ctx)
}

// StopSandbox stops a sandbox and ends its sessions.
func (a *App) StopSandbox(ctx context.Context, host, root, name string) error {
	c, err := a.on(host)
	if err != nil {
		return err
	}
	return c.Stop(ctx, root, name)
}

// PickProject asks for a project folder and returns "" if none was chosen.
func (a *App) PickProject() (string, error) {
	return application.Get().Dialog.OpenFile().SetTitle("Open project").
		CanChooseFiles(false).CanChooseDirectories(true).PromptForSingleSelection()
}

// OpenSession starts a session in a new terminal and returns its ID.
func (a *App) OpenSession(host, root, name, profile string, cols, rows uint16) (string, error) {
	c, err := a.on(host)
	if err != nil {
		return "", err
	}
	cmd, err := c.SessionCommand(cli.Session{Root: root, Name: name, Profile: profile})
	if err != nil {
		return "", err
	}
	return a.terms.Start(cmd, cols, rows)
}

// WriteTerminal sends keyboard input.
func (a *App) WriteTerminal(id, data string) error { return a.terms.Write(id, []byte(data)) }

// ResizeTerminal sets a terminal's size.
func (a *App) ResizeTerminal(id string, cols, rows uint16) error {
	return a.terms.Resize(id, cols, rows)
}

// AckTerminal reports that n bytes of output have been drawn.
func (a *App) AckTerminal(id string, n int) error { return a.terms.Ack(id, n) }

// CloseSession ends a session. exitEvent follows once its scan is done.
func (a *App) CloseSession(id string) error { return a.terms.Close(id) }

// ServiceShutdown ends all sessions when the app quits.
func (a *App) ServiceShutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), quitTimeout)
	defer cancel()
	return a.terms.CloseAll(ctx)
}

// windowEvents sends terminal output to the window.
type windowEvents struct{}

func (windowEvents) Output(id string, data []byte) {
	application.Get().Event.Emit(outputEvent, OutputData{ID: id, Data: base64.StdEncoding.EncodeToString(data)})
}

func (windowEvents) Exited(id string, code int) {
	application.Get().Event.Emit(exitEvent, ExitData{ID: id, Code: code})
}
