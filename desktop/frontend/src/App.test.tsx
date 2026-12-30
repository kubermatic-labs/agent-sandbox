import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, expect, test, vi } from 'vitest';

import { expectAccessible } from './a11y';
import type { PrunePlan, PruneOptions, Task } from './api';
import { App } from './App';
import { api, HOSTILE, HOSTILE_SHOWN, overview } from './fake';
import type { Result } from './useTasks';

vi.mock('./api', async () => (await import('./fake')).api);

// The terminal needs a real browser; tests start and end its command here.
const terminals = vi.hoisted(() => [] as { task: Task; onStarted: (id: string) => void; onEnded: (r: Result) => void }[]);
vi.mock('./Terminal', async () => {
  const { useEffect } = await import('react');
  return {
    Terminal: (props: (typeof terminals)[number]) => {
      useEffect(() => {
        terminals.push(props);
        props.onStarted(`t${terminals.length}`);
      }, []); // eslint-disable-line react-hooks/exhaustive-deps
      return null;
    },
  };
});

const user = userEvent.setup();
const button = (name: string | RegExp) => screen.findByRole('button', { name });
const click = async (name: string | RegExp) => user.click(await button(name));
const region = async (name: string) => within(await screen.findByRole('region', { name: new RegExp(`^${name}`) }));

beforeEach(() => {
  vi.clearAllMocks();
  api.getStatus.mockImplementation(async () => overview());
  terminals.length = 0;
});

async function start() {
  render(<App />);
  await screen.findByRole('heading', { name: 'Sandboxes' });
  await region('shop');
}

async function openSession() {
  await start();
  await user.click((await region('shop')).getByRole('button', { name: 'New session' }));
  await click('Open session');
  await screen.findByRole('heading', { name: 'shop · default' });
}

test('groups sandboxes by project and shows state, staleness and findings', async () => {
  await start();
  const blog = await region('blog');
  expect(blog.getByText('Running')).toBeVisible();
  expect(blog.getByText('Stale')).toBeVisible();
  expect(blog.getByText('1 finding')).toBeVisible();
  expect(blog.getByText(/planted <file>/)).toBeVisible();
  expect((await region('shop')).getByText('Failed (3)')).toBeVisible();
  await expectAccessible();
});

test('stops a sandbox only after confirmation, and shows why it failed', async () => {
  await start();
  await user.click((await region('blog')).getByRole('button', { name: 'Stop' }));
  expect(api.stopSandbox).not.toHaveBeenCalled();
  api.stopSandbox.mockRejectedValueOnce('podman is not running');
  await click('Stop sandbox');
  expect(api.stopSandbox).toHaveBeenCalledWith('local', '/src/blog', 'default');
  expect(await screen.findByText('podman is not running')).toBeInTheDocument();
});

test('keeps old data when a refresh fails', async () => {
  await start();
  api.getStatus.mockRejectedValue('timeout');
  act(() => void window.dispatchEvent(new Event('focus')));
  expect(await screen.findByText(/Last updated .* ago\. timeout/)).toBeVisible();
  expect(screen.getByText('/src/blog')).toBeVisible();
});

test('shows hostile text as text', async () => {
  const all = overview();
  const root = `/src/${HOSTILE}`;
  all.projects = [{ root, missing: false, opened: false }];
  all.sandboxes = [{ ...all.sandboxes[0]!, projectRoot: root, name: HOSTILE, gitMode: HOSTILE }];
  all.findings = [{ projectId: 'x', projectRoot: root, path: HOSTILE, reason: HOSTILE }];
  api.getStatus.mockImplementation(async () => all);
  api.worktrees.mockResolvedValueOnce([{ name: HOSTILE, branch: HOSTILE, path: HOSTILE, ahead: null, dirty: null, running: null }]);
  render(<App />);
  expect((await screen.findAllByText(HOSTILE_SHOWN, { exact: false })).length).toBeGreaterThan(3);
  expect(document.querySelector('img')).toBeNull();
  await click('Details');
  await screen.findByRole('table', { name: 'Worktrees' });
  expect(document.querySelector('img')).toBeNull();
  expect(document.body.textContent).not.toMatch(/[\u202e\u001b]/);
});

