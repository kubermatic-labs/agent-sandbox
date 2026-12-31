# AGENTS.md

`agent-sandbox` is a Go CLI that runs AI coding agents in a per-project sandbox. On Linux the engine is rootless
podman; on macOS (26+, Apple silicon) it is Apple `container`, one lightweight VM per sandbox. The adversary is the
agent: a change that weakens isolation is a bug even if the tests pass.

## Go repository instructions

- Inspect neighboring packages before creating new directories or layers.
- Prefer standard-library solutions unless a dependency is justified.
- Do not introduce an interface for one implementation without a consumer need.
- Preserve existing package boundaries and public APIs unless asked otherwise.
- Pass context.Context to operations that support cancellation.
- Handle errors explicitly; preserve useful error context with %w.
- Test observable behavior, including failures and edge cases.
- Keep diffs scoped to the requested change; avoid unrelated refactors.
- Run `make test lint` before reporting success.
- Never claim a check passed unless you executed it and saw the result.

## Sign Off

Never ever sign-off commits or PRs with Co-Authored-By: or something similar, only human can be held responsible for
code.

## Source of truth

- `docs/specs/2026-11-12-agent-sandbox-design.md` is the approved design. Package comments cite it as `(spec 4.4)`;
  keep comments and the spec in sync when behavior changes. Section 12 covers the Apple container engine.
- `docs/manual/` is the user-facing contract: CLI, config keys, residual risks. `README.md` is a short introduction for
  new users; put details in the manual, not there.
