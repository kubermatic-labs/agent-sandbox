import { act, renderHook } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';

import { api, overview } from './fake';
import { useStatuses } from './useStatus';

vi.mock('./api', async () => (await import('./fake')).api);
afterEach(() => vi.useRealTimers());

test('focusing the window during a refresh does not add a second loop', async () => {
  vi.useFakeTimers();
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
  api.getStatus.mockImplementation(() => new Promise((resolve) => setTimeout(() => resolve(overview()), 100)));
  renderHook(() => useStatuses([api.LOCAL]));
  for (let i = 0; i < 5; i++) act(() => void window.dispatchEvent(new Event('focus')));
  await act(() => vi.advanceTimersByTimeAsync(1_000));
  api.getStatus.mockClear();
  await act(() => vi.advanceTimersByTimeAsync(31_000)); // every 3.1 seconds
  expect(api.getStatus.mock.calls.length).toBeGreaterThanOrEqual(9);
  expect(api.getStatus.mock.calls.length).toBeLessThanOrEqual(10);
});

test('slow refreshes run less often', async () => {
  vi.useFakeTimers();
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
  api.getStatus.mockImplementation(() => new Promise((resolve) => setTimeout(() => resolve(overview()), 2_000)));
  api.getStatus.mockClear();
  renderHook(() => useStatuses([api.LOCAL]));
  await act(() => vi.advanceTimersByTimeAsync(7_900)); // 2 seconds, then 6 of pause
  expect(api.getStatus).toHaveBeenCalledTimes(1);
  await act(() => vi.advanceTimersByTimeAsync(200));
  expect(api.getStatus).toHaveBeenCalledTimes(2);
});

test('a failing remote host is asked less and less often, and a slow one delays nobody', async () => {
  vi.useFakeTimers();
  vi.spyOn(document, 'hasFocus').mockReturnValue(true);
  let remoteWorks = true;
  api.getStatus.mockImplementation((host) => {
    if (host === 'ssh:slow#0') return new Promise(() => {});
    if (host === 'ssh:box#0' && !remoteWorks) return Promise.reject(new Error('gone', { cause: { kind: 'disconnected' } }));
    return Promise.resolve(overview());
  });
  const calls = (host: string) => api.getStatus.mock.calls.filter((c) => c[0] === host).length;
  const { result, rerender } = renderHook(({ hosts }) => useStatuses(hosts), { initialProps: { hosts: ['local', 'ssh:box#0', 'ssh:slow#0'] } });
  await act(() => vi.advanceTimersByTimeAsync(100));
  expect(result.current.states['ssh:box#0']!.status).toBeDefined();
  remoteWorks = false;
  api.getStatus.mockClear();
  // It fails after 3 seconds, then again after 5, 10, 20, 40, 60 and 60.
  await act(() => vi.advanceTimersByTimeAsync(3_000));
  for (const [seconds, total] of [[5, 2], [10, 3], [20, 4], [40, 5], [60, 6], [60, 7]] as const) {
    await act(() => vi.advanceTimersByTimeAsync((seconds - 1) * 1_000));
    expect(calls('ssh:box#0')).toBe(total - 1);
    await act(() => vi.advanceTimersByTimeAsync(1_000));
    expect(calls('ssh:box#0')).toBe(total);
  }
  expect(calls('local')).toBeGreaterThanOrEqual(65);
  const box = result.current.states['ssh:box#0']!;
  expect(box).toMatchObject({ error: 'gone', kind: 'disconnected' });
  expect(box.status).toBeDefined(); // the last data stays

  remoteWorks = true;
  act(() => result.current.retry('ssh:box#0'));
  await act(() => vi.advanceTimersByTimeAsync(3_100));
  expect(result.current.states['ssh:box#0']!.error).toBeUndefined();
  expect(calls('ssh:box#0')).toBe(9);

  rerender({ hosts: ['local'] });
  await act(() => vi.advanceTimersByTimeAsync(10_000));
  expect(calls('ssh:box#0')).toBe(9);
  expect(Object.keys(result.current.states)).toEqual(['local']);
});
