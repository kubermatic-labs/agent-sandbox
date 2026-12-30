import { Alert, Button, CodeBlock, StatusBadge, type StatusTone } from '@kubermatic/ui-kit';

import { openContainerReleases, type Check, type Info } from './api';
import { visible } from './text';

const STATE: Record<Check['state'], { tone: StatusTone; label: string }> = {
  ok: { tone: 'success', label: 'OK' },
  failed: { tone: 'error', label: 'Needs attention' },
  optional: { tone: 'neutral', label: 'Optional' },
  unknown: { tone: 'neutral', label: 'Not checked' },
};

const TITLE: Record<Check['id'], string> = {
  runtime: 'Container runtime', service: 'Container service', sandboxes: 'Sandboxes work for your user', image: 'Base image',
  connection: 'Connection', cli: 'agent-sandbox CLI', tmux: 'Sessions go on without the app', lingering: 'Sessions go on after you log out',
};

function Row({ title, state, detail, children }: { title: string; state: Check['state']; detail: string; children?: React.ReactNode }) {
  return (
    <li className="flex flex-col gap-2 border-b py-3 last:border-b-0">
      <div className="flex items-center justify-between gap-4">
        <span className="font-medium">{title}</span>
        <StatusBadge tone={STATE[state].tone}>{STATE[state].label}</StatusBadge>
      </div>
      <p className="text-muted-foreground text-sm break-words whitespace-pre-wrap">{detail.split('\n').map(visible).join('\n')}</p>
      {children}
    </li>
  );
}

const COMMANDS: Partial<Record<Check['id'], { text: string; commands: string }>> = {
  sandboxes: {
    text: 'If podman 5.0 or newer is missing on the host, install it there and check again. It needs administrator rights:',
    commands: 'sudo dnf install podman   # Fedora\nsudo apt install podman   # Debian, Ubuntu',
  },
  tmux: {
    text: 'To let sessions go on, install tmux 3.3 or newer on the host. It needs administrator rights:',
    commands: 'sudo dnf install tmux   # Fedora\nsudo apt install tmux   # Debian, Ubuntu',
  },
};

/** The checks of a remote host. The app runs none of the commands it shows here (desktop spec 5.7). */
export function RemoteChecks({ checks }: { checks: Check[] }) {
  return (
    <ul>
      {checks.map((c) => {
        const help = c.state === 'failed' || c.state === 'optional' ? COMMANDS[c.id] : undefined;
        return (
          <Row key={c.id} title={TITLE[c.id]} state={c.state} detail={c.detail}>
            {help && (
              <>
                <p className="text-sm">{help.text}</p>
                <CodeBlock copyable>{help.commands}</CodeBlock>
              </>
            )}
            {c.fix && (
              <>
                <p className="text-sm">Run this on the host. It needs administrator rights:</p>
                <CodeBlock copyable>{c.fix}</CodeBlock>
              </>
            )}
            {c.state === 'optional' && c.id === 'image' && <p className="text-sm">To build it now, open a project and choose “Build images”.</p>}
          </Row>
        );
      })}
    </ul>
  );
}

interface Props {
  info: Info;
  checks: Check[];
  onStartService: () => void;
}

/** What sessions need, each with its state and what to do about it. Commands are fixed in the app (desktop spec 9.4). */
export function Checks({ info, checks, onStartService }: Props) {
  const mac = info.platform === 'darwin';
  return (
    <>
      <ul>
        <Row
          title="agent-sandbox CLI"
          state={info.problem ? 'failed' : 'ok'}
          detail={info.problem || `${info.cli.version || 'unknown version'}, ${info.cli.path}`}
        >
          {info.problem && (
            <p className="text-sm">Install a current agent-sandbox in a folder of your PATH, or set its path below. The app's own package brings it along.</p>
          )}
        </Row>
        {checks.map((c) => (
          <Row key={c.id} title={TITLE[c.id]} state={c.state} detail={c.detail}>
            {c.state === 'failed' && c.fix && (
              <>
                <p className="text-sm">Run this in a terminal, then check again:</p>
                <CodeBlock copyable>{c.fix}</CodeBlock>
              </>
            )}
            {c.state === 'failed' && c.id === 'runtime' && mac && (
              <Button size="sm" variant="outline" className="self-start" onClick={() => void openContainerReleases()}>
                Open Apple's download page
              </Button>
            )}
            {c.state === 'failed' && c.id === 'service' && (
              <>
                <p className="text-sm">The app can run this for you. The first time, it asks whether to download a Linux kernel; answer yes.</p>
                <CodeBlock>container system start</CodeBlock>
                <Button size="sm" className="self-start" onClick={onStartService}>
                  Start the service
                </Button>
              </>
            )}
            {c.state === 'optional' && c.id === 'image' && <p className="text-sm">To build it now, open a project and choose “Build images”.</p>}
          </Row>
        ))}
      </ul>
      {info.cli.others.length > 0 && (
        <Alert tone="warning" title="There are several agent-sandbox CLIs in your PATH">
          The app and your shell use the first one. Sandboxes started by another one look stale. Not used: {info.cli.others.map(visible).join(', ')}
        </Alert>
      )}
    </>
  );
}