test('a deleted project offers no commands', async () => {
  const all = overview();
  all.projects[0]!.missing = true;
  api.getStatus.mockImplementation(async () => all);
  await start();
  const blog = await region('blog');
  expect(blog.getByText('Folder deleted')).toBeVisible();
  expect(blog.queryByRole('button', { name: /session|Stop/ })).toBeNull();
  await user.click(blog.getByRole('button', { name: 'Details' }));
  expect(await screen.findByText(/only cleaning up/)).toBeVisible();
  expect(api.trustState).not.toHaveBeenCalled();
  expect(api.worktrees).not.toHaveBeenCalled();
});

test('opens a picked project and forgets one', async () => {
  const all = overview();
  all.projects.push({ root: '/src/new', missing: false, opened: true });
  api.getStatus.mockImplementation(async () => all);
  await start();
  await user.click((await region('new')).getByRole('button', { name: 'Remove from list' }));
  expect(api.forgetProject).toHaveBeenCalledWith('local', '/src/new');
  api.pickProject.mockResolvedValueOnce('/src/new');
  await click('Open project');
  expect(await screen.findByRole('heading', { name: 'new' })).toBeVisible();
});

test('shows a project and reviews its configuration in a terminal', async () => {
  api.trustState.mockResolvedValueOnce('untrusted');
  await start();
  await user.click((await region('shop')).getByRole('button', { name: 'Details' }));
  expect(await screen.findByText('Not approved')).toBeVisible();
  expect(await screen.findByText('asb/dev')).toBeVisible();
  expect(screen.getByText('Unknown changes')).toBeVisible();
  await expectAccessible();
  await click('Review in terminal');
  expect(await screen.findByRole('heading', { name: 'Review shop' })).toBeVisible();
  expect(terminals[0]!.task).toEqual({ kind: 'trust', root: '/src/shop' });
  act(() => terminals[0]!.onEnded({ code: 0 }));
  await click('Close');
  expect(await screen.findByText('Approved')).toBeVisible();
});

/** A call as Wails makes it: it can be cancelled, and then fails with a CancelError. */
function cancellable(): Promise<void> & { cancel: () => void } {
  let fail!: (e: Error) => void;
  const p = new Promise<void>((_, reject) => (fail = reject));
  return Object.assign(p, { cancel: vi.fn(() => fail(Object.assign(new Error('Promise cancelled.'), { name: 'CancelError' }))) });
}

test('stopping a sandbox can be cancelled', async () => {
  await start();
  const call = cancellable();
  api.stopSandbox.mockReturnValueOnce(call);
  await user.click((await region('blog')).getByRole('button', { name: 'Stop' }));
  expect(screen.queryByRole('button', { name: 'Cancel now' })).toBeNull();
  await click('Stop sandbox');
  await expectAccessible();
  await click('Cancel now');
  expect(call.cancel).toHaveBeenCalled();
  expect(await screen.findByText(/You cancelled it/)).toBeVisible();
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
});

test('removing a worktree with changes needs its name', async () => {
  await start();
  await user.click((await region('shop')).getByRole('button', { name: 'Details' }));
  const row = (await screen.findByText('asb/dev')).closest('tr')!;
  await user.click(within(row).getByRole('button', { name: 'Remove' }));
  const dialog = within(await screen.findByRole('alertdialog'));
  expect(dialog.getByText(/uncommitted changes are lost.*Its sandbox is stopped/)).toBeInTheDocument();
  const call = cancellable();
  api.removeWorktree.mockReturnValueOnce(call);
  expect(dialog.getByRole('button', { name: 'Remove worktree' })).toBeDisabled();
  await user.type(dialog.getByRole('textbox'), 'dev');
  await user.click(dialog.getByRole('button', { name: 'Remove worktree' }));
  expect(api.removeWorktree).toHaveBeenCalledWith('local', '/src/shop', 'dev', true, false);
  await click('Cancel now');
  expect(call.cancel).toHaveBeenCalled();
  expect(await screen.findByText(/You cancelled it/)).toBeVisible();
});