- `cmd/agent-sandbox/main.go` is the CLI; `internal/app` wires the commands. `_init` (container PID 1), `_proxy`
  (allowlist proxy), `_session` (no-new-privileges shim), `_sessions` (session count for Apple container),
  `_ready` (readiness probe, run as nobody by absolute path), `_end-session` (ends a session's processes), `_remote`
  (requests of the desktop app over SSH) and `_remote-session` (a session's process in tmux) are hidden subcommands,
  not user API.

## Commands

- `make build`: builds `dist/agent-sandbox`. The binary is copied into the container, so never add cgo code. On macOS
  it embeds a linux/arm64 guest binary; a plain `go build` there cannot start a sandbox.
- `make test`: unit tests. Focused: `go test ./internal/mounts -run TestName`.
- `make lint`: gofmt, `go vet` for Linux and macOS, golangci-lint v2.
- `make desktop-build desktop-test desktop-lint`: the desktop app, a separate module in `desktop/` with its own CI job.
  `make test lint` does not cover it.
- `make integration`: needs rootless podman (>= 5) on Linux, or Apple `container` 1.8+ with its service running
  (`container system start`) on macOS. Focused: `go test -tags integration ./test -run TestName`.

CI runs only on Linux and never runs integration tests; darwin-only code is vetted, not tested. When touching runtime
or isolation, run the integration tests on each affected host OS. The ancestor-lock mount-namespace test skips when
unprivileged; set `ASB_REQUIRE_MOUNTNS=1` to make it fail instead.

## Golden files

Goldens capture the mount plans, container argv and nftables rulesets. They are security-critical: review every diff.

- Linux goldens (`internal/sandbox/testdata`, `internal/initd/testdata`) are frozen: they must stay byte-identical
  unless a Linux behaviour intentionally changes. Only then run
  `go test ./internal/sandbox ./internal/initd -update` (flag after the package list).
- Apple goldens: `go test ./internal/applecontainer -update`.
- New host behaviour gets a new golden file (for example `restricted-vmnet.golden`), not a change to a Linux one.
- `--lock-ancestor` and `--ro-runtime` are Apple-only; they must never appear in a Linux plan.

## Rules that are easy to break

The rationale is in the cited spec sections; read them before changing the code a rule covers.

### Isolation and mounts

- Fail closed: `_init` must exit non-zero before writing `/run/asb/ready` if any setup or verification step fails.
  Never add an unfiltered fallback (spec 4.2).
- `internal/mounts` and `internal/initd/netrules.go` stay pure: no engine, syscalls or host probing. Changes there are
  security changes; update the integration escape tests too.
- Host platform probes and fd-relative no-follow helpers live in `internal/hostfs`. `internal/volstore` reuses them and
  keeps only mutation wrappers; walks of protected files and volume paths are component-wise and no-follow (spec 3.5).
- Mount the project at its real host absolute path, never `/workspace`-style: error messages and `file:line` links
  depend on it. `$HOME` keeps its raw host spelling in the guest; only host-side checks canonicalize it (spec 2.2).
- Refuse mount sources that are, contain or lie in protected paths, including their macOS aliases. Never
  host-canonicalize guest destinations (spec 3.1, 12.6).
- `run` deliberately has no `--rm` (spec 4.1).
- Call the runtimes only through the CLI wrappers `internal/podman` and `internal/applecontainer`, not Go bindings.

### Secrets and session env

- Secret values never appear in argv, errors or listings.
- `secrets.env` reaches the container only through native `--env-file` at container start. Do not parse it or forward it
  on exec; only check that it is a regular file, not a symlink, with mode 0600 (spec 3.2).
- Credential profile values reach a session only through `engine.Stdio.Env`, with key-only `--env KEY` in the exec argv.
  `engine.MergeEnv` must drop inherited variables of the same names. Never put values in a file, the run argv or the
  container config, and never add profiles to the policy hash (spec 3.6).
- Keychain access goes only through `credstore.Backend`, with per-call timeouts and read-back after `Set`. Tests use
  `credstoretest.Mem`, never go-keyring's `MockInit`.
- Build session env only with `sandbox.SessionEnvArgs`; its order matters (spec 4.3). Keep it consistent with the
  reserved keys in `config.CheckEnvKey`. Pass-through and anti-telemetry variables are not reserved; do not document
  them as such.

### Host git

- Never run host `git` for project discovery or inspection; discovery is pure Go (spec 2.1).
- Every other host `git` call goes through `internal/hostgit.Runner` (spec 5.4).

### Labels and networks

- Labels are defined only in `internal/labels` and listed only in the spec 2.1 table. Use the constants and builders;
  only `labels_test.go` spells keys out. Never rename a key or value: it orphans existing objects.
- Network operations require the complete `labels.Network` set. Never adopt or delete an unlabelled, foreign or
  partially labelled network (spec 12.5).

### Config and platform code

- A new config key needs changes in `internal/config/config.go`, `validate.go`, `configTemplate` in
  `internal/app/manage.go`, `docs/manual/04-configuration.md` and the spec. `allow_case_insensitive_fs` is global only.
- No mutable global platform variable. Select the platform with per-OS files and build tags, and keep pure helpers
  injectable so darwin behaviour can be unit-tested on Linux.

### Integration tests

- Isolate state with `AGENT_SANDBOX_CONFIG_DIR` and `AGENT_SANDBOX_DATA_DIR`. Never change `XDG_CONFIG_HOME` or
  `XDG_DATA_HOME`: podman keeps its image store there.
- Clean up by the `agent-sandbox.project-id` label.
- On macOS, create projects under `$HOME`, not `$TMPDIR`, which `CheckRoot` refuses.

## Apple container rules

Apple `container` has no seccomp filter, user namespace or no-new-privileges option, and the container has
`CAP_SYS_ADMIN`, so agent-sandbox adds the missing confinement itself (spec 12). Do not weaken any of these:

- **Confinement:** `_init` and `_session` install podman's default seccomp profile, embedded unmodified, and
  `seccomp.SandboxCaps` must equal podman's `--cap-add`. Every user session runs through `_session`, which verifies
  its identity, capabilities (including `CapInh`), no-new-privileges and seccomp (spec 12.4).
- **`CAP_DAC_OVERRIDE`:** `_init` holds it only while creating mount targets and loses it at the privilege drop.
- **Networks:** one per sandbox, never `default`; created before the run, removed by stop and prune (spec 12.5).
- **Ancestor locks:** keep `mounts.OverlayAncestors` and `_init --lock-ancestor` for host binds and host-backed
  volumes. `--read-only-path` does not lock ancestors, so without them a session can rename a parent and escape the
  overlay.
- **Read-only verification:** pass every runtime read-only target to `_init --ro-runtime`. The runtime silently skips
  missing paths.
- **Read-only files:** use `--read-only-path` if a host bind already shows the file; otherwise stage a copy and use
  `--ro-bind-from`. Include staged sources in the policy hash.
- **Read-write files:** bind from the shared parent directory, which must pass `config.CheckShare` and be detached
  before ready. Never stage one as a copy or hard link.
- **Volume markers:** hide `.agent-sandbox-volume` with `--masked-path`. `Stage` refuses a symlink or non-regular
  marker, because `--masked-path` follows symlinks.
- **Source checks:** lowering requires `Resolve(src) == src`. `Stage` revalidates sources, and nested bind destinations
  are checked no-follow, right before `container run` (spec 12.3).
- **Residual risks:** the bind-source TOCTOU window and the startup rename window remain open; never describe them as
  closed (spec 11).
- **Staged binaries:** never prune a directory referenced by any existing container's binary label.
- **Worktrees:** keep the placement in `.agent-sandbox-worktrees` and its protection, and require admin files to be
  regular non-symlinks (spec 5.3).
- **CLI quirks (spec 12.3):** match only the known not-found diagnostics. Confirm `failed to delete one or more ...` by
  re-inspecting. Keep the in-use guard in `ImageRemove`: the CLI deletes in-use images. Only container lists have a
  native `--label` filter; filter volumes, networks and images client-side.
