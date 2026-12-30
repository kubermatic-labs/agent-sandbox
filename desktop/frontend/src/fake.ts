import { readFileSync } from 'node:fs';

import { vi } from 'vitest';

import type * as API from './api';

const golden = (name: string) => JSON.parse(readFileSync(`../../internal/app/testdata/${name}.golden`, 'utf8'));

/** The CLI's own example, as the backend passes it on, so a breaking change fails here too. */
export function overview(): API.Overview {
  const { sandboxes, findings } = golden('status-all');
  const roots: Record<string, string> = { 'shop-11111111': '/src/shop', 'blog-22222222': '/src/blog' };
  return {
    projects: [
      { root: '/src/blog', missing: false, opened: false },
      { root: '/src/shop', missing: false, opened: true },
    ],
    sandboxes,
    findings: findings.map((f: API.Finding) => ({ ...f, projectRoot: roots[f.projectId] })),
    sessions: [],
  };
}

export const HOSTILE = '<img src=x onerror=alert(1)>\u202egnp.exe\u001b[2J';
export const HOSTILE_SHOWN = '<img src=x onerror=alert(1)>\\u{202e}gnp.exe\\u{1b}[2J';

const { HERE, LOCAL, errorKind, newSessionID } = await vi.importActual<typeof API>('./api');

const settings: API.Settings = { cliPath: '', theme: 'system', renderer: 'dom', tray: true };

/** Stands in for the whole backend. Tests replace single calls with vi.mocked. */
export const api = {
  HERE,
  LOCAL,
  errorKind,
  newSessionID,
  message: (e: unknown) => (e instanceof Error ? e.message : String(e)),
  connect: vi.fn<typeof API.connect>(async () => ({ platform: 'linux', settings, cli: { path: '/usr/bin/agent-sandbox', version: 'v1.2.3', others: [] }, problem: '' })),
  saveSettings: vi.fn<typeof API.saveSettings>(async () => {}),
  setupChecks: vi.fn<typeof API.setupChecks>(async () => [
    { id: 'runtime', state: 'ok', detail: 'podman 5.7.0', fix: '' },
    { id: 'sandboxes', state: 'ok', detail: 'agent-sandbox can list its sandboxes.', fix: '' },
    { id: 'image', state: 'optional', detail: 'The first session builds it.', fix: '' },
  ]),
  openContainerReleases: vi.fn<typeof API.openContainerReleases>(async () => {}),
  getStatus: vi.fn<typeof API.getStatus>(async () => overview()),
  hosts: vi.fn<typeof API.hosts>(async () => []),
  addHost: vi.fn<typeof API.addHost>(async () => ''),
  removeHost: vi.fn<typeof API.removeHost>(async () => {}),
  connectHost: vi.fn<typeof API.connectHost>(async () => {}),
  disconnectHost: vi.fn<typeof API.disconnectHost>(async () => {}),
  hostCapabilities: vi.fn<typeof API.hostCapabilities>(async () => ({ tmux: '3.4', userServices: true, lingering: true })),
  folders: vi.fn<typeof API.folders>(async () => ({ dir: '/home/jane', parent: '/home', dirs: ['.config', 'src'], truncated: false })),
  openFolder: vi.fn<typeof API.openFolder>(async (_, dir) => dir),
  endSession: vi.fn<typeof API.endSession>(async () => {}),
  forgetSession: vi.fn<typeof API.forgetSession>(async () => {}),
  installScript: vi.fn<typeof API.installScript>(async () => 'curl --fail …\nsha256sum -c'),
  installCLI: vi.fn<typeof API.installCLI>(async () => ''),
  stopSandbox: vi.fn<typeof API.stopSandbox>(async () => {}),
  logs: vi.fn<typeof API.logs>(async () => ''),
  pickProject: vi.fn<typeof API.pickProject>(async () => ''),
  forgetProject: vi.fn<typeof API.forgetProject>(async () => {}),
  projectFindings: vi.fn<typeof API.projectFindings>(async () => golden('status').findings),
  worktrees: vi.fn<typeof API.worktrees>(async () => golden('worktree-list').worktrees),
  removeWorktree: vi.fn<typeof API.removeWorktree>(async () => {}),
  trustState: vi.fn<typeof API.trustState>(async () => 'trusted'),
  profiles: vi.fn<typeof API.profiles>(async () => golden('profiles').profiles),
  logout: vi.fn<typeof API.logout>(async () => {}),
  planPrune: vi.fn<typeof API.planPrune>(async () => golden('prune')),
  prune: vi.fn<typeof API.prune>(async () => {}),
  closeTask: vi.fn<typeof API.closeTask>(async () => {}),
  quit: vi.fn<typeof API.quit>(async () => {}),
  onTray: vi.fn<typeof API.onTray>(() => () => {}),
  onQuit: vi.fn<typeof API.onQuit>(() => () => {}),
};
