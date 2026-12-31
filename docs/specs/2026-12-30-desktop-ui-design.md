# agent-sandbox desktop: design

Date: 2026-12-30
Status: draft for review; phases 1 to 4 are implemented, except for what section 10 lists as open
Builds on: [agent-sandbox design](2026-11-12-agent-sandbox-design.md), cited below as "main spec"

## 1. Purpose

`agent-sandbox-desktop` is a graphical app for agent-sandbox. It shows every sandbox on this machine and on remote
hosts, opens agent sessions in terminal tabs, and covers the maintenance commands. It is a front end for the
`agent-sandbox` CLI, which stays complete on its own and remains the only code that touches a sandbox.

### Goals

- See all sandboxes across projects: state, uptime, sessions, staleness, git mode.
- Start a session in a project, use it in a terminal tab, and stop its sandbox.
- Surface what is easy to miss in a shell: post-session findings, stale sandboxes, blocked domains.
- Manage worktrees, credential profiles and cleanup.
- Do all of this on remote machines over SSH, with sessions that keep running after a disconnect (5.7).
- Weaken no isolation property of the main spec.
- Install everything from one download, including the CLI and the container runtime (section 9). This follows the first
  release.

### Non-goals

- Shipping our own container runtime or a shared Linux VM. The installer brings in podman or Apple `container` as their
  projects publish them (9.1).
- Multi-user use, Windows and Intel Macs, as in the main spec.
- Making services on a remote host reachable locally (port forwarding), and syncing files or settings between hosts.
- Managing containers that do not belong to agent-sandbox.
- Local sessions that survive closing the app (5.4). Remote sessions do (5.7).
- A code editor, diff viewer or chat interface for agents.

## 2. Decisions

| Decision | Choice | Main reason |
|---|---|---|
| Integration | Run the CLI as a subprocess | Isolation logic stays in one place (2.1) |
| Framework | Wails v3, with Electron as the fallback | Go backend, small package (2.2) |
| Frontend | React and TypeScript on `@kubermatic/ui-kit`, plus xterm.js | Same look and components as other Kubermatic products (2.4) |
| Transport | Wails in-process bindings, no listening socket | A sandbox can reach host ports in `open` mode (6.1) |
| Location | `desktop/` in this repository, own Go module | CLI and app change together; dependencies stay apart |
| Remote hosts | The system's `ssh` runs the CLI on the host | Uses the user's SSH setup; isolation stays on the host (5.7) |
| CLI binary | One CLI per machine, shared by shell and app | A second binary makes sandboxes look stale (2.3) |
| Installer | One download per platform that brings in the runtime | Nothing to set up by hand (9) |

### 2.1 Why not import `internal/app`

- On Linux the running executable is staged into the sandbox and becomes its `_init`. If the app imported the package,
  that would be the desktop binary, which is linked against GTK and WebKit through cgo. The guest binary must be
  static.
- `internal/app` resolves the project from the process working directory and uses the process's stdin, stdout and
  stderr. One app process serves many projects.
- A session has to outlive a cancelled context so that the post-session scan runs (main spec 7). One CLI process per
  session already guarantees this.

Reading podman or Apple `container` directly is ruled out too: labels, staleness and session counting would then exist
twice.

### 2.2 Framework

Wails v3 is a stable release with system tray and multi-window support. It renders with the platform webview: WebKitGTK
on Linux and WKWebView on macOS.

