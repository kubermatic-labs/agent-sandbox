import { Button, ConfirmDialog, Section, StatusBadge, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@kubermatic/ui-kit';
import { useState } from 'react';

import type { HostRef, RemoteSession } from './api';
import { CommandError, useAction } from './common';
import { folderName, on, uptime, visible } from './text';

export interface SessionActions {
  /** Whether a tab of this app shows the session. */
  isOpen: (host: HostRef, session: RemoteSession) => boolean;
  /** Shows the session's tab, or attaches to it in a new one. */
  show: (host: HostRef, session: RemoteSession) => void;
  end: (host: HostRef, session: RemoteSession) => Promise<void>;
  forget: (host: HostRef, session: RemoteSession) => Promise<void>;
}

interface Props {
  host: HostRef;
  disabled: boolean;
  sessions: RemoteSession[];
  actions: SessionActions;
}

/** What the session started with: the program after --, or a shell. */
function program(s: RemoteSession): string {
  const i = s.args.indexOf('--');
  return i < 0 ? 'As configured' : visible(s.args.slice(i + 1).join(' '));
}

function State({ session, open }: { session: RemoteSession; open: boolean }) {
  if (session.exitCode === null) {
    return (
      <div className="flex gap-2">
        <StatusBadge tone="success" dot>
          Running
        </StatusBadge>
        {open ? <StatusBadge tone="neutral">Open here</StatusBadge> : session.attached && <StatusBadge tone="neutral">Open elsewhere</StatusBadge>}
      </div>
    );
  }
  if (session.exitCode === 0) return <StatusBadge tone="neutral">Finished</StatusBadge>;
  return <StatusBadge tone="error">{session.exitCode < 0 ? 'Ended for an unknown reason' : `Ended (${session.exitCode})`}</StatusBadge>;
}

/** The sessions that go on without the app, on a remote host. */
export function SessionTable({ host, disabled, sessions, actions }: Props) {
  const [ending, setEnding] = useState<RemoteSession>();
  const { busy, error, run } = useAction();
  if (!sessions.length && !error) return null;
  return (
    <Section title="Sessions" description={`They go on${on(host)} without this app.`}>
      <CommandError title="That did not work" error={error} />
      <Table aria-label={`Sessions${on(host)}`}>
        <TableHeader>
          <TableRow>
            <TableHead>Session</TableHead>
            <TableHead>Program</TableHead>
            <TableHead>Started</TableHead>
            <TableHead>State</TableHead>
            <TableHead className="text-right">Actions</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {sessions.map((s) => (
            <TableRow key={s.id}>
              <TableCell>
                <div className="font-medium">
                  {visible(folderName(s.root))} · {visible(s.name)}
                </div>
                <div className="text-muted-foreground text-xs break-all">{visible(s.root)}</div>
              </TableCell>
              <TableCell>{program(s)}</TableCell>
              <TableCell>{uptime(s.startedAt, Date.now())} ago</TableCell>
              <TableCell>
                <State session={s} open={actions.isOpen(host, s)} />
              </TableCell>
              <TableCell>
                <div className="flex justify-end gap-2">
                  {s.exitCode === null ? (
                    <>
                      <Button size="sm" variant="outline" disabled={disabled && !actions.isOpen(host, s)} onClick={() => actions.show(host, s)}>
                        {actions.isOpen(host, s) ? 'Show' : 'Attach'}
                      </Button>
                      <Button size="sm" variant="ghost" disabled={disabled || busy} onClick={() => setEnding(s)}>
                        End session
                      </Button>
                    </>
                  ) : (
                    <Button size="sm" variant="ghost" disabled={disabled || busy} onClick={() => void run(() => actions.forget(host, s))}>
                      Remove from list
                    </Button>
                  )}
                </div>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <ConfirmDialog
        open={!!ending}
        onOpenChange={(open) => !open && !busy && setEnding(undefined)}
        onConfirm={() => ending && void run(() => actions.end(host, ending)).then(() => setEnding(undefined))}
        title={`End the session in ${visible(folderName(ending?.root ?? ''))}${on(host)}?`}
        description="The program in it is stopped. Changes to your project stay."
        confirmLabel="End session"
        cancelLabel="Keep it running"
        tone="destructive"
        busy={busy}
      />
    </Section>
  );
}
