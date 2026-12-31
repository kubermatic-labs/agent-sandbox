import {
  Button, Checkbox, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Field, Input,
} from '@kubermatic/ui-kit';
import { useEffect, useRef, useState } from 'react';

import { folders, openFolder, type Folders, type Host } from './api';
import { CommandError, useAction } from './common';
import { visible } from './text';

interface Props {
  host: Host;
  onOpened: (root: string) => void;
  onClose: () => void;
}

/** Chooses a folder on a remote host. Its paths mean nothing on this computer. */
export function FolderDialog({ host, onOpened, onClose }: Props) {
  const [path, setPath] = useState('');
  const [shown, setShown] = useState<Folders>();
  const [hidden, setHidden] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const listing = useAction();
  const opening = useAction();
  const latest = useRef(0);

  const go = (dir: string) => {
    const mine = ++latest.current;
    void listing.run(async () => {
      const f = await folders(host.id, dir);
      if (mine !== latest.current) return;
      setShown(f);
      setPath(f.dir);
    });
  };
  const start = useRef(go);
  useEffect(() => start.current(''), []);

  const open = () =>
    void opening.run(async () => {
      onOpened(await openFolder(host.id, path));
    });
  const names = shown?.dirs.filter((d) => hidden || !d.startsWith('.')) ?? [];
  const child = (name: string) => `${shown!.dir.replace(/\/$/, '')}/${name}`;

  return (
    <Dialog open onOpenChange={(isOpen) => !isOpen && !opening.busy && onClose()}>
      <DialogContent size="lg" initialFocus={input}>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (path !== shown?.dir) go(path);
            else open();
          }}
        >
          <DialogHeader>
            <DialogTitle>Open a project on {visible(host.name)}</DialogTitle>
            <DialogDescription>Choose a folder on the host, or type its path. A folder inside a project opens that project.</DialogDescription>
          </DialogHeader>
          <DialogBody className="flex flex-col gap-4 py-4">
            <div className="flex items-end gap-2">
              <Field label="Folder" className="flex-1">
                <Input ref={input} value={path} onChange={(e) => setPath(e.target.value)} spellCheck={false} placeholder="/home/you/project" />
              </Field>
              <Button type="button" variant="outline" disabled={!path || path === shown?.dir || listing.busy} onClick={() => go(path)}>
                Show
              </Button>
              <Button type="button" variant="outline" disabled={!shown?.parent || listing.busy} onClick={() => go(shown!.parent!)}>
                Up
              </Button>
            </div>
            <CommandError title="The folder could not be read" error={listing.error} />
            <CommandError title="The project could not be opened" error={opening.error} />
            {shown ? (
              <ul aria-label="Folders" className="h-56 overflow-y-auto rounded border p-1" aria-busy={listing.busy}>
                {names.map((name) => (
                  <li key={name}>
                    <Button type="button" variant="ghost" size="sm" className="w-full justify-start truncate" disabled={listing.busy} onClick={() => go(child(name))}>
                      {visible(name)}
                    </Button>
                  </li>
                ))}
                {!names.length && <li className="text-muted-foreground p-2 text-sm">No folders in here.</li>}
                {shown.truncated && <li className="text-muted-foreground p-2 text-sm">There are more folders. Type the path of one that is missing.</li>}
              </ul>
            ) : (
              <p role="status" className="text-muted-foreground h-56 text-sm">
                {listing.busy ? 'Reading…' : ''}
              </p>
            )}
            <label className="flex items-center gap-2 text-sm">
              <Checkbox checked={hidden} onCheckedChange={(isOn) => setHidden(isOn === true)} />
              Show hidden folders
            </label>
            {host.recent.length > 0 && (
              <div className="flex flex-col gap-1">
                <h2 className="text-sm font-medium">Opened before</h2>
                <ul aria-label="Opened before">
                  {host.recent.map((r) => (
                    <li key={r}>
                      <Button type="button" variant="ghost" size="sm" className="w-full justify-start truncate" disabled={listing.busy} onClick={() => go(r)}>
                        {visible(r)}
                      </Button>
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" disabled={opening.busy} onClick={onClose}>
              Cancel
            </Button>
            <Button type="button" disabled={!path.startsWith('/') || opening.busy} onClick={open}>
              {opening.busy ? 'Opening…' : 'Open this folder'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
