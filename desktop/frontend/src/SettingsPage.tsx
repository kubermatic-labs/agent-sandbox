import { Button, Checkbox, PageHeader, Section } from '@kubermatic/ui-kit';

import { LOCAL, setupChecks, type Info, type Settings, type Task } from './api';
import { Checks } from './Checks';
import { CLIPath } from './CLIPath';
import { Choice, CommandError, useAction, useLoad } from './common';

interface Props {
  info: Info;
  /** Terminals are running, so the CLI must not change now. */
  busy: boolean;
  onSave: (settings: Settings) => Promise<void>;
  onTask: (task: Task) => void;
}

const localChecks = () => setupChecks(LOCAL);

export function SettingsPage({ info, busy, onSave, onTask }: Props) {
  const { settings } = info;
  const saving = useAction();
  const checks = useLoad(localChecks);
  const change = (c: Partial<Settings>) => void saving.run(() => onSave({ ...settings, ...c }));
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="Settings" />
      <CommandError title="The settings were not saved" error={saving.error} />
      <Section title="Appearance">
        <div className="flex flex-col gap-4">
          <Choice
            label="Theme"
            value={settings.theme}
            onValueChange={(theme) => change({ theme: theme as Settings['theme'] })}
            options={[
              { value: 'system', label: 'As the system' },
              { value: 'light', label: 'Light' },
              { value: 'dark', label: 'Dark' },
            ]}
          />
          <Choice
            label="Terminal drawing"
            value={settings.renderer}
            onValueChange={(renderer) => change({ renderer: renderer as Settings['renderer'] })}
            options={[
              { value: 'dom', label: 'Compatible' },
              { value: 'webgl', label: 'Graphics card (WebGL)' },
            ]}
          />
          <p className="text-muted-foreground text-sm">
            WebGL is faster, but shows a blank terminal with some graphics drivers. It applies to terminals you open from now on.
          </p>
        </div>
      </Section>
      <Section title="System tray">
        <label className="flex items-center gap-2 text-sm">
          <Checkbox checked={settings.tray} onCheckedChange={(on) => change({ tray: on === true })} />
          Show running sandboxes in the system tray
        </label>
        {info.platform === 'linux' && (
          <p className="text-muted-foreground mt-2 text-sm">Some desktops show no tray icons. If you turn it off, the icon goes away when the app restarts.</p>
        )}
      </Section>
      <Section
        title="Diagnostics"
        actions={
          <Button size="sm" variant="outline" onClick={() => void checks.reload()}>
            Check again
          </Button>
        }
      >
        <CommandError title="The checks failed" error={checks.error} />
        {checks.data ? (
          <Checks info={info} checks={checks.data} onStartService={() => onTask({ kind: 'service', root: '' })} />
        ) : (
          !checks.error && <p role="status">Checking…</p>
        )}
      </Section>
      <Section title="CLI">
        <CLIPath key={settings.cliPath} settings={settings} disabled={busy} onSave={onSave} />
      </Section>
    </div>
  );
}
