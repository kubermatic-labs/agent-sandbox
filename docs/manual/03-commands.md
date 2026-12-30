# 3. Commands

```
agent-sandbox [-n NAME [--git MODE]] [--profile PROFILE] [--strict] [--gc] [--replace] [-- CMD ARGS...]
agent-sandbox init [--base IMAGE] [--caches LIST]
agent-sandbox trust [--json]
agent-sandbox build [--no-cache] [--pull]
agent-sandbox status [--all] [--json]
agent-sandbox logs [-n NAME] [--tail N]
agent-sandbox stop [-n NAME | --all]
agent-sandbox worktree list [--json]
agent-sandbox worktree rm NAME [--force] [--delete-branch]
agent-sandbox login [PROFILE] [--preset claude|opencode] [-y]
agent-sandbox logout PROFILE
agent-sandbox profiles [--json]
agent-sandbox version [--json]
agent-sandbox prune {containers|volumes|images|state|all}... [--orphaned | --all-projects] [--base] [--force] [--dry-run [--json] | -y [--expect-plan ID]]
```

The hidden `_init`, `_proxy`, `_session`, `_sessions`, `_ready`, `_end-session`, `_remote` and `_remote-session`
subcommands are internal, not user API.

## Run a session (default command)

| Flag | Meaning |
|---|---|
| `-n, --name NAME` | sandbox name (default `default`); each name is an independent sandbox of the project |
| `--git ro\|worktree` | git mode for this invocation only; needs an explicit `-n`; nothing is saved |
| `--profile NAME` | credential profile for this session; overrides config `profile`; `--profile=""` for none |
| `--strict` | refuse to start while unresolved post-session findings exist (also `strict = true`) |
| `--gc` | worktree mode: run `git gc` on the host first (refused while a sandbox of the project runs) |
| `--replace` | stop and replace a running sandbox whose policy, git mode, image or binary is out of date; its other sessions end. With `--git`, a sandbox running in another mode is still refused |
| `-- CMD ARGS...` | the command to run; unknown positional arguments are an error |

What happens, in short (spec 2.4): resolve project, check trust, ensure the worktree (worktree mode), build images if
missing, find or start the sandbox, wait for it to be ready (up to 10 s), exec the command, then run the post-session
scan.

Policy changes: if the config (network, mounts, `readonly`, resources, `idle_timeout`, the `secrets.env` file's
existence, ...) differs from what the running sandbox enforces, new sessions are refused until `agent-sandbox stop -n
NAME`, or you pass `--replace`. A newer image or agent-sandbox binary only produces a warning (the sandbox is "stale").

Ctrl-C, SIGTERM or closing the terminal (SIGHUP) during startup cancels it, removes the container and staged files this
invocation started, and exits 1; a second signal, other than a repeated SIGHUP, terminates even a command that ignores
cancellation. Once the session is running, signals belong to the session: they do not stop the wrapper, which always
runs the post-session scan afterwards. A signal then only aborts a restart of the sandbox (when it went idle just as the
session began). The scan's waits are bounded.

Closing the terminal, or sending SIGTERM to `agent-sandbox`, during a session also ends its command in the sandbox before
the scan: the command, the processes in its terminal session and their children get SIGHUP, and SIGKILL after 5 seconds.
Programs that detached themselves, such as a tmux server, keep running, as they do when a session ends normally. One
whose terminal session has no living leader may end too if the signal already killed the command. Under
`nohup`, closing the terminal does not end the session.

## `init`

Scaffolds `.agent-sandbox/config.toml` and `Containerfile` and trusts them. Refuses if `.agent-sandbox/` exists.
`--base` picks one of `fedora:45`, `debian:12`, `ubuntu:26.04`, `alpine:3`. `--caches` takes `go`, `npm`, `pip`;
without it, presets are detected from `go.mod`/`go.work`, `package.json`, `requirements.txt`/`pyproject.toml`/
`setup.py`/`setup.cfg`/`Pipfile` at the project root; `--caches=` writes none.

## `trust`

Shows a diff of `.agent-sandbox/` against the last approved snapshot with a summary of security-relevant settings, and
asks `y/N`. Needs a terminal. With `--json` it only reports the state and never asks or approves.

## `build`

Forces an image build. `--no-cache` drops the build cache. `--pull` refreshes the distribution image and the agent
versions (images keep their tag; stale detection compares image IDs). Gated by trust.

## `status`

Lists this project's sandboxes: name, container ID, state, uptime, sessions, stale marker, git mode. `--all` covers
every project, works in any directory, and also lists the home/cache state by logical name.

## `logs`

Prints a sandbox's container log: the applied network rules, the allowlist proxy's denials and why the sandbox stopped.
A stopped sandbox keeps its log until the next start or `stop`; a failed start prints its log itself. `--tail N` prints
only the last N lines. Control characters are dropped, since the agent chooses the host names in the denials.

## `stop`

`stop` stops the default sandbox (or `-n NAME`) now. `stop --all` stops every sandbox of the project, continuing past
failures, printing `stopped NAME` for each success and returning all errors at the end.

## `worktree list` and `worktree rm`

`list` shows name, branch, commits ahead of `HEAD`, dirty flag, running state and path. `rm NAME` refuses while the
sandbox runs or the worktree is dirty; `--force` stops it and discards changes. The branch `asb/<name>` is kept unless
`--delete-branch`.

## `login`, `logout`, `profiles`

Manage keychain credential profiles. `login -y` (`--yes`) replaces an existing profile without asking. See [chapter 7](07-credentials.md).

## `prune`

Removes what agent-sandbox leaves behind. See [chapter 8](08-maintenance.md#prune). `prune` with no kind prints help.

A script that shows a dry run to a person before removing anything can pass the `planId` from `--dry-run --json` to
`prune ... --yes --expect-plan ID`, with the same kinds and scope. If anything about the plan changed, including whether
a running sandbox would be stopped, nothing is removed and the exit code is 1.

## `version`

Prints the release tag, or a pseudo-version for other builds.

## JSON output

`status`, `worktree list`, `profiles`, `trust`, `version` and `prune --dry-run` take `--json`:

- Stdout holds exactly one JSON object with `"version": 1`, the version of the format. On an error stdout is empty, the
  message is on stderr and the exit code is non-zero.
- Fields may be added within a version, so ignore unknown ones. Removing a field or changing its meaning increments it.
- An unknown value is `null`. An empty list is `[]`. Times are RFC 3339 in UTC.
- Secret values never appear.

| Command | Fields |
|---|---|
| `status` | `sandboxes`: `name`, `projectId`, `projectRoot`, `containerId`, `state` (the engine's word), `startedAt`, `exitCode` (`null` unless stopped), `sessions` (`null` unless running), `stale`, `gitMode`. `findings`: recorded post-session findings whose path still exists, with `projectId`, `path` (invalid UTF-8 bytes become U+FFFD), `reason`. Without `--all` also `projectId` and `projectRoot` of the current project, with it `volumes`: `projectId`, `names` |
| `worktree list` | `worktrees`: `name`, `branch`, `ahead`, `dirty`, `running`, `path` |
| `profiles` | `profiles`: `name`, `variables` (names only), `invalid` |
| `trust` | `state`: `trusted`, `untrusted` or `absent` (no `.agent-sandbox/`). `diff` and `summary`: text, `null` unless untrusted. The exit code is 0 in every state |
| `version` | `cliVersion` |
| `prune --dry-run` | `planId`. `remove`: `kind`, `name`, `projectId`, `projectRoot`, `stop` (a running sandbox is stopped first). `keep`: the same without `stop`, plus `reason`. `unknownProjects`: IDs whose directory was never recorded |
