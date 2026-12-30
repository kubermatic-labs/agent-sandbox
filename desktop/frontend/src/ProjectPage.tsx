import {
  Button, Checkbox, ConfirmDialog, DescriptionItem, DescriptionList, DetailPage, Section, StatusBadge, Table, TableBody, TableCell, TableHead, TableHeader,
  TableRow, type StatusTone,
} from '@kubermatic/ui-kit';
import { useCallback, useEffect, useRef, useState } from 'react';

import { projectFindings, removeWorktree, trustState, worktrees, type HostRef, type Overview, type Sandbox, type Task, type Worktree } from './api';
import { CancelAction, CommandError, FindingsAlert, useAction, useLoad } from './common';
import { Outdated } from './SandboxList';
import type { SessionActions } from './SessionTable';
import { SessionTable } from './SessionTable';
import { SandboxTable } from './SandboxTable';
import { folderName, on, visible } from './text';

const TRUST: Record<string, { tone: StatusTone; label: string; text: string }> = {
  trusted: { tone: 'success', label: 'Approved', text: 'Sandboxes use the approved configuration in .agent-sandbox.' },
  untrusted: {
    tone: 'warning',
    label: 'Not approved',
    text: 'The configuration in .agent-sandbox is new or has changed. An agent could have changed it, so review it before the next session.',
  },
  absent: { tone: 'neutral', label: 'No configuration', text: 'The project has no .agent-sandbox folder. Sandboxes use your global settings.' },
};

interface Props {
  host: HostRef;
  /** The host cannot be reached, so nothing can be done. */
  disabled: boolean;
  sessions: SessionActions;
  root: string;
  status?: Overview;
  statusError?: string;
  updatedAt?: number;
  /** Changes whenever a terminal tab ended, which may have changed anything here. */
  generation: number;
  refresh: () => Promise<unknown>;
  onBack: () => void;
  onSession: (host: HostRef, root: string, sandbox?: Pick<Sandbox, 'name' | 'gitMode'>) => void;
  onLogs: (host: HostRef, sandbox: Sandbox) => void;
  onTask: (host: HostRef, task: Task) => void;
  /** With a project, or without one for all whose folder is gone. */
  onCleanup: (host: HostRef, root?: string) => void;
}

