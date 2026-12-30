import {
  Alert, AppShell, BrandProvider, Button, ConfirmDialog, ErrorState, Sidebar, SidebarBrand, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupLabel,
  SidebarHeader, SidebarMenu, SidebarMenuButton, SidebarMenuItem, ThemeProvider, useTheme,
} from '@kubermatic/ui-kit';
import { useCallback, useEffect, useRef, useState } from 'react';

import {
  connect, connectHost, disconnectHost, endSession, errorKind, forgetProject, forgetSession, HERE, hosts as listHosts, LOCAL, message, onQuit, onTray,
  pickProject, removeHost, saveSettings, setupChecks, stopSandbox,
  type Check, type Finding, type Host, type HostRef, type Info, type RemoteSession, type Sandbox, type Settings, type Task,
} from './api';
import { CleanupPage } from './CleanupPage';
import { CloseSession } from './CloseSession';
import { CommandError, FindingsAlert, useAction } from './common';
import { FolderDialog } from './FolderDialog';
import { HostPage } from './HostPage';
import { HostsPage, type HostActions } from './HostsPage';
import { LogsPage } from './LogsPage';
import { NewSession, type SessionDraft } from './NewSession';
import { ProfilesPage } from './ProfilesPage';
import { ProjectPage } from './ProjectPage';
import { QuitDialog } from './QuitDialog';
import { SandboxList } from './SandboxList';
import { StopDialog } from './SandboxTable';
import type { SessionActions } from './SessionTable';
import { SettingsPage } from './SettingsPage';
import { SetupPage } from './SetupPage';
import { TaskTab } from './TaskTab';
import { folderName, on, visible } from './text';
import { useProfiles } from './useProfiles';
import { useStatuses, type HostState } from './useStatus';
import { useTasks, type Result, type Tab } from './useTasks';

type View =
  | { page: 'sandboxes' }
  | { page: 'hosts' }
  | { page: 'host'; host: string }
  | { page: 'profiles'; host: HostRef }
  | { page: 'cleanup'; host: HostRef; root?: string }
  | { page: 'settings' }
  | { page: 'project'; host: HostRef; root: string }
  | { page: 'logs'; host: HostRef; root: string; name: string; back: View }
  | { page: 'tab'; key: number };

const HOME: View = { page: 'sandboxes' };
/** A tab that lost its connection so soon after it attached does not attach again by itself. */
const STABLE = 10_000;
const findingKey = (f: Finding) => JSON.stringify([f.projectId, f.path, f.reason]);
const at = (host: HostRef, s: Sandbox) => ({ host, sandbox: s });

export function App() {
  return (
    <BrandProvider brand={{ name: 'agent-sandbox', logo: <span className="font-bold">agent-sandbox</span>, href: '#' }}>
      {/* The app's own settings keep the theme. */}
      <ThemeProvider defaultTheme="system" storageKey={null}>
        <Start />
      </ThemeProvider>
    </BrandProvider>
  );
}

/** Connects to the CLI and checks the system; shows the setup page if something is missing (desktop spec 9.4). */
function Start() {
  const [info, setInfo] = useState<Info>();
  const [checks, setChecks] = useState<Check[]>();
  const [hosts, setHosts] = useState<Host[]>([]);
  const [error, setError] = useState<string>();
  const [ready, setReady] = useState(false);
  const { setTheme } = useTheme();

  const reconnect = useCallback(async () => {
    setError(undefined);
    try {
      const now = await connect();
      setTheme(now.settings.theme);
      const [found, remote] = await Promise.all([setupChecks(LOCAL), listHosts()]);
      setInfo(now);
      setChecks(found);
      setHosts(remote);
      // With remote hosts the app is of use even if this computer is not set up.
      setReady(remote.length > 0 || (!now.problem && !found.some((c) => c.state === 'failed')));
    } catch (e) {
      setError(message(e));
    }
  }, [setTheme]);
  useEffect(() => void reconnect(), [reconnect]);

  const save = useCallback(
    async (settings: Settings) => {
      await saveSettings(settings);
      setTheme(settings.theme);
      if (settings.cliPath !== info?.settings.cliPath) await reconnect();
      else setInfo((old) => old && { ...old, settings });
    },
    [info, reconnect, setTheme],
  );

  if (error || !info || !checks) {
    return (
      <main className="flex h-screen items-center justify-center p-8">
        {error ? (
          <ErrorState title="agent-sandbox is not ready" error={visible(error)} onRetry={() => void reconnect()} />
        ) : (
          <p role="status">Looking for agent-sandbox…</p>
        )}
      </main>
    );
  }
  if (!ready) return <SetupPage info={info} checks={checks} onCheck={reconnect} onSave={save} onContinue={() => setReady(true)} />;
  return <Main info={info} initialHosts={hosts} onSave={save} />;
}

