import { useCallback, useRef, useState } from 'react';

import { closeTask, type Task } from './api';
import { folderName, visible } from './text';

export type Result = { code: number } | { error: string };

/** A terminal tab. */
export interface Tab {
  key: number;
  task: Task;
  title: string;
  terminalId?: string;
  closing?: boolean;
  result?: Result;
}

function baseTitle(task: Task): string {
  const project = visible(folderName(task.root));
  switch (task.kind) {
    case 'session':
      return `${project} · ${visible(task.name ?? '')}`;
    case 'build':
      return `Build ${project}`;
    case 'init':
      return `Configure ${project}`;
    case 'trust':
      return `Review ${project}`;
    case 'login':
      return `Log in ${visible(task.profile ?? '')}`;
    case 'service':
      return 'Container service';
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

  const open = useCallback((task: Task) => {
    const key = nextKey.current++;
    setTabs((all) => {
      const base = baseTitle(task);
      const taken = new Set(all.map((t) => t.title));
      let title = base;
      for (let n = 2; taken.has(title); n++) title = `${base} (${n})`;
      return [...all, { key, title, task }];
    });
    return key;
  }, []);

  const remove = useCallback((key: number) => setTabs((all) => all.filter((t) => t.key !== key)), []);

  /** Runs an ended tab's command again in the same place. */
  const restart = useCallback((key: number) => {
    const next = nextKey.current++;
    setTabs((all) => all.map((t) => (t.key === key ? { key: next, title: t.title, task: { ...t.task } } : t)));
    return next;
  }, []);

  const end = useCallback(
    (tab: Tab) => {
      update(tab.key, { closing: true });
      if (tab.terminalId) void closeTask(tab.terminalId).catch(() => {}); // it ended meanwhile
    },
    [update],
  );

  const started = useCallback(
    (tab: Tab, terminalId: string) => {
      update(tab.key, { terminalId });
      if (tab.closing) void closeTask(terminalId).catch(() => {}); // the user was faster
    },
    [update],
  );

  return { tabs, open, update, remove, restart, started, end };
}
