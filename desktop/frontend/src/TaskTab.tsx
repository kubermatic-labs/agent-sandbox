import { Alert, Button, StatusBadge } from '@kubermatic/ui-kit';

import { Terminal } from './Terminal';
import { visible } from './text';
import type { Result, Tab } from './useTasks';

interface Props {
  tab: Tab;
  active: boolean;
  onStarted: (terminalId: string) => void;
  onEnded: (result: Result) => void;
  onEnd: () => void;
  onRestart: () => void;
  onAttach: () => void;
  onClose: () => void;
  webgl: boolean;
}

function Badge({ tab }: { tab: Tab }) {
  const { result } = tab;
  if (!result) return tab.checking ? <StatusBadge tone="pending">Checking the session</StatusBadge> : tab.closing && <StatusBadge tone="pending">Ending</StatusBadge>;
  if ('lost' in result) return <StatusBadge tone="warning">Connection lost</StatusBadge>;
  if ('error' in result) return <StatusBadge tone="error">Not started</StatusBadge>;
  if (result.code === 0) return <StatusBadge tone="neutral">Finished</StatusBadge>;
  return <StatusBadge tone="error">{result.code < 0 ? 'Ended for an unknown reason' : `Ended (${result.code})`}</StatusBadge>;
}

const HINT: Partial<Record<Tab['task']['kind'], string>> = {
  login: 'The terminal hides what you type or paste for a value.',
  connect: 'ssh asks here for what it needs. The app does not see or keep it.',
};

export function TaskTab({ tab, active, onStarted, onEnded, onEnd, onRestart, onAttach, onClose, webgl }: Props) {
  const { result, task } = tab;
  const lost = result && 'lost' in result;
  const place = [tab.host.name, task.root].filter(Boolean).map(visible).join(': ');
  return (
    <section hidden={!active} aria-label={tab.title} className={active ? 'flex h-full flex-col gap-3' : undefined}>
      <header className="flex items-center gap-3">
        <div className="min-w-0 flex-1">
          <h1 className="font-medium">{tab.title}</h1>
          <p className="text-muted-foreground truncate text-xs">{HINT[task.kind] ?? place}</p>
        </div>
        <Badge tab={tab} />
        {result ? (
          <>
            {lost && (
              <Button size="sm" onClick={onAttach}>
                Attach again
              </Button>
            )}
            {!lost && task.kind !== 'attach' && (
              <Button size="sm" variant="outline" onClick={onRestart}>
                {task.kind === 'connect' ? 'Try again' : 'Restart'}
              </Button>
            )}
            <Button size="sm" variant="outline" onClick={onClose}>
              Close
            </Button>
          </>
        ) : (
          <Button size="sm" variant="outline" disabled={tab.closing || tab.checking || !tab.terminalId} onClick={onEnd}>
            {tab.lasting ? 'Close' : task.kind === 'session' ? 'End session' : 'Cancel'}
          </Button>
        )}
      </header>
      {result && 'error' in result && (
        <Alert tone="error" title="The command could not be started">
          <p className="break-words whitespace-pre-wrap">{result.error.split('\n').map(visible).join('\n')}</p>
        </Alert>
      )}
      {lost && (
        <Alert tone="warning" title="The session goes on without this terminal">
          The connection to {visible(tab.host.name)} ended. When the host can be reached again, this tab attaches to the session by itself.
        </Alert>
      )}
      <div className="min-h-0 flex-1 rounded border p-2">
        <Terminal host={tab.host.id} task={task} active={active} webgl={webgl} onStarted={onStarted} onEnded={onEnded} />
      </div>
    </section>
  );
}
