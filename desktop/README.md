# agent-sandbox-desktop

The desktop app for agent-sandbox. It shows the sandboxes of all projects, opens sessions in terminal tabs, and covers
logs, worktrees, credential profiles and cleanup. It runs the `agent-sandbox` it finds in your `PATH`, or the one set in
its settings, and never touches a sandbox itself.

It is not packaged or released yet. The design is in `docs/specs/2026-12-30-desktop-ui-design.md`.

## Build and run

You need Go, a C compiler (on macOS the Xcode command line tools) and Node 24 or newer. On Linux you also need
WebKitGTK; on Fedora:

```sh
sudo dnf install gcc gtk4-devel webkitgtk6.0-devel nodejs24 nodejs24-npm
```

In the repository root:

```sh
make desktop-build
desktop/dist/agent-sandbox-desktop
```

On macOS the app needs version 26 or newer, as Apple `container` does.

`make desktop-test` and `make desktop-lint` check the code. `go test -tags integration ./test` in `desktop/` runs the
backend against a real sandbox.

## Results so far

These measurements are from the prototype, which had to show whether Wails is good enough (section 2.2 of the design).
They were made in a Fedora 45 container with WebKitGTK 2.54, X11 on a virtual screen, software rendering and a stand-in
for the CLI:

| Check | Result |
|---|---|
| Print 50 MB | 10 seconds; the window keeps working |
| Ctrl-C while printing | Takes effect after 80 ms |
| Four sessions printing at once | A dialog opens in about 0.5 seconds |
| Quit with four busy sessions | All four end and finish their scan |
| Network ports | The app opens none |
| First dialog | About 3 seconds the first time the app ever runs, 0.3 seconds after a restart |

The slow first dialog is not the app: the dialog is in the page after 34 ms. The graphics driver (Mesa) then compiles its
shaders, here without a graphics card, and keeps them in `~/.cache/mesa_shader_cache`. With that cache turned off, every
start is slow again. The delay on a real graphics card is still to be measured.

Not tested yet, so the choice between Wails and Electron is still open:

- a real desktop with Wayland, a graphics card, and an NVIDIA card in particular
- the window on macOS; CI builds the app there and runs its unit tests
- a full session with `claude` and `opencode`, including mouse, paste and input methods

The design for remote hosts, sessions in tmux over SSH, was tested without the app and works. Section 5.7 of the design
has the results.
