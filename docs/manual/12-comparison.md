# 12. Comparison with other sandboxes

Use agent-sandbox when the agent works in your own checkout. Most sandboxes keep an agent from breaking out;
agent-sandbox also protects you from what the agent leaves behind: files in the repository that your computer runs later
by itself.

Choose another tool if the agent must never see a real token, if you need a separate kernel on Linux, or if you are
building a product on top of sandboxes.

This chapter reflects each project's public documentation as of 2026-12-30. None of the other tools was installed or
tested. "Not documented" means that the pages we read did not mention it; the tool may still do it. These projects
change quickly, so check their own docs before deciding.

## Where agent-sandbox is different

- **It locks files your computer runs by itself.** Existing Git hooks, `.envrc`, `.vscode/`, `.husky/`, `.mcp.json` and
  agent settings are read-only ([chapter 6](06-git-and-protected-files.md#built-in-read-only-deny-list)). Of the tools
  below, only sandbox-runtime documents similar built-in protection for Git hooks.
- **It checks the project after every session** and reports nested `.git` directories and newly created risky files.
  `--strict` refuses the next start until you deal with them.
- **It limits what the agent can do in Git.** By default the agent edits and you commit. In `worktree` mode it can move
  only `asb/*` branches and cannot change Git config or hooks.
- **It does not trust the repository's own config.** Sandbox settings and a Containerfile shipped by a project apply
  only after you approve the diff, and again after every change ([chapter 4](04-configuration.md#trust)).
- **It is ready for daily work.** One command finds the project and starts an image that contains `claude`, `opencode`
  and `pi`. The project keeps its real host path, so `file:line` links still work.
- **It runs on Linux without KVM.** Rootless podman is enough.

## Which tool for which job

| Job | Use | Why |
|---|---|---|
| Daily coding with an agent in your own repository | **agent-sandbox** | protects hooks and editor config, keeps host paths, leaves commits to you |
| Unattended work that you review as a branch | **agent-sandbox** | `worktree` mode confines the agent to `asb/*` branches |
| A repository whose config you do not trust | **agent-sandbox** | its sandbox settings need your approval |
| Linux machines without KVM | **agent-sandbox** | needs only rootless podman; nono and sandbox-runtime also work without a VM |
| The agent must never hold a real token | Docker Sandboxes, OpenShell or nono | a proxy outside the sandbox adds the credential to approved requests |
| Hostile code on Linux | microsandbox or Docker Sandboxes | each sandbox has its own kernel |
| Sandboxes inside your own product | microsandbox | SDKs for five languages, snapshots and forks |
| A light wrapper around one command | sandbox-runtime or nono | no container or VM; sandbox-runtime can read your home by default, so deny paths such as `~/.ssh` |
| Central policy for a team or cluster | OpenShell | checks each connection against policy; can run on Kubernetes |
| Developers on Windows | Docker Sandboxes | supports Windows 11; agent-sandbox does not run on Windows |

## Side by side

### Isolation and network

| Tool | Isolation | Runs on | Default network |
|---|---|---|---|
| agent-sandbox | rootless podman on Linux, VM on macOS | Linux, macOS 26+ | internet open; host and LAN blocked |
| [Docker Sandboxes][docker] | microVM | Linux, macOS, Windows | you choose a preset; "Balanced" is suggested |
| [microsandbox][msb] | microVM | Linux, macOS, Windows | internet open; host and private networks blocked |
| [OpenShell][openshell] | Landlock and seccomp on Linux; container or VM elsewhere | Linux, macOS, Windows (WSL 2, experimental) | all blocked |
| [nono][nono] | kernel-enforced process sandbox | Linux, macOS, Windows (WSL 2) | not documented |
| [sandbox-runtime][srt] | bubblewrap and seccomp, or Seatbelt on macOS | Linux, macOS, Windows (alpha) | all blocked |
| [brood-box][brood] | microVM | Linux, macOS | permissive profile |
| [abox][abox] | microVM, built on microsandbox | Linux, macOS | only through an audited proxy |

### Credentials, Git and review

| Tool | Agent sees real tokens | Git hook protection | Reviewing changes | Maturity |
|---|---|---|---|---|
| agent-sandbox | yes | yes, read-only | you commit, or a worktree branch; scan after each session | early releases (0.x) |
| Docker Sandboxes | no, added by a proxy | no, [docs advise a manual check][docker-sec] | direct edits, or a private clone | not documented |
| microsandbox | no, [placeholder][msb-secrets] | not documented | [snapshots][msb-snap]; mounted host files are not included | beta |
| OpenShell | no, added for approved endpoints | not documented | not documented | 0.1.x, CNCF Sandbox |
| nono | no, substitute token | not documented | rollback from snapshots | before 1.0 |
| sandbox-runtime | can be denied or masked; masking needs experimental TLS support | yes, writes blocked | none | beta research preview |
| brood-box | yes, for forwarded variables | not documented | snapshot, then review per file | experimental |
| abox | no, placeholder | not documented | a worktree and branch per task | early stage |

Dagger's container-use is left out because it was archived on 2026-12-17.

## What agent-sandbox does not solve

- **The agent can read its tokens.** They are stored in the keychain but reach the session as real values. Most of the
  tools above can keep them outside.
- **On Linux it shares your kernel.** Kernel exploits are out of scope. On macOS each sandbox is its own VM.
- **Deny-list paths that did not exist at start are not locked.** The scan reports them but does not prevent them.
- **It has no SDK, no snapshots and no Windows support.**

[Chapter 11](11-security.md) has the full list of residual risks.

## Cloud and Kubernetes sandboxes

E2B, Modal, Daytona and Vercel Sandbox are mainly APIs for products that run AI-generated code on hosted
infrastructure. They solve a different problem from protecting a developer's own checkout.

[kubernetes-sigs/agent-sandbox](https://github.com/kubernetes-sigs/agent-sandbox) has the same name but is a separate
project: it adds a `Sandbox` resource for running stateful agent pods in a cluster.

[docker]: https://docs.docker.com/ai/sandboxes/
[docker-sec]: https://docs.docker.com/sandboxes/security/
[msb]: https://github.com/superradcompany/microsandbox
[msb-secrets]: https://docs.microsandbox.dev/security/secrets.md
[msb-snap]: https://docs.microsandbox.dev/sandboxes/snapshots.md
[openshell]: https://github.com/ai-openshell/openshell
[nono]: https://github.com/always-further/nono
[srt]: https://github.com/anthropics/sandbox-runtime
[brood]: https://github.com/stacklok/brood-box
[abox]: https://github.com/x-mckay/abox
