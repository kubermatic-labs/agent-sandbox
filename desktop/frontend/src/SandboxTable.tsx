import { Button, ConfirmDialog, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@kubermatic/ui-kit';
import { useState } from 'react';

import { stopSandbox, type Sandbox } from './api';
import { CommandError, SandboxState, useAction } from './common';
import { folderName, uptime, visible } from './text';

interface Props {
  label: string;
  sandboxes: Sandbox[];
  /** The project's folder is gone, so no command works in it. */
  missing?: boolean;
  refresh: () => Promise<unknown>;
  onSession: (sandbox: Sandbox) => void;
  onLogs: (sandbox: Sandbox) => void;
}

const GIT: Record<string, string> = { ro: 'Read-only', worktree: 'Worktree' };

export function SandboxTable({ label, sandboxes, missing, refresh, onSession, onLogs }: Props) {
  const [stopping, setStopping] = useState<Sandbox>();
  const { busy, error, run } = useAction();
  const count = stopping?.sessions;
  return (
    <>
      <CommandError title="The sandbox could not be stopped" error={error} />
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
                    <Button size="sm" variant="outline" onClick={() => onSession(s)}>
                      Open session
                    </Button>
                  )}
                  {!missing && (
                    <Button size="sm" variant="ghost" onClick={() => onLogs(s)}>
                      Logs
                    </Button>
                  )}
                  {!missing && s.state === 'running' && (
                    <Button size="sm" variant="ghost" onClick={() => setStopping(s)}>
                      Stop
                    </Button>
                  )}
                </div>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <ConfirmDialog
        open={!!stopping}
        onOpenChange={(open) => !open && !busy && setStopping(undefined)}
        onConfirm={() =>
          stopping &&
          void run(() => stopSandbox(stopping.projectRoot, stopping.name)).then(async () => {
            await refresh();
            setStopping(undefined);
          })
        }
        title={`Stop sandbox ${visible(stopping?.name ?? '')} of ${visible(folderName(stopping?.projectRoot ?? ''))}?`}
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
      />
    </>
  );
}
