import { Button, ConfirmDialog, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@kubermatic/ui-kit';
import { useState } from 'react';

import { stopSandbox, type HostRef, type Sandbox } from './api';
import { CancelAction, CommandError, SandboxState, useAction } from './common';
import { folderName, on, uptime, visible } from './text';

interface Props {
  host: HostRef;
  /** The host cannot be reached, so nothing can be done. */
  disabled?: boolean;
  label: string;
  sandboxes: Sandbox[];
  /** The project's folder is gone, so no command works in it. */
  missing?: boolean;
  refresh: () => Promise<unknown>;
  onSession: (sandbox: Sandbox) => void;
  onLogs: (sandbox: Sandbox) => void;
}

const GIT: Record<string, string> = { ro: 'Read-only', worktree: 'Worktree' };

export function SandboxTable({ host, disabled, label, sandboxes, missing, refresh, onSession, onLogs }: Props) {
  const [stopping, setStopping] = useState<Sandbox>();
  return (
    <>
      <Table aria-label={label}>
        <TableHeader>
          <TableRow>
            <TableHead>Sandbox</TableHead>
            <TableHead>State</TableHead>
            <TableHead>Uptime</TableHead>
            <TableHead>Processes</TableHead>
            <TableHead>Git</TableHead>
            <TableHead className="text-right">Actions</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {sandboxes.map((s) => (
            <TableRow key={s.containerId}>
              <TableCell className="font-medium">{visible(s.name)}</TableCell>
              <TableCell>
                <SandboxState sandbox={s} />
              </TableCell>
              <TableCell>{s.state === 'running' ? uptime(s.startedAt, Date.now()) : '–'}</TableCell>
              <TableCell>{s.sessions ?? '–'}</TableCell>
              <TableCell>{GIT[s.gitMode] ?? visible(s.gitMode || '–')}</TableCell>
              <TableCell>
                <div className="flex justify-end gap-2">
                  {!missing && (
                    <Button size="sm" variant="outline" disabled={disabled} onClick={() => onSession(s)}>
                      Open session
                    </Button>
                  )}
                  {!missing && (
                    <Button size="sm" variant="ghost" disabled={disabled} onClick={() => onLogs(s)}>
                      Logs
                    </Button>
                  )}
                  {!missing && s.state === 'running' && (
                    <Button size="sm" variant="ghost" disabled={disabled} onClick={() => setStopping(s)}>
                      Stop
                    </Button>
                  )}
                </div>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <StopDialog host={host} sandbox={stopping} refresh={refresh} onClose={() => setStopping(undefined)} />
    </>
  );
}

interface StopProps {
  host: HostRef;
  sandbox?: Sandbox;
  refresh: () => Promise<unknown>;
  onClose: () => void;
}

/** Asks before it stops a sandbox. */
export function StopDialog({ host, sandbox, refresh, onClose }: StopProps) {
  const { busy, error, run, cancel } = useAction();
  const count = sandbox?.sessions;
  return (
    <>
      <CommandError title="The sandbox could not be stopped" error={error} />
      <ConfirmDialog
        open={!!sandbox}
        onOpenChange={(open) => !open && !busy && onClose()}
        onConfirm={() =>
          sandbox &&
          void run(() => stopSandbox(host.id, sandbox.projectRoot, sandbox.name)).then(async () => {
            await refresh();
            onClose();
          })
        }
        title={`Stop sandbox ${visible(sandbox?.name ?? '')} of ${visible(folderName(sandbox?.projectRoot ?? ''))}${on(host)}?`}
        description={
          count === 0
            ? 'It has no open sessions.'
            : count
              ? `This ends ${count} running ${count === 1 ? 'process' : 'processes'} in it.`
              : 'This ends its sessions.'
        }
        confirmLabel="Stop sandbox"
        tone="destructive"
        busy={busy}
      >
        <CancelAction busy={busy} host={host} onCancel={cancel} />
      </ConfirmDialog>
    </>
  );
}