function Main({ info, initialHosts, onSave }: { info: Info; initialHosts: Host[]; onSave: (settings: Settings) => Promise<void> }) {
  const [hosts, setHosts] = useState(initialHosts);
  // Someone who came here without a usable CLI wants remote hosts.
  const [view, setView] = useState<View>(info.problem && !initialHosts.length ? { page: 'hosts' } : HOME);
  const [draft, setDraft] = useState<SessionDraft>();
  const [ending, setEnding] = useState<Tab>();
  const [quitting, setQuitting] = useState(false);
  const [left, setLeft] = useState<{ host: HostRef; sandbox: Sandbox }>(); // still busy after its session ended
  const [generation, setGeneration] = useState(0);
  const [picking, setPicking] = useState<Host>(); // a folder on this host
  const [leaving, setLeaving] = useState<Host>(); // to disconnect, while tabs need the connection
  const [connecting, setConnecting] = useState<string>();
  const pick = useAction();
  const stop = useAction();
  const { states: polled, refresh, retry } = useStatuses([...(info.problem ? [] : [LOCAL]), ...hosts.map((h) => h.id)]);
  const states: Record<string, HostState> = info.problem ? { ...polled, [LOCAL]: { error: info.problem } } : polled;
  const { tabs, open, update, remove, restart, started, close } = useTasks();
  const fresh = useNewFindings(states, [HERE, ...hosts]);
  const refs: HostRef[] = [HERE, ...hosts];
  const usable = (host: HostRef) => !host.name || (!!states[host.id]?.status && states[host.id]?.error === undefined);

  // Reading the keychain can ask the user to unlock it, so it waits until needed.
  const credentials = useProfiles();
  const needed = draft?.host ?? (view.page === 'profiles' ? view.host : undefined);
  const { need } = credentials;
  const canRead = !!needed && usable(needed);
  useEffect(() => {
    if (needed && canRead) need(needed.id);
  }, [needed, canRead, need]);

  const openTask = useCallback((host: HostRef, task: Task, lasting = false) => setView({ page: 'tab', key: open(host, task, lasting) }), [open]);
  const newSession = useCallback(
    (host: HostRef, root: string, sandbox?: Pick<Sandbox, 'name' | 'gitMode'>) => setDraft({ host, root, name: sandbox?.name, git: sandbox?.gitMode }),
    [],
  );

  const openLogs = (host: HostRef, s: Sandbox) => setView({ page: 'logs', host, root: s.projectRoot, name: s.name, back: view });

  const [stopping, setStopping] = useState<{ host: HostRef; sandbox: Sandbox }>(); // chosen in the tray
  const onChoice = useRef<Parameters<typeof onTray>[0]>(() => {});
  onChoice.current = ({ action, host: id, root, name }) => {
    const host = refs.find((h) => h.id === id);
    const sandbox = states[id]?.status?.sandboxes.find((s) => s.projectRoot === root && s.name === name);
    if (!host || !sandbox || !usable(host)) return;
    if (action === 'open') newSession(host, root, sandbox);
    else setStopping(at(host, sandbox));
  };
  useEffect(() => onTray((choice) => onChoice.current(choice)), []);

  // Only these need the app or its connection.
  const running = tabs.filter((t) => !t.result && !t.lasting && t.task.kind !== 'connect');
  useEffect(() => onQuit(() => setQuitting(true)), []);

  /** Shows another command in the tab's place. */
  const replace = (tab: Tab, task?: Task) => {
    const key = restart(tab.key, task);
    setView((v) => (v.page === 'tab' && v.key === tab.key ? { page: 'tab', key } : v));
  };
  const attach = (tab: Tab) => replace(tab, { ...tab.task, kind: 'attach' });
  const leave = (tab: Tab, to: View) => {
    remove(tab.key);
    setView((v) => (v.page === 'tab' && v.key === tab.key ? to : v));
  };

  const ended = async (tab: Tab, result: Result) => {
    const { host, task } = tab;
    if (task.kind === 'connect') {
      if ('code' in result && result.code === 0) leave(tab, { page: 'hosts' });
      else update(tab.key, { result });
      retry(host.id);
      return;
    }
    if (tab.leaving) {
      leave(tab, HOME);
      void refresh(host.id);
      return;
    }
    update(tab.key, tab.lasting ? { checking: true } : { result });
    setGeneration((n) => n + 1);
    const now = await refresh(host.id);
    const session = task.session && now?.sessions.find((s) => s.id === task.session);
    if (session && session.exitCode !== null) {
      result = { code: session.exitCode };
      void forgetSession(host.id, session.id).then(() => refresh(host.id), () => {}); // the tab says how it ended
    } else if (tab.lasting && (session || !now) && !('error' in result && !tab.startedAt)) {
      // attach fails by itself, for example without tmux; 255 is ssh's own failure.
      if (session && task.kind === 'attach' && 'code' in result && ![0, 255].includes(result.code)) return update(tab.key, { checking: false, result });
      if (session && tab.startedAt && Date.now() - tab.startedAt > STABLE) return attach(tab);
      result = { lost: true };
    }
    if (tab.lasting) update(tab.key, { checking: false, result });
    if (task.kind === 'login') void credentials.reload(host.id);
    if ((task.kind !== 'session' && task.kind !== 'attach') || 'lost' in result) return;
    const same = (t: { root: string; name?: string }) => t.root === task.root && t.name === task.name;
    const others =
      tabs.some((t) => t.key !== tab.key && !t.result && t.host.id === host.id && same(t.task)) ||
      now?.sessions.some((s) => s.id !== task.session && s.exitCode === null && same(s));
    const sandbox = now?.sandboxes.find((s) => s.projectRoot === task.root && s.name === task.name);
    if (!others && sandbox?.state === 'running' && sandbox.sessions) setLeft(at(host, sandbox));
  };

  // A host that is back gets its tabs back (desktop spec 5.7).
  const wasUsable = useRef<Record<string, boolean>>({});
  useEffect(() => {
    for (const h of hosts) {
      const ok = usable(h);
      if (ok && wasUsable.current[h.id] === false) {
        for (const t of tabs) {
          if (t.host.id !== h.id || !t.result || !('lost' in t.result)) continue;
          if (states[h.id]?.status?.sessions.some((s) => s.id === t.task.session && s.exitCode === null)) attach(t);
        }
      }
      wasUsable.current[h.id] = ok;
    }
  });

  const reloadHosts = async () => setHosts(await listHosts());
  const disconnect = async (host: Host) => {
    await disconnectHost(host.id);
    await refresh(host.id);
  };
  const hostActions: HostActions = {
    connecting,
    connect: (host) =>
      void pick.run(async () => {
        const tab = tabs.find((t) => t.host.id === host.id && t.task.kind === 'connect' && !t.result);
        if (tab) return setView({ page: 'tab', key: tab.key });
        setConnecting(host.id);
        try {
          await connectHost(host.id);
        } catch (e) {
          if (errorKind(e) === 'login') return openTask(host, { kind: 'connect', root: '' });
          if (!errorKind(e)) throw e; // else the host's state says it
        } finally {
          setConnecting(undefined);
        }
        retry(host.id);
      }),
    disconnect: (host) => {
      if (running.some((t) => t.host.id === host.id)) setLeaving(host);
      else void pick.run(() => disconnect(host));
    },
    remove: async (host) => {
      tabs.filter((t) => t.host.id === host.id).forEach((t) => {
        close(t, { leaving: true });
        remove(t.key);
      });
      await removeHost(host.id);
      await reloadHosts();
    },
    setup: (host) => setView({ page: 'host', host: host.id }),
  };

  const sessionTab = (host: HostRef, s: RemoteSession) => tabs.find((t) => t.host.id === host.id && t.task.session === s.id && !t.result);
  const sessions: SessionActions = {
    isOpen: (host, s) => !!sessionTab(host, s),
    show: (host, s) => {
      const tab = sessionTab(host, s);
      if (tab) return setView({ page: 'tab', key: tab.key });
      const lost = tabs.find((t) => t.host.id === host.id && t.task.session === s.id);
      if (lost) remove(lost.key);
      openTask(host, { kind: 'attach', root: s.root, name: s.name, session: s.id }, true);
    },
    end: async (host, s) => {
      await endSession(host.id, s.id);
      await refresh(host.id);
    },
    forget: async (host, s) => {
      await forgetSession(host.id, s.id);
      await refresh(host.id);
    },
  };
  const pickOn = (host: HostRef) => setPicking(hosts.find((h) => h.id === host.id));
  const hostOf = (id: string) => hosts.find((h) => h.id === id);
  const shownHost = view.page === 'host' ? hostOf(view.host) : undefined;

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
                  <SidebarMenuButton isActive={['sandboxes', 'project', 'logs'].includes(view.page)} onClick={() => setView(HOME)}>
                    Sandboxes
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton isActive={['hosts', 'host'].includes(view.page)} onClick={() => setView({ page: 'hosts' })}>
                    Hosts
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton isActive={view.page === 'profiles'} onClick={() => setView({ page: 'profiles', host: info.problem && hosts[0] ? hosts[0] : HERE })}>
                    Credentials
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton isActive={view.page === 'cleanup'} onClick={() => setView({ page: 'cleanup', host: info.problem && hosts[0] ? hosts[0] : HERE })}>
                    Cleanup
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton isActive={view.page === 'settings'} onClick={() => setView({ page: 'settings' })}>
                    Settings
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroup>
            {tabs.length > 0 && (
              <SidebarGroup>
                <SidebarGroupLabel>Terminals</SidebarGroupLabel>
                <SidebarMenu>
                  {tabs.map((t) => (
                    <SidebarMenuItem key={t.key}>
                      <SidebarMenuButton isActive={view.page === 'tab' && view.key === t.key} onClick={() => setView({ page: 'tab', key: t.key })}>
                        {t.title}
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  ))}
                </SidebarMenu>
              </SidebarGroup>
            )}
          </SidebarContent>
          <SidebarFooter>
            <p className="text-xs">{info.problem ? 'Only remote hosts' : `agent-sandbox ${visible(info.cli.version)}`}</p>
          </SidebarFooter>
        </Sidebar>
      }
    >
      <div className="flex h-full flex-col gap-4">
        {fresh.found.length > 0 && (
          <div className="flex flex-col gap-2">
            {fresh.found.map(({ host, findings }) => (
              <FindingsAlert key={host.id} host={host} findings={findings} isNew />
            ))}
            <Button size="sm" variant="outline" className="self-end" onClick={fresh.dismiss}>
              Dismiss
            </Button>
          </div>
        )}
        <StopDialog
          host={stopping?.host ?? HERE}
          sandbox={stopping?.sandbox}
          refresh={() => refresh(stopping?.host.id ?? LOCAL)}
          onClose={() => setStopping(undefined)}
        />
        {left && (
          <Alert
            tone="warning"
            title={`Sandbox ${visible(left.sandbox.name)} of ${visible(folderName(left.sandbox.projectRoot))}${on(left.host)} is still busy`}
            action={
              <div className="flex gap-2">
                <Button
                  size="sm"
                  variant="outline"
                  disabled={stop.busy}
                  onClick={() =>
                    void stop.run(() => stopSandbox(left.host.id, left.sandbox.projectRoot, left.sandbox.name)).then(async (ok) => {
                      await refresh(left.host.id);
                      if (ok) setLeft(undefined);
                    })
                  }
                >
                  Stop sandbox
                </Button>
                <Button size="sm" variant="ghost" onClick={() => (stop.busy ? stop.cancel() : setLeft(undefined))}>
                  {stop.busy ? 'Cancel' : 'Keep it'}
                </Button>
              </div>
            }
          >
            The session ended, but {left.sandbox.sessions} {left.sandbox.sessions === 1 ? 'process is' : 'processes are'} still running in it.
          </Alert>
        )}
        <CommandError title="The sandbox could not be stopped" error={stop.error} />
        {view.page !== 'tab' && <CommandError title="That did not work" error={pick.error} />}
        {view.page === 'sandboxes' && (
          <SandboxList
            here={HERE}
            hosts={hosts}
            states={states}
            hostActions={hostActions}
            sessions={sessions}
            refresh={refresh}
            onProject={(host, root) => setView({ page: 'project', host, root })}
            onSession={newSession}
            onLogs={openLogs}
            onPick={() =>
              void pick.run(async () => {
                const root = await pickProject();
                await refresh(LOCAL);
                if (root) setView({ page: 'project', host: HERE, root });
              })
            }
            onFolder={pickOn}
            onSetup={() => setView({ page: 'settings' })}
            onForget={(host, root) => void pick.run(() => forgetProject(host.id, root)).then(() => refresh(host.id))}
          />
        )}
        {view.page === 'hosts' && (
          <HostsPage
            hosts={hosts}
            states={states}
            actions={hostActions}
            onAdded={async (id) => {
              const all = await listHosts();
              const added = all.find((h) => h.id === id);
              // The first connection is made where ssh can ask (desktop spec 5.7).
              if (added) openTask(added, { kind: 'connect', root: '' });
              setHosts(all);
            }}
          />
        )}
        {shownHost && (
          <HostPage
            key={shownHost.id}
            host={shownHost}
            state={states[shownHost.id]}
            actions={hostActions}
            refresh={() => refresh(shownHost.id)}
            onBack={() => setView({ page: 'hosts' })}
          />
        )}
        {view.page === 'project' && (
          <ProjectPage
            key={view.host.id + view.root}
            host={view.host}
            disabled={!usable(view.host)}
            sessions={sessions}
            root={view.root}
            status={states[view.host.id]?.status}
            statusError={states[view.host.id]?.error}
            updatedAt={states[view.host.id]?.updatedAt}
            generation={generation}
            refresh={() => refresh(view.host.id)}
            onBack={() => setView(HOME)}
            onSession={newSession}
            onLogs={openLogs}
            onTask={openTask}
            onCleanup={(host, root) => setView({ page: 'cleanup', host, root })}
          />
        )}
        {view.page === 'logs' && <LogsPage host={view.host} root={view.root} name={view.name} onBack={() => setView(view.back)} />}
        {view.page === 'profiles' && (
          <ProfilesPage
            key={view.host.id}
            host={view.host}
            hosts={refs}
            onHost={(host) => setView({ page: 'profiles', host })}
            disabled={!usable(view.host)}
            profiles={credentials.all[view.host.id]?.data}
            error={credentials.all[view.host.id]?.error ?? (usable(view.host) ? undefined : states[view.host.id]?.error)}
            reload={() => credentials.reload(view.host.id)}
            onTask={(task) => openTask(view.host, task)}
          />
        )}
        {view.page === 'cleanup' && (
          <CleanupPage
            key={view.host.id + (view.root ?? '')}
            host={view.host}
            hosts={refs}
            onHost={(host) => setView({ page: 'cleanup', host })}
            disabled={!usable(view.host)}
            root={view.root}
            projects={states[view.host.id]?.status?.projects ?? []}
            refresh={() => refresh(view.host.id)}
          />
        )}
        {view.page === 'settings' && <SettingsPage info={info} busy={tabs.some((t) => !t.result)} onSave={onSave} onTask={(task) => openTask(HERE, task)} />}
        <div className={view.page === 'tab' ? 'min-h-0 flex-1' : undefined}>
          {tabs.map((t) => (
            <TaskTab
              key={t.key}
              tab={t}
              active={view.page === 'tab' && view.key === t.key}
              webgl={info.settings.renderer === 'webgl'}
              onStarted={(terminalId) => started(t, terminalId)}
              onEnded={(result) => void ended(t, result)}
              onEnd={() => setEnding(t)}
              onRestart={() => replace(t)}
              onAttach={() => attach(t)}
              onClose={() => leave(t, after(t))}
            />
          ))}
        </div>
      </div>
      {draft && (
        <NewSession
          draft={draft}
          profiles={credentials.all[draft.host.id]?.data}
          onClose={() => setDraft(undefined)}
          onOpen={(task, lasting) => {
            setDraft(undefined);
            openTask(draft.host, task, lasting);
          }}
        />
      )}
      {picking && (
        <FolderDialog
          host={picking}
          onClose={() => setPicking(undefined)}
          onOpened={(root) => {
            setPicking(undefined);
            setView({ page: 'project', host: picking, root });
            void Promise.all([refresh(picking.id), reloadHosts()]);
          }}
        />
      )}
      {quitting && (
        <QuitDialog
          running={running}
          lasting={tabs.filter((t) => !t.result && t.lasting).length}
          onEndAll={() => running.forEach((t) => close(t, { closing: true }))}
          onClose={() => setQuitting(false)}
        />
      )}
      <ConfirmDialog
        open={!!leaving}
        onOpenChange={(isOpen) => !isOpen && setLeaving(undefined)}
        onConfirm={() => {
          if (leaving) void pick.run(() => disconnect(leaving));
          setLeaving(undefined);
        }}
        title={`Disconnect ${visible(leaving?.name ?? '')}?`}
        description="Some terminals need the connection, and what runs in them ends with it. Lasting sessions go on."
        confirmLabel="Disconnect"
        tone="destructive"
      >
        <ul className="list-disc pl-5 text-sm">
          {running
            .filter((t) => t.host.id === leaving?.id)
            .map((t) => (
              <li key={t.key}>{t.title}</li>
            ))}
        </ul>
      </ConfirmDialog>
      {ending?.lasting && (
        <CloseSession
          tab={ending}
          onDisconnect={() => {
            close(ending, { leaving: true });
            setEnding(undefined);
          }}
          onEnd={async () => {
            await endSession(ending.host.id, ending.task.session!);
            update(ending.key, { closing: true });
          }}
          onClose={() => setEnding(undefined)}
        />
      )}
      <ConfirmDialog
        open={!!ending && !ending.lasting}
        onOpenChange={(isOpen) => !isOpen && setEnding(undefined)}
        onConfirm={() => {
          if (ending) close(ending, { closing: true });
          setEnding(undefined);
        }}
        title={ending?.task.kind === 'session' ? 'End this session?' : 'Cancel this command?'}
        description={ending?.task.kind === 'session' ? 'The program in it is stopped. Changes to your project stay.' : 'It stops before it is done.'}
        confirmLabel={ending?.task.kind === 'session' ? 'End session' : 'Cancel command'}
        cancelLabel="Keep it running"
        tone="destructive"
      />
    </AppShell>
  );
}

