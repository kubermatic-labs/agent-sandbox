import { Alert, Button, EmptyState, ErrorState, PageHeader, Section, Skeleton, StatusBadge } from '@kubermatic/ui-kit';

import type { Overview, Sandbox } from './api';
import { FindingsAlert } from './common';
import { SandboxTable } from './SandboxTable';
import { folderName, uptime, visible } from './text';

interface Props {
  status?: Overview;
  error?: string;
  updatedAt?: number;
  refresh: () => Promise<unknown>;
  onProject: (root: string) => void;
  onSession: (root: string, sandbox?: Sandbox) => void;
  onLogs: (sandbox: Sandbox) => void;
  onPick: () => void;
  onForget: (root: string) => void;
  onSetup: () => void;
}

/** Every project with its sandboxes, by folder name. */
export function SandboxList({ status, error, updatedAt, refresh, onProject, onSession, onLogs, onPick, onForget, onSetup }: Props) {
  const unknown = status?.sandboxes.filter((s) => !s.projectRoot) ?? [];
  const homeless = status?.findings.filter((f) => !f.projectRoot) ?? [];
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="Sandboxes" description="Every project's sandboxes on this computer." actions={<Button onClick={onPick}>Open project</Button>} />
      {error && status && <Outdated error={error} updatedAt={updatedAt} />}
      <FindingsAlert findings={homeless} />
      {!status && error && <ErrorState title="The sandboxes could not be listed" error={visible(error)} onRetry={() => void refresh()} action={<Button variant="outline" onClick={onSetup}>Check the setup</Button>} />}
      {!status && !error && <Skeleton className="h-40 w-full" />}
      {status && !status.projects.length && !unknown.length && (
        <EmptyState title="No sandboxes yet" description="Open a project to start one." action={<Button onClick={onPick}>Open project</Button>} />
      )}
      {status?.projects.map((p) => {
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
                  <Button size="sm" onClick={() => onSession(p.root)}>
                    New session
                  </Button>
                )}
                <Button size="sm" variant="outline" onClick={() => onProject(p.root)}>
                  Details
                </Button>
                {p.opened && !sandboxes.length && (
                  <Button size="sm" variant="ghost" onClick={() => onForget(p.root)}>
                    Remove from list
                  </Button>
                )}
              </div>
            }
          >
            <FindingsAlert findings={findings} />
            {sandboxes.length ? (
              <SandboxTable label={`Sandboxes of ${name}`} sandboxes={sandboxes} missing={p.missing} refresh={refresh} onSession={(s) => onSession(p.root, s)} onLogs={onLogs} />
            ) : (
              <p className="text-muted-foreground text-sm">No sandboxes.</p>
            )}
          </Section>
        );
      })}
      {unknown.length > 0 && (
        <Section title="Unknown project" description="The project of these sandboxes was never recorded.">
          <SandboxTable label="Sandboxes of unknown projects" sandboxes={unknown} missing refresh={refresh} onSession={() => {}} onLogs={() => {}} />
        </Section>
      )}
    </div>
  );
}

export function Outdated({ error, updatedAt }: { error: string; updatedAt?: number }) {
  return (
    <Alert tone="warning" title="This page is out of date">
      Last updated {uptime(new Date(updatedAt ?? 0).toISOString(), Date.now())} ago. {visible(error)}
    </Alert>
  );
}
