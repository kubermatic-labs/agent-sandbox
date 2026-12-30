import {
  Alert, Button, CopyButton, Field, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, StatusBadge, type StatusTone,
} from '@kubermatic/ui-kit';
import { useCallback, useEffect, useRef, useState } from 'react';

import { message, type Finding, type HostRef, type Sandbox } from './api';
import { on, visible } from './text';

/** A failed command: what the CLI said, with a copy button (desktop spec 7). */
export function CommandError({ title, error }: { title: string; error?: string }) {
  if (!error) return null;
  return (
    <Alert tone="error" title={title} action={<CopyButton value={visible(error)} label="Copy message" size="sm" variant="outline" />}>
      <p className="break-words whitespace-pre-wrap">{error.split('\n').map(visible).join('\n')}</p>
    </Alert>
  );
}

export function FindingsAlert({ findings, host, isNew }: { findings: Finding[]; host: HostRef; isNew?: boolean }) {
  if (!findings.length) return null;
  const where = on(host) || ' on this computer';
  return (
    <Alert tone="error" title={`${isNew ? 'New findings: check' : 'Check'} these files before you use them${where}`}>
      <ul>
        {findings.map((f) => (
          <li key={f.projectId + f.path + f.reason} className="break-words">
            {visible(f.path)}: {visible(f.reason)}
          </li>
        ))}
      </ul>
    </Alert>
  );
}

/** The engines' words for a state: podman's and Apple container's. */
function state(s: Sandbox): { tone: StatusTone; label: string } {
  if (s.state === 'running') return { tone: 'success', label: 'Running' };
  if (['created', 'initialized', 'starting'].includes(s.state)) return { tone: 'pending', label: 'Starting' };
  if (s.exitCode) return { tone: 'error', label: `Failed (${s.exitCode})` };
  return { tone: 'neutral', label: 'Stopped' };
}

export function SandboxState({ sandbox }: { sandbox: Sandbox }) {
  const { tone, label } = state(sandbox);
  return (
    <div className="flex gap-2">
      <StatusBadge tone={tone} dot>
        {label}
      </StatusBadge>
      {sandbox.stale && sandbox.state === 'running' && <StatusBadge tone="warning">Stale</StatusBadge>}
    </div>
  );
}

/** Loads data when a screen opens. A failed reload keeps the last data next to the error. */
export function useLoad<T>(load: () => Promise<T>) {
  const [data, setData] = useState<T>();
  const [error, setError] = useState<string>();
  const latest = useRef(0);
  const reload = useCallback(async () => {
    const mine = ++latest.current;
    try {
      const value = await load();
      if (mine === latest.current) {
        setData(value);
        setError(undefined);
      }
    } catch (e) {
      if (mine === latest.current) setError(message(e));
    }
  }, [load]);
  useEffect(() => {
    void reload();
    return () => {
      latest.current++;
    };
  }, [reload]);
  return { data, error, reload };
}

const CANCELLED = 'You cancelled it. What was under way may still have been finished.';

/** Runs a change with progress; on failure it returns false and keeps the message. cancel ends the change under way. */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const current = useRef<Promise<unknown>>(undefined);
  const run = useCallback(async (action: () => Promise<unknown>) => {
    setBusy(true);
    setError(undefined);
    try {
      current.current = action();
      await current.current;
      return true;
    } catch (e) {
      setError(e instanceof Error && e.name === 'CancelError' ? CANCELLED : message(e));
      return false;
    } finally {
      current.current = undefined;
      setBusy(false);
    }
  }, []);
  // Wails' promises can be cancelled, which cancels the backend's call.
  const cancel = useCallback(() => {
    const p = current.current as { cancel?: () => unknown } | undefined;
    void p?.cancel?.();
  }, []);
  return { busy, error, run, cancel };
}

/** For a confirmation dialog, whose own buttons are off while it is busy. */
export function CancelAction({ busy, host, onCancel }: { busy: boolean; host: HostRef; onCancel: () => void }) {
  if (!busy) return null;
  return (
    <div className="flex items-center justify-between gap-4 text-sm">
      <span role="status">
        {host.name ? 'Working. If you cancel, the app stops waiting, but the host still finishes the command.' : 'Working. If you cancel, the current step is still finished.'}
      </span>
      <Button size="sm" variant="outline" onClick={onCancel}>
        Cancel now
      </Button>
    </div>
  );
}

interface ChoiceProps {
  label: string;
  value: string;
  onValueChange: (value: string) => void;
  options: { value: string; label: string }[];
}

/** A labelled select as wide as its form; the kit's FilterSelect cuts long options. */
export function Choice({ label, value, onValueChange, options }: ChoiceProps) {
  return (
    <Field label={label}>
      <Select value={value} onValueChange={(v) => onValueChange(v as string)} items={options}>
        <SelectTrigger className="data-placeholder:text-foreground w-full max-w-md">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {options.map((o) => (
            <SelectItem key={o.value} value={o.value}>
              {o.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </Field>
  );
}

/** Chooses the host a page is about. Without remote hosts there is nothing to choose. */
export function HostChoice({ host, hosts, onHost }: { host: HostRef; hosts: HostRef[]; onHost: (host: HostRef) => void }) {
  if (hosts.length < 2) return null;
  return (
    <Choice
      label="Host"
      value={host.id}
      onValueChange={(id) => onHost(hosts.find((h) => h.id === id) ?? host)}
      options={hosts.map((h) => ({ value: h.id, label: visible(h.name) || 'This computer' }))}
    />
  );
}