/** Where to go after a tab was closed. */
function after({ host, task }: Tab): View {
  switch (task.kind) {
    case 'session':
    case 'attach':
      return HOME;
    case 'login':
      return { page: 'profiles', host };
    case 'service':
      return { page: 'settings' };
    case 'connect':
      return { page: 'hosts' };
    default:
      return { page: 'project', host, root: task.root };
  }
}

/** Findings that appeared while the app ran, by host, until the user dismisses them. */
function useNewFindings(states: Record<string, HostState>, hosts: HostRef[]) {
  const known = useRef<Record<string, Set<string>>>({});
  const seen = useRef<Record<string, unknown>>({}); // the status last looked at
  const [fresh, setFresh] = useState<Record<string, string[]>>({});
  useEffect(() => {
    for (const [host, { status }] of Object.entries(states)) {
      if (!status || seen.current[host] === status) continue;
      seen.current[host] = status;
      const keys = status.findings.map(findingKey);
      const before = known.current[host];
      const added = before ? keys.filter((k) => !before.has(k)) : [];
      known.current[host] = new Set(keys);
      setFresh((all) => {
        const old = all[host] ?? [];
        const next = [...old.filter((k) => keys.includes(k)), ...added.filter((k) => !old.includes(k))];
        return next.length || old.length ? { ...all, [host]: next } : all;
      });
    }
  }, [states]);
  return {
    found: hosts
      .map((host) => ({ host, findings: states[host.id]?.status?.findings.filter((f) => fresh[host.id]?.includes(findingKey(f))) ?? [] }))
      .filter((f) => f.findings.length > 0),
    dismiss: () => setFresh({}),
  };
}
