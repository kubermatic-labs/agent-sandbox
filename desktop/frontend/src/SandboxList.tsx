import { Alert, Button, EmptyState, ErrorState, PageHeader, Section, Skeleton, StatusBadge } from '@kubermatic/ui-kit';

import type { Host, HostRef, Sandbox } from './api';
import { FindingsAlert } from './common';
import { hostState, isOff, type HostActions } from './HostsPage';
import { SandboxTable } from './SandboxTable';
import { SessionTable, type SessionActions } from './SessionTable';
import { folderName, on, uptime, visible } from './text';
import type { HostState } from './useStatus';

interface Shared {
  refresh: (host: string) => Promise<unknown>;
  onProject: (host: HostRef, root: string) => void;
  onSession: (host: HostRef, root: string, sandbox?: Sandbox) => void;
  onLogs: (host: HostRef, sandbox: Sandbox) => void;
  onForget: (host: HostRef, root: string) => void;
  sessions: SessionActions;
}

interface Props extends Shared {
  here: HostRef;
  hosts: Host[];
  states: Record<string, HostState>;
  hostActions: HostActions;
  /** Opens a project on this computer. */
  onPick: () => void;
  /** Opens a project on a remote host. */
  onFolder: (host: Host) => void;
  onSetup: () => void;
}

/** Every project with its sandboxes, by host and folder name. */
export function SandboxList({ here, hosts, states, hostActions, onPick, onFolder, onSetup, ...shared }: Props) {
  const local = states[here.id];
  const open = <Button onClick={onPick}>Open project</Button>;
  const failed = local?.error !== undefined && !local.status && (
    <ErrorState
      title="The sandboxes could not be listed"
      error={visible(local.error)}
      onRetry={() => void shared.refresh(here.id)}
      action={
        <Button variant="outline" onClick={onSetup}>
          Check the setup
        </Button>
      }
    />
  );
  const mine = (
    <>
      {local?.error !== undefined && local.status && <Outdated error={local.error} updatedAt={local.updatedAt} />}
      {failed}
      {!local?.status && !failed && <Skeleton className="h-40 w-full" />}
      <Projects
        host={here}
        state={local}
        disabled={false}
        empty={<EmptyState title="No sandboxes yet" description="Open a project to start one." action={hosts.length ? undefined : open} />}
        {...shared}
      />
    </>
  );
  if (!hosts.length) {
    return (
      <div className="flex flex-col gap-4">
        <PageHeader title="Sandboxes" description="Every project's sandboxes on this computer." actions={open} />
        {mine}
      </div>
    );
  }
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="Sandboxes" description="Every project's sandboxes, by host." />
      <Group name="This computer" actions={<Button size="sm" onClick={onPick}>Open project</Button>}>
        {mine}
      </Group>
      {hosts.map((h) => (
        <RemoteHost key={h.id} host={h} state={states[h.id]} actions={hostActions} onFolder={() => onFolder(h)} {...shared} />
      ))}
    </div>
  );
}

function Group({ name, badge, actions, children }: { name: string; badge?: React.ReactNode; actions: React.ReactNode; children: React.ReactNode }) {
  return (
    <section aria-label={`Host ${name}`} className="flex flex-col gap-4 border-t pt-4">
      <header className="flex items-center justify-between gap-4">
        <div className="flex min-w-0 items-center gap-2">
          <h2 className="font-heading truncate text-xl font-bold">{name}</h2>
          {badge}
        </div>
        <div className="flex shrink-0 gap-2">{actions}</div>
      </header>
      {children}
    </section>
  );
}

