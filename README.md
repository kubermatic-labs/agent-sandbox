# agent-sandbox

Run AI coding agents such as `claude`, `opencode` and `pi` without giving them access to your whole computer.

`agent-sandbox` starts the agent in a sandbox that sees only the project you are working on. Inside the project the
agent can work freely, without asking for permission at every step. By default it cannot reach:

- your SSH keys, cloud credentials and other projects;
- your computer's own services and your local network;
- project files your computer runs automatically, such as git hooks and `.envrc`: existing ones are read-only.

On Linux the sandbox is a rootless podman container. On macOS it is a lightweight virtual machine.

## Requirements

- **Linux:** [podman](https://podman.io) 5.0 or newer, set up for rootless use
- **macOS:** macOS 26 or newer on Apple silicon, with Apple `container` 1.8.0 or newer:

  ```sh
  brew install container
  container system start
  ```

## Install

1. Download the archive for your system from the
   [releases page](https://github.com/kubermatic-labs/agent-sandbox/releases): `linux_amd64`, `linux_arm64` or
   `darwin_arm64` (macOS).
2. Unpack it and install the binary, here for Linux on amd64:

   ```sh
   tar -xzf agent-sandbox_*_linux_amd64.tar.gz agent-sandbox
   sudo install -m 0755 agent-sandbox /usr/local/bin/
   ```

If macOS refuses to run the binary, run `sudo xattr -d com.apple.quarantine /usr/local/bin/agent-sandbox`.

To verify the download or build from source, see [Getting started](docs/manual/02-getting-started.md#install).

## Quick start

This example uses Claude Code. You need `claude` on your computer once, to create a token:

```sh
claude setup-token               # prints a token
agent-sandbox login claude       # paste the token; it is stored in your system keychain
```

Then start the agent in your project:

```sh
cd ~/src/myproject
agent-sandbox --profile claude -- claude
```

The first run builds an image and takes a few minutes. Later runs start quickly.

When the agent is done, review its changes and commit them yourself: by default the agent can edit files but not commit.
The sandbox stops by itself after 10 minutes without a session.

For other agents and ways to log in, see [Credentials](docs/manual/07-credentials.md).

> **macOS:** if agent-sandbox refuses to start because your disk is case-insensitive (the macOS default), see
> [Case-insensitive APFS](docs/manual/09-macos.md#case-insensitive-apfs) for the two ways to fix it.

## Common commands

| Command | What it does |
|---|---|
| `agent-sandbox -- claude` | run an agent, or any other command, in the sandbox |
| `agent-sandbox` | open a shell in the sandbox, or run the `command` you configured |
| `agent-sandbox init` | create a config for this project |
| `agent-sandbox status` | show this project's sandboxes |
| `agent-sandbox stop` | stop the sandbox now |
| `agent-sandbox build --pull` | update the image and the agents |
| `agent-sandbox prune all --dry-run` | show what a cleanup of this project would remove |

All commands and flags are in [Commands](docs/manual/03-commands.md).

## Configuration

You do not need any configuration to start. To change the defaults, edit `~/.config/agent-sandbox/config.toml` for all
projects, or run `agent-sandbox init` and edit `.agent-sandbox/config.toml` for one project:

```toml
command = ["claude"]      # what `agent-sandbox` runs without arguments
profile = "claude"        # use this login without typing --profile
network = "allowlist"     # allow only the agents' own services and the domains below
allow_domains = ["github.com"]
```

When a project's config is new or has changed, agent-sandbox shows you the changes and asks before using it.

All settings are in [Configuration](docs/manual/04-configuration.md).

## Stay safe

agent-sandbox limits what an agent can do, but some risks remain:

- **Review changes before you run them.** The agent can change scripts, tests and build files in your project.
- **The agent can read the tokens you give it**, and could send them elsewhere. Use tokens you can revoke.
- **The internet is reachable by default.** `network = "allowlist"` restricts it, but cannot fully prevent data leaks.
- **Read the warnings after a session.** They list new files that could be dangerous to your computer.

The full list is in [Security model and residual risks](docs/manual/11-security.md).

## Learn more

- [User manual](docs/manual/README.md): everything in detail
  - [Concepts](docs/manual/01-concepts.md)
  - [Network modes](docs/manual/05-network-modes.md)
  - [Git modes and protected files](docs/manual/06-git-and-protected-files.md), including letting the agent commit
    on its own branch
  - [Maintenance and cleanup](docs/manual/08-maintenance.md)
  - [macOS notes](docs/manual/09-macos.md)
  - [Troubleshooting](docs/manual/10-troubleshooting.md)
  - [Comparison with other sandboxes](docs/manual/12-comparison.md): when to use which tool
- [Contributing](CONTRIBUTING.md): build, test and send changes
- [Design spec](docs/specs/2026-11-12-agent-sandbox-design.md): how it works and why
