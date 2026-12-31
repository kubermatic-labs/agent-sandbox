import { Call, Events } from '@wailsio/runtime';

/** This computer. Remote hosts have IDs of their own (desktop spec 5.7). */
export const LOCAL = 'local';

/** Names a host in the backend and for the user. */
export interface HostRef {
  id: string;
  /** '' for this computer. */
  name: string;
}

export const HERE: HostRef = { id: LOCAL, name: '' };

/** A remote host in the user's list. */
export interface Host extends HostRef {
  /** 0 for the one in the SSH config. */
  port: number;
  keyFile: string;
  /** Folders opened before. */
  recent: string[];
}

/** Why a remote host cannot be used now; '' for any other error. */
export type ErrorKind = 'disconnected' | 'login' | 'hostkey' | 'off' | 'setup' | '';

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

/** A session on a remote host, which goes on without the app. */
export interface RemoteSession {
  id: string;
  root: string;
  /** Of the sandbox. */
  name: string;
  args: string[];
  startedAt: string;
  attached: boolean;
  /** Null while it runs, negative if nobody knows. */
  exitCode: number | null;
}

export interface Overview {
  projects: Project[];
  sandboxes: Sandbox[];
  findings: (Finding & { projectRoot: string })[];
  sessions: RemoteSession[];
}

/** What makes sessions on a remote host go on without the app. */
export interface Capabilities {
  tmux: string | null;
  userServices: boolean;
  lingering: boolean | null;
}

export interface Folders {
  dir: string;
  parent: string | null;
  dirs: string[];
  truncated: boolean;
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
  id: 'runtime' | 'service' | 'sandboxes' | 'image' | 'connection' | 'cli' | 'tmux' | 'lingering';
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
  kind: 'session' | 'build' | 'init' | 'trust' | 'login' | 'service' | 'connect' | 'attach';
  /** The project; '' for a login, a connection or the container service. */
  root: string;
  name?: string;
  git?: string;
  profile?: string;
  agent?: string;
  preset?: string;
  /** The ID of a session on a remote host. */
  session?: string;
}

const call = <T>(method: string, ...args: unknown[]): Promise<T> =>
  Call.ByName(`k8c.io/agent-sandbox/desktop/internal/backend.App.${method}`, ...args);

export const connect = () => call<Info>('Connect');
export const saveSettings = (settings: Settings) => call<void>('SaveSettings', settings);
export const setupChecks = (host: string) => call<Check[]>('SetupChecks', host);
export const openContainerReleases = () => call<void>('OpenContainerReleases');
export const hosts = () => call<Host[]>('Hosts');
export const addHost = (host: Pick<Host, 'name' | 'port' | 'keyFile'>) => call<string>('AddHost', host);
export const removeHost = (host: string) => call<void>('RemoveHost', host);
export const connectHost = (host: string) => call<void>('ConnectHost', host);
export const disconnectHost = (host: string) => call<void>('DisconnectHost', host);
export const hostCapabilities = (host: string) => call<Capabilities>('HostCapabilities', host);
export const folders = (host: string, dir: string) => call<Folders>('Folders', host, dir);
export const openFolder = (host: string, dir: string) => call<string>('OpenFolder', host, dir);
export const endSession = (host: string, session: string) => call<void>('EndSession', host, session);
export const forgetSession = (host: string, session: string) => call<void>('ForgetSession', host, session);
export const installScript = () => call<string>('InstallScript');
export const installCLI = (host: string) => call<string>('InstallCLI', host);
export const getStatus = (host: string) => call<Overview>('Status', host);
export const stopSandbox = (host: string, root: string, name: string) => call<void>('StopSandbox', host, root, name);
export const logs = (host: string, root: string, name: string) => call<string>('Logs', host, root, name);
export const pickProject = () => call<string>('PickProject');
export const forgetProject = (host: string, root: string) => call<void>('ForgetProject', host, root);
export const projectFindings = (host: string, root: string) => call<Finding[]>('ProjectFindings', host, root);
export const worktrees = (host: string, root: string) => call<Worktree[]>('Worktrees', host, root);
export const removeWorktree = (host: string, root: string, name: string, force: boolean, branch: boolean) =>
  call<void>('RemoveWorktree', host, root, name, force, branch);
export const trustState = (host: string, root: string) => call<'trusted' | 'untrusted' | 'absent'>('TrustState', host, root);
export const profiles = (host: string) => call<Profile[]>('Profiles', host);
export const logout = (host: string, name: string) => call<void>('Logout', host, name);
export const planPrune = (host: string, options: PruneOptions) => call<PrunePlan>('PlanPrune', host, options);
export const prune = (host: string, options: PruneOptions, planId: string) => call<void>('Prune', host, options, planId);
export const openTask = (host: string, task: Task, cols: number, rows: number) =>
  task.kind === 'service' ? call<string>('StartService', cols, rows) : call<string>('OpenTask', host, task, cols, rows);
export const writeTerminal = (id: string, data: string) => call<void>('WriteTerminal', id, data);
export const resizeTerminal = (id: string, cols: number, rows: number) => call<void>('ResizeTerminal', id, cols, rows);
export const ackTerminal = (id: string, n: number) => call<void>('AckTerminal', id, n);
export const closeTask = (id: string) => call<void>('CloseTask', id);
export const quit = (force: boolean) => call<void>('Quit', force);

/** The user wants to quit while tasks run. Returns a function that ends the subscription. */
export const onQuit = (listener: () => void): (() => void) => Events.On('app:quit', listener);

export interface TrayAction {
  action: 'open' | 'stop';
  host: string;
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

/** What a failed call says about its host. */
export function errorKind(error: unknown): ErrorKind {
  const cause = error instanceof Error ? error.cause : undefined;
  return cause && typeof cause === 'object' && 'kind' in cause ? (cause.kind as ErrorKind) : '';
}

/** A new session's ID. */
export function newSessionID(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(16).padStart(2, '0')).join('');
}
