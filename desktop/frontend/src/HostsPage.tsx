import {
  Button, ConfirmDialog, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, EmptyState, Field, Input,
  PageHeader, StatusBadge, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, type StatusTone,
} from '@kubermatic/ui-kit';
import { useRef, useState } from 'react';

import { addHost, type Host } from './api';
import { CommandError, useAction } from './common';
import { visible } from './text';
import type { HostState } from './useStatus';

export function hostState(s: HostState | undefined): { tone: StatusTone; label: string } {
  if (s?.error === undefined) return s?.status ? { tone: 'success', label: 'Connected' } : { tone: 'pending', label: 'Connecting' };
  switch (s.kind) {
    case 'disconnected':
      return { tone: 'warning', label: 'Not reachable' };
    case 'login':
      return { tone: 'warning', label: 'Login needed' };
    case 'hostkey':
      return { tone: 'error', label: 'Host key changed' };
    case 'off':
      return { tone: 'neutral', label: 'Disconnected' };
    case 'setup':
      return { tone: 'warning', label: 'Needs setup' };
    default:
      return { tone: 'error', label: 'Needs attention' };
  }
}

/** A host with neither a connection nor an attempt to make one. */
export const isOff = (s: HostState | undefined) => !!s?.kind && ['disconnected', 'login', 'hostkey', 'off'].includes(s.kind);

export interface HostActions {
  connect: (host: Host) => void;
  disconnect: (host: Host) => void;
  /** Resolves when the host is gone from the list. */
  remove: (host: Host) => Promise<unknown>;
  setup: (host: Host) => void;
  /** The ID of the host whose connection is being opened. */
  connecting?: string;
}

interface Props {
  hosts: Host[];
  states: Record<string, HostState>;
  actions: HostActions;
  onAdded: (id: string) => Promise<void>;
}

/** The remote hosts and their connections (desktop spec 5.7). */
export function HostsPage({ hosts, states, actions, onAdded }: Props) {
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<Host>();
  const removal = useAction();
  const add = <Button onClick={() => setAdding(true)}>Add host</Button>;
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="Hosts" description="Other computers with agent-sandbox, reached with ssh. Their sandboxes, projects and credentials stay there." actions={add} />
      <CommandError title="The host could not be removed" error={removal.error} />
      {!hosts.length && <EmptyState title="No remote hosts yet" description="Add a Linux computer that you can reach with ssh." action={add} />}
      {hosts.length > 0 && (
        <Table aria-label="Hosts">
          <TableHeader>
            <TableRow>
              <TableHead>Host</TableHead>
              <TableHead>State</TableHead>
              <TableHead className="text-right">Actions</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {hosts.map((h) => {
              const s = states[h.id];
              const { tone, label } = hostState(s);
              return (
                <TableRow key={h.id}>
                  <TableCell>
                    <div className="font-medium break-all">{visible(h.name)}</div>
                    <div className="text-muted-foreground text-xs break-all">
                      {[h.port ? `Port ${h.port}` : '', h.keyFile ? `Key ${visible(h.keyFile)}` : ''].filter(Boolean).join(', ')}
                    </div>
                  </TableCell>
                  <TableCell className="max-w-md">
                    <StatusBadge tone={tone} dot>
                      {label}
                    </StatusBadge>
                    {s?.error && s.kind !== 'off' && (
                      <p className="text-muted-foreground mt-1 max-h-40 overflow-y-auto text-xs break-words whitespace-pre-wrap">{s.error.split('\n').map(visible).join('\n')}</p>
                    )}
                    {s?.kind === 'hostkey' && (
                      <p className="mt-1 text-xs">Ask who runs the host why its key changed. The app never accepts another key; if it is right, remove the old one with ssh-keygen -R.</p>
                    )}
                  </TableCell>
                  <TableCell>
                    <div className="flex justify-end gap-2">
                      {isOff(s) ? (
                        <Button size="sm" disabled={actions.connecting === h.id} onClick={() => actions.connect(h)}>
                          {actions.connecting === h.id ? 'Connecting…' : 'Connect'}
                        </Button>
                      ) : (
                        <Button size="sm" variant="outline" onClick={() => actions.disconnect(h)}>
                          Disconnect
                        </Button>
                      )}
                      <Button size="sm" variant="outline" onClick={() => actions.setup(h)}>
                        Set up
                      </Button>
                      <Button size="sm" variant="ghost" onClick={() => setRemoving(h)}>
                        Remove
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
      {adding && <AddHost onClose={() => setAdding(false)} onAdded={onAdded} />}
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(open) => !open && !removal.busy && setRemoving(undefined)}
        onConfirm={() => removing && void removal.run(() => actions.remove(removing)).then(() => setRemoving(undefined))}
        title={`Remove ${visible(removing?.name ?? '')} from the list?`}
        description="Nothing is deleted on the host, and its sandboxes and lasting sessions go on. The app forgets which folders you opened there."
        confirmLabel="Remove host"
        tone="destructive"
        busy={removal.busy}
      />
    </div>
  );
}

function AddHost({ onClose, onAdded }: { onClose: () => void; onAdded: (id: string) => Promise<void> }) {
  const [name, setName] = useState('');
  const [port, setPort] = useState('');
  const [keyFile, setKeyFile] = useState('');
  const first = useRef<HTMLInputElement>(null);
  const { busy, error, run } = useAction();
  const validPort = !port || (/^[0-9]{1,5}$/.test(port) && +port >= 1 && +port <= 65535);
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent initialFocus={first}>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (!name.trim() || !validPort) return;
            void run(async () => onAdded(await addHost({ name: name.trim(), port: Number(port), keyFile: keyFile.trim() })));
          }}
        >
          <DialogHeader>
            <DialogTitle>Add a host</DialogTitle>
            <DialogDescription>
              The app then connects in a terminal tab, where ssh asks for what it needs. Add only hosts you trust: whoever controls one controls what the app shows for it.
            </DialogDescription>
          </DialogHeader>
          <DialogBody className="flex flex-col gap-4 py-4">
            <Field label="Host" description="A name from your SSH config, or user@host.">
              <Input ref={first} value={name} onChange={(e) => setName(e.target.value)} spellCheck={false} autoCapitalize="off" placeholder="jane@server.example.com" />
            </Field>
            <Field label="Port (optional)" description="Empty for the one in your SSH config, or 22." error={validPort ? undefined : 'Use a number from 1 to 65535.'}>
              <Input value={port} onChange={(e) => setPort(e.target.value.trim())} inputMode="numeric" />
            </Field>
            <Field label="Key file (optional)" description="Empty for the keys ssh uses by itself. The app remembers the path, not the key.">
              <Input value={keyFile} onChange={(e) => setKeyFile(e.target.value)} spellCheck={false} placeholder="~/.ssh/id_ed25519" />
            </Field>
            <CommandError title="The host was not added" error={error} />
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={!name.trim() || !validPort || busy}>
              Add and connect
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