The main risk is terminal quality on WebKitGTK. Tauri, which uses the same webview, documents [blank windows and
rendering faults](https://v2.tauri.app/develop/debug/linux-graphics/) on some Linux setups, mostly with NVIDIA GPUs.
The app therefore uses the xterm.js DOM renderer on Linux by default, with WebGL as an opt-in setting.

Phase 2 decides whether to keep Wails. It has to pass all of these on Fedora (Wayland) and macOS 26:

1. `claude` and `opencode` are usable for a full session, including resize, mouse, paste, Unicode and IME input.
2. Printing a 50 MB file does not freeze the window, and Ctrl-C takes effect within one second.
3. Four busy terminal tabs stay responsive.
4. The app starts and draws on one NVIDIA machine.
5. The UI kit's components look and work as in its catalogue, including overlays and copy buttons (2.4).

If one of these fails and has no reasonable fix, the app moves to Electron. The CLI contract (section 4) and the
TypeScript frontend carry over; the Go backend would be rewritten.

### 2.3 One CLI binary

`status` marks a sandbox stale when it was started by a different agent-sandbox binary. A private copy inside the app
would make sandboxes started from the shell look stale in the app, and the reverse. The installer therefore puts the CLI
in a normal `PATH` directory, where the shell and the app use the same file.

Lookup order: the path in the app's settings, then the user's `PATH` (section 5.5). The result is an absolute path with
symlinks resolved. If `PATH` holds several CLIs, for example an older one from `go install`, the app uses the first, as
the shell does, and shows a warning that lists them all. If it finds none, it shows the setup page (9.4). It refuses a
binary located inside a known project root, because an agent could have written it. The app cannot check this on a
remote host. There it runs the CLI that the user's login shell finds, as in a shell, and that CLI itself refuses to mount
directories of its `PATH`.

### 2.4 Frontend and UI kit

The frontend is built on the [Kubermatic UI kit](https://github.com/kubermatic/ui-kit)
([catalogue](https://ui-kit-kubermatic.netlify.app/)). It is a React 19 and Tailwind CSS 4 library under Apache-2.0,
published on npm as `@kubermatic/ui-kit`. That makes React the framework for the app.

| Need | From the kit |
|---|---|
| Window frame, navigation, session tabs | `AppShell`, `AppHeader`, `Sidebar`, `Tabs` |
| Sandboxes, hosts, profiles, cleanup lists | `ListPage`, `DataTable`, `StatusBadge` |
| Project page | `DetailPage`, `DescriptionList`, `Card` |
| Destructive actions (6.1) | `ConfirmDialog`, with a typed name when agent history or uncommitted changes are lost |
| Setup page, add host | `Field`, `Input`, `Select`, `Alert`, `CodeBlock` |
| Loading, empty and failed states | `Skeleton`, `EmptyState`, `ErrorState`, `Toast` |

Status tones are the same everywhere: running is `success`, starting is `pending`, stopped is `neutral`, stale is
`warning`, and findings or a failed start are `error`. A tone always comes with a text label.

- **Colours and components:** the app uses the kit's semantic tokens and defines no colours of its own.
  Light, dark and system themes come from the kit's `ThemeProvider`, and the choice is kept in the app's settings.
  `make desktop-lint` checks the colours with the rule from `@kubermatic/eslint-config`.
- **Missing parts:** the kit has no terminal, diff view, log view or folder picker. The app builds these from the kit's
  tokens. Parts that other products could use are proposed to the kit instead of being copied into the app.
- **Terminal:** xterm.js takes its background, text, cursor and selection from the kit's tokens. The 16 ANSI colours are
  a fixed palette per theme, checked for contrast.
- **Fonts:** the kit names Ubuntu and Roboto but does not load them. The app embeds both, with their licenses, because
  it loads nothing from the network.
- **Logo:** the kit contains no artwork, so the app supplies its own logo and icon through the kit's `Brand` setting.
- **Version:** the kit is before 1.0, so the app pins an exact version and updates it on purpose. Building the frontend
  needs Node 24 or newer. Users do not need Node.

The kit's browser tests run in Chromium only, while Wails uses WebKit. Phase 2 therefore checks the kit on the oldest
WebKitGTK we support and on macOS 26. The checks include the clipboard, which webviews can restrict, and the content
security policy (6.1).

## 3. Architecture

```
agent-sandbox-desktop
  frontend (React and @kubermatic/ui-kit in the webview)
      │  Wails bindings: typed calls and events, in-process
  backend (Go)
      ├─ cli       runs `agent-sandbox … --json`, decodes it, applies timeouts
      ├─ host      where a command runs: local subprocess or ssh
      ├─ overview  merges the CLI's status with the opened projects
      ├─ setup     checks the runtime for the setup page (9.4)
      ├─ terminal  host PTY per tab, runs interactive CLI commands
      └─ store     hosts, recent projects and app settings
             ├─ local:   agent-sandbox CLI               →  podman / Apple container
             └─ remote:  ssh  →  agent-sandbox CLI there  →  podman
```

- Every call names its host, from phase 2 on, so remote hosts need no redesign. A project is identified by host and
  root: the CLI's project ID comes from the path, so two hosts can report the same one.
- The backend builds every argv from typed values, never as a shell string. `ssh` always involves the remote shell,
  which 5.7 deals with. Bindings are specific, such as `StopSandbox(host, projectRoot, name)`. There is no "run this
  host command" binding.
- User-supplied names are validated with the CLI's own patterns before use, and the CLI validates them again.
- No daemon and no background service. The app does nothing after it quits.

```
desktop/
  go.mod               # k8c.io/agent-sandbox/desktop
  main.go
  internal/{backend,cli,host,overview,setup,store,terminal}   # host runs commands here or over ssh
  frontend/
  packaging/
```

The nested module path would technically allow imports of `k8c.io/agent-sandbox/internal/...`. A lint rule forbids
them.

## 4. CLI changes

These come first and are useful for scripting without the app.

### 4.1 JSON output

`--json` is added to `status`, `worktree list`, `profiles` and `prune --dry-run`. Rules:

- stdout holds exactly one JSON object with `"version": 1`, or nothing on an error. Diagnostics go to stderr, and the
  exit code keeps its meaning.
- Fields may be added within a version. Removing a field or changing its meaning increments the version.
- Unknown values are `null`, never a placeholder. Empty lists are `[]`.
- Times are RFC 3339 in UTC.
- Secret values never appear. `profiles --json` carries variable names only, like the text output.

`status --all --json`:

```json
{
  "version": 1,
  "sandboxes": [
    {
      "name": "default",
      "projectId": "…",
      "projectRoot": "/home/jane/src/shop",
      "containerId": "…",
      "state": "running",
      "startedAt": "2026-12-30T09:12:44Z",
      "exitCode": null,
      "sessions": 1,
      "stale": false,
      "gitMode": "ro"
    }
  ],
  "volumes": [{ "projectId": "…", "names": ["…"] }],
  "findings": [
    { "projectId": "…", "path": "/home/jane/src/shop/tools/.envrc", "reason": "…" }
  ]
}
```

- `containerId` is the full ID. `exitCode` is `null` while running and when the engine cannot tell.
- `findings` lists recorded post-session findings whose path still exists. Without `--all`, everything is limited to
  the current project, and `volumes` is omitted, as in the text output. Instead `projectId` and `projectRoot` name the
  project, which the app needs when the user opens a subfolder or a project without a sandbox.

The other commands:

- `worktree list --json`: `name`, `branch`, `ahead`, `dirty`, `running` and `path`. `ahead`, `dirty` and
  `running` can be `null`.
- `profiles --json`: `name`, `variables` and `invalid`.
- `prune --dry-run --json`: `remove`, `keep` and `unknownProjects`, with kind, name, project, whether a running sandbox
  is stopped, and the reason for kept items; plus `planId` (4.3).

### 4.2 Other additions

| Change | Why |
|---|---|
| `version [--json]` | There is no version command. The app needs the CLI version and its JSON version. |
| `logs [-n NAME] [--tail N]` | Shows the network ruleset, proxy denials and why a sandbox stopped, without calling the engine. |
| `status --all` works in any directory | It resolves the current project first, so it fails in `$HOME`. `prune --all-projects` already avoids this. |
| `trust --json` | Reports `trusted`, `untrusted` or `absent`, plus diff and summary when untrusted. Never changes anything, and exits 0 for each state. |
| SIGHUP cancels startup like SIGTERM | See below. |
| `_remote` (hidden, phase 4) | Runs CLI commands and keeps sessions for an app connected over SSH (5.7). `_remote-session` is the process of such a session. |

**SIGHUP.** The main command turns SIGINT and SIGTERM into a clean cancellation during startup. SIGHUP is forwarded
while a session runs, but otherwise keeps its default action and kills the CLI. Closing a terminal during startup can
therefore leave a container and staged copies behind, and a SIGHUP during the post-session scan ends the scan. This
already affects ordinary terminals, and the app would make it more common. SIGHUP gets the same handling as SIGTERM,
except that a repeated SIGHUP does not end the cleanup, since closing one terminal can send several. Under `nohup` it
stays ignored.

### 4.3 Confirmed prune

Between a dry run and `prune --yes`, more resources can become removable. A dialog that lists three items could then
delete four. `prune --dry-run --json` returns `planId`, a hash over the kind, reference and stop flag of every item to
remove. `prune --yes --expect-plan ID` plans again and removes nothing if the plan no longer matches. The app always
passes it, and shows the new list on a mismatch. The existing re-check under the prune lock stays.

### 4.4 Compatibility

The app checks `version --json` (`version` is the JSON version, `cliVersion` the CLI's) at startup and when the CLI file
changes. With an unsupported JSON version, or a CLI without the command, it shows the setup page (9.4). It never parses
the text output. Remote hosts are updated at their own pace, so from phase 4 on the app supports the current and the
previous JSON version.

## 5. App behaviour

### 5.1 Screens

| Screen | Content | Actions |
|---|---|---|
| Sandboxes | All sandboxes grouped by host and project; findings and stale badges | New session, stop, logs |
| Project | Sandboxes, worktrees, trust state, findings | Open session, build, init, review trust |
| Terminal | Tabs, one per session | Close, restart |
| Credentials | Profile and variable names | Log in, log out |
| Cleanup | Prune plan by kind | Choose scope, remove |
| Hosts | Remote hosts with connection state | Add, connect, disconnect, set up, remove |
| Settings | CLI path, theme, renderer, tray, CLI and engine diagnostics | |

The tray menu lists running sandboxes, with open and stop actions that ask in the window first. GNOME needs an extension
to show tray icons, so nothing is available only from the tray. Closing the window quits the app even with a tray icon.
On Linux, Wails cannot take the icon away again, so turning it off takes effect at the next start.

A new session offers a shell, `claude`, `opencode` and `pi`, never a free command. The keychain is read only when the
Credentials screen or the dialog for a new session needs it, because reading it can ask the user to unlock it.

### 5.2 Projects

The CLI keeps no list of projects. The app shows the union of project roots reported by `status --all --json` and the
folders the user has opened in the app. Opening a folder inside a project opens that project. Removing a project from
the list deletes nothing. A project whose folder is gone is shown as deleted and offers only cleanup, because the other
commands need the folder. On a remote host the app asks for each project's folder through `_remote`, at most once a
minute, and counts it as gone only if the host says that it does not exist.

### 5.3 Refreshing

- The frontend asks for all refreshes. `status --all --json` runs every 3 seconds while the window is focused, every 30
  seconds otherwise, and right after an action.
- Refreshes never overlap. Each has a 15-second timeout. A failure keeps the last data and marks it as outdated with
  its age.
- Session counts cost one engine call per running sandbox. With ten running sandboxes on Linux a refresh took 1.7 seconds
  (median of 20, podman 5.7). The pause after a refresh is therefore at least three times as long as the refresh took.
  Apple `container` is still to be measured.
- Worktree, profile, trust and prune data is loaded when its screen opens.

### 5.4 Local sessions

A session tab runs `agent-sandbox -n NAME [--profile P] [--git M] [-- CMD]` in a new host PTY, with the project root as
its working directory. Image builds, trust prompts, warnings and exit codes behave as in a shell.

- **Closing a tab** asks for confirmation while the session runs. The backend then sends SIGTERM to the CLI and keeps
  reading the PTY until the CLI exits, so the post-session scan completes.
- **Quitting** does the same for all tabs and shows progress. The user can force it, after a warning that the scan may
  not run.
- **If the app crashes**, the PTY closes and the CLI receives SIGHUP, which is why 4.2 needs that change.
- After a session ends, the app refreshes and shows new findings outside the terminal. Findings count as new if they were
  not there at an earlier refresh since the app started.
- Sessions on remote hosts that run in tmux are only detached (5.7). Quitting neither asks about them nor waits.

The agent process has to end with the CLI. Otherwise closing a tab would leave an agent working unseen, and the scan
would run while it can still write files. Ending the engine's exec client is not enough, so the CLI ends the session's
processes in the sandbox itself before the scan (main spec 4.3). This works with podman 5.7 for SIGTERM and SIGHUP.
Phase 2 must still verify it with a real agent and on Apple `container`. If the CLI warns that it could not end the
session, the app says so and offers to stop the sandbox.

### 5.5 Environment

Apps started from the macOS Dock or a Linux desktop often have a shorter `PATH` than the user's shell. This matters for
more than finding programs: the CLI refuses read-write mounts that overlap `$PATH` directories, so a shorter `PATH`
would weaken that check.

The backend reads the environment once at startup from the user's login shell, started in `$HOME` with a 10-second
timeout, and passes it to every CLI call. If that fails, the app shows an error with a retry, and does not start
sessions until it succeeds. Settings can override the CLI path but not skip this step.

### 5.6 Stored data

Settings, hosts and recent projects are stored in `desktop/` inside the agent-sandbox config directory, normally
`~/.config/agent-sandbox/desktop/`. The CLI already refuses project roots that overlap this directory, so an agent
cannot change the configured CLI path from a project. The app stores no secrets, terminal output or commands.

### 5.7 Remote hosts

A remote host is a machine with its own agent-sandbox CLI and podman, reached over SSH. Sandboxes, projects, trust
approvals and credentials live there. The app only runs the CLI and shows the result. The model is Claude Desktop's
[SSH sessions](https://code.claude.com/docs/en/desktop-ssh.md): add a host, pick a folder, work, disconnect, come back.

**Scope.** Phase 4 supports Linux hosts. macOS hosts follow once a test shows that Apple `container` and its service
work from an SSH login. The app needs no local runtime for remote work, so a Mac without `container` can manage a Linux
server.

**Adding a host.** The user enters a name from `~/.ssh/config` or `user@host`, with optional port and key file. Any
other option belongs in the SSH config. The first connection runs `ssh` in a terminal tab, so host key questions,
passwords and one-time codes are asked by `ssh` itself. The app never sees or stores them and never accepts a host key
on its own.

**Projects.** The user picks a folder in a dialog that lists directories on the host through `_remote`, or types a path.
Recent folders are remembered per host.

**Connection.** The app runs the system's `ssh`, so the user's config, keys, agent and jump hosts work.

- One connection per host is shared by all commands through OpenSSH's connection sharing. The control socket is created
  by `ssh` in a directory that only the user can access.
- Agent, X11 and port forwarding, `LocalCommand` and `RemoteCommand` are always turned off. The remote host gets no way
  back to the local machine.
- Background commands use `BatchMode`, so they fail instead of asking. The host is then shown as disconnected, with a
  connect button.
- Host names starting with `-` are refused, and `--` ends the options.
- After a failed login or a changed host key the app does not try again by itself, because servers lock out users who
  fail often. The user connects again. A changed key can only be replaced outside the app, with `ssh-keygen -R`.
- The shared connection ends when the app quits, or five minutes after the last command if the app crashes.

**Running commands.** `ssh` passes its command to the remote user's shell as one string, and that shell also starts
without the user's login `PATH`. The app therefore encodes working directory and arguments as one base64url word, which
no shell interprets, and runs `agent-sandbox _remote WORD` in a login shell. `_remote` decodes it, changes the
directory and runs one of a fixed list of CLI commands. The login shell supplies the full `PATH` that the mount check
needs (5.5). Startup files may print text of their own, so `_remote` starts its output with a random marker from the
request, and the app ignores everything before it. The login shell is not interactive, so a `PATH` that only `.bashrc` or
`.zshrc` sets is not seen. bash, dash, zsh and fish work; shells with another syntax, such as tcsh, do not.

**Sessions keep running.** An agent must not stop because a laptop went to sleep.

- `_remote` starts each session in tmux on the host, and the tab attaches to it. The CLI runs inside, so its
  post-session scan completes without the app. tmux does not read the user's or the system's configuration.
- Each session has a tmux server of its own, with its socket in the CLI's runtime directory. Sessions therefore cannot
  affect each other, and each keeps the environment of the login that started it.
- Losing the connection, closing the laptop and quitting the app only detach. After reconnecting, the app lists the
  running sessions and attaches again. Output beyond tmux's history is lost.
- Closing a tab offers **Disconnect** (the default) and **End session**, which sends SIGTERM to the CLI as in 5.4.
- The CLI records each session in its data directory: id, project, arguments, start and exit code. The session's process
  holds a lock while it lives, so after a crash or a reboot the session counts as ended, with exit code -1. Records of
  ended sessions are removed after 7 days, or earlier by the app.
- The last screen of an ended session is shown after tmux is gone, because it holds the CLI's errors and scan warnings.
  It is kept in the runtime directory with the record's lifetime, so it is also shown when the user comes back later.
- systemd can stop a user's processes, including rootless podman, when the last login ends. Sessions therefore start in
  a scope of the user's service manager instead of the SSH login, and the host needs lingering (`loginctl
  enable-linger`). The setup page checks this. Without tmux or lingering, the app warns before each session that it
  ends with the connection.

**The `_remote` request.** WORD is one JSON object: `version`, `marker`, `op`, `dir`, `args` and `id`. Unknown fields,
versions and operations are refused, and so is every argument that does not have the fixed shape of its command. An
invalid request ends with exit code 2 before the marker.

| Operation | Does |
|---|---|
| `run` | One command of a fixed list that never asks: `version`, `status`, `worktree list`, `profiles` and `trust` with `--json`, `stop`, `logs`, `worktree rm`, `logout`, and `prune` as a dry run or with the ID of a plan. It reads no input, but ends when its input ends: `sshd` sends no signal to a command without a terminal. As in section 7, a query ends with its children, and a change finishes its step |
| `task` | `build`, `init`, `trust` or `login` in the terminal; ends with the connection |
| `start`, `attach` | A session in tmux. They exit with the session's exit code, or 0 after a detach |
| `sessions`, `end`, `forget` | List the sessions, send SIGTERM to one's CLI, remove an ended one's record |
| `dirs`, `check` | Directories for the folder dialog; the tmux version, the service manager and lingering |

`task`, `start` and `attach` refuse to run without a terminal, so trust is never approved without one. A session starts a
shell, or the config's `command`, or one of the agents in 5.1. On macOS `start` fails for now.

**Refreshing.** Each host is polled on its own, so a slow host does not delay others. After a failure the interval
grows from 5 seconds to one minute. The last data stays visible, marked as outdated, and actions are disabled while
disconnected. A command that is cancelled or takes too long also ends on the host: `_remote run` ends it when its input
ends, in the same way as section 7 says for local ones.

**Setup.** The setup page (9.4) runs the same checks on the host, plus tmux and lingering. It can install or update the
CLI in `~/.local/bin` from the release archive, checked against its checksum, after a click. Steps that need root are
shown as commands to copy; the app does not run them. The installation runs the downloaded CLI once to see whether it
knows `_remote`, and changes nothing if it does not. Version 0.2.0 does not, so until the next release the CLI has to be
built from source. The checksum comes from the same place as the archive, so it finds a damaged download, not a forged
release.

**Credentials.** Profiles are stored in the remote host's keychain, and `login` runs there. Servers without a desktop
session often have no usable keychain. The app then points to `secrets.env` on that host. Local profiles are never
copied.

**Test result.** Phase 2 tested this design with tmux 3.6 over a local SSH connection and a real podman sandbox. tmux
does not get in the way, so a session holder in the CLI is not needed.

- Resize, true colour, mouse events, pasting several lines, a dropped connection and a second attach at another size
  work, also while the first connection hangs. The command in the sandbox keeps running while disconnected.
- `claude` and `opencode` draw correctly, follow a resize and come back after a dropped connection. Both were tested up
  to their first screen, without signing in.
- tmux must run with `-u`. Without it, a login that sets no locale shows `_` instead of non-ASCII characters.
- tmux's own configuration turns the status line and all key bindings off, and the mouse, focus events and RGB colours
  on. The wheel scrolls through tmux's history where the program does not use the mouse. `window-size latest` makes the
  size follow the client used last.
- Clipboard writes and tmux's passthrough of escape sequences are off. tmux before 3.3 cannot turn the second one off and
  counts as missing.
- Sessions work when tmux is started with `systemd-run --user --scope`. Stopping that unit ends the command in the
  sandbox, and the scan runs.
- `sessions` in `status --json` counts all processes in the sandbox, so the app takes its list of sessions from
  `_remote`.

The app was tested against an unprivileged `sshd` with `_remote`, tmux 3.8 and a stand-in for the CLI: a tab attaches
again by itself after a lost connection, and sessions go on after the app quit.

A VM with Fedora 44 was tested as the host, too (section 8). A login with a password through PAM works, and the app does
not ask again until it disconnects. After the last logout a session goes on with lingering. Without it, systemd ends the
session about 10 seconds later, and the app lists it as ended with exit code 129. That is also the code after a reboot;
after a power loss it is -1.

Still open: a real network with delays, and a full session with a signed-in agent.

## 6. Security

The adversary is still the agent. The app adds a new surface: agent-controlled text shown in a program with host
access.

### 6.1 Rules

1. **No listening TCP ports**, on any host. In `open` mode a sandbox can reach the host it runs on. The only Unix
   sockets are those of `ssh` and the remote tmux (5.7), in directories that only the user can access and that are
   never mounted.
2. **No remote content.** All assets are embedded. The content security policy allows only the app's own origin,
   navigation is blocked, and developer tools are off in release builds. Inline scripts are forbidden. Inline styles are
   allowed if xterm.js or the UI kit need them.
3. **All CLI data is untrusted text**, local or remote. Paths from a remote host are never used as local paths. Paths,
   branch names, logs, findings and diffs are rendered as text, never HTML, with control and bidirectional characters
   made visible. A lint rule forbids `dangerouslySetInnerHTML`.
4. **Terminal output has no side effects.** Clipboard writes (OSC 52) are off. Links are not opened at all. If that
   changes, they open only after a confirmation that shows the full URL, and only for `http` and `https`.
5. **Terminal output cannot imitate the app.** Titles set by the terminal never replace the project and sandbox name.
   Dialogs are drawn outside the terminal area.
6. **Pasting several lines** asks first, unless the program enabled bracketed paste.
7. **Destructive actions** name what is lost: a forced stop ends sessions, a home volume holds agent history, and a
   forced worktree removal discards changes.

### 6.2 Trust

Approval is the gate that keeps an agent from changing its own sandbox configuration. The main spec requires a terminal
for it (3.4).

- **Until phase 6**, `agent-sandbox trust` runs in a terminal tab, on whichever host the project is. The trust rules do
  not change.
- **Phase 6** may add a native dialog. It shows the diff and summary from `trust --json`, which then also returns the
  hash of the reviewed copy. `trust --approve-hash HASH` stages the directory again and approves only if the hash still
  matches.

The second form allows approval without a terminal, so a script could approve without anyone reading the diff. That is
a change to the main spec. It is accepted in principle and still needs its own security review before phase 6. The app
must never approve automatically or offer "always trust".

### 6.3 Credentials

`login` runs in a terminal tab, so values go directly from the PTY to the CLI's hidden prompt. The frontend carries the
keystrokes but never stores or logs them. A native form is not planned.

### 6.4 Residual risks

- A flaw in the webview or terminal emulator could be triggered by agent output and would run with the user's rights.
  Ordinary terminal emulators carry the same kind of risk. Dependencies are pinned and updated regularly.
- A process already running as the user can control the app, as it can the CLI.
- Someone who controls a remote host controls the sandboxes and credentials on it, and what the app shows for it. They
  get no access to the local machine or other hosts beyond the first risk above. Users should add only hosts they
  trust.
- Remote sessions run without anyone watching. The sandbox limits are the same, but a mistake is noticed later.
- An agent can print a convincing fake prompt inside its own terminal, as in any terminal.

## 7. Errors

| Situation | Behaviour |
|---|---|
| CLI missing or too old | Setup page (9.4) |
| Engine missing, too old or not running | Setup page (9.4) with the CLI's message |
| Command fails | Its stderr with a copy button; no automatic retry |
| Command times out | The process group is killed and the last data is marked as outdated. Applies to read-only commands only |
| Host unreachable or login expired | Host shown as disconnected with `ssh`'s message; sessions kept in tmux go on running |
| Remote CLI missing, too old or without `_remote` | The host's setup page (9.4) |
| JSON cannot be decoded | Error naming the command and both versions; never a partial view |

Stop, prune, build and worktree removal have no app timeout. They show progress and can be cancelled. Cancelling stop,
prune or worktree removal starts no further step, but the engine or git command under way is finished, so nothing is cut
off halfway. The CLI runs engine commands in process groups of their own, so on a timeout it gets SIGTERM first and ends
them itself.

## 8. Testing

- **CLI:** unit tests for each JSON shape, including empty lists, unknown values and names with control characters. New
  golden files hold the JSON examples; existing goldens do not change. SIGHUP gets the same tests as SIGTERM.
- **Contract:** the app's decoder tests read those same JSON files, so a breaking change fails in CI.
- **Backend:** a fake CLI covers timeouts, bad output, version mismatch, overlapping refreshes and closing a tab during
  startup, a session and the scan.
- **Remote:** tests against a local SSH server cover paths with spaces, quotes and newlines, shells other than bash,
  noisy startup files, a dropped connection, reattaching, an unreachable host, a changed host key and a remote CLI that
  is one version older. The server is an unprivileged `sshd` with keys of its own. Tests without it use a fake `ssh`.
- **Remote, in a VM:** a workflow boots a Fedora VM with KVM and uses the backend against it, since a server on the same
  machine shares its kernel, systemd and network. The tests cut the network during a session, log in with a password
  through PAM, log out with and without lingering, restart the VM, and pass a credential to a stand-in for an agent. The
  workflow runs when the code for remote hosts changes and every night. Its check is not required yet.
- **Frontend:** component tests with Vitest and Testing Library, as in the UI kit, including hostile strings in every
  field shown. Each screen is also scanned with axe for WCAG 2.2 AA. The tests have no real browser, so contrast in light
  and dark is checked by eye.
- **Packages:** a workflow installs the RPM and the DEB in clean containers and starts the app there.
- **End to end:** a manual checklist on Fedora and macOS for each release, since CI has no engine.

`make test lint` stays limited to the CLI. The app gets `make desktop-build`, `desktop-test` and `desktop-lint`, with a
separate CI job that runs when `desktop/` or the JSON goldens change.

## 9. Installation and packaging

The goal is one download per platform that leaves a working system: app, CLI and container runtime. The first release
(phase 3) already installs everything on Linux. On macOS the runtime stays a separate install until phase 5.

### 9.1 Where the runtime comes from

| | Linux | macOS |
|---|---|---|
| Runtime | podman 5.0+ and its dependencies | Apple `container` 1.8+ |
| Source | The distribution's packages | Apple's signed package, unmodified and pinned by checksum |
| Brought in by | Package dependency | Our installer |
| Security updates | The distribution | A new release of ours, or the user updating it |

We do not run the engine in one Linux VM, because a VM shared by all projects would give up the
per-project isolation that the main spec requires (12.1). Bundling our own podman build is ruled out as well: rootless
podman depends on setuid helpers, SELinux or AppArmor policy and network tools that belong to the distribution, and we
would have to ship every security fix ourselves.

### 9.2 Linux

One RPM and one DEB, for amd64 and arm64. Each contains the app and the CLI (`/usr/bin/agent-sandbox`) and depends on
podman 5.0 or newer and the distribution's WebKitGTK. The DEB also names `uidmap` and `passt`, which rootless podman
needs but Debian's podman only recommends. The packages are built on Ubuntu 24.04, whose C library is older than that of
every supported distribution. Installing the downloaded file with `dnf` or `apt` also installs the dependencies.

Every distribution that packages podman 5.0 or newer is supported; others are ruled out for now, and installation fails
there with a dependency error. Releases are tested on Fedora, Debian 13 and Ubuntu 26.04, which all qualify. The tests
include rootless podman for a new user (subordinate IDs, and AppArmor on Ubuntu). A package repository, so that updates
arrive with system updates, follows in phase 5.

### 9.3 macOS

- **Phase 3:** a signed and notarized PKG that installs the app in `/Applications` and the CLI as
  `/usr/local/bin/agent-sandbox`. The setup page guides the user through installing Apple `container`.
- **Phase 5:** the app also carries Apple's signed `container` package, so there is one download. The setup page checks
  the embedded file against its pinned checksum and opens it in the macOS Installer, which verifies Apple's signature
  and asks for the administrator password. Afterwards the app checks the installed version itself, because closing the
  Installer early does not report an error.

The alternative is to download Apple's package from its GitHub release during setup. We embed it, so that each release
of ours is tested with one exact version and setup does not depend on another download. The cost is size: the 1.8.0
package is about 170 MB. Merging Apple's package into our own PKG would save one Installer window, but means repackaging
it, so we do not.

`container` is licensed under Apache-2.0, which allows redistribution. We ship the package unmodified, together with its
license and notices, and use Apple's names only to describe the component.

An existing `container` is never replaced silently, whether it came from Apple's package or Homebrew. If it is recent
enough, it is kept. If it is too old, the user is asked, because an upgrade has to stop the service and ends every
running container, including those of other tools.

Signing needs Apple Developer ID certificates for both the app and the installer. They do not exist yet and must be in
place before the macOS package of phase 3 is published. Until then, macOS builds are for development only. Their file
name contains `UNSIGNED-DEV`.

### 9.4 Setup page

The app checks the system at startup and shows this page when something is missing. Users who only work on remote hosts
can skip the local runtime. Each check has its own status and fix:

1. CLI present and compatible (4.4).
2. Runtime present and recent enough.
3. macOS: the `container` service is running. Starting it for the first time also installs its Linux kernel, so the
   kernel has no check of its own.
4. The CLI can list sandboxes. On Linux this shows that rootless podman works for this user.
5. A base image is built. This is optional and saves waiting at the first session. The page explains how to build one:
   open a project and build its images.

The app runs only the command that starts the `container` service. Commands that install software are shown for the user
to copy, because they need administrator rights. Settings shows the same checks. If only the CLI works, the user can
continue anyway.

- Nothing runs without a click, and the page shows each command before running it. The CLI itself still never starts the
  `container` service; only the app does, on request.
- The app never runs as root. Steps that need administrator rights use the system's own prompt, and the commands are
  fixed in the app, never taken from settings, project files or CLI output.
- Each remote host has a page of its own with these checks: connection, CLI, sandboxes, base image, tmux and lingering
  (5.7). If remote hosts are configured, a missing local CLI does not stop the app from starting.
- Setup needs a network connection for the kernel and the base image. An offline installer is not planned.

### 9.5 Updates and removal

- **Updates:** app and CLI are always updated together. Sandboxes that are running keep working and show as stale until
  restarted. The app has no self-update; on macOS an update means running the new PKG.
- **Update check:** once the installer carries a runtime, users depend on us to learn about security fixes. Phase 5 adds
  a check for new releases that can be turned off. It sends no identifying data. Before that, the app makes no network
  requests of its own.
- **Removal:** uninstalling removes the app and CLI only. The runtime stays, since other tools may use it, and so do
  sandboxes, volumes and settings. The documentation lists the `prune` command to run first and how to remove the
  runtime.

### 9.6 Build and release

- The app needs cgo and native toolchains, so it cannot use the existing CLI release job, which runs on Linux with cgo
  off. It gets its own workflow with Linux and macOS runners.
- The macOS app requires macOS 26 or newer, the same as Apple `container`. This also applies to a Mac that only uses
  remote hosts (5.7).
- The CLI inside the packages is the same file as in the CLI archives of that release. Those archives stay available for
  users who do not want the app.
- So far the workflow only builds and tests the packages. It publishes and uploads nothing.
- Checksums, SBOMs and Sigstore signatures as for the CLI. The SBOM of the macOS package covers the bundled `container`,
  and its license and notices are included.
- App and CLI share the repository's version tags.

## 10. Phases

| Phase | Contents | Done when |
|---|---|---|
| 1. CLI contract | Section 4 | Merged with tests; README, manual and main spec updated |
| 2. Prototype | Sandbox list, stop, one session tab, SSH test | The framework tests (2.2), session-end checks (5.4) and SSH test (5.7) have results, and Wails or Electron is chosen |
| 3. First release | All screens in 5.1 except Hosts, tray, setup page, packages | The end-to-end checklist passes on Fedora and macOS |
| 4. Remote hosts | Section 5.7 | On a Linux host, a session survives a dropped connection and quitting the app, and its scan runs |
| 5. Single installer | macOS runtime bundling, Linux repository, update check | A new user on a clean machine gets to a first session from one download, without a shell |
| 6. Later | Config editor, native trust dialog, log following, notifications | Specified separately |

Phase 1 is several independent pull requests: JSON output, `version`, `logs`, `status --all`, SIGHUP, ending the session
in the sandbox, and the prune plan check.

Still open in phase 3: the end-to-end checklist on Fedora and macOS, the decision between Wails and Electron that phase 2
left open (2.2), signing, the logo, third-party license notices in the packages, and publishing.

Still open in phase 4: a real host with a real network and systemd, a full session with a signed-in agent (5.7), and a
release whose CLI knows `_remote`.

Phase 1 changes these parts of the main spec: 2.3 (commands), 2.5 (prune), 3.4 (`trust --json`), 4.2 and 4.3 (signals and
ending a session). Its "single module" statement changes in phase 2. Phase 4 adds `_remote` (2.3, 4.2).

## 11. Decisions and open items

Decided on 2026-12-30:

1. **Name:** `agent-sandbox-desktop`, for now.
2. **Linux distributions:** those without podman 5 are ruled out for now (9.2).
3. **Native trust dialog:** approval without a terminal is acceptable in principle (6.2).
4. **Bundling Apple `container`:** embed Apple's signed package and open it in the macOS Installer (9.3).
5. **Remote hosts:** connect over SSH as Claude Desktop does, including sessions that keep running after a disconnect
   (5.7).
6. **Frontend:** React on the Kubermatic UI kit (2.4).

Open:

1. **Apple signing:** the Developer ID certificates (application and installer) will be created later. They block the
   macOS package in phase 3, not phases 1 and 2.
2. **Logo and app icon:** needed before the first release (2.4). The app and the packages use a placeholder icon.
