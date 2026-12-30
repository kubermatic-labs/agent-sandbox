import {
  Alert, AppShell, BrandProvider, Button, ConfirmDialog, ErrorState, Sidebar, SidebarBrand, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupLabel,
  SidebarHeader, SidebarMenu, SidebarMenuButton, SidebarMenuItem, ThemeProvider, ThemeToggle,
} from '@kubermatic/ui-kit';
import { useCallback, useEffect, useRef, useState } from 'react';

import { connect, forgetProject, message, onQuit, pickProject, profiles, stopSandbox, type Info, type Overview, type Sandbox, type Task } from './api';
import { CleanupPage } from './CleanupPage';
import { CommandError, FindingsAlert, useAction, useLoad } from './common';
import { LogsPage } from './LogsPage';
import { NewSession, type SessionDraft } from './NewSession';
import { ProfilesPage } from './ProfilesPage';
import { ProjectPage } from './ProjectPage';
import { QuitDialog } from './QuitDialog';
import { SandboxList } from './SandboxList';
import { TaskTab } from './TaskTab';
import { folderName, visible } from './text';
import { useStatus } from './useStatus';
import { useTasks, type Result, type Tab } from './useTasks';

type View = { page: 'sandboxes' } | { page: 'profiles' } | { page: 'cleanup'; root?: string } | { page: 'project'; root: string } | { page: 'logs'; root: string; name: string; back: View } | { page: 'tab'; key: number };

const HOME: View = { page: 'sandboxes' };
const findingKey = (f: Overview['findings'][number]) => JSON.stringify([f.projectId, f.path, f.reason]);

export function App() {
  return (
    <BrandProvider brand={{ name: 'agent-sandbox', logo: <span className="font-bold">agent-sandbox</span>, href: '#' }}>
      <ThemeProvider defaultTheme="system">
        <Start />
      </ThemeProvider>
    </BrandProvider>
  );
}

function Start() {
  const [info, setInfo] = useState<Info>();
  const [connectError, setConnectError] = useState<string>();

  const reconnect = useCallback(async () => {
    setConnectError(undefined);
    try {
      setInfo(await connect());
    } catch (e) {
      setConnectError(message(e));
    }
  }, []);
  useEffect(() => void reconnect(), [reconnect]);

  if (!info || connectError || info.problem) {
    const problem = connectError ?? info?.problem;
    return (
      <main className="flex h-screen items-center justify-center p-8">
        {problem ? (
          <ErrorState title="agent-sandbox is not ready" error={visible(problem)} onRetry={() => void reconnect()} />
        ) : (
          <p role="status">Looking for agent-sandbox…</p>
        )}
      </main>
    );
  }
  return <Main info={info} />;
}

