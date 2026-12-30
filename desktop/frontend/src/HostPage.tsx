import { Alert, Button, CodeBlock, DetailPage, Section, StatusBadge } from '@kubermatic/ui-kit';
import { useCallback, useEffect, useRef, useState } from 'react';

import { installCLI, installScript, setupChecks, type Host } from './api';
import { RemoteChecks } from './Checks';
import { CommandError, useAction, useLoad } from './common';
import { hostState, isOff, type HostActions } from './HostsPage';
import { visible } from './text';
import type { HostState } from './useStatus';

interface Props {
  host: Host;
  state?: HostState;
  actions: HostActions;
  refresh: () => Promise<unknown>;
  onBack: () => void;
}

/** What a remote host needs. Nothing runs without a click, and nothing that needs administrator rights (desktop spec 5.7). */
export function HostPage({ host, state, actions, refresh, onBack }: Props) {
  const checks = useLoad(useCallback(() => setupChecks(host.id), [host.id]));
  const script = useLoad(installScript);
  const install = useAction();
  const [done, setDone] = useState<string>();
  const { tone, label } = hostState(state);
  const off = isOff(state);

  // The connection can come and go while the page is open.
  const reload = useRef(checks.reload);
  reload.current = checks.reload;
  const seen = useRef(off);
  useEffect(() => {
    if (seen.current === off) return;
    seen.current = off;
    void reload.current();
  }, [off]);

  const cli = checks.data?.find((c) => c.id === 'cli');
  const connected = checks.data?.some((c) => c.id === 'connection' && c.state === 'ok') ?? false;
  return (
    <DetailPage
      back={{ label: 'Hosts', onClick: onBack }}
      title={`Set up ${visible(host.name)}`}
      description="What sessions on this host need."
      status={
        <StatusBadge tone={tone} dot>
          {label}
        </StatusBadge>
      }
      actions={
        <div className="flex gap-2">
          {off && (
            <Button disabled={actions.connecting === host.id} onClick={() => actions.connect(host)}>
              {actions.connecting === host.id ? 'Connecting…' : 'Connect'}
            </Button>
          )}
          <Button variant="outline" onClick={() => void Promise.all([checks.reload(), refresh()])}>
            Check again
          </Button>
        </div>
      }
    >
      <div className="flex flex-col gap-4">
        <Section title="Checks">
          <CommandError title="The checks failed" error={checks.error} />
          {checks.data ? <RemoteChecks checks={checks.data} /> : !checks.error && <p role="status">Checking…</p>}
        </Section>
        <Section
          title={cli?.state === 'ok' ? 'Update agent-sandbox' : 'Install agent-sandbox'}
          description="Installs the newest release for your user on the host, in ~/.local/bin."
        >
          <div className="flex flex-col gap-3 text-sm">
            <Alert tone="info" title="A release may not support remote hosts yet">
              Version 0.2.0, the newest one when this was written, does not. The command below checks that first and otherwise changes nothing. Until there is a
              newer release, build agent-sandbox from its source and copy it to ~/.local/bin on the host.
            </Alert>
            <p>
              The host downloads the release from GitHub and compares it with the checksum published there. That finds a damaged download, but not a release
              that was replaced together with its checksums. Your login shell on the host has to have ~/.local/bin in its PATH. After an update, running
              sandboxes show as stale until you restart them.
            </p>
            <CommandError title="The command could not be read" error={script.error} />
            {script.data && (
              <CodeBlock copyable maxHeight="16rem" tabIndex={0} aria-label="Install command">
                {script.data}
              </CodeBlock>
            )}
            <CommandError title="The installation failed" error={install.error} />
            {done && (
              <Alert tone="success" title="The command is done">
                <p className="break-words whitespace-pre-wrap">{done.split('\n').map(visible).join('\n')}</p>
              </Alert>
            )}
            <Button
              className="self-start"
              disabled={!connected || !script.data || install.busy}
              onClick={() => {
                setDone(undefined);
                void install.run(async () => setDone(await installCLI(host.id))).then(() => Promise.all([checks.reload(), refresh()]));
              }}
            >
              {install.busy ? 'Installing…' : 'Run this on the host'}
            </Button>
          </div>
        </Section>
      </div>
    </DetailPage>
  );
}
