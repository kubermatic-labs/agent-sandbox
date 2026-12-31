import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, expect, test, vi } from 'vitest';

import { expectAccessible } from './a11y';
import type { ErrorKind, Host, Overview, RemoteSession, Task } from './api';
import { App } from './App';
import { api, HOSTILE, HOSTILE_SHOWN, overview } from './fake';
import type { Result } from './useTasks';

vi.mock('./api', async () => (await import('./fake')).api);

const terminals = vi.hoisted(() => [] as { host: string; task: Task; onStarted: (id: string) => void; onEnded: (r: Result) => void }[]);
vi.mock('./Terminal', async () => {
  const { useEffect, useRef } = await import('react');
  return {
    Terminal: (props: (typeof terminals)[number]) => {
      const mine = useRef<(typeof terminals)[number]>(undefined);
      if (mine.current) Object.assign(mine.current, props); // the real one uses the latest handlers, too
      useEffect(() => {
        mine.current = { ...props };
        terminals.push(mine.current);
        props.onStarted(`t${terminals.length}`);
      }, []); // eslint-disable-line react-hooks/exhaustive-deps
      return null;
    },
  };
});

const user = userEvent.setup();
const button = (name: string | RegExp) => screen.findByRole('button', { name });
const click = async (name: string | RegExp) => user.click(await button(name));
const region = async (name: string) => within(await screen.findByRole('region', { name }));
const dialog = async (role = 'dialog') => within(await screen.findByRole(role));
const nav = () => within(screen.getByRole('navigation', { name: 'Main' }));

const BOX = 'ssh:box#0';
const box: Host = { id: BOX, name: 'box', port: 0, keyFile: '', recent: ['/srv/old app'] };
const fails = (kind: ErrorKind, text = 'box cannot be reached') => new Error(text, { cause: { kind } });
const session = (change: Partial<RemoteSession> = {}): RemoteSession => ({
  id: 'abcdef0123456789', root: '/srv/app', name: 'default', args: ['run', '--name', 'default', '--', 'claude'],
  startedAt: '2026-12-30T10:00:00Z', attached: false, exitCode: null, ...change,
});

/** What box says about itself, or why it cannot. */
let remote: Overview | Error;
const sandbox = () => ({ ...overview().sandboxes[0]!, projectRoot: '/srv/app', name: 'default', state: 'running', sessions: 1 });

beforeEach(() => {
  vi.clearAllMocks();
  terminals.length = 0;
  api.hosts.mockResolvedValue([box]);
  remote = { projects: [{ root: '/srv/app', missing: false, opened: true }], sandboxes: [sandbox()], findings: [], sessions: [] };
  api.getStatus.mockImplementation(async (host) => {
    if (host !== BOX) return overview();
    if (remote instanceof Error) throw remote;
    return remote;
  });
});

async function start() {
  render(<App />);
  return region('Host box');
}

const poll = () => act(() => void window.dispatchEvent(new Event('focus')));

test('groups sandboxes by host, and every action names its host', async () => {
  const group = await start();
  expect(await group.findByText('Connected')).toBeVisible();
  expect(await screen.findByRole('region', { name: 'Host This computer' })).toBeVisible();
  await expectAccessible();
  await user.click(group.getByRole('button', { name: 'Stop' }));
  const ask = await dialog('alertdialog');
  expect(ask.getByText('Stop sandbox default of app on box?')).toBeInTheDocument();
  await user.click(ask.getByRole('button', { name: 'Stop sandbox' }));
  expect(api.stopSandbox).toHaveBeenCalledWith(BOX, '/srv/app', 'default');
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull());

  await user.click(group.getByRole('button', { name: 'Logs' }));
  await waitFor(() => expect(api.logs).toHaveBeenCalledWith(BOX, '/srv/app', 'default'));
  await user.click(nav().getByRole('button', { name: 'Sandboxes' }));
  await user.click((await region('Host box')).getByRole('button', { name: 'Details' }));
  expect(await screen.findByText('/srv/app on box')).toBeVisible();
  await waitFor(() => expect(api.trustState).toHaveBeenCalledWith(BOX, '/srv/app'));
  expect(api.worktrees).toHaveBeenCalledWith(BOX, '/srv/app');
  await expectAccessible();
  await click('Clean up');
  await click('Show what would be removed');
  await waitFor(() => expect(api.planPrune).toHaveBeenCalledWith(BOX, expect.objectContaining({ root: '/srv/app' })));
});

