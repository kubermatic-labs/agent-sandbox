import { Alert, Button, ConfirmDialog, ListPage, StatusBadge, type ColumnDef, type StatusTone } from '@kubermatic/ui-kit';
import { useMemo, useState } from 'react';

import { message, stopSandbox, type Sandbox, type Status } from './api';
import { folderName, uptime, visible } from './text';

function state(s: Sandbox): { tone: StatusTone; label: string } {
  if (s.state === 'running') return { tone: 'success', label: 'Running' };
  if (s.exitCode) return { tone: 'error', label: `Failed (${s.exitCode})` };
  return { tone: 'neutral', label: 'Stopped' };
}

interface Props {
  status?: Status;
  error?: string;
  updatedAt?: number;
  refresh: () => Promise<void>;
  onOpen: (root: string, name: string) => void;
  onPick: () => void;
}

export function SandboxList({ status, error, updatedAt, refresh, onOpen, onPick }: Props) {
  const [stopping, setStopping] = useState<Sandbox>();
  const [busy, setBusy] = useState(false);
  const [stopError, setStopError] = useState<string>();

  const columns = useMemo<ColumnDef<Sandbox>[]>(
    () => [
      {
        id: 'project',
        header: 'Project',
        accessorFn: (s) => folderName(s.projectRoot),
        cell: ({ row: { original: s } }) => (
          <div>
            <div className="font-medium">{visible(folderName(s.projectRoot))}</div>
            <div className="text-muted-foreground text-xs">{visible(s.projectRoot)}</div>
          </div>
        ),
      },
      { id: 'sandbox', header: 'Sandbox', accessorFn: (s) => visible(s.name) },
      {
        id: 'state',
        header: 'State',
        accessorFn: (s) => state(s).label,
        cell: ({ row: { original: s } }) => (
          <div className="flex gap-2">
            <StatusBadge tone={state(s).tone} dot>
              {state(s).label}
            </StatusBadge>
            {s.stale && s.state === 'running' && <StatusBadge tone="warning">Stale</StatusBadge>}
          </div>
        ),
      },
      { id: 'uptime', header: 'Uptime', accessorFn: (s) => (s.state === 'running' ? uptime(s.startedAt, Date.now()) : '–') },
      { id: 'sessions', header: 'Sessions', accessorFn: (s) => s.sessions ?? '–' },
      { id: 'git', header: 'Git', accessorFn: (s) => (s.gitMode === 'worktree' ? 'Worktree' : 'Read-only') },
      {
        id: 'actions',
        header: '',
        enableSorting: false,
        cell: ({ row: { original: s } }) => (
          <div className="flex justify-end gap-2">
            <Button size="sm" variant="outline" onClick={() => onOpen(s.projectRoot, s.name)}>
              Open session
            </Button>
            {s.state === 'running' && (
              <Button size="sm" variant="ghost" onClick={() => setStopping(s)}>
                Stop
              </Button>
            )}
          </div>
        ),
      },
    ],
    [onOpen],
  );

  const stop = async (s: Sandbox) => {
    setBusy(true);
    setStopError(undefined);
    try {
      await stopSandbox(s.projectRoot, s.name);
    } catch (e) {
      setStopError(message(e));
    }
    await refresh();
    setBusy(false);
    setStopping(undefined);
  };

  const sessions = stopping?.sessions;
  return (
    <div className="flex flex-col gap-4">
      {stopError && (
        <Alert tone="error" title="The sandbox could not be stopped">
          {visible(stopError)}
        </Alert>
      )}
      {error && status && (
        <Alert tone="warning" title="This list is out of date">
          Last updated {uptime(new Date(updatedAt ?? 0).toISOString(), Date.now())} ago. {visible(error)}
        </Alert>
      )}
      {status?.findings.length ? (
        <Alert tone="error" title="Check these files before you use them on this computer">
          <ul>
            {status.findings.map((f) => (
              <li key={f.projectId + f.path}>
                {visible(f.path)}: {visible(f.reason)}
              </li>
            ))}
          </ul>
        </Alert>
      ) : null}
      <ListPage
        title="Sandboxes"
        description="Every project's sandboxes on this computer."
        actions={<Button onClick={onPick}>Open project</Button>}
        data={status?.sandboxes ?? []}
        columns={columns}
        loading={!status && !error}
        error={status ? undefined : error && visible(error)}
        onRetry={refresh}
        getRowId={(s) => s.containerId}
        emptyMessage="No sandboxes yet. Open a project to start one."
        caption="Sandboxes"
        pagination={false}
      />
      <ConfirmDialog
        open={!!stopping}
        onOpenChange={(open) => !open && setStopping(undefined)}
        onConfirm={() => stopping && void stop(stopping)}
        title={`Stop sandbox ${visible(stopping?.name ?? '')} of ${visible(folderName(stopping?.projectRoot ?? ''))}?`}
        description={
          sessions === 0
            ? 'It has no open sessions.'
            : sessions
              ? `This ends ${sessions} running ${sessions === 1 ? 'process' : 'processes'} in it.`
              : 'This ends its sessions.'
        }
        confirmLabel="Stop sandbox"
        tone="destructive"
        busy={busy}
      />
    </div>
  );
}
