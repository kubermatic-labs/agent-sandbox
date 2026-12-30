import { useCallback, useRef, useState } from 'react';

import { closeTask, newSessionID, type HostRef, type Task } from './api';
import { folderName, on, visible } from './text';

/** Lost: the terminal ended, but as far as the app knows, the session on the remote host goes on. */
export type Result = { code: number } | { error: string } | { lost: true };

/** A terminal tab. */
export interface Tab {
  key: number;
  host: HostRef;
  task: Task;
  title: string;
  /** A session on a remote host that goes on without this tab. */
  lasting: boolean;
  terminalId?: string;
  startedAt?: number;
  /** The user ends what runs in it. */
  closing?: boolean;
  /** The user leaves a lasting session; the tab goes away. */
  leaving?: boolean;
  /** The terminal ended, and the app asks the host about the session. */
  checking?: boolean;
  result?: Result;
}

function baseTitle(host: HostRef, task: Task): string {
  const project = visible(folderName(task.root)) + on(host);
  switch (task.kind) {
    case 'session':
    case 'attach':
      return `${visible(folderName(task.root))} · ${visible(task.name ?? '')}${on(host)}`;
    case 'build':
      return `Build ${project}`;
    case 'init':
      return `Configure ${project}`;
    case 'trust':
      return `Review ${project}`;
    case 'login':
      return `Log in ${visible(task.profile ?? '')}${on(host)}`;
    case 'service':
      return 'Container service';
    case 'connect':
      return `Connect to ${visible(host.name)}`;
  }
}

/** The open terminal tabs. */
export function useTasks() {
  const [tabs, setTabs] = useState<Tab[]>([]);
  const nextKey = useRef(1);

  const update = useCallback(
    (key: number, change: Partial<Tab>) => setTabs((all) => all.map((t) => (t.key === key ? { ...t, ...change } : t))),
    [],
  );

  const open = useCallback((host: HostRef, task: Task, lasting = false) => {
    const key = nextKey.current++;
    setTabs((all) => {
      const base = baseTitle(host, task);
      const taken = new Set(all.map((t) => t.title));
      let title = base;
      for (let n = 2; taken.has(title); n++) title = `${base} (${n})`;
      return [...all, { key, host, title, task, lasting }];
    });
    return key;
  }, []);

  const remove = useCallback((key: number) => setTabs((all) => all.filter((t) => t.key !== key)), []);

  /** Runs an ended tab's command again in the same place, or another one. */
  const restart = useCallback((key: number, task?: Task) => {
    const next = nextKey.current++;
    const again = (t: Tab): Tab => ({
      key: next, host: t.host, title: t.title, lasting: t.lasting,
      task: task ?? { ...t.task, ...(t.task.session && { session: newSessionID() }) },
    });
    setTabs((all) => all.map((t) => (t.key === key ? again(t) : t)));
    return next;
  }, []);

  const close = useCallback(
    (tab: Tab, change: Partial<Tab>) => {
      update(tab.key, change);
      if (tab.terminalId) void closeTask(tab.terminalId).catch(() => {}); // it ended meanwhile
    },
    [update],
  );

  const started = useCallback(
    (tab: Tab, terminalId: string) => {
      update(tab.key, { terminalId, startedAt: Date.now() });
      if (tab.closing || tab.leaving) void closeTask(terminalId).catch(() => {}); // the user was faster
    },
    [update],
  );

  return { tabs, open, update, remove, restart, started, close };
}
