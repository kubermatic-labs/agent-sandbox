import {
  Alert, Button, Checkbox, ConfirmDialog, EmptyState, PageHeader, Section, StatusBadge, Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@kubermatic/ui-kit';
import { useRef, useState } from 'react';

import { planPrune, prune, type HostRef, type Project, type PruneItem, type PruneOptions, type PrunePlan } from './api';
import { CancelAction, Choice, CommandError, HostChoice, useAction } from './common';
import { folderName, on, visible } from './text';

const KIND: Record<string, string> = {
  container: 'Sandbox', network: 'Network', staged: 'Copied files', volume: 'Volume', image: 'Image', trust: 'Approval', findings: 'Findings', worktrees: 'Worktrees',
};
const KINDS = [
  { key: 'containers', label: 'Sandboxes', text: 'stopped ones' },
  { key: 'volumes', label: 'Volumes', text: 'caches, and the agents\' settings and history' },
  { key: 'images', label: 'Images', text: 'built again when needed' },
  { key: 'state', label: 'Approvals and findings', text: 'you review each project\'s configuration again' },
] as const;

const isHome = (i: PruneItem) => i.kind === 'volume' && i.name === `asb-${i.projectId}-home`;
const owner = (i: PruneItem) => (i.projectRoot ? visible(i.projectRoot) : i.projectId ? visible(i.projectId) : 'All projects');
const count = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

interface Props {
  host: HostRef;
  /** To choose another host from; only this one if there are no others. */
  hosts: HostRef[];
  onHost: (host: HostRef) => void;
  /** The host cannot be reached, so nothing can be done. */
  disabled: boolean;
  projects: Project[];
  /** A project to start with. */
  root?: string;
  refresh: () => Promise<unknown>;
}

/** Shows what would be removed, then removes exactly that (desktop spec 4.3). */
export function CleanupPage({ host, hosts, onHost, disabled, projects, root, refresh }: Props) {
  const existing = projects.filter((p) => !p.missing);
  const [options, setOptions] = useState<PruneOptions>({
    scope: root ? 'project' : 'orphaned', root: root ?? existing[0]?.root ?? '',
    containers: true, volumes: true, images: true, state: true, base: false, force: false,
  });
  const [plan, setPlan] = useState<PrunePlan>();
  const [asking, setAsking] = useState(false);
  const [done, setDone] = useState<string>();
  const listing = useAction();
  const removal = useAction();
  const latest = useRef(0);

  const change = (c: Partial<PruneOptions>) => {
    latest.current++; // a plan still being made is for other options
    setPlan(undefined);
    setDone(undefined);
    setOptions({ ...options, ...c });
  };
  const list = () => {
    const mine = ++latest.current;
    return listing.run(async () => {
      const p = await planPrune(host.id, options);
      if (mine === latest.current) setPlan(p);
    });
  };
  const remove = async () => {
    if (!plan) return;
    const ok = await removal.run(() => prune(host.id, options, plan.planId));
    setDone(ok ? `Removed ${count(plan.remove.length, 'item')}.` : undefined);
    // After a failure too: something may be gone, or the plan has changed.
    await Promise.all([list(), refresh()]);
    setAsking(false);
  };

  const homes = plan?.remove.filter(isHome) ?? [];
  const stops = plan?.remove.filter((i) => i.stop).length ?? 0;
  const only = homes.length === 1 ? visible(folderName(homes[0]!.projectRoot || homes[0]!.projectId)) : 'delete history';
  const busy = listing.busy || removal.busy;

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="Cleanup" description="Remove what sandboxes leave behind. Your project folders and worktrees are never removed." />
      <Section title="What to clean up">
        <div className="flex flex-col gap-4">
          <div className="flex flex-col gap-4">
            <HostChoice host={host} hosts={hosts} onHost={onHost} />
            <Choice
              label="Projects"
              value={options.scope}
              onValueChange={(scope) => change({ scope: scope as PruneOptions['scope'] })}
              options={[
                { value: 'orphaned', label: 'Projects whose folder is gone' },
                ...(existing.length ? [{ value: 'project', label: 'One project' }] : []),
                { value: 'all', label: 'All projects' },
              ]}
            />
            {options.scope === 'project' && (
              <Choice
                label="Project"
                value={options.root}
                onValueChange={(r) => change({ root: r })}
                options={existing.map((p) => ({ value: p.root, label: visible(p.root) }))}
              />
            )}
          </div>
          {options.scope === 'orphaned' && (
            <p className="text-muted-foreground text-sm">A folder on a drive that is not connected counts as gone, too.</p>
          )}
          <div className="flex flex-col gap-2 text-sm">
            {KINDS.map((k) => (
              <label key={k.key} className="flex items-center gap-2">
                <Checkbox checked={options[k.key]} onCheckedChange={(on) => change({ [k.key]: on === true })} />
                <span>
                  {k.label} <span className="text-muted-foreground">({k.text})</span>
                </span>
              </label>
            ))}
            <label className="flex items-center gap-2">
              <Checkbox checked={options.force} disabled={!options.containers} onCheckedChange={(on) => change({ force: on === true })} />
              Also running sandboxes, which ends their sessions
            </label>
            <label className="flex items-center gap-2">
              <Checkbox checked={options.base} disabled={!options.images} onCheckedChange={(on) => change({ base: on === true })} />
              Also the base images, which all projects share
            </label>
          </div>
          <Button className="self-start" disabled={busy || disabled || !KINDS.some((k) => options[k.key])} onClick={() => void list()}>
            {listing.busy ? 'Listing…' : 'Show what would be removed'}
          </Button>
        </div>
      </Section>
      <CommandError title="Not everything could be removed" error={removal.error} />
      <CommandError title="The list could not be made" error={listing.error} />
      {done && <Alert tone="success" title={done} />}
      {plan && !plan.remove.length && !done && <EmptyState title="Nothing to remove" />}
      {!!plan?.remove.length && (
        <Section
          title={`${count(plan.remove.length, 'item')} to remove`}
          actions={
            <Button variant="destructive" disabled={busy || disabled} onClick={() => setAsking(true)}>
              Remove
            </Button>
          }
        >
          <Items label="To remove" items={plan.remove} />
        </Section>
      )}
      {!!plan?.keep.length && (
        <Section title="Kept">
          <Items label="Kept" items={plan.keep} />
        </Section>
      )}
      {!!plan?.unknownProjects.length && (
        <Alert tone="info" title="Some projects are unknown">
          The folder of {plan.unknownProjects.map(visible).join(', ')} was never recorded, so it is unclear whether it still exists. Choose all projects to
          include them.
        </Alert>
      )}
      <ConfirmDialog
        open={asking}
        onOpenChange={(open) => !open && !busy && setAsking(false)}
        onConfirm={() => void remove()}
        title={`Remove ${count(plan?.remove.length ?? 0, 'item')}${on(host)}?`}
        description={
          <>
            {homes.length > 0 && `The agents' settings, sessions and history of ${count(homes.length, 'project')} are lost. `}
            {stops > 0 && `${count(stops, 'running sandbox is', 'running sandboxes are')} stopped, which ends the sessions. `}
            This cannot be undone.
          </>
        }
        confirmLabel="Remove"
        tone="destructive"
        busy={busy}
        verification={homes.length ? { value: only, label: `Type ${only} to confirm` } : undefined}
      >
        <CancelAction busy={removal.busy} host={host} onCancel={removal.cancel} />
      </ConfirmDialog>
    </div>
  );
}

function Items({ label, items }: { label: string; items: PruneItem[] }) {
  return (
    <Table aria-label={label}>
      <TableHeader>
        <TableRow>
          <TableHead>Kind</TableHead>
          <TableHead>Name</TableHead>
          <TableHead>Project</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((i) => (
          <TableRow key={i.kind + i.name}>
            <TableCell>{KIND[i.kind] ?? visible(i.kind)}</TableCell>
            <TableCell>
              <div className="flex flex-wrap items-center gap-2 break-all">
                {visible(i.name)}
                {isHome(i) && !i.reason && <StatusBadge tone="warning">Agent history</StatusBadge>}
                {i.stop && <StatusBadge tone="warning">Running</StatusBadge>}
              </div>
              {i.reason && <div className="text-muted-foreground text-xs">{visible(i.reason)}</div>}
            </TableCell>
            <TableCell className="break-all">{owner(i)}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
