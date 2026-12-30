import {
  Button, ConfirmDialog, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, EmptyState, Field, Input,
  PageHeader, Skeleton, StatusBadge, Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@kubermatic/ui-kit';
import { useRef, useState } from 'react';

import { logout, type Profile, type Task } from './api';
import { Choice, CommandError, useAction } from './common';
import { NAME } from './NewSession';
import { visible } from './text';

interface Props {
  profiles?: Profile[];
  error?: string;
  reload: () => Promise<void>;
  onTask: (task: Task) => void;
}

/** Credential profiles: names only. Values are typed into the CLI's own hidden prompt (desktop spec 6.3). */
export function ProfilesPage({ profiles, error, reload, onTask }: Props) {
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<Profile>();
  const removal = useAction();
  const add = <Button onClick={() => setAdding(true)}>Log in</Button>;
  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="Credentials"
        description="Profiles in your keychain. A session gets the variables of the profile it uses. Values are never shown here."
        actions={add}
      />
      <CommandError title="The profiles could not be read" error={error} />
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
                    <Button size="sm" variant="outline" onClick={() => onTask({ kind: 'login', root: '', profile: p.name, preset: '' })}>
                      Replace
                    </Button>
                    <Button size="sm" variant="ghost" onClick={() => setRemoving(p)}>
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
          void removal.run(() => logout(removing.name)).then(async () => {
            await reload();
            setRemoving(undefined);
          })
        }
        title={`Log out of ${visible(removing?.name ?? '')}?`}
        description="Its variables are removed from your keychain. To use them again, you have to enter them again. Running sessions keep theirs."
        confirmLabel="Log out"
        tone="destructive"
        busy={removal.busy}
      />
    </div>
  );
}

function Login({ onClose, onTask }: { onClose: () => void; onTask: (task: Task) => void }) {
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
            <DialogDescription>You enter the values in a terminal tab, which hides them. They go straight to your keychain.</DialogDescription>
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
