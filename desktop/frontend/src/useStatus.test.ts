import { act, renderHook } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';

import { api, overview } from './fake';
import { useStatus } from './useStatus';

vi.mock('./api', async () => (await import('./fake')).api);
afterEach(() => vi.useRealTimers());

test('focusing the window during a refresh does not add a second loop', async () => {
  vi.useFakeTimers();
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
  api.getStatus.mockImplementation(() => new Promise((resolve) => setTimeout(() => resolve(overview()), 100)));
  renderHook(() => useStatus(true));
  for (let i = 0; i < 5; i++) act(() => void window.dispatchEvent(new Event('focus')));
  await act(() => vi.advanceTimersByTimeAsync(1_000));
  api.getStatus.mockClear();
  await act(() => vi.advanceTimersByTimeAsync(31_000)); // every 3.1 seconds
  expect(api.getStatus.mock.calls.length).toBeGreaterThanOrEqual(9);
  expect(api.getStatus.mock.calls.length).toBeLessThanOrEqual(10);
});