test('a running worktree counts as changed, since its agent may have written since it was listed', async () => {
  api.worktrees.mockResolvedValueOnce([{ name: 'busy', branch: 'asb/busy', ahead: null, dirty: false, running: true, path: '/w/busy' }]);
  await start();
  await user.click((await region('shop')).getByRole('button', { name: 'Details' }));
  const row = (await screen.findByText('asb/busy')).closest('tr')!;
  await user.click(within(row).getByRole('button', { name: 'Remove' }));
  const dialog = within(await screen.findByRole('alertdialog'));
  expect(dialog.getByText(/uncommitted changes are lost/)).toBeInTheDocument();
  expect(dialog.getByText(/any commits that are only on it/)).toBeInTheDocument();
  expect(dialog.getByRole('button', { name: 'Remove worktree' })).toBeDisabled();
});

test('a choice in the tray menu asks first', async () => {
  await start();
  const choose = (action: 'open' | 'stop', name = 'default') => act(() => api.onTray.mock.lastCall![0]({ action, host: 'local', root: '/src/blog', name }));
  choose('stop', 'gone meanwhile');
  expect(screen.queryByRole('alertdialog')).toBeNull();
  choose('stop');
  await click('Stop sandbox');
  expect(api.stopSandbox).toHaveBeenCalledWith('local', '/src/blog', 'default');
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
  choose('open');
  await click('Open session');
  await waitFor(() => expect(terminals[0]!.task).toMatchObject({ kind: 'session', root: '/src/blog', name: 'default' }));
});

test('shows a log as text, and an error', async () => {
  await start();
  api.logs.mockResolvedValueOnce(`rules loaded\ndenied ${HOSTILE}\n`);
  await user.click((await region('blog')).getByRole('button', { name: 'Logs' }));
  expect(await screen.findByText(/rules loaded/)).toHaveTextContent(`denied ${HOSTILE_SHOWN}`);
  expect(api.logs).toHaveBeenCalledWith('local', '/src/blog', 'default');
  await expectAccessible();
  api.logs.mockRejectedValueOnce('no sandbox default');
  await click('Refresh');
  expect(await screen.findByText('no sandbox default')).toBeVisible();
  expect(screen.getByText(/rules loaded/)).toBeVisible();
  await user.click(screen.getAllByRole('button', { name: 'Sandboxes' }).at(-1)!);
  expect(await region('blog')).toBeTruthy();
});

test('a session has a valid name and git mode', async () => {
  await start();
  await user.click((await region('shop')).getByRole('button', { name: 'New session' }));
  const name = await screen.findByRole('textbox', { name: 'Sandbox' });
  await expectAccessible();
  await user.clear(name);
  await user.type(name, '--strict');
  expect(await button('Open session')).toBeDisabled();
  await user.clear(name);
  await user.type(name, 'dev');
  await click('Open session');
  await waitFor(() => expect(terminals[0]!.task).toEqual({ kind: 'session', root: '/src/shop', name: 'dev', git: '', agent: '', profile: '' }));
});

test('a session joining a sandbox keeps its git mode', async () => {
  const all = overview();
  all.sandboxes[0]!.gitMode = 'worktree';
  api.getStatus.mockImplementation(async () => all);
  await start();
  await user.click((await region('blog')).getByRole('button', { name: 'Open session' }));
  expect(await screen.findByRole('textbox', { name: 'Sandbox' })).toBeDisabled();
  await click('Open session');
  await waitFor(() => expect(terminals[0]!.task).toMatchObject({ root: '/src/blog', name: 'default', git: 'worktree' }));
});

