import { Alert, Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Field, Input } from '@kubermatic/ui-kit';
import { useCallback, useRef, useState } from 'react';

import { hostCapabilities, newSessionID, type Capabilities, type HostRef, type Profile, type Task } from './api';
import { Choice, useLoad } from './common';
import { folderName, on, visible } from './text';

export const NAME = /^[a-z0-9][a-z0-9-]{0,30}$/; // the CLI's rule

export interface SessionDraft {
  host: HostRef;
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
  /** Lasting sessions go on without the app. */
  onOpen: (task: Task, lasting: boolean) => void;
}

/** Why a session on a remote host may end too early, '' if it does not (desktop spec 5.7). */
function endsWhen(can: Capabilities | undefined): string {
  if (!can) return '';
  if (!can.tmux) return 'tmux 3.3 or newer is missing on the host, so this session ends when the connection does, also when you quit the app or your computer sleeps.';
  if (!can.userServices || can.lingering === false) return 'The host may end this session when you are logged out there, for example after the connection was lost.';
  if (can.lingering === null) return 'It is unknown whether the host ends this session when you are logged out there.';
  return '';
}

/** Asks for a session's options. The CLI checks them again. */
export function NewSession({ draft, profiles, onClose, onOpen }: Props) {
  const [name, setName] = useState(draft.name ?? 'default');
  const [git, setGit] = useState(draft.git ?? '');
  const [agent, setAgent] = useState('');
  const first = useRef<HTMLInputElement>(null);
  const submit = useRef<HTMLButtonElement>(null);
  const [profile, setProfile] = useState('');
  const remote = !!draft.host.name;
  const { data: can, error } = useLoad(useCallback(async () => (remote ? hostCapabilities(draft.host.id) : undefined), [remote, draft.host.id]));
  const checking = remote && !can && !error;
  const warning = error ? `It is unknown whether this session goes on without the app. ${visible(error)}` : endsWhen(can);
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
            if (invalid || checking) return;
            const task: Task = { kind: 'session', root: draft.root, name, git, agent, profile };
            onOpen(remote ? { ...task, session: newSessionID() } : task, !!can?.tmux);
          }}
        >
          <DialogHeader>
            <DialogTitle>New session in {visible(folderName(draft.root))}
              {on(draft.host)}</DialogTitle>
            <DialogDescription>It opens in a terminal tab. The first session of a project builds an image and takes a few minutes.</DialogDescription>
          </DialogHeader>
          <DialogBody className="flex flex-col gap-4 py-4">
            {warning && (
              <Alert tone="warning" title="This session may end without you">
                {warning} The host's page under Hosts says how to change that.
              </Alert>
            )}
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
            <Button ref={submit} type="submit" disabled={!!invalid || checking}>
              {checking ? 'Checking the host…' : 'Open session'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
