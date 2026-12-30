# agent-sandbox user manual

`agent-sandbox` runs AI coding agents (`claude`, `opencode`, `pi`, ...) in permissive mode inside a per-project sandbox
that can see only the project. On Linux the sandbox is a rootless podman container; on macOS it is an Apple
`container` lightweight VM.

New here? Start with the short [README](../../README.md). This manual is the full user-facing contract: CLI, config
keys and residual risks. The [design spec](../specs/2026-11-12-agent-sandbox-design.md) is the approved design and its
reasoning; section numbers quoted in the manual, such as "spec 4.4", refer to it.

## Chapters

1. [Concepts](01-concepts.md): what a sandbox is, what the agent can and cannot do, project identity.
2. [Getting started](02-getting-started.md): install, first run, authentication, daily workflow.
3. [Commands](03-commands.md): every command and flag.
4. [Configuration](04-configuration.md): config files, every key, mounts, caches, images, trust.
5. [Network modes](05-network-modes.md): `restricted`, `allowlist`, `open`.
6. [Git modes and protected files](06-git-and-protected-files.md): `ro`, `worktree`, the deny-list, the post-session scan.
7. [Credentials](07-credentials.md): `secrets.env` and keychain profiles.
8. [Maintenance and cleanup](08-maintenance.md): lifecycle, `status`, `stop`, `prune`.
9. [macOS notes](09-macos.md): what differs with Apple `container`.
10. [Troubleshooting](10-troubleshooting.md): common errors and fixes.
11. [Security model and residual risks](11-security.md): what is and is not protected.
12. [Comparison with other sandboxes](12-comparison.md): how it differs and when to use another tool.
