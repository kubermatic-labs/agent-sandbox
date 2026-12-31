import {
  Alert, Button, ConfirmDialog, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, EmptyState, Field, Input,
  PageHeader, Skeleton, StatusBadge, Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@kubermatic/ui-kit';
import { useRef, useState } from 'react';

import { logout, type HostRef, type Profile, type Task } from './api';
import { Choice, CommandError, HostChoice, useAction } from './common';
import { NAME } from './NewSession';
import { on, visible } from './text';

interface Props {
  host: HostRef;
  hosts: HostRef[];
  onHost: (host: HostRef) => void;
  /** The host cannot be reached, so nothing can be done. */
  disabled: boolean;
  profiles?: Profile[];
  error?: string;
  reload: () => Promise<void>;
  onTask: (task: Task) => void;
}

/** Credential profiles: names only. Values are typed into the CLI's own hidden prompt (desktop spec 6.3). */
export function ProfilesPage({ host, hosts, onHost, disabled, profiles, error, reload, onTask }: Props) {
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<Profile>();
  const removal = useAction();
  const keychain = host.name ? `the keychain of ${visible(host.name)}` : 'your keychain';
  const add = <Button disabled={disabled} onClick={() => setAdding(true)}>Log in</Button>;
  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="Credentials"
        description={`Profiles in ${keychain}. A session gets the variables of the profile it uses. Values are never shown here.`}
        actions={add}
      />
      <HostChoice host={host} hosts={hosts} onHost={onHost} />
      <CommandError title="The profiles could not be read" error={error} />
      {host.name && (
        <Alert tone="info" title="A server often has no keychain">
          Without a desktop session, {visible(host.name)} may have no keychain that agent-sandbox can use. Put the variables into secrets.env in the
          configuration folder of agent-sandbox there instead, which is normally ~/.config/agent-sandbox. Profiles of this computer are never copied.
        </Alert>
      )}
      <CommandError title="The profile could not be removed" error={removal.error} />
      {!profiles && !error && <Skeleton className="h-32 w-full" />}
      {profiles && !profiles.length && <EmptyState title="No profiles yet" description="Log in to give an agent its key or token." action={add} />}
      {!!profiles?.length && (
        <Table aria-label="Profiles">
          <TableHeader>
            <TableRow>
              <TableHead>Profile</TableHead>
              <TableHead>Variables</TableHead>
              <TableHead className="text-right">Actions</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {profiles.map((p) => (
              <TableRow key={p.name}>
                <TableCell className="font-medium">{visible(p.name)}</TableCell>
                <TableCell>{p.invalid ? <StatusBadge tone="error">Unreadable</StatusBadge> : visible(p.variables.join(', '))}</TableCell>
                <TableCell>
                  <div className="flex justify-end gap-2">
                    <Button size="sm" variant="outline" disabled={disabled} onClick={() => onTask({ kind: 'login', root: '', profile: p.name, preset: '' })}>
                      Replace
                    </Button>
                    <Button size="sm" variant="ghost" disabled={disabled} onClick={() => setRemoving(p)}>
                      Log out
                    </Button>
                  </div>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {adding && (
        <Login
          keychain={keychain}
          onClose={() => setAdding(false)}
          onTask={(task) => {
            setAdding(false);
            onTask(task);
          }}
        />
      )}
      <ConfirmDialog
        open={!!removing}
        onOpenChange={(open) => !open && !removal.busy && setRemoving(undefined)}
        onConfirm={() =>
          removing &&
          void removal.run(() => logout(host.id, removing.name)).then(async () => {
            await reload();
            setRemoving(undefined);
          })
        }
        title={`Log out of ${visible(removing?.name ?? '')}${on(host)}?`}
        description={`Its variables are removed from ${keychain}. To use them again, you have to enter them again. Running sessions keep theirs.`}
        confirmLabel="Log out"
        tone="destructive"
        busy={removal.busy}
      />
    </div>
  );
}

function Login({ keychain, onClose, onTask }: { keychain: string; onClose: () => void; onTask: (task: Task) => void }) {
  const [name, setName] = useState('');
  const [preset, setPreset] = useState('');
  const first = useRef<HTMLInputElement>(null);
  const valid = NAME.test(name);
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent initialFocus={first}>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (valid) onTask({ kind: 'login', root: '', profile: name, preset });
          }}
        >
          <DialogHeader>
            <DialogTitle>Log in</DialogTitle>
            <DialogDescription>You enter the values in a terminal tab, which hides them. They go straight to {keychain}.</DialogDescription>
          </DialogHeader>
          <DialogBody className="flex flex-col gap-4 py-4">
            <Choice
              label="For"
              value={preset}
              onValueChange={(p) => {
                setPreset(p);
                if (p && !name) setName(p);
              }}
              options={[
                { value: '', label: 'Variables of my choice' },
                { value: 'claude', label: 'claude' },
                { value: 'opencode', label: 'opencode' },
              ]}
            />
            <Field
              label="Name"
              description="You choose this profile when you open a session."
              error={name && !valid ? 'Use up to 31 lowercase letters, digits and hyphens, starting with a letter or digit.' : undefined}
            >
              <Input ref={first} value={name} onChange={(e) => setName(e.target.value)} spellCheck={false} />
            </Field>
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={!valid}>
              Continue in terminal
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
