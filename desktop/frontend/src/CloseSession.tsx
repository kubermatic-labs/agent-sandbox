import { Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@kubermatic/ui-kit';
import { useRef } from 'react';

import { CommandError, useAction } from './common';
import { visible } from './text';
import type { Tab } from './useTasks';

interface Props {
  tab: Tab;
  onDisconnect: () => void;
  onEnd: () => Promise<void>;
  onClose: () => void;
}

/** Closing the tab of a lasting session: leaving it is the default (desktop spec 5.7). */
export function CloseSession({ tab, onDisconnect, onEnd, onClose }: Props) {
  const first = useRef<HTMLButtonElement>(null);
  const { busy, error, run } = useAction();
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent initialFocus={first}>
        <DialogHeader>
          <DialogTitle>Close {tab.title}?</DialogTitle>
          <DialogDescription>
            If you disconnect, the session goes on, and you can attach to it again from the list of sandboxes. If you end it, the program in it is
            stopped. Changes to your project stay on {visible(tab.host.name)} either way.
          </DialogDescription>
        </DialogHeader>
        {error && (
          <DialogBody className="py-4">
            <CommandError title="The session could not be ended" error={error} />
          </DialogBody>
        )}
        <DialogFooter>
          <Button variant="outline" disabled={busy} onClick={onClose}>
            Cancel
          </Button>
          <Button variant="destructive" disabled={busy} onClick={() => void run(onEnd).then((ok) => ok && onClose())}>
            End session
          </Button>
          <Button ref={first} disabled={busy} onClick={onDisconnect}>
            Disconnect
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