test('an unreachable host keeps its data without actions, and the local one goes on', async () => {
  const group = await start();
  await group.findByText('Connected');
  remote = fails('disconnected');
  poll();
  expect(await group.findByText('Not reachable')).toBeVisible();
  expect(group.getByText(/Last updated .* ago\. box cannot be reached/)).toBeVisible();
  for (const name of ['New session', 'Stop', 'Logs', 'Open session']) expect(group.getByRole('button', { name })).toBeDisabled();
  expect((await region('Host This computer')).getAllByRole('button', { name: 'New session' })[0]).toBeEnabled();
  await expectAccessible();

  await user.click(group.getByRole('button', { name: 'Details' }));
  expect(await button('New session')).toBeDisabled();
});

test('connects in the background, and in a terminal if ssh has to ask', async () => {
  remote = fails('login', 'Permission denied');
  const group = await start();
  expect(await group.findByText('Login needed')).toBeVisible();
  api.connectHost.mockRejectedValueOnce(fails('login'));
  await user.click(group.getByRole('button', { name: 'Connect' }));
  await waitFor(() => expect(terminals[0]).toMatchObject({ host: BOX, task: { kind: 'connect', root: '' } }));
  expect(screen.getByRole('heading', { name: 'Connect to box' })).toBeVisible();
  await expectAccessible();
  act(() => terminals[0]!.onEnded({ code: 255 }));
  expect(await screen.findByText('Ended (255)')).toBeVisible();
  await click('Try again');
  await waitFor(() => expect(terminals).toHaveLength(2));
  remote = { ...overview(), sandboxes: [], projects: [], findings: [] };
  act(() => terminals[1]!.onEnded({ code: 0 }));
  expect(await screen.findByText('Connected')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Connect to box' })).toBeNull(); // its tab is gone
});

test('adds a host, connects where ssh can ask, and removes it again', async () => {
  api.hosts.mockResolvedValue([]);
  render(<App />);
  await screen.findByRole('heading', { name: 'Sandboxes' });
  await user.click(nav().getByRole('button', { name: 'Hosts' }));
  expect(await screen.findByText('No remote hosts yet')).toBeVisible();
  await user.click(screen.getAllByRole('button', { name: 'Add host' })[0]!);
  const form = await dialog();
  await expectAccessible();
  const add = form.getByRole('button', { name: 'Add and connect' });
  expect(add).toBeDisabled();
  await user.type(form.getByRole('textbox', { name: /^Host/ }), 'box');
  await user.type(form.getByRole('textbox', { name: /Port/ }), '70000');
  expect(add).toBeDisabled();
  await user.clear(form.getByRole('textbox', { name: /Port/ }));
  await user.type(form.getByRole('textbox', { name: /Port/ }), '2222');
  api.addHost.mockRejectedValueOnce(new Error('this host is in the list already'));
  await user.click(add);
  expect(await form.findByText('this host is in the list already')).toBeInTheDocument();
  expect(terminals).toHaveLength(0);
  remote = fails('disconnected');
  api.addHost.mockResolvedValueOnce(BOX);
  api.hosts.mockResolvedValue([box]);
  await user.click(add);
  expect(api.addHost).toHaveBeenLastCalledWith({ name: 'box', port: 2222, keyFile: '' });
  await waitFor(() => expect(terminals[0]).toMatchObject({ host: BOX, task: { kind: 'connect' } }));
  expect(screen.queryByRole('dialog')).toBeNull();

  await user.click(nav().getByRole('button', { name: 'Hosts' }));
  await expectAccessible();
  await click('Remove');
  expect(api.removeHost).not.toHaveBeenCalled();
  api.hosts.mockResolvedValue([]);
  await click('Remove host');
  expect(api.removeHost).toHaveBeenCalledWith(BOX);
  expect(await screen.findByText('No remote hosts yet')).toBeVisible();
  expect(api.closeTask).toHaveBeenCalledWith('t1'); // the terminal of a removed host
});

test('a changed host key is never accepted', async () => {
  remote = fails('hostkey', 'REMOTE HOST IDENTIFICATION HAS CHANGED');
  await start();
  await user.click(nav().getByRole('button', { name: 'Hosts' }));
  expect(await screen.findByText('Host key changed')).toBeVisible();
  expect(screen.getByText(/never accepts another key/)).toBeVisible();
  api.connectHost.mockRejectedValueOnce(remote);
  await click('Connect');
  await waitFor(() => expect(api.connectHost).toHaveBeenCalledWith(BOX));
  expect(terminals).toHaveLength(0);
});

test('sets a host up only after a click, and shows the command first', async () => {
  remote = fails('setup', 'agent-sandbox on box is too old');
  api.setupChecks.mockImplementation(async (host) =>
    host !== BOX
      ? [{ id: 'runtime', state: 'ok', detail: '', fix: '' }]
      : [
          { id: 'connection', state: 'ok', detail: 'Connected.', fix: '' },
          { id: 'cli', state: 'failed', detail: 'agent-sandbox on box is too old', fix: '' },
          { id: 'sandboxes', state: 'unknown', detail: '', fix: '' },
          { id: 'tmux', state: 'optional', detail: 'tmux is missing', fix: '' },
          { id: 'lingering', state: 'optional', detail: 'off', fix: 'sudo loginctl enable-linger $USER' },
        ],
  );
  const group = await start();
  expect(await group.findByText('Needs setup')).toBeVisible();
  await user.click(group.getByRole('button', { name: 'Set up' }));
  expect(await screen.findByText('sudo loginctl enable-linger $USER')).toBeVisible();
  expect(await screen.findByText(/sha256sum -c/)).toBeVisible();
  await expectAccessible();
  expect(api.installCLI).not.toHaveBeenCalled();
  api.installCLI.mockRejectedValueOnce(new Error(`v0.2.0 does not support remote hosts yet ${HOSTILE}`));
  await click('Run this on the host');
  expect(api.installCLI).toHaveBeenCalledWith(BOX);
  expect(await screen.findByText(`v0.2.0 does not support remote hosts yet ${HOSTILE_SHOWN}`)).toBeVisible();
  api.installCLI.mockResolvedValueOnce('Installed v0.3.0');
  await click('Run this on the host');
  expect(await screen.findByText('Installed v0.3.0')).toBeVisible();
});

test('chooses a folder on the host', async () => {
  const group = await start();
  await group.findByText('Connected');
  await user.click(group.getByRole('button', { name: 'Open project' }));
  const pick = await dialog();
  expect(await pick.findByRole('button', { name: 'src' })).toBeInTheDocument();
  expect(pick.queryByRole('button', { name: '.config' })).toBeNull();
  await user.click(pick.getByRole('checkbox'));
  expect(pick.getByRole('button', { name: '.config' })).toBeInTheDocument();
  await expectAccessible();
  api.folders.mockResolvedValueOnce({ dir: '/home/jane/src', parent: '/home/jane', dirs: [HOSTILE], truncated: true });
  await user.click(pick.getByRole('button', { name: 'src' }));
  expect(api.folders).toHaveBeenLastCalledWith(BOX, '/home/jane/src');
  expect(await pick.findByRole('button', { name: HOSTILE_SHOWN })).toBeInTheDocument();
  expect(pick.getByText(/There are more folders/)).toBeInTheDocument();
  expect(document.querySelector('img')).toBeNull();
  api.folders.mockRejectedValueOnce(new Error('permission denied'));
  await user.click(pick.getByRole('button', { name: '/srv/old app' }));
  expect(await pick.findByText('permission denied')).toBeInTheDocument();
  expect(pick.getByRole('textbox')).toHaveValue('/home/jane/src');
  await user.click(pick.getByRole('button', { name: 'Open this folder' }));
  expect(api.openFolder).toHaveBeenCalledWith(BOX, '/home/jane/src');
  expect(await screen.findByRole('heading', { name: 'src' })).toBeVisible();
});

async function openRemoteSession() {
  const group = await start();
  await group.findByText('Connected');
  await user.click(group.getByRole('button', { name: 'New session' }));
  await waitFor(async () => expect(await button('Open session')).toBeEnabled());
  await click('Open session');
  await screen.findByRole('heading', { name: 'app · default on box' });
  await waitFor(() => expect(terminals).toHaveLength(1));
  return terminals[0]!.task.session!;
}

test('closing a session disconnects by default, or ends it', async () => {
  const id = await openRemoteSession();
  expect(id).toMatch(/^[a-f0-9]{24}$/);
  (remote as Overview).sessions = [session({ id, attached: true })];
  await click('Close');
  const ask = await dialog();
  await expectAccessible();
  expect(ask.getByRole('button', { name: 'Disconnect' })).toHaveFocus();
  await user.click(ask.getByRole('button', { name: 'Disconnect' }));
  expect(api.closeTask).toHaveBeenCalledWith('t1');
  expect(api.endSession).not.toHaveBeenCalled();
  act(() => terminals[0]!.onEnded({ code: 143 }));
  const group = await region('Host box');
  await user.click(await group.findByRole('button', { name: 'Attach' }));
  await waitFor(() => expect(terminals[1]).toMatchObject({ host: BOX, task: { kind: 'attach', root: '/srv/app', name: 'default', session: id } }));

  await click('Close');
  api.endSession.mockRejectedValueOnce(new Error('box is gone'));
  await user.click((await dialog()).getByRole('button', { name: 'End session' }));
  expect(await screen.findByText('box is gone')).toBeInTheDocument();
  await user.click((await dialog()).getByRole('button', { name: 'End session' }));
  expect(api.endSession).toHaveBeenLastCalledWith(BOX, id);
  (remote as Overview).sessions = [session({ id, exitCode: 0 })];
  act(() => terminals[1]!.onEnded({ code: 0 }));
  expect(await screen.findByText('Finished')).toBeVisible();
  await waitFor(() => expect(api.forgetSession).toHaveBeenCalledWith(BOX, id));
});

test('attaches again after a lost connection', async () => {
  const id = await openRemoteSession();
  const status = remote as Overview;
  status.sessions = [session({ id })];
  remote = fails('disconnected');
  act(() => terminals[0]!.onEnded({ code: 255 }));
  expect(await screen.findByText('Connection lost')).toBeVisible();
  await expectAccessible();
  expect(terminals).toHaveLength(1);
  remote = status;
  poll();
  await waitFor(() => expect(terminals).toHaveLength(2)); // by itself
  expect(terminals[1]!.task).toMatchObject({ kind: 'attach', session: id });
  // Lost again at once: it waits for the user, not to loop.
  act(() => terminals[1]!.onEnded({ code: 255 }));
  await click('Attach again');
  await waitFor(() => expect(terminals).toHaveLength(3));
});

test('a session that cannot be attached to is not called lost', async () => {
  (remote as Overview).sessions = [session()];
  await start();
  await click('Attach');
  await waitFor(() => expect(terminals).toHaveLength(1));
  act(() => terminals[0]!.onEnded({ code: 1 }));
  expect(await screen.findByText('Ended (1)')).toBeVisible();
  expect(screen.queryByText('Connection lost')).toBeNull();
  expect(screen.queryByRole('button', { name: /again|Restart/ })).toBeNull();
  await click('Close');
  expect(await screen.findByRole('table', { name: 'Sessions on box' })).toBeVisible();
});

test('lists sessions after a restart of the app, and how they ended', async () => {
  (remote as Overview).sessions = [session({ attached: true }), session({ id: 'ended001', exitCode: -1, name: 'dev' })];
  await start();
  const table = within(await screen.findByRole('table', { name: 'Sessions on box' }));
  expect(table.getByText('Open elsewhere')).toBeVisible();
  expect(table.getAllByText('claude')).toHaveLength(2);
  expect(table.getByText('Ended for an unknown reason')).toBeVisible();
  await user.click(table.getByRole('button', { name: 'Remove from list' }));
  expect(api.forgetSession).toHaveBeenCalledWith(BOX, 'ended001');
  await user.click(table.getByRole('button', { name: 'End session' }));
  expect(api.endSession).not.toHaveBeenCalled();
  api.endSession.mockRejectedValueOnce(new Error('no such session'));
  await user.click((await dialog('alertdialog')).getByRole('button', { name: 'End session' }));
  expect(api.endSession).toHaveBeenCalledWith(BOX, 'abcdef0123456789');
  expect(await screen.findByText('no such session')).toBeInTheDocument();
});

test.each([
  [{ tmux: null, userServices: true, lingering: true }, /tmux 3\.3 or newer is missing/],
  [{ tmux: '3.4', userServices: false, lingering: null }, /when you are logged out there/],
  [{ tmux: '3.4', userServices: true, lingering: false }, /when you are logged out there/],
])('warns before a session that does not last: %o', async (can, text) => {
  api.hostCapabilities.mockResolvedValueOnce(can);
  const group = await start();
  await group.findByText('Connected');
  await user.click(group.getByRole('button', { name: 'New session' }));
  expect(await screen.findByText(text)).toBeInTheDocument();
  await expectAccessible();
  await click('Open session');
  // Without tmux the session ends with its tab, so the app says so.
  expect(await button(can.tmux ? 'Close' : 'End session')).toBeVisible();
});

test('quitting does not wait for sessions on other hosts', async () => {
  await openRemoteSession();
  await user.click(nav().getByRole('button', { name: 'Sandboxes' }));
  await user.click((await region('Host This computer')).getAllByRole('button', { name: 'New session' })[0]!);
  await click('Open session');
  await waitFor(() => expect(terminals).toHaveLength(2));
  act(() => api.onQuit.mock.calls.at(-1)![0]());
  expect(await screen.findByText('One session on a remote host goes on.')).toBeInTheDocument();
  const ask = await dialog();
  expect(ask.queryByText(/app · default/)).toBeNull();
  await user.click(ask.getByRole('button', { name: 'End all and quit' }));
  expect(api.closeTask.mock.calls).toEqual([['t2']]);
  act(() => terminals[1]!.onEnded({ code: 143 }));
  await waitFor(() => expect(api.quit).toHaveBeenCalledWith(false));
});

test('disconnecting asks only if terminals would end', async () => {
  api.hostCapabilities.mockResolvedValueOnce({ tmux: null, userServices: true, lingering: true });
  await openRemoteSession();
  await user.click(nav().getByRole('button', { name: 'Hosts' }));
  await click('Disconnect');
  expect(api.disconnectHost).not.toHaveBeenCalled();
  await user.click((await dialog('alertdialog')).getByRole('button', { name: 'Disconnect' }));
  expect(api.disconnectHost).toHaveBeenCalledWith(BOX);
});

test('credentials and cleanup are per host', async () => {
  const group = await start();
  await group.findByText('Connected');
  await click('Credentials');
  await waitFor(() => expect(api.profiles).toHaveBeenCalledWith('local'));
  expect(api.profiles).not.toHaveBeenCalledWith(BOX);
  api.profiles.mockRejectedValueOnce(new Error('no keychain'));
  await user.click(await screen.findByRole('combobox', { name: 'Host' }));
  await user.click(await screen.findByRole('option', { name: 'box' }));
  await waitFor(() => expect(api.profiles).toHaveBeenCalledWith(BOX));
  expect(await screen.findByText('no keychain')).toBeVisible();
  expect(screen.getByText(/secrets\.env/)).toBeVisible();
  await expectAccessible();
  await click('Cleanup');
  await user.click(await screen.findByRole('combobox', { name: 'Host' }));
  await user.click(await screen.findByRole('option', { name: 'box' }));
  await click('Show what would be removed');
  await waitFor(() => expect(api.planPrune).toHaveBeenCalledWith(BOX, expect.anything()));
});

test('new findings name their host', async () => {
  const group = await start();
  await group.findByText('Connected');
  remote = { ...(remote as Overview), findings: [{ projectId: 'a', projectRoot: '/srv/app', path: '/srv/app/.envrc', reason: 'runs on cd' }] };
  poll();
  expect(await screen.findByText('New findings: check these files before you use them on box')).toBeVisible();
});

test('hostile text of a host stays text', async () => {
  api.hosts.mockResolvedValue([{ ...box, name: HOSTILE }]);
  const root = `/srv/${HOSTILE}`;
  remote = {
    projects: [{ root, missing: false, opened: true }], sandboxes: [{ ...sandbox(), projectRoot: root }],
    findings: [{ projectId: 'a', projectRoot: root, path: HOSTILE, reason: HOSTILE }],
    sessions: [session({ root, name: HOSTILE, args: ['run', '--', HOSTILE] })],
  };
  render(<App />);
  await screen.findByRole('table', { name: /^Sessions/ });
  expect(screen.getAllByText(HOSTILE_SHOWN, { exact: false }).length).toBeGreaterThan(4);
  remote = fails('disconnected', HOSTILE);
  poll();
  await screen.findByText('Not reachable');
  await user.click(nav().getByRole('button', { name: 'Hosts' }));
  await screen.findByRole('table', { name: 'Hosts' });
  expect(document.querySelector('img')).toBeNull();
  expect(document.body.textContent).not.toMatch(/[\u202e\u001b]/);
});

test('remote hosts work without a local CLI', async () => {
  const info = await api.connect();
  api.connect.mockResolvedValue({ ...info, problem: 'agent-sandbox was not found' });
  const group = await start();
  expect(await group.findByText('Connected')).toBeVisible();
  expect(api.getStatus).not.toHaveBeenCalledWith('local');
  expect(screen.getByText('agent-sandbox was not found')).toBeVisible();
  expect(group.getByRole('button', { name: 'New session' })).toBeEnabled();
  api.connect.mockResolvedValue(info);
});