function Main({ info }: { info: Info }) {
  const [view, setView] = useState<View>(HOME);
  const [draft, setDraft] = useState<SessionDraft>();
  const [ending, setEnding] = useState<Tab>();
  const [quitting, setQuitting] = useState(false);
  const [left, setLeft] = useState<Sandbox>(); // still busy after its session ended
  const [generation, setGeneration] = useState(0);
  const pick = useAction();
  const stop = useAction();
  const { status, error, updatedAt, refresh } = useStatus(true);
  const { tabs, open, update, remove, restart, started, end } = useTasks();
  const fresh = useNewFindings(status);

  // Reading the keychain can ask the user to unlock it, so it waits until needed.
  const [needProfiles, setNeedProfiles] = useState(false);
  const credentials = useLoad(useCallback(async () => (needProfiles ? profiles() : undefined), [needProfiles]));
  useEffect(() => {
    if (draft || view.page === 'profiles') setNeedProfiles(true);
  }, [draft, view.page]);

  const openTask = useCallback((task: Task) => setView({ page: 'tab', key: open(task) }), [open]);
  const newSession = useCallback(
    (root: string, sandbox?: Pick<Sandbox, 'name' | 'gitMode'>) => setDraft({ root, name: sandbox?.name, git: sandbox?.gitMode }),
    [],
  );

  const openLogs = (s: Sandbox) => setView({ page: 'logs', root: s.projectRoot, name: s.name, back: view });

  const running = tabs.filter((t) => !t.result);
  useEffect(() => onQuit(() => setQuitting(true)), []);

  const ended = async (tab: Tab, result: Result) => {
    update(tab.key, { result });
    setGeneration((n) => n + 1);
    const now = await refresh();
    if (tab.task.kind === 'login') void credentials.reload();
    if (tab.task.kind !== 'session') return;
    const others = tabs.some((t) => t.key !== tab.key && !t.result && t.task.root === tab.task.root && t.task.name === tab.task.name);
    const sandbox = now?.sandboxes.find((s) => s.projectRoot === tab.task.root && s.name === tab.task.name);
    if (!others && sandbox?.state === 'running' && sandbox.sessions) setLeft(sandbox);
  };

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
                  <SidebarMenuButton isActive={view.page === 'profiles'} onClick={() => setView({ page: 'profiles' })}>
                    Credentials
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton isActive={view.page === 'cleanup'} onClick={() => setView({ page: 'cleanup' })}>
                    Cleanup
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
            <ThemeToggle />
            <p className="text-xs">agent-sandbox {visible(info.cli.version)}</p>
          </SidebarFooter>
        </Sidebar>
      }
    >
      <div className="flex h-full flex-col gap-4">
        {fresh.findings.length > 0 && (
          <div className="flex flex-col gap-2">
            <FindingsAlert findings={fresh.findings} title="New findings: check these files before you use them on this computer" />
            <Button size="sm" variant="outline" className="self-end" onClick={fresh.dismiss}>
              Dismiss
            </Button>
          </div>
        )}
        {left && (
          <Alert
            tone="warning"
            title={`Sandbox ${visible(left.name)} of ${visible(folderName(left.projectRoot))} is still busy`}
            action={
              <div className="flex gap-2">
                <Button
                  size="sm"
                  variant="outline"
                  disabled={stop.busy}
                  onClick={() =>
                    void stop.run(() => stopSandbox(left.projectRoot, left.name)).then(async (ok) => {
                      await refresh();
                      if (ok) setLeft(undefined);
                    })
                  }
                >
                  Stop sandbox
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setLeft(undefined)}>
                  Keep it
                </Button>
              </div>
            }
          >
            The session ended, but {left.sessions} {left.sessions === 1 ? 'process is' : 'processes are'} still running in it.
          </Alert>
        )}
        <CommandError title="The sandbox could not be stopped" error={stop.error} />
        {view.page !== 'tab' && <CommandError title="The project could not be opened" error={pick.error} />}
        {view.page === 'sandboxes' && (
          <SandboxList
            status={status}
            error={error}
            updatedAt={updatedAt}
            refresh={refresh}
            onProject={(root) => setView({ page: 'project', root })}
            onSession={newSession}
            onLogs={openLogs}
            onPick={() =>
              void pick.run(async () => {
                const root = await pickProject();
                await refresh();
                if (root) setView({ page: 'project', root });
              })
            }
            onForget={(root) => void pick.run(() => forgetProject(root)).then(refresh)}
          />
        )}
        {view.page === 'project' && (
          <ProjectPage
            key={view.root}
            root={view.root}
            status={status}
            statusError={error}
            updatedAt={updatedAt}
            generation={generation}
            refresh={refresh}
            onBack={() => setView(HOME)}
            onSession={newSession}
            onLogs={openLogs}
            onTask={openTask}
            onCleanup={(root) => setView({ page: 'cleanup', root })}
          />
        )}
        {view.page === 'logs' && <LogsPage root={view.root} name={view.name} onBack={() => setView(view.back)} />}
        {view.page === 'profiles' && (
          <ProfilesPage profiles={credentials.data} error={credentials.error} reload={credentials.reload} onTask={openTask} />
        )}
        {view.page === 'cleanup' && <CleanupPage key={view.root} root={view.root} projects={status?.projects ?? []} refresh={refresh} />}
        <div className={view.page === 'tab' ? 'min-h-0 flex-1' : undefined}>
          {tabs.map((t) => (
            <TaskTab
              key={t.key}
              tab={t}
              active={view.page === 'tab' && view.key === t.key}
              onStarted={(terminalId) => started(t, terminalId)}
              onEnded={(result) => void ended(t, result)}
              onEnd={() => setEnding(t)}
              onRestart={() => setView({ page: 'tab', key: restart(t.key) })}
              onClose={() => {
                remove(t.key);
                setView(t.task.kind === 'session' ? HOME : t.task.kind === 'login' ? { page: 'profiles' } : { page: 'project', root: t.task.root });
              }}
            />
          ))}
        </div>
      </div>
      {draft && (
        <NewSession
          draft={draft}
          profiles={credentials.data}
          onClose={() => setDraft(undefined)}
          onOpen={(task) => {
            setDraft(undefined);
            openTask(task);
          }}
        />
      )}
      {quitting && (
        <QuitDialog
          running={running}
          onEndAll={() => running.forEach(end)}
          onClose={() => setQuitting(false)}
        />
      )}
      <ConfirmDialog
        open={!!ending}
        onOpenChange={(isOpen) => !isOpen && setEnding(undefined)}
        onConfirm={() => {
          if (ending) end(ending);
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

/** Findings that appeared while the app ran, until the user dismisses them. */
function useNewFindings(status?: Overview) {
  const known = useRef<Set<string>>(undefined);
  const [fresh, setFresh] = useState<string[]>([]);
  useEffect(() => {
    if (!status) return;
    const keys = status.findings.map(findingKey);
    const added = known.current ? keys.filter((k) => !known.current!.has(k)) : [];
    known.current = new Set(keys);
    setFresh((old) => {
      const next = [...old.filter((k) => keys.includes(k)), ...added.filter((k) => !old.includes(k))];
      return next.length || old.length ? next : old;
    });
  }, [status]);
  return {
    findings: status?.findings.filter((f) => fresh.includes(findingKey(f))) ?? [],
    dismiss: () => setFresh([]),
  };
}