test('ends a session after confirmation, then restarts and closes its tab', async () => {
  await openSession();
  await click('End session');
  expect(api.closeTask).not.toHaveBeenCalled();
  await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'End session' }));
  expect(api.closeTask).toHaveBeenCalledWith('t1');
  expect(await screen.findByText('Ending')).toBeVisible();
  act(() => terminals[0]!.onEnded({ code: 143 }));
  expect(await screen.findByText('Ended (143)')).toBeVisible();
  await click('Restart');
  await waitFor(() => expect(terminals).toHaveLength(2));
  expect(terminals[1]!.task).toEqual(terminals[0]!.task);
  act(() => terminals[1]!.onEnded({ error: 'no podman' }));
  expect(await screen.findByText('no podman')).toBeVisible();
  await click('Close');
  expect(await screen.findByRole('heading', { name: 'Sandboxes' })).toBeVisible();
});

test('shows what a session left behind, outside its terminal', async () => {
  await openSession();
  expect(screen.queryByText(/New findings/)).toBeNull();
  const after = overview();
  after.findings.push({ projectId: 'shop-11111111', projectRoot: '/src/shop', path: '/src/shop/.vscode', reason: 'runs on open' });
  api.getStatus.mockImplementation(async () => after);
  act(() => terminals[0]!.onEnded({ code: 0 }));
  expect(await screen.findByText(/New findings/)).toBeVisible();
  expect(screen.getByText('/src/shop/.vscode: runs on open')).toBeVisible();
  // The golden's sandbox still counts a process.
  expect(screen.getByText(/shop is still busy/)).toBeVisible();
  await click('Dismiss');
  expect(screen.queryByText(/New findings/)).toBeNull();
  await click('Stop sandbox');
  await waitFor(() => expect(screen.queryByText(/still busy/)).toBeNull());
  expect(api.stopSandbox).toHaveBeenCalledWith('local', '/src/shop', 'default');
});

test('judges an ended session by a status read after it ended', async () => {
  await openSession();
  // A poll is under way when the session ends, and still counts its processes.
  let answer!: (o: ReturnType<typeof overview>) => void;
  api.getStatus.mockImplementationOnce(() => new Promise((resolve) => (answer = resolve)));
  const after = overview();
  after.sandboxes.forEach((s) => (s.sessions = 0));
  api.getStatus.mockImplementation(async () => after);
  act(() => void window.dispatchEvent(new Event('focus')));
  const calls = api.getStatus.mock.calls.length;
  act(() => terminals[0]!.onEnded({ code: 0 }));
  await act(async () => answer(overview()));
  await waitFor(() => expect(api.getStatus.mock.calls.length).toBeGreaterThan(calls));
  expect(await screen.findByText('Finished')).toBeVisible();
  expect(screen.queryByText(/still busy/)).toBeNull();
});

test('lists credentials without values, logs in in a terminal and logs out', async () => {
  await start();
  expect(api.profiles).not.toHaveBeenCalled(); // it may ask to unlock the keychain
  await click('Credentials');
  expect(await screen.findByText('A_KEY, B_TOKEN')).toBeVisible();
  await expectAccessible();

  await click('Log in');
  await user.type(await screen.findByRole('textbox', { name: 'Name' }), 'team');
  await expectAccessible();
  await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Continue in terminal' }));
  await waitFor(() => expect(terminals[0]!.task).toEqual({ kind: 'login', root: '', profile: 'team', preset: '' }));
  api.profiles.mockResolvedValue([{ name: 'team', variables: [], invalid: true }]);
  act(() => terminals[0]!.onEnded({ code: 0 }));
  await click('Close');
  expect(await screen.findByText('Unreadable')).toBeVisible();

  await click('Log out');
  expect(api.logout).not.toHaveBeenCalled();
  api.logout.mockRejectedValueOnce('the keychain is locked');
  await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Log out' }));
  expect(api.logout).toHaveBeenCalledWith('local', 'team');
  expect(await screen.findByText('the keychain is locked')).toBeInTheDocument();
});

