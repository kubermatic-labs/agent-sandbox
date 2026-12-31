import { Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Field, Input } from '@kubermatic/ui-kit';
import { useRef, useState } from 'react';

import type { Profile, Task } from './api';
import { Choice } from './common';
import { folderName, visible } from './text';

export const NAME = /^[a-z0-9][a-z0-9-]{0,30}$/; // the CLI's rule

export interface SessionDraft {
  root: string;
  /** Set when the session joins an existing sandbox or worktree. */
  name?: string;
  git?: string;
}

interface Props {
  draft: SessionDraft;
  /** Undefined while they are read from the keychain. */
  profiles?: Profile[];
  onClose: () => void;
  onOpen: (task: Task) => void;
}

/** Asks for a session's options. The CLI checks them again. */
export function NewSession({ draft, profiles, onClose, onOpen }: Props) {
  const [name, setName] = useState(draft.name ?? 'default');
  const [git, setGit] = useState(draft.git ?? '');
  const [agent, setAgent] = useState('');
  const first = useRef<HTMLInputElement>(null);
  const submit = useRef<HTMLButtonElement>(null);
  const [profile, setProfile] = useState('');
  const invalid = !NAME.test(name)
    ? 'Use up to 31 lowercase letters, digits and hyphens, starting with a letter or digit.'
    : git && !draft.name && name === 'default'
      ? 'A sandbox with its own git mode needs its own name.'
      : undefined;
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent initialFocus={draft.name ? submit : first}>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (!invalid) onOpen({ kind: 'session', root: draft.root, name, git, agent, profile });
          }}
        >
          <DialogHeader>
            <DialogTitle>New session in {visible(folderName(draft.root))}</DialogTitle>
            <DialogDescription>It opens in a terminal tab. The first session of a project builds an image and takes a few minutes.</DialogDescription>
          </DialogHeader>
          <DialogBody className="flex flex-col gap-4 py-4">
            <Field label="Sandbox" description="Sessions with the same name share one sandbox." error={invalid}>
              <Input ref={first} value={name} disabled={!!draft.name} onChange={(e) => setName(e.target.value)} spellCheck={false} />
            </Field>
            <Choice
              label="Start"
              value={agent}
              onValueChange={setAgent}
              options={[
                { value: '', label: 'A shell' },
                { value: 'claude', label: 'claude' },
                { value: 'opencode', label: 'opencode' },
                { value: 'pi', label: 'pi' },
              ]}
            />
            <Choice
              label="Credentials"
              value={profile}
              onValueChange={setProfile}
              options={[
                { value: '', label: 'As configured' },
                ...(profiles ?? []).filter((p) => !p.invalid).map((p) => ({ value: p.name, label: visible(p.name) })),
              ]}
            />
            {!draft.name && (
              <Choice
                label="Git"
                value={git}
                onValueChange={setGit}
                options={[
                  { value: '', label: 'As configured' },
                  { value: 'ro', label: 'Read-only: the agent cannot commit' },
                  { value: 'worktree', label: 'Worktree: the agent commits to its own branch' },
                ]}
              />
            )}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button ref={submit} type="submit" disabled={!!invalid}>
              Open session
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
