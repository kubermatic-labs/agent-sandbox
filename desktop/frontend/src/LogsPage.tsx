import { Button, CodeBlock, DetailPage } from '@kubermatic/ui-kit';
import { useCallback } from 'react';

import { logs, type HostRef } from './api';
import { CommandError, useLoad } from './common';
import { folderName, on, visible } from './text';

/** A sandbox's log: network rules, denied connections and why it stopped. */
export function LogsPage({ host, root, name, onBack }: { host: HostRef; root: string; name: string; onBack: () => void }) {
  const { data, error, reload } = useLoad(useCallback(() => logs(host.id, root, name), [host.id, root, name]));
  return (
    <DetailPage
      back={{ label: 'Sandboxes', onClick: onBack }}
      title={`Log of ${visible(name)}`}
      description={`${visible(folderName(root))}${on(host)}: network rules, denied connections and why the sandbox stopped. The last 2000 lines.`}
      actions={
        <Button variant="outline" onClick={() => void reload()}>
          Refresh
        </Button>
      }
    >
      <div className="flex flex-col gap-4">
        <CommandError title="The log could not be read" error={error} />
        {data ? (
          <CodeBlock copyable copyLabel="Copy log" maxHeight="calc(100vh - 11rem)" tabIndex={0} aria-label="Log">
            {data.trimEnd().split('\n').map(visible).join('\n')}
          </CodeBlock>
        ) : (
          !error && <p className="text-muted-foreground">{data === undefined ? 'Loading…' : 'The log is empty.'}</p>
        )}
      </div>
    </DetailPage>
  );
}