test('removes only what it listed, after the project name is typed', async () => {
  const plan = await api.planPrune('local', {} as PruneOptions);
  plan.remove.forEach((i) => (i.projectRoot = '/src/shop'));
  api.planPrune.mockResolvedValueOnce(plan);
  await start();
  await user.click((await region('shop')).getByRole('button', { name: 'Details' }));
  await click('Clean up');
  await user.click(await screen.findByRole('checkbox', { name: /Images/ }));
  await expectAccessible();
  await click('Show what would be removed');
  const options = { scope: 'project', root: '/src/shop', containers: true, volumes: true, images: false, state: true, base: false, force: false };
  expect(api.planPrune).toHaveBeenLastCalledWith('local', options);
  expect(await screen.findByText('Agent history')).toBeVisible();
  expect(screen.getByText(/worktrees are never pruned/)).toBeVisible();
  await expectAccessible();

  await click('Remove');
  const dialog = within(await screen.findByRole('alertdialog'));
  expect(dialog.getByText(/settings, sessions and history of 1 project/)).toBeInTheDocument();
  expect(dialog.getByRole('button', { name: 'Remove' })).toBeDisabled();
  await user.type(dialog.getByRole('textbox'), 'shop');
  // Something else became removable meanwhile: the CLI refuses, and the new list is shown.
  api.prune.mockRejectedValueOnce('nothing removed: what would be removed has changed');
  api.planPrune.mockResolvedValueOnce({ planId: 'NEW', remove: [{ ...plan.remove[0]!, name: 'other', stop: true }], keep: [], unknownProjects: ['old-1'] });
  await user.click(dialog.getByRole('button', { name: 'Remove' }));
  expect(api.prune).toHaveBeenCalledWith('local', options, 'PLAN-ID');
  expect(await screen.findByText(/has changed/)).toBeInTheDocument();
  expect(await screen.findByText('other')).toBeInTheDocument();
  expect(screen.getByText(/old-1 was never recorded/)).toBeInTheDocument();

  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());
  await click('Remove');
  expect(await screen.findByText(/1 running sandbox is stopped/)).toBeInTheDocument();
  api.planPrune.mockResolvedValueOnce({ planId: 'NONE', remove: [], keep: [], unknownProjects: [] });
  await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }));
  expect(api.prune).toHaveBeenLastCalledWith('local', options, 'NEW');
  expect(await screen.findByText('Removed 1 item.')).toBeInTheDocument();
});

test('a list for other options is dropped', async () => {
  await start();
  await click('Cleanup');
  let finish = (_: PrunePlan) => {};
  api.planPrune.mockReturnValueOnce(new Promise((resolve) => (finish = resolve)));
  await click('Show what would be removed');
  await user.click(await screen.findByRole('checkbox', { name: /Volumes/ }));
  await act(async () => finish(await api.planPrune('local', {} as PruneOptions)));
  expect(screen.queryByText('Agent history')).toBeNull();
  expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull();
});

test('quitting ends the sessions first, and can be forced', async () => {
  await openSession();
  act(() => api.onQuit.mock.calls.at(-1)![0]());
  await click('End all and quit');
  expect(api.closeTask).toHaveBeenCalledWith('t1');
  expect(await screen.findByText(/0 of 1 ended/)).toBeInTheDocument();
  await click('Quit without waiting');
  expect(api.quit).toHaveBeenLastCalledWith(true);
  act(() => terminals[0]!.onEnded({ code: 143 }));
  await waitFor(() => expect(api.quit).toHaveBeenLastCalledWith(false));
});

test('says why the app is not ready, and tries again', async () => {
  api.connect.mockRejectedValueOnce('your login shell sets no PATH');
  render(<App />);
  expect(await screen.findByText('your login shell sets no PATH')).toBeVisible();
  await click(/retry|try again/i);
  expect(await screen.findByRole('heading', { name: 'Sandboxes' })).toBeVisible();
});

