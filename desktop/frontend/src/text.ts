import type { HostRef } from './api';

/**
 * Makes control and bidirectional characters visible. Paths, names and
 * reasons can come from an agent, and must not hide or reorder what is shown.
 */
export function visible(text: string): string {
  return text.replace(
    // eslint-disable-next-line no-control-regex
    /[\u0000-\u001f\u007f-\u009f\u061c\u200b-\u200f\u2028-\u202e\u2060-\u2069\ufeff]/g,
    (c) => `\\u{${c.charCodeAt(0).toString(16)}}`,
  );
}

export function folderName(path: string): string {
  return path.split('/').filter(Boolean).at(-1) ?? path;
}

export function uptime(startedAt: string | null, now: number): string {
  if (!startedAt) return '–';
  const minutes = Math.max(0, Math.floor((now - Date.parse(startedAt)) / 60_000));
  if (minutes < 1) return 'under a minute';
  if (minutes < 60) return `${minutes} min`;
  const hours = Math.floor(minutes / 60);
  return hours < 24 ? `${hours} h ${minutes % 60} min` : `${Math.floor(hours / 24)} d ${hours % 24} h`;
}

/** ' on NAME' for a remote host, '' for this computer. */
export function on(host: HostRef): string {
  return host.name && ` on ${visible(host.name)}`;
}

/**
 * Writes one piece at a time, since calls that run at once can overtake each
 * other. What arrives meanwhile is written together.
 */
export function inOrder(write: (data: string) => Promise<void>): (data: string) => void {
  let waiting = '';
  let busy = false;
  const next = async () => {
    busy = true;
    while (waiting) {
      const data = waiting;
      waiting = '';
      await write(data).catch(() => {}); // it ended, so there is nothing to write to
    }
    busy = false;
  };
  return (data) => {
    waiting += data;
    if (!busy) void next();
  };
}
