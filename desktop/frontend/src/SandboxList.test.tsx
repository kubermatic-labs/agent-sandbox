import { readFileSync } from 'node:fs';

import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, expect, test, vi } from 'vitest';

import type { Status } from './api';
import { SandboxList } from './SandboxList';

const stopSandbox = vi.hoisted(() => vi.fn());
vi.mock('./api', () => ({ stopSandbox, message: String }));

// The CLI's own example, so a breaking change fails here too.
const status = JSON.parse(readFileSync('../../internal/app/testdata/status-all.golden', 'utf8')) as Status;

const props = { refresh: vi.fn(async () => {}), onOpen: vi.fn(), onPick: vi.fn() };
beforeEach(() => vi.clearAllMocks());

const row = (text: string) => screen.getByText(text).closest('tr')!;

test('shows the CLI\'s sandboxes', () => {
  render(<SandboxList {...props} status={status} />);
  expect(within(row('/src/blog')).getByText('Running')).toBeVisible();
  expect(within(row('/src/blog')).getByText('Stale')).toBeVisible();
  expect(screen.getByText('Failed (3)')).toBeVisible();
  expect(screen.getByText(/planted <file>/, { selector: 'li:first-child' })).toBeVisible();
});

test('stops a sandbox only after confirmation', async () => {
  render(<SandboxList {...props} status={status} />);
  await userEvent.click(within(row('/src/blog')).getByRole('button', { name: 'Stop' }));
  expect(stopSandbox).not.toHaveBeenCalled();
  await userEvent.click(await screen.findByRole('button', { name: 'Stop sandbox' }));
  await waitFor(() => expect(stopSandbox).toHaveBeenCalledWith('/src/blog', 'default'));
  expect(props.refresh).toHaveBeenCalled();
});

test('shows why stopping failed', async () => {
  stopSandbox.mockRejectedValue('podman is not running');
  render(<SandboxList {...props} status={status} />);
  await userEvent.click(within(row('/src/blog')).getByRole('button', { name: 'Stop' }));
  await userEvent.click(await screen.findByRole('button', { name: 'Stop sandbox' }));
  expect(await screen.findByText('podman is not running')).toBeInTheDocument();
});

test('keeps old data when a refresh fails', () => {
  render(<SandboxList {...props} status={status} error="timeout" updatedAt={Date.now() - 5 * 60_000} />);
  expect(screen.getByText(/Last updated 5 min ago/)).toBeVisible();
  expect(screen.getByText('/src/blog')).toBeVisible();
});

test('shows hostile text as text', () => {
  const root = '/src/<img src=x onerror=alert(1)>\u202egnp.exe\u001b[2J';
  render(<SandboxList {...props} status={{ findings: [], sandboxes: [{ ...status.sandboxes[0]!, projectRoot: root }] }} />);
  expect(document.querySelector('td img')).toBeNull();
  expect(screen.getAllByText(/<img src=x onerror=alert\(1\)>\\u\{202e\}gnp\.exe\\u\{1b\}\[2J/).length).toBeGreaterThan(0);
});