function RemoteHost({ host, state, actions, onFolder, ...shared }: Shared & { host: Host; state?: HostState; actions: HostActions; onFolder: () => void }) {
  const { tone, label } = hostState(state);
  const off = isOff(state);
  const disabled = !state?.status || state.error !== undefined;
  return (
    <Group
      name={visible(host.name) + (host.port ? `, port ${host.port}` : '')}
      badge={
        <StatusBadge tone={tone} dot>
          {label}
        </StatusBadge>
      }
      actions={
        <>
          {off && (
            <Button size="sm" disabled={actions.connecting === host.id} onClick={() => actions.connect(host)}>
              {actions.connecting === host.id ? 'Connecting…' : 'Connect'}
            </Button>
          )}
          {state?.error !== undefined && !off && (
            <Button size="sm" onClick={() => actions.setup(host)}>
              Set up
            </Button>
          )}
          {!off && (
            <Button size="sm" variant={disabled ? 'outline' : 'default'} disabled={disabled} onClick={onFolder}>
              Open project
            </Button>
          )}
        </>
      }
    >
      {state?.error !== undefined && (state.kind !== 'off' || state.status) && <Outdated error={state.error} updatedAt={state.updatedAt} />}
      {!state && <Skeleton className="h-24 w-full" />}
      <SessionTable host={host} disabled={disabled} sessions={state?.status?.sessions ?? []} actions={shared.sessions} />
      <Projects host={host} state={state} disabled={disabled} empty={<p className="text-muted-foreground text-sm">No sandboxes. Open a project to start one.</p>} {...shared} />
    </Group>
  );
}

function Projects({ host, state, disabled, empty, refresh, onProject, onSession, onLogs, onForget }: Shared & { host: HostRef; state?: HostState; disabled: boolean; empty: React.ReactNode }) {
  const status = state?.status;
  if (!status) return null;
  const unknown = status.sandboxes.filter((s) => !s.projectRoot);
  const again = () => refresh(host.id);
  return (
    <>
      <FindingsAlert host={host} findings={status.findings.filter((f) => !f.projectRoot)} />
      {!status.projects.length && !unknown.length && empty}
      {status.projects.map((p) => {
        const sandboxes = status.sandboxes.filter((s) => s.projectRoot === p.root);
        const findings = status.findings.filter((f) => f.projectRoot === p.root);
        const name = visible(folderName(p.root));
        return (
          <Section
            key={p.root}
            title={
              <span className="flex items-center gap-2">
                {name}
                {p.missing && <StatusBadge tone="neutral">Folder deleted</StatusBadge>}
                {findings.length > 0 && (
                  <StatusBadge tone="error">{findings.length === 1 ? '1 finding' : `${findings.length} findings`}</StatusBadge>
                )}
              </span>
            }
            description={visible(p.root)}
            actions={
              <div className="flex gap-2">
                {!p.missing && (
                  <Button size="sm" disabled={disabled} onClick={() => onSession(host, p.root)}>
                    New session
                  </Button>
                )}
                <Button size="sm" variant="outline" onClick={() => onProject(host, p.root)}>
                  Details
                </Button>
                {p.opened && !sandboxes.length && (
                  <Button size="sm" variant="ghost" onClick={() => onForget(host, p.root)}>
                    Remove from list
                  </Button>
                )}
              </div>
            }
          >
            <FindingsAlert host={host} findings={findings} />
            {sandboxes.length ? (
              <SandboxTable
                host={host}
                disabled={disabled}
                label={`Sandboxes of ${name}${on(host)}`}
                sandboxes={sandboxes}
                missing={p.missing}
                refresh={again}
                onSession={(s) => onSession(host, p.root, s)}
                onLogs={(s) => onLogs(host, s)}
              />
            ) : (
              <p className="text-muted-foreground text-sm">No sandboxes.</p>
            )}
          </Section>
        );
      })}
      {unknown.length > 0 && (
        <Section title="Unknown project" description="The project of these sandboxes was never recorded.">
          <SandboxTable host={host} label={`Sandboxes of unknown projects${on(host)}`} sandboxes={unknown} missing refresh={again} onSession={() => {}} onLogs={() => {}} />
        </Section>
      )}
    </>
  );
}

/** Says that what is shown is old, or that there is nothing to show yet. */
export function Outdated({ error, updatedAt }: { error: string; updatedAt?: number }) {
  return (
    <Alert tone="warning" title={updatedAt ? 'This is out of date' : 'Nothing is known about this host yet'}>
      <p className="max-h-40 overflow-y-auto break-words whitespace-pre-wrap">
        {updatedAt && `Last updated ${uptime(new Date(updatedAt).toISOString(), Date.now())} ago. `}
        {error.split('\n').map(visible).join('\n')}
      </p>
    </Alert>
  );
}
