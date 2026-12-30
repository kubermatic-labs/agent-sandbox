import { useCallback, useEffect, useRef, useState } from 'react';

import { getStatus, message, type Status } from './api';

const FOCUSED = 3_000;
const BACKGROUND = 30_000;

/** Refreshes never overlap, and a failed one keeps the last data (desktop spec 5.3). */
export function useStatus(enabled: boolean) {
  const [status, setStatus] = useState<Status>();
  const [error, setError] = useState<string>();
  const [updatedAt, setUpdatedAt] = useState<number>();
  const running = useRef<Promise<void>>(undefined);

  const refresh = useCallback(() => {
    running.current ??= getStatus()
      .then(
        (s) => {
          setStatus(s);
          setError(undefined);
          setUpdatedAt(Date.now());
        },
        (e: unknown) => setError(message(e)),
      )
      .finally(() => {
        running.current = undefined;
      });
    return running.current;
  }, []);

  useEffect(() => {
    if (!enabled) return;
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    const loop = async () => {
      await refresh();
      if (!stopped) timer = setTimeout(loop, document.hasFocus() ? FOCUSED : BACKGROUND);
    };
    const now = () => {
      clearTimeout(timer);
      void loop();
    };
    void loop();
    window.addEventListener('focus', now);
    return () => {
      stopped = true;
      clearTimeout(timer);
      window.removeEventListener('focus', now);
    };
  }, [enabled, refresh]);

  return { status, error, updatedAt, refresh };
}
