import { useCallback, useEffect, useRef, useState } from 'react';

import { getStatus, message, type Overview } from './api';

const FOCUSED = 3_000;
const BACKGROUND = 30_000;
/** With many sandboxes a refresh takes seconds, so the pause grows with it. */
const PAUSE = 3;

/** Refreshes never overlap, and a failed one keeps the last data (desktop spec 5.3). */
export function useStatus(enabled: boolean) {
  const [status, setStatus] = useState<Overview>();
  const [error, setError] = useState<string>();
  const [updatedAt, setUpdatedAt] = useState<number>();
  const running = useRef<Promise<Overview | undefined>>(undefined);
  const next = useRef<Promise<Overview | undefined>>(undefined);

  /**
   * Resolves to data read after this call, or undefined if it could not be
   * read. A refresh under way may show the state before the caller's action,
   * so another one follows it.
   */
  const refresh = useCallback(() => {
    const start = () => {
      next.current = undefined;
      const mine = getStatus()
        .then(
          (s) => {
            setStatus(s);
            setError(undefined);
            setUpdatedAt(Date.now());
            return s;
          },
          (e: unknown) => {
            setError(message(e));
            return undefined;
          },
        )
        .finally(() => {
          running.current = undefined;
        });
      running.current = mine;
      return mine;
    };
    if (!running.current) return next.current ?? start();
    next.current ??= running.current.then(start);
    return next.current;
  }, []);

  useEffect(() => {
    if (!enabled) return;
    let timer: ReturnType<typeof setTimeout>;
    let latest = 0; // only the newest loop goes on
    const loop = async () => {
      const mine = ++latest;
      clearTimeout(timer);
      const begin = Date.now();
      await refresh();
      const pause = Math.max(document.hasFocus() ? FOCUSED : BACKGROUND, PAUSE * (Date.now() - begin));
      if (mine === latest) timer = setTimeout(() => void loop(), pause);
    };
    const now = () => void loop();
    void loop();
    window.addEventListener('focus', now);
    return () => {
      latest++;
      clearTimeout(timer);
      window.removeEventListener('focus', now);
    };
  }, [enabled, refresh]);

  return { status, error, updatedAt, refresh };
}
