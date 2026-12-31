# agent-sandbox-desktop

The desktop app for agent-sandbox. It shows the sandboxes of all projects, opens sessions in terminal tabs, and covers
logs, worktrees, credential profiles and cleanup. It runs the `agent-sandbox` it finds in your `PATH`, or the one set in
its settings, and never touches a sandbox itself. It does the same on other computers that you reach with ssh.

It is not released yet. The design is in `docs/specs/2026-12-30-desktop-ui-design.md`.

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

The tests for remote hosts start an `sshd` of their own on a loopback port if there is one in `/usr/sbin`, with keys and
settings in a temporary folder. They never use your own SSH setup. Set `ASB_REQUIRE_SSHD=1` or `ASB_REQUIRE_SHELLS=1` to
let them fail instead of being skipped when `sshd`, or bash, dash, zsh or fish, is missing.

`make desktop-vm-test` uses a real Linux machine as the remote host: it boots a Fedora VM in a rootless podman container,
with keys and passwords made for that run, and deletes it afterwards. It needs podman, about 6 GB of disk and, without
KVM, the better part of an hour. Set `ASB_VM_ACCEL=kvm` if you may use `/dev/kvm`. While you work on a test, keep the VM:

```sh
make build && desktop/test/vm/vm.sh up /tmp/vm      # prints the variables for go test
cd desktop && ASB_VM=/tmp/vm go test -tags integration -run TestVM -v ./test
test/vm/vm.sh down /tmp/vm
```

## Remote hosts

Under **Hosts**, add a Linux computer with a name from your SSH config or as `user@host`. The first connection opens in a
terminal tab, where ssh asks about the host key and for a password if it needs one. The app does not see or keep them.
Afterwards commands share that connection.

The host needs:

- an `agent-sandbox` that supports the app, in the `PATH` of your login shell there. Version 0.2.0 does not support it
  yet; until the next release, build it from source and copy it to `~/.local/bin` on the host
- podman 5.0 or newer
- tmux 3.3 or newer, so that sessions go on when you close the app or lose the connection
- lingering, so that they also go on after you log out: `sudo loginctl enable-linger $USER`

**Set up** on the host's page checks all of this. It can install the newest release for your user, and shows the command
first.

Your login shell has to be bash, zsh, fish or another one that understands `exec "$SHELL" -l -c`. It does not read
`.bashrc` or `.zshrc`, so set `PATH` in `.profile`, `.bash_profile` or `.zprofile`.

If ssh reports that a host key has changed, find out why first. The app has no way to accept the new one; remove the old
one with `ssh-keygen -R HOST` and connect again.

## Packages

`make desktop-packages` builds these in `desktop/dist`:

| On | Result |
|---|---|
| Linux | An RPM and a DEB with the app and the CLI. They need podman 5.0 or newer from your distribution |
| macOS | `agent-sandbox-UNSIGNED-DEV-….pkg`, for development only. There are no certificates to sign it yet, so macOS blocks it until you allow it in System Settings |

Set `VERSION` for another version and `CLI` for another CLI binary. Linux packages work on distributions whose C library
is not older than the one you build with. `packaging/test-install.sh` installs a package in a clean container and starts
the app. The workflow `desktop-packages.yml` does all this for each change to the packaging, and publishes nothing.

The icon is a placeholder until there is a logo.

## Remove

Uninstalling removes the app and the CLI, but not your sandboxes. To remove those first, together with the agents'
history, run this and check what it lists before you confirm:

```sh
agent-sandbox prune all --all-projects --base --force
```

`--force` also stops running sandboxes, which ends their sessions.

Then remove the package `agent-sandbox-desktop` with `dnf` or `apt`. On macOS, delete `/Applications/agent-sandbox.app`
and `/usr/local/bin/agent-sandbox`. Your settings stay in `~/.config/agent-sandbox`. podman or Apple `container` stay as
well, since other programs may use them; remove them the way you installed them.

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

Remote hosts were tested with an `sshd` in a container and a stand-in for the CLI, not yet over a real network. Section
5.7 of the design has the results.
