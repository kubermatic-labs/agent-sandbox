import { useCallback, useEffect, useRef, useState } from 'react';

import { errorKind, getStatus, LOCAL, message, type ErrorKind, type Overview } from './api';

const FOCUSED = 3_000;
const BACKGROUND = 30_000;
/** With many sandboxes a refresh takes seconds, so the pause grows with it. */
const PAUSE = 3;
/** A remote host that fails is asked again after 5, 10, 20, 40 and then every 60 seconds. */
const RETRY = 5_000;
const MAX_RETRY = 60_000;

/** What is known about a host. After a failure, status is the last data. */
export interface HostState {
  status?: Overview;
  error?: string;
  kind?: ErrorKind;
  updatedAt?: number;
}

type Refresh = () => Promise<Overview | undefined>;

/** Polls one host. Refreshes never overlap, and a failed one keeps the last data (desktop spec 5.3). */
function poll(host: string, report: (change: HostState) => void): { refresh: Refresh; now: () => void; stop: () => void } {
  let running: Promise<Overview | undefined> | undefined;
  let next: Promise<Overview | undefined> | undefined;
  let failures = 0;
  let stopped = false;

  const start: Refresh = () => {
    next = undefined;
    const mine = getStatus(host)
      .then(
        (status) => {
          failures = 0;
          if (!stopped) report({ status, error: undefined, kind: undefined, updatedAt: Date.now() });
          return status;
        },
        (e: unknown) => {
          failures++;
          if (!stopped) report({ error: message(e), kind: errorKind(e) });
          return undefined;
        },
      )
      .finally(() => {
        running = undefined;
      });
    running = mine;
    return mine;
  };
  const refresh: Refresh = () => {
    if (!running) return next ?? start();
    next ??= running.then(start);
    return next;
  };

  let timer: ReturnType<typeof setTimeout>;
  let latest = 0; // only the newest loop goes on
  const loop = async () => {
    const mine = ++latest;
    clearTimeout(timer);
    const begin = Date.now();
    await refresh();
    let pause = Math.max(document.hasFocus() ? FOCUSED : BACKGROUND, PAUSE * (Date.now() - begin));
    if (failures && host !== LOCAL) pause = Math.max(document.hasFocus() ? 0 : BACKGROUND, Math.min(RETRY * 2 ** (failures - 1), MAX_RETRY));
    if (mine === latest) timer = setTimeout(() => void loop(), pause);
  };
  const now = () => void loop();
  now();
  window.addEventListener('focus', now);
  return {
    refresh,
    now,
    stop: () => {
      stopped = true;
      latest++;
      clearTimeout(timer);
      window.removeEventListener('focus', now);
    },
  };
}

/** Polls each host on its own, so a slow one does not delay the others (desktop spec 5.7). */
export function useStatuses(hosts: string[]) {
  const [states, setStates] = useState<Record<string, HostState>>({});
  const pollers = useRef(new Map<string, ReturnType<typeof poll>>());

  const key = JSON.stringify(hosts);
  useEffect(() => {
    const wanted = JSON.parse(key) as string[];
    const all = pollers.current;
    for (const [host, p] of all) {
      if (wanted.includes(host)) continue;
      p.stop();
      all.delete(host);
      setStates(({ [host]: _, ...rest }) => rest);
    }
    for (const host of wanted) {
      if (!all.has(host)) all.set(host, poll(host, (change) => setStates((old) => ({ ...old, [host]: { ...old[host], ...change } }))));
    }
  }, [key]);
  useEffect(() => {
    const all = pollers.current;
    return () => {
      all.forEach((p) => p.stop());
      all.clear();
    };
  }, []);

  /**
   * Resolves to data read after this call, or undefined if it could not be
   * read. A refresh under way may show the state before the caller's action,
   * so another one follows it.
   */
  const refresh = useCallback(async (host: string) => pollers.current.get(host)?.refresh(), []);
  /** Refreshes a host and polls it at the usual pace again. */
  const retry = useCallback((host: string) => pollers.current.get(host)?.now(), []);
  return { states, refresh, retry };
}