export function ProjectPage({ host, disabled, sessions, root, status, statusError, updatedAt, generation, refresh, onBack, onSession, onLogs, onTask, onCleanup }: Props) {
  const missing = status?.projects.find((p) => p.root === root)?.missing ?? false;
  const trust = useLoad(useCallback(async () => (missing ? undefined : trustState(host.id, root)), [host.id, root, missing]));
  const trees = useLoad(useCallback(async () => (missing ? [] : worktrees(host.id, root)), [host.id, root, missing]));
  const scanned = useLoad(useCallback(async () => (missing ? [] : projectFindings(host.id, root)), [host.id, root, missing]));
  const [removing, setRemoving] = useState<Worktree>();
  const [branch, setBranch] = useState(false);
  const removal = useAction();

  const reloads = useRef([trust.reload, trees.reload, scanned.reload]);
  reloads.current = [trust.reload, trees.reload, scanned.reload];
  const reload = () => void Promise.all(reloads.current.map((f) => f()));
  const state = `${generation} ${disabled}`;
  const seen = useRef(state);
  useEffect(() => {
    if (seen.current === state) return; // useLoad loads the first time
    seen.current = state;
    if (!disabled) reload(); // also when the host is back
  }, [state, disabled]);

  const sandboxes = status?.sandboxes.filter((s) => s.projectRoot === root) ?? [];
  const known = trust.data ? TRUST[trust.data] : undefined;
  // Without --force the CLI refuses these; unknown counts as losing something.
  // --force also discards what a running agent wrote since the list was made.
  const stops = removing?.running !== false;
  const discards = stops || removing?.dirty !== false;

  return (
    <DetailPage
      back={{ label: 'Sandboxes', onClick: onBack }}
      title={visible(folderName(root))}
      description={visible(root) + on(host)}
      status={missing ? <StatusBadge tone="neutral">Folder deleted</StatusBadge> : undefined}
      actions={
        missing ? (
          <Button disabled={disabled} onClick={() => onCleanup(host)}>Clean up</Button>
        ) : (
          <div className="flex gap-2">
            <Button variant="outline" disabled={disabled} onClick={reload}>
              Refresh
            </Button>
            <Button variant="outline" disabled={disabled} onClick={() => onTask(host, { kind: 'build', root })}>
              Build images
            </Button>
            <Button variant="outline" disabled={disabled} onClick={() => onCleanup(host, root)}>
              Clean up
            </Button>
            <Button disabled={disabled} onClick={() => onSession(host, root)}>
              New session
            </Button>
          </div>
        )
      }
    >
      <div className="flex flex-col gap-4">
        {statusError && status && <Outdated error={statusError} updatedAt={updatedAt} />}
        <CommandError title="The findings could not be read" error={scanned.error} />
        <FindingsAlert host={host} findings={missing ? (status?.findings.filter((f) => f.projectRoot === root) ?? []) : (scanned.data ?? [])} />
        {missing && <p>The project's folder is gone, so only cleaning up what it left behind is possible.</p>}
        {!missing && (
          <Section
            title="Configuration"
            actions={
              trust.data === 'absent' ? (
                <Button size="sm" variant="outline" disabled={disabled} onClick={() => onTask(host, { kind: 'init', root })}>
                  Create configuration
                </Button>
              ) : trust.data === 'untrusted' ? (
                <Button size="sm" disabled={disabled} onClick={() => onTask(host, { kind: 'trust', root })}>
                  Review in terminal
                </Button>
              ) : undefined
            }
          >
            <CommandError title="The configuration could not be checked" error={trust.error} />
            {known && (
              <DescriptionList>
                <DescriptionItem term="State">
                  <StatusBadge tone={known.tone}>{known.label}</StatusBadge>
                </DescriptionItem>
                <DescriptionItem term="Meaning">{known.text}</DescriptionItem>
              </DescriptionList>
            )}
            {!known && !trust.error && <p role="status">Checking…</p>}
          </Section>
        )}
        <SessionTable host={host} disabled={disabled} sessions={status?.sessions.filter((s) => s.root === root) ?? []} actions={sessions} />
        <Section title="Sandboxes">
          {sandboxes.length ? (
            <SandboxTable
              host={host}
              disabled={disabled}
              label="Sandboxes"
              sandboxes={sandboxes}
              missing={missing}
              refresh={refresh}
              onSession={(s) => onSession(host, root, s)}
              onLogs={(s) => onLogs(host, s)}
            />
          ) : (
            <p className="text-muted-foreground text-sm">No sandboxes.</p>
          )}
        </Section>
        {!missing && (
          <Section title="Worktrees" description="Sandboxes in worktree mode work on their own branch, outside your checkout.">
            <CommandError title="The worktrees could not be listed" error={trees.error} />
            <CommandError title="The worktree could not be removed" error={removal.error} />
            {trees.data?.length ? (
              <Table aria-label="Worktrees">
                <TableHeader>
                  <TableRow>
                    <TableHead>Name</TableHead>
                    <TableHead>Branch</TableHead>
                    <TableHead>Commits ahead</TableHead>
                    <TableHead>State</TableHead>
                    <TableHead className="text-right">Actions</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {trees.data.map((w) => (
                    <TableRow key={w.name}>
                      <TableCell>
                        <div className="font-medium">{visible(w.name)}</div>
                        <div className="text-muted-foreground text-xs break-all">{visible(w.path)}</div>
                      </TableCell>
                      <TableCell>{visible(w.branch)}</TableCell>
                      <TableCell>{w.ahead ?? 'Unknown'}</TableCell>
                      <TableCell>
                        <div className="flex gap-2">
                          {w.running && (
                            <StatusBadge tone="success" dot>
                              Running
                            </StatusBadge>
                          )}
                          <StatusBadge tone={w.dirty === false ? 'neutral' : 'warning'}>
                            {w.dirty === null ? 'Unknown changes' : w.dirty ? 'Uncommitted changes' : 'Clean'}
                          </StatusBadge>
                        </div>
                      </TableCell>
                      <TableCell>
                        <div className="flex justify-end gap-2">
                          <Button size="sm" variant="outline" disabled={disabled} onClick={() => onSession(host, root, { name: w.name, gitMode: 'worktree' })}>
                            Open session
                          </Button>
                          <Button
                            size="sm"
                            variant="ghost"
                            disabled={disabled}
                            onClick={() => {
                              setBranch(false);
                              setRemoving(w);
                            }}
                          >
                            Remove
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            ) : (
              !trees.error && <p className="text-muted-foreground text-sm">{trees.data ? 'No worktrees.' : 'Loading…'}</p>
            )}
          </Section>
        )}
      </div>
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(open) => !open && !removal.busy && setRemoving(undefined)}
        onConfirm={() =>
          removing &&
          void removal.run(() => removeWorktree(host.id, root, removing.name, discards, branch)).then(async () => {
            await Promise.all([refresh(), trees.reload()]);
            setRemoving(undefined);
          })
        }
        title={`Remove worktree ${visible(removing?.name ?? '')}${on(host)}?`}
        description={
          <>
            {discards && 'Its uncommitted changes are lost. '}
            {stops && 'Its sandbox is stopped, which ends its sessions. '}
            {!discards && 'It has no uncommitted changes. '}
            {!branch && `Its commits stay on branch ${visible(removing?.branch ?? '')}.`}
          </>
        }
        confirmLabel="Remove worktree"
        tone="destructive"
        busy={removal.busy}
        verification={discards && removing ? { value: removing.name, label: `Type ${visible(removing.name)} to confirm` } : undefined}
      >
        <label className="flex items-center gap-2 text-sm">
          <Checkbox checked={branch} onCheckedChange={(on) => setBranch(on === true)} />
          Also delete the branch
          {stops || removing?.ahead == null
            ? ' and any commits that are only on it'
            : removing.ahead > 0 && ` and its ${removing.ahead} new ${removing.ahead === 1 ? 'commit' : 'commits'}`}
        </label>
        <CancelAction busy={removal.busy} host={host} onCancel={removal.cancel} />
      </ConfirmDialog>
    </DetailPage>
  );
}
