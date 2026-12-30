import {
  Alert, AppShell, Button, ConfirmDialog, ErrorState, Sidebar, SidebarBrand, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupLabel,
  SidebarHeader, SidebarMenu, SidebarMenuButton, SidebarMenuItem, StatusBadge, ThemeToggle,
} from '@kubermatic/ui-kit';
import { useCallback, useEffect, useRef, useState } from 'react';

import { closeSession, connect, message, pickProject, type CLIInfo } from './api';
import { SandboxList } from './SandboxList';
import { Terminal, type SessionTarget } from './Terminal';
import { folderName, visible } from './text';
import { useStatus } from './useStatus';

interface Session {
  key: number;
  target: SessionTarget;
  title: string;
  terminalId?: string;
  closing?: boolean;
  result?: { code: number } | { error: string };
}

export function App() {
  const [cli, setCLI] = useState<CLIInfo>();
  const [connectError, setConnectError] = useState<string>();
  const [sessions, setSessions] = useState<Session[]>([]);
  const [active, setActive] = useState<number>(); // undefined: the sandbox list
  const [closing, setClosing] = useState<Session>();
  const [pickError, setPickError] = useState<string>();
  const nextKey = useRef(1);
  const { status, error, updatedAt, refresh } = useStatus(!!cli);

  const reconnect = useCallback(() => {
    setConnectError(undefined);
    connect().then(setCLI, (e: unknown) => setConnectError(message(e)));
  }, []);
  useEffect(reconnect, [reconnect]);

  const update = useCallback(
    (key: number, change: Partial<Session>) =>
      setSessions((all) => all.map((s) => (s.key === key ? { ...s, ...change } : s))),
    [],
  );

  const open = useCallback((root: string, name: string) => {
    const key = nextKey.current++;
    setSessions((all) => {
      const base = `${visible(folderName(root))} · ${visible(name)}`;
      const taken = new Set(all.map((s) => s.title));
      let title = base;
      for (let n = 2; taken.has(title); n++) title = `${base} (${n})`;
      return [...all, { key, title, target: { root, name, profile: '' } }];
    });
    setActive(key);
  }, []);

  const pick = useCallback(async () => {
    setPickError(undefined);
    try {
      const root = await pickProject();
      if (root) open(root, 'default');
    } catch (e) {
      setPickError(message(e));
    }
  }, [open]);

  const remove = (key: number) => {
    setSessions((all) => all.filter((s) => s.key !== key));
    setActive((a) => (a === key ? undefined : a));
  };

  if (!cli) {
    return (
      <main className="flex h-screen items-center justify-center p-8">
        {connectError ? (
          <ErrorState title="agent-sandbox is not ready" error={visible(connectError)} onRetry={reconnect} />
        ) : (
          <p role="status">Looking for agent-sandbox…</p>
        )}
      </main>
    );
  }

  return (
    <AppShell
      contentClassName="h-full p-6"
      sidebar={
        <Sidebar label="Main">
          <SidebarHeader>
            <SidebarBrand />
          </SidebarHeader>
          <SidebarContent>
            <SidebarGroup>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton isActive={active === undefined} onClick={() => setActive(undefined)}>
                    Sandboxes
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroup>
            {sessions.length > 0 && (
              <SidebarGroup>
                <SidebarGroupLabel>Sessions</SidebarGroupLabel>
                <SidebarMenu>
                  {sessions.map((s) => (
                    <SidebarMenuItem key={s.key}>
                      <SidebarMenuButton isActive={active === s.key} onClick={() => setActive(s.key)}>
                        {s.title}
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  ))}
                </SidebarMenu>
              </SidebarGroup>
            )}
          </SidebarContent>
          <SidebarFooter>
            <ThemeToggle />
            <p className="text-xs">agent-sandbox {visible(cli.version)}</p>
          </SidebarFooter>
        </Sidebar>
      }
    >
      <div hidden={active !== undefined}>
        {pickError && (
          <Alert tone="error" title="The project could not be opened">
            {visible(pickError)}
          </Alert>
        )}
        <SandboxList status={status} error={error} updatedAt={updatedAt} refresh={refresh} onOpen={open} onPick={pick} />
      </div>
      {sessions.map((s) => (
        <section
          key={s.key}
          hidden={active !== s.key}
          aria-label={`Session ${s.title}`}
          className={active === s.key ? 'flex h-full flex-col gap-3' : undefined}
        >
          <header className="flex items-center gap-3">
            <div className="min-w-0 flex-1">
              <h1 className="font-medium">{s.title}</h1>
              <p className="text-muted-foreground truncate text-xs">{visible(s.target.root)}</p>
            </div>
            {s.result ? (
              <StatusBadge tone={'code' in s.result && s.result.code === 0 ? 'neutral' : 'error'}>
                {'code' in s.result ? `Ended (${s.result.code})` : 'Not started'}
              </StatusBadge>
            ) : (
              s.closing && <StatusBadge tone="pending">Ending</StatusBadge>
            )}
            <Button
              size="sm"
              variant="outline"
              disabled={!s.result && (s.closing || !s.terminalId)}
              onClick={() => (s.result ? remove(s.key) : setClosing(s))}
            >
              {s.result ? 'Close' : 'End session'}
            </Button>
          </header>
          {s.result && 'error' in s.result && (
            <Alert tone="error" title="The session could not be started">
              {visible(s.result.error)}
            </Alert>
          )}
          <div className="min-h-0 flex-1 rounded border p-2">
            <Terminal
              target={s.target}
              active={active === s.key}
              onStarted={(terminalId) => update(s.key, { terminalId })}
              onEnded={(result) => {
                update(s.key, { result });
                void refresh();
              }}
            />
          </div>
        </section>
      ))}
      <ConfirmDialog
        open={!!closing}
        onOpenChange={(isOpen) => !isOpen && setClosing(undefined)}
        onConfirm={() => {
          if (closing?.terminalId) {
            update(closing.key, { closing: true });
            void closeSession(closing.terminalId).catch(() => {}); // it ended meanwhile
          }
          setClosing(undefined);
        }}
        title="End this session?"
        description="The program in it is stopped. Changes to your project stay."
        confirmLabel="End session"
        tone="destructive"
      />
    </AppShell>
  );
}
