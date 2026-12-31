import { Alert, Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@kubermatic/ui-kit';
import { useEffect, useRef, useState } from 'react';

import { quit } from './api';
import type { Tab } from './useTasks';

interface Props {
  /** What quitting ends. */
  running: Tab[];
  /** Sessions on remote hosts go on. */
  lasting: number;
  onEndAll: () => void;
  onClose: () => void;
}

/** Quitting ends every session and waits for its scan; the user can skip the wait (desktop spec 5.4). */
export function QuitDialog({ running, lasting, onEndAll, onClose }: Props) {
  const [ending, setEnding] = useState(false);
  const total = useRef(running.length);
  useEffect(() => {
    if (ending && !running.length) void quit(false);
  }, [ending, running.length]);
  return (
    <Dialog open onOpenChange={(open) => !open && !ending && onClose()}>
      <DialogContent showClose={!ending}>
        <DialogHeader>
          <DialogTitle>{ending ? 'Ending your sessions…' : 'Quit and end what is running?'}</DialogTitle>
          <DialogDescription>
            {ending
              ? `${total.current - running.length} of ${total.current} ended. Each session's changes are checked before it ends.`
              : 'The programs in these terminals are stopped. Changes to your projects stay.'}
          </DialogDescription>
        </DialogHeader>
        <DialogBody className="flex flex-col gap-3 py-4">
          <ul className="list-disc pl-5">
            {running.map((t) => (
              <li key={t.key}>{t.title}</li>
            ))}
          </ul>
          {lasting > 0 && <p className="text-sm">{lasting === 1 ? 'One session on a remote host goes on.' : `${lasting} sessions on remote hosts go on.`}</p>}
          {ending && (
            <Alert tone="warning" title="Quitting now may skip that check">
              You would then not learn about files that could run on this computer.
            </Alert>
          )}
        </DialogBody>
        <DialogFooter>
          {ending ? (
            <Button variant="destructive" onClick={() => void quit(true)}>
              Quit without waiting
            </Button>
          ) : (
            <>
              <Button variant="outline" onClick={onClose}>
                Cancel
              </Button>
              <Button
                variant="destructive"
                onClick={() => {
                  setEnding(true);
                  onEndAll();
                }}
              >
                End all and quit
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
