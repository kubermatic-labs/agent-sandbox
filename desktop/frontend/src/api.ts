import { Call, Events } from '@wailsio/runtime';

/** The only host for now; remote hosts come later (desktop spec 5.7). */
export const LOCAL = 'local';

export interface Sandbox {
  name: string;
  projectId: string;
  projectRoot: string;
  containerId: string;
  state: string;
  startedAt: string | null;
  exitCode: number | null;
  sessions: number | null;
  stale: boolean;
  gitMode: string;
}

export interface Finding {
  projectId: string;
  path: string;
  reason: string;
}

export interface Project {
  root: string;
  missing: boolean;
  opened: boolean;
}

export interface Overview {
  projects: Project[];
  sandboxes: Sandbox[];
  findings: (Finding & { projectRoot: string })[];
}

export interface Worktree {
  name: string;
  branch: string;
  ahead: number | null;
  dirty: boolean | null;
  running: boolean | null;
  path: string;
}

export interface Settings {
  cliPath: string;
  theme: 'system' | 'light' | 'dark';
  renderer: 'dom' | 'webgl';
  tray: boolean;
}

export interface Check {
  id: 'runtime' | 'service' | 'sandboxes' | 'image';
  state: 'ok' | 'failed' | 'optional' | 'unknown';
  detail: string;
  /** A command for the user to run, '' if there is none. */
  fix: string;
}

export interface Info {
  platform: string;
  settings: Settings;
  cli: { path: string; version: string; others: string[] };
  /** Why the CLI cannot be used, '' if it can. */
  problem: string;
}

export interface Profile {
  name: string;
  /** Names only; the CLI never reports values. */
  variables: string[];
  invalid: boolean;
}

export interface PruneOptions {
  scope: 'project' | 'orphaned' | 'all';
  root: string;
  containers: boolean;
  volumes: boolean;
  images: boolean;
  state: boolean;
  base: boolean;
  force: boolean;
}

export interface PruneItem {
  kind: string;
  name: string;
  projectId: string;
  projectRoot: string;
  stop: boolean;
  reason: string;
}

export interface PrunePlan {
  planId: string;
  remove: PruneItem[];
  keep: PruneItem[];
  unknownProjects: string[];
}

/** An interactive command, run in a terminal tab. */
export interface Task {
  kind: 'session' | 'build' | 'init' | 'trust' | 'login' | 'service';
  /** The project; '' for a login or the container service. */
  root: string;
  name?: string;
  git?: string;
  profile?: string;
  agent?: string;
  preset?: string;
}

const call = <T>(method: string, ...args: unknown[]): Promise<T> =>
  Call.ByName(`k8c.io/agent-sandbox/desktop/internal/backend.App.${method}`, ...args);

export const connect = () => call<Info>('Connect');
export const saveSettings = (settings: Settings) => call<void>('SaveSettings', settings);
export const setupChecks = () => call<Check[]>('SetupChecks', LOCAL);
export const openContainerReleases = () => call<void>('OpenContainerReleases');
export const getStatus = () => call<Overview>('Status', LOCAL);
export const stopSandbox = (root: string, name: string) => call<void>('StopSandbox', LOCAL, root, name);
export const logs = (root: string, name: string) => call<string>('Logs', LOCAL, root, name);
export const pickProject = () => call<string>('PickProject');
export const forgetProject = (root: string) => call<void>('ForgetProject', LOCAL, root);
export const projectFindings = (root: string) => call<Finding[]>('ProjectFindings', LOCAL, root);
export const worktrees = (root: string) => call<Worktree[]>('Worktrees', LOCAL, root);
export const removeWorktree = (root: string, name: string, force: boolean, branch: boolean) =>
  call<void>('RemoveWorktree', LOCAL, root, name, force, branch);
export const trustState = (root: string) => call<'trusted' | 'untrusted' | 'absent'>('TrustState', LOCAL, root);
export const profiles = () => call<Profile[]>('Profiles', LOCAL);
export const logout = (name: string) => call<void>('Logout', LOCAL, name);
export const planPrune = (options: PruneOptions) => call<PrunePlan>('PlanPrune', LOCAL, options);
export const prune = (options: PruneOptions, planId: string) => call<void>('Prune', LOCAL, options, planId);
export const openTask = (task: Task, cols: number, rows: number) =>
  task.kind === 'service' ? call<string>('StartService', LOCAL, cols, rows) : call<string>('OpenTask', LOCAL, task, cols, rows);
export const writeTerminal = (id: string, data: string) => call<void>('WriteTerminal', id, data);
export const resizeTerminal = (id: string, cols: number, rows: number) => call<void>('ResizeTerminal', id, cols, rows);
export const ackTerminal = (id: string, n: number) => call<void>('AckTerminal', id, n);
export const closeTask = (id: string) => call<void>('CloseTask', id);
export const quit = (force: boolean) => call<void>('Quit', force);

/** The user wants to quit while tasks run. Returns a function that ends the subscription. */
export const onQuit = (listener: () => void): (() => void) => Events.On('app:quit', listener);

export interface TrayAction {
  action: 'open' | 'stop';
  root: string;
  name: string;
}

/** The user chose something in the tray menu. Returns a function that ends the subscription. */
export const onTray = (listener: (action: TrayAction) => void): (() => void) =>
  Events.On('app:tray', (e: { data: TrayAction }) => listener(e.data));

type TerminalEvent = { data: Uint8Array } | { exit: number };
type Listener = (event: TerminalEvent) => void;

const listeners = new Map<string, Listener>();
// Output can arrive before openSession returned the terminal's ID.
const early = new Map<string, TerminalEvent[]>();

function deliver(id: string, event: TerminalEvent) {
  const listener = listeners.get(id);
  if (listener) listener(event);
  else early.set(id, [...(early.get(id) ?? []), event]);
}

Events.On('terminal:output', ({ data }: { data: { id: string; data: string } }) =>
  deliver(data.id, { data: Uint8Array.from(atob(data.data), (c) => c.charCodeAt(0)) }),
);
Events.On('terminal:exit', ({ data }: { data: { id: string; code: number } }) =>
  deliver(data.id, { exit: data.code }),
);

export function onTerminal(id: string, listener: Listener): void {
  listeners.set(id, listener);
  early.get(id)?.forEach(listener);
  early.delete(id);
}

/** What a rejected call says, without the JSON Wails wraps errors in. */
export function message(error: unknown): string {
  const text = error instanceof Error ? error.message : String(error);
  try {
    const parsed: unknown = JSON.parse(text);
    if (parsed && typeof parsed === 'object' && 'message' in parsed) return String(parsed.message);
  } catch {
    // plain text
  }
  return text;
}
