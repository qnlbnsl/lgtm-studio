import { test } from 'node:test';
import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import { createBrowserAccess } from './browser-access.mjs';

function fixture() {
  const dialogs = [], calls = [];
  const answers = [], watchers = [];
  const allow = createBrowserAccess({
    dialog: { async showMessageBox(_win, options) {
      dialogs.push(options.message);
      return { response: answers.shift() ?? 0 };
    } },
    async watchChrome(address, id, origin, blocked, signal, revoke) { watchers.push({ signal, revoke }); },
    async chromeTabs() { return [{ id: 'ex', title: 'Chrome', url: 'https://example.org/app' }]; },
    async runGuest(wc, origin, blocked, action, signal) { calls.push({ wc, origin, action, signal }); return 'local'; },
    async runChrome(address, id, origin, blocked, action, signal) { calls.push({ address, id, origin, action, signal }); return 'external'; },
  });
  function open() {
    const win = new EventEmitter();
    let handle;
    const url = 'https://studio.example';
    const frame = { url };
    win.webContents = Object.assign(new EventEmitter(), {
      isDestroyed: () => false, mainFrame: frame,
      ipc: { handle(name, fn) { assert.equal(name, 'studio:browser-agent'); handle = fn; } },
    });
    const page = { getURL: () => 'https://example.org/path?secret=private', isDestroyed: () => false, getTitle: () => 'Test page' };
    const browser = allow(win, value => value === url, value => value.startsWith(url), () => page, () => {});
    const send = (name, value, from = frame) => handle({ senderFrame: from }, name, value);
    return { send, win, browser, page };
  }
  return { calls, dialogs, answers, watchers, open };
}

const request = { agentId: 'agent', agentName: 'Build lead', tabId: 'studio' };
const action = lease => ({ agentId: 'agent', lease, action: { action: 'read' } });

test('only one window and one explicitly approved chat can use the selected guest', async () => {
  const { calls, dialogs, answers, open } = fixture();
  const a = open(), b = open();
  assert.ok((await a.send('grant', request, { url: 'https://studio.example' })).error);
  assert.equal(dialogs.length, 0);
  assert.ok((await a.send('grant', request)).error);
  answers.push(1);
  const { lease } = await a.send('grant', request);
  assert.ok(lease);
  assert.ok(a.browser.sharing());
  assert.ok((await b.send('grant', request)).error);
  const status = await a.send('status');
  assert.equal(status.tabs[0].url, 'https://example.org/path');
  assert.equal(status.lease, undefined);
  assert.ok((await b.send('run', action(lease))).error);
  assert.ok((await a.send('run', action('invalid'))).error);
  assert.ok((await a.send('run', { ...action(lease), agentId: 'another' })).error);
  assert.equal(calls.length, 0);
  assert.equal((await a.send('run', action(lease))).result, 'local');
  assert.equal(calls[0].wc, a.page);
  a.browser.navigating(a.page, 'https://example.org/other');
  assert.equal(calls[0].signal.aborted, false);
  a.browser.navigating(a.page, 'https://other.example.org/');
  assert.equal(calls[0].signal.aborted, true);
  assert.ok((await a.send('run', action(lease))).error);
});

test('connecting Chrome does not grant an agent tools and disconnect revokes the approved target', async () => {
  const { calls, dialogs, answers, open } = fixture();
  const { send } = open();
  assert.ok((await send('connect', 'https://example.org')).error);
  assert.equal(dialogs.length, 0);
  answers.push(1, 1);
  const connected = await send('connect', '127.0.0.1:9222');
  assert.equal(connected.tabs.length, 2);
  assert.equal(connected.agentId, undefined);
  assert.ok((await send('run', action(undefined))).error);
  const { lease } = await send('grant', { ...request, tabId: 'chrome:ex' });
  assert.equal((await send('run', action(lease))).result, 'external');
  assert.equal(calls[0].id, 'ex');
  assert.equal(calls[0].origin, 'https://example.org');
  await send('disconnect');
  assert.equal(calls[0].signal.aborted, true);
  assert.ok((await send('run', action(lease))).error);
});

test('a navigation ends external access even before the next status refresh', async () => {
  const { watchers, calls, answers, open } = fixture();
  const { send } = open();
  answers.push(1, 1);
  await send('connect', '127.0.0.1:9222');
  const { lease } = await send('grant', { ...request, tabId: 'chrome:ex' });
  assert.ok(lease);
  watchers[0].revoke();
  assert.ok(watchers[0].signal.aborted);
  assert.ok((await send('run', action(lease))).error);
  assert.equal(calls.length, 0);
});
