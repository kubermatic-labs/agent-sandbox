import { Button, ConfirmDialog, PageHeader, Section } from '@kubermatic/ui-kit';
import { useEffect, useState } from 'react';

import { LOCAL, onQuit, quit, type Check, type Info, type Settings, type Task } from './api';
import { Checks } from './Checks';
import { CLIPath } from './CLIPath';
import { Terminal } from './Terminal';

const SERVICE: Task = { kind: 'service', root: '' };

interface Props {
  info: Info;
  checks: Check[];
  onCheck: () => Promise<void>;
  onSave: (settings: Settings) => Promise<void>;
  onContinue: () => void;
}

/** Shown at startup when something sessions need is missing. Nothing runs without a click. */
export function SetupPage({ info, checks, onCheck, onSave, onContinue }: Props) {
  const [checking, setChecking] = useState(false);
  const [starting, setStarting] = useState(0);
  const [quitting, setQuitting] = useState(false);
  useEffect(() => onQuit(() => setQuitting(true)), []);
  const check = async () => {
    setChecking(true);
    await onCheck();
    setChecking(false);
  };
  return (
    <main className="mx-auto flex max-w-3xl flex-col gap-4 p-8">
      <PageHeader title="Set up agent-sandbox" description="Something that sessions need is missing on this computer." />
      <Section
        title="Checks"
        actions={
          <Button size="sm" variant="outline" disabled={checking} onClick={() => void check()}>
            {checking ? 'Checking…' : 'Check again'}
          </Button>
        }
      >
        <Checks info={info} checks={checks} onStartService={() => setStarting((n) => n + 1)} />
      </Section>
      {starting > 0 && (
        <Section title="Starting the container service">
          <div className="h-64 rounded border p-2">
            <Terminal key={starting} host={LOCAL} task={SERVICE} active webgl={false} onStarted={() => {}} onEnded={() => void check()} />
          </div>
        </Section>
      )}
      <Section title="CLI">
        <CLIPath settings={info.settings} onSave={onSave} />
      </Section>
      <Button variant="ghost" className="self-end" onClick={onContinue}>
        {info.problem ? 'Only use remote hosts' : 'Continue anyway'}
      </Button>
      <ConfirmDialog
        open={quitting}
        onOpenChange={setQuitting}
        onConfirm={() => void quit(false)}
        title="Quit while the container service starts?"
        description="The command that starts it is stopped before it is done."
        confirmLabel="Quit"
        tone="destructive"
      />
    </main>
  );
}
