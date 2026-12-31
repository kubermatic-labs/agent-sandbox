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
  onClose: () => void;
  webgl: boolean;
}

export function TaskTab({ tab, active, onStarted, onEnded, onEnd, onRestart, onClose, webgl }: Props) {
  const { result } = tab;
  const session = tab.task.kind === 'session';
  return (
    <section hidden={!active} aria-label={tab.title} className={active ? 'flex h-full flex-col gap-3' : undefined}>
      <header className="flex items-center gap-3">
        <div className="min-w-0 flex-1">
          <h1 className="font-medium">{tab.title}</h1>
          <p className="text-muted-foreground truncate text-xs">{visible(tab.task.root) || 'The terminal hides what you type or paste for a value.'}</p>
        </div>
        {result ? (
          <StatusBadge tone={'code' in result && result.code === 0 ? 'neutral' : 'error'}>
            {'code' in result ? (result.code === 0 ? 'Finished' : `Ended (${result.code})`) : 'Not started'}
          </StatusBadge>
        ) : (
          tab.closing && <StatusBadge tone="pending">Ending</StatusBadge>
        )}
        {result ? (
          <>
            <Button size="sm" variant="outline" onClick={onRestart}>
              Restart
            </Button>
            <Button size="sm" variant="outline" onClick={onClose}>
              Close
            </Button>
          </>
        ) : (
          <Button size="sm" variant="outline" disabled={tab.closing || !tab.terminalId} onClick={onEnd}>
            {session ? 'End session' : 'Cancel'}
          </Button>
        )}
      </header>
      {result && 'error' in result && (
        <Alert tone="error" title="The command could not be started">
          {visible(result.error)}
        </Alert>
      )}
      <div className="min-h-0 flex-1 rounded border p-2">
        <Terminal task={tab.task} active={active} webgl={webgl} onStarted={onStarted} onEnded={onEnded} />
      </div>
    </section>
  );
}