test('guides through the setup without running anything by itself', async () => {
  const info = await api.connect();
  api.connect.mockResolvedValueOnce({ ...info, platform: 'darwin', problem: 'agent-sandbox was not found in your PATH' });
  api.setupChecks.mockResolvedValueOnce([
    { id: 'runtime', state: 'failed', detail: 'container is not installed.', fix: 'brew install container' },
    { id: 'service', state: 'failed', detail: 'The container service is not running.', fix: '' },
    { id: 'sandboxes', state: 'unknown', detail: 'Not checked', fix: '' },
  ]);
  render(<App />);
  expect(await screen.findByText('agent-sandbox was not found in your PATH')).toBeVisible();
  expect(screen.getByText('brew install container')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Continue anyway' })).toBeNull(); // without the CLI, only remote hosts work
  expect(terminals).toHaveLength(0);
  await expectAccessible();
  await click(/download page/);
  expect(api.openContainerReleases).toHaveBeenCalled();
  await click('Start the service');
  await waitFor(() => expect(terminals[0]!.task.kind).toBe('service'));
  act(() => terminals[0]!.onEnded({ code: 0 })); // checks again, and all is well
  expect(await screen.findByRole('heading', { name: 'Sandboxes' })).toBeVisible();
});

test('can quit from the setup page while the service starts', async () => {
  api.setupChecks.mockResolvedValueOnce([{ id: 'service', state: 'failed', detail: 'not running', fix: '' }]);
  render(<App />);
  await click('Start the service');
  await waitFor(() => expect(terminals).toHaveLength(1));
  act(() => api.onQuit.mock.calls.at(-1)![0]());
  expect(api.quit).not.toHaveBeenCalled();
  await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Quit' }));
  expect(api.quit).toHaveBeenCalledWith(false);
});

test('continues without a runtime if the user wants to', async () => {
  api.setupChecks.mockResolvedValueOnce([{ id: 'runtime', state: 'failed', detail: 'podman 4.9 is too old', fix: '' }]);
  api.getStatus.mockRejectedValue('podman 4.9 is too old');
  render(<App />);
  await click('Continue anyway');
  expect(await screen.findByText('The sandboxes could not be listed')).toBeVisible();
  await click('Check the setup');
  expect(await screen.findByRole('heading', { name: 'Diagnostics' })).toBeVisible();
});

test('saves settings, and connects again for another CLI', async () => {
  const info = await api.connect();
  api.connect.mockResolvedValueOnce({ ...info, settings: { ...info.settings, theme: 'dark' }, cli: { ...info.cli, others: ['/home/j/go/bin/agent-sandbox'] } });
  await start();
  await waitFor(() => expect(document.documentElement).toHaveClass('dark'));
  await click('Settings');
  expect(await screen.findByText('podman 5.7.0')).toBeVisible();
  expect(screen.getByText(/go\/bin\/agent-sandbox/)).toBeVisible();
  await expectAccessible();

  const path = screen.getByRole('textbox', { name: /Path of the/ });
  await user.type(path, '/opt/agent-sandbox');
  api.saveSettings.mockRejectedValueOnce('not a program');
  await click('Use this path');
  expect(await screen.findByText('not a program')).toBeVisible();
  const before = api.connect.mock.calls.length;
  await click('Use this path');
  expect(api.saveSettings).toHaveBeenLastCalledWith({ ...info.settings, theme: 'dark', cliPath: '/opt/agent-sandbox' });
  await waitFor(() => expect(api.connect.mock.calls.length).toBe(before + 1));

  await user.click(await screen.findByRole('checkbox', { name: /system tray/ }));
  expect(api.saveSettings).toHaveBeenLastCalledWith(expect.objectContaining({ tray: false }));
  await user.click(await screen.findByRole('combobox', { name: /Theme/ }));
  await user.click(await screen.findByRole('option', { name: 'Light' }));
  await waitFor(() => expect(api.saveSettings).toHaveBeenLastCalledWith(expect.objectContaining({ theme: 'light' })));
  await waitFor(() => expect(document.documentElement).not.toHaveClass('dark'));
});
