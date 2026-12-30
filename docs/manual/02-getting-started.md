# 2. Getting started

## Requirements

- Linux: rootless podman 5.0 or newer (developed on Fedora with podman 6, SELinux enforcing) and the `nf_tables`
  kernel module (`sudo modprobe nf_tables` if `_init` cannot apply its rules).
- macOS: 26 or newer on Apple silicon, Apple `container` 1.8.0 or newer (`brew install container`), with its service
  running (`container system start`; agent-sandbox never starts it).
- Go 1.27 to build from source.

## Install

An `asb` symlink to the binary behaves identically.

### From a release

[Releases](https://github.com/kubermatic-labs/agent-sandbox/releases) publish archives for linux/amd64, linux/arm64 and
darwin/arm64, with a checksum file and a keyless Sigstore bundle signed by the release workflow (spec 12.9). The macOS
binary already embeds the Linux guest binary.

```sh
VERSION=X.Y.Z          # a published release tag, without the leading v
PLATFORM=linux_amd64   # or linux_arm64, darwin_arm64
ARCHIVE="agent-sandbox_${VERSION}_${PLATFORM}.tar.gz"
BASE="https://github.com/kubermatic-labs/agent-sandbox/releases/download/v${VERSION}"
curl -fsSLO "${BASE}/${ARCHIVE}" -O "${BASE}/checksums.txt" -O "${BASE}/checksums.txt.sigstore.json"
```

Optional, with cosign installed: verify that the release workflow signed the checksum file before trusting it.

```sh
cosign verify-blob --bundle checksums.txt.sigstore.json \
  --certificate-identity-regexp "^https://github.com/kubermatic-labs/agent-sandbox/.github/workflows/release.yml@refs/tags/v" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com checksums.txt
```

Check the archive and install the binary. On Linux, `sha256sum -c -` works in place of `shasum -a 256 -c -`.

```sh
# check only this archive; shasum -c fails if checksums.txt does not list it
grep " ${ARCHIVE}\$" checksums.txt | shasum -a 256 -c - &&
  tar -xzf "${ARCHIVE}" agent-sandbox &&
  sudo install -m 0755 agent-sandbox /usr/local/bin/  # or another directory on $PATH
```

The macOS binary is not notarized. `curl` does not quarantine the download, but a browser does, and Gatekeeper then
refuses to run the binary. Remove the flag with `xattr -d com.apple.quarantine agent-sandbox`.

### From source

On Linux:

```sh
CGO_ENABLED=0 go install k8c.io/agent-sandbox/cmd/agent-sandbox@main
```

`CGO_ENABLED=0` is required: the binary runs inside the sandbox as its init and must be static. agent-sandbox refuses
to start a sandbox from a cgo build, which plain `go install` produces whenever a C compiler is installed.

On macOS, clone the repository and run `make install` (or `make build`, then copy `dist/agent-sandbox`). It builds the
linux/arm64 guest binary and embeds it, so there is one file to install. A plain `go install` has no embedded guest
binary and cannot start a sandbox.

## Authenticate the agent

Host logins are never mounted, and each project has its own home, so log in once through one of two mechanisms:

```sh
claude setup-token                 # on the host, once
agent-sandbox login claude         # paste the token; stored in the host keychain
```

or put tokens in `~/.config/agent-sandbox/secrets.env` (mode `0600`). Details in
[chapter 7](07-credentials.md).

## First run

```sh
cd ~/src/myproject
agent-sandbox init                     # optional: scaffold .agent-sandbox/ and trust it
agent-sandbox --profile claude -- claude
```

The first run builds the base image (Fedora by default); expect a few minutes. After that, starting is fast.

Without `-- CMD`, agent-sandbox runs `command` from the config, or `bash -l`. Piping works: a TTY is only allocated
when stdin is a terminal.

```sh
agent-sandbox                              # command from config, or bash -l
echo "fix the tests" | agent-sandbox -- claude -p
agent-sandbox -n feature -- claude         # second independent sandbox of the same project
```

The exit code of the command is passed through.

## Daily workflow

1. `cd` into the project and run the agent as above.
2. Review the agent's changes on the host with your normal tools. In `ro` git mode you stage and commit; in
   `worktree` mode review branch `asb/<name>`.
3. Read the warning printed after the session, if any (nested `.git`, new protected files). See
   [chapter 6](06-git-and-protected-files.md#post-session-scan).
4. Do nothing to stop: the sandbox exits after the idle timeout. `agent-sandbox stop` stops it now.

## Setting up a project

`agent-sandbox init` writes a commented `.agent-sandbox/config.toml` and a `Containerfile`, then records them as
trusted. Commit them so teammates get the same environment (they will be asked to approve them on first use).

```sh
agent-sandbox init --base debian:12 --caches go,npm
```

Edit the `Containerfile` to add project tools, with the base's package manager (`dnf`, `apt-get` or `apk`):

```Dockerfile
ARG BASE_IMAGE
FROM ${BASE_IMAGE}
RUN apt-get update && apt-get install -y --no-install-recommends golang && rm -rf /var/lib/apt/lists/*
```

The next run shows a diff and asks you to approve the change (`agent-sandbox trust` does the same explicitly).
