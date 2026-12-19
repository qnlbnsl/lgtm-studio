import { test } from 'node:test';
import { EventEmitter } from 'node:events';
import assert from 'node:assert/strict';
import { limitPermissions } from './voice-permissions.mjs';

const url = 'https://studio.example.org/';
const details = { mediaTypes: ['audio'], isMainFrame: true, requestingUrl: url };

function fixture(local = false, macMedia, onPrompt) {
  let request, check, prompted = 0, address = url, allow = true;
  const webContents = { getURL: () => address };
  let focused = true;
  const primary = Object.assign(new EventEmitter(), { webContents, isDestroyed: () => false, isFocused: () => focused });
  const session = {
    setPermissionRequestHandler(handler) { request = handler; },
    setPermissionCheckHandler(handler) { check = handler; },
  };
  limitPermissions(session, () => primary, u => u === url,
    { showMessageBox: async () => { prompted++; onPrompt?.(); return { response: allow ? 1 : 0 }; } }, local, macMedia);
  return {
    ask: (d = details, p = 'media', w = webContents) => new Promise(resolve => request(w, p, resolve, d)),
    check: () => check(webContents, 'media', url, details),
    decline: () => { allow = false; },
    leave: () => { address = 'https://elsewhere.example.org'; },
    focus: value => { focused = value; if (value) primary.emit('focus'); },
    prompts: () => prompted,
  };
}

test('microphone permission requires consent for the focused Studio page on each request', async () => {
  const f = fixture();
  assert.equal(f.check(), false);
  assert.equal(await f.ask(), true);
  f.decline();
  assert.equal(await f.ask(), false);
  assert.equal(f.prompts(), 2);
  const g = fixture();
  const answer = g.ask();
  g.leave();
  assert.equal(await answer, false);
});

test('macOS consent follows Studio consent and still requires the original page', async () => {
  const requests = [];
  const mac = {
    getMediaAccessStatus: () => 'not-determined',
    async askForMediaAccess(kind) { requests.push(kind); return true; },
  };
  const declined = fixture(false, mac);
  declined.decline();
  assert.equal(await declined.ask(), false);
  assert.deepEqual(requests, []);
  const connected = fixture(false, mac);
  assert.equal(await connected.ask(), true);
  assert.deepEqual(requests, ['microphone']);
  const local = fixture(true, { ...mac, async askForMediaAccess() { local.leave(); return true; } });
  assert.equal(await local.ask(), false);
});

test('a system denial or restriction cannot be overridden by the Studio prompt', async () => {
  for (const status of ['denied', 'restricted', 'not-determined']) {
    const f = fixture(false, {
      getMediaAccessStatus: () => status,
      askForMediaAccess: async () => false,
    });
    assert.equal(await f.ask(), false);
    assert.equal(f.prompts(), 2);
  }
});

test('a native sheet may briefly hold focus as it closes', async () => {
  const f = fixture(false, { getMediaAccessStatus: () => 'granted' }, () => {
    f.focus(false);
    setTimeout(() => f.focus(true), 10);
  });
  assert.equal(await f.ask(), true);
  f.focus(false);
  assert.equal(await f.ask(), false);
});

test('no other origin, frame, window, camera or display can prompt for voice access', async () => {
  const f = fixture();
  for (const change of [{ isMainFrame: false }, { requestingUrl: 'https://elsewhere.example.org' },
    { mediaTypes: [] }, { mediaTypes: ['audio', 'video'] }, { mediaTypes: ['video'] }, { mediaTypes: undefined }]) {
    assert.equal(await f.ask({ ...details, ...change }), false);
  }
  assert.equal(await f.ask(details, 'media', { getURL: () => url }), false);
  assert.equal(await f.ask(details, 'display-capture'), false);
  assert.equal(await f.ask(details, 'clipboard-sanitized-write'), false);
  assert.equal(await fixture(true).ask(details, 'clipboard-sanitized-write'), true);
  assert.equal(f.prompts(), 0);
});
