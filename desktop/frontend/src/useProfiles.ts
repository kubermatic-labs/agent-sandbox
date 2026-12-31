import { useCallback, useRef, useState } from 'react';

import { message, profiles, type Profile } from './api';

/** The credential profiles of each host. A keychain is read when they are needed, once unless that fails. */
export function useProfiles() {
  const [all, setAll] = useState<Record<string, { data?: Profile[]; error?: string }>>({});
  const read = useRef(new Set<string>());
  const latest = useRef(0);

  const reload = useCallback(async (host: string) => {
    const mine = ++latest.current;
    read.current.add(host);
    try {
      const data = await profiles(host);
      setAll((old) => ({ ...old, [host]: { data } }));
    } catch (e) {
      if (mine === latest.current) read.current.delete(host);
      setAll((old) => ({ ...old, [host]: { ...old[host], error: message(e) } })); // the last data stays
    }
  }, []);
  const need = useCallback(
    (host: string) => {
      if (!read.current.has(host)) void reload(host);
    },
    [reload],
  );
  return { all, need, reload };
}
