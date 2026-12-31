import { Button, Field, Input } from '@kubermatic/ui-kit';
import { useState } from 'react';

import type { Settings } from './api';
import { CommandError, useAction } from './common';

/** The path of the CLI to use instead of the first in PATH. */
export function CLIPath({ settings, disabled, onSave }: { settings: Settings; disabled?: boolean; onSave: (s: Settings) => Promise<void> }) {
  const [path, setPath] = useState(settings.cliPath);
  const { busy, error, run } = useAction();
  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        void run(() => onSave({ ...settings, cliPath: path.trim() }));
      }}
    >
      <Field
        label="Path of the agent-sandbox CLI"
        description={disabled ? 'You can change this when no terminal is running.' : 'Leave it empty to use the first one in your PATH, as your shell does.'}
      >
        <Input value={path} disabled={disabled} onChange={(e) => setPath(e.target.value)} spellCheck={false} placeholder="/usr/bin/agent-sandbox" />
      </Field>
      <Button type="submit" variant="outline" className="self-start" disabled={disabled || busy || path.trim() === settings.cliPath}>
        Use this path
      </Button>
      <CommandError title="The path was not saved" error={error} />
    </form>
  );
}
