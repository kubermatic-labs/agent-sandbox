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

export interface Status {
  sandboxes: Sandbox[];
  findings: Finding[];
}

export interface CLIInfo {
  path: string;
  version: string;
}

const call = <T>(method: string, ...args: unknown[]): Promise<T> =>
  Call.ByName(`main.App.${method}`, ...args);

export const connect = () => call<CLIInfo>('Connect');
export const getStatus = () => call<Status>('Status', LOCAL);
export const stopSandbox = (root: string, name: string) =>
  call<void>('StopSandbox', LOCAL, root, name);
export const pickProject = () => call<string>('PickProject');
export const openSession = (root: string, name: string, profile: string, cols: number, rows: number) =>
  call<string>('OpenSession', LOCAL, root, name, profile, cols, rows);
export const writeTerminal = (id: string, data: string) => call<void>('WriteTerminal', id, data);
export const resizeTerminal = (id: string, cols: number, rows: number) =>
  call<void>('ResizeTerminal', id, cols, rows);
export const ackTerminal = (id: string, n: number) => call<void>('AckTerminal', id, n);
export const closeSession = (id: string) => call<void>('CloseSession', id);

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
