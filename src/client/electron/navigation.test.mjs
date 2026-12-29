import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import { test } from 'node:test';
import { guardStudioNavigation } from './navigation.mjs';
import { matches } from './sites.mjs';

const studio = 'http://127.0.0.1:18878';
const outside = 'https://example.com/path?q=1#page';

function contents() {
  const host = new EventEmitter();
  host.getURL = () => studio;
  host.setWindowOpenHandler = handler => { host.open = url => handler({ url }).action; };
  host.prevented = (name, url, main = true) => {
    let prevented = false;
    host.emit(name, { preventDefault() { prevented = true; } }, url, false, main);
    return prevented;
  };
  return host;
}

function windows() {
  const primary = contents(), popup = contents(), opened = [];
  let retries = 0, restarts = 0;
  guardStudioNavigation(primary, {
    ownAddress: matches(new URL(studio)),
    shell: { openExternal(url) { opened.push(url); } },
    retry() { retries++; },
    restart() { restarts++; },
    attachPopup(child) { assert.equal(child.webContents, popup); },
  });
  assert.equal(primary.open(studio + '/project'), 'allow');
  primary.emit('did-create-window', { webContents: popup });
  return { primary, popup, opened, retries: () => retries, restarts: () => restarts };
}

for (const name of ['primary', 'popup']) {
  test(`${name} keeps Studio navigation and sends outside links and redirects to the browser`, () => {
    const fixture = windows();
    const host = fixture[name];
    for (const event of ['will-navigate', 'will-redirect']) {
      assert.equal(host.prevented(event, studio + '/login'), false);
      assert.equal(host.prevented(event, outside), true);
      assert.equal(host.prevented(event, 'file:///private'), true);
    }
    assert.equal(host.prevented('will-redirect', outside, false), false);
    assert.deepEqual(fixture.opened, [outside, outside]);
  });
}

test('redirect details on the event distinguish a popup from its embedded frames', () => {
  const { popup, opened } = windows();
  const prevented = [];
  for (const isMainFrame of [false, true]) {
    popup.emit('will-redirect', { url: outside, isMainFrame, preventDefault() { prevented.push(isMainFrame); } });
  }
  assert.deepEqual(prevented, [true]);
  assert.deepEqual(opened, [outside]);
});

test('outside new-window links work from either window without allowing nested popups', () => {
  const { primary, popup, opened } = windows();
  const otherPort = 'http://127.0.0.1:5173/';
  assert.equal(primary.open(outside), 'deny');
  assert.equal(popup.open(otherPort), 'deny');
  assert.equal(popup.open(studio + '/project'), 'deny');
  assert.equal(popup.open('javascript:void(0)'), 'deny');
  assert.deepEqual(opened, [outside, otherPort]);
});

test('a page of an agent at the address of Studio opens in the browser and never in a window of Studio', () => {
  const { primary, popup, opened } = windows();
  const pages = ['/frames/key/', '/frames/key/next.html', '/%66rames/key/', '/x/../frames/key/', '/lgtm/frames/key/'].map(path => studio + path);
  for (const page of pages) {
    assert.equal(primary.open(page), 'deny', page);
    assert.equal(popup.prevented('will-navigate', page), true, page);
  }
  assert.equal(opened.length, 2 * pages.length);
  assert.equal(primary.open(studio + '/framesets'), 'allow');
});

test('only the offline page in the primary window can retry loading Studio', () => {
  const { primary, popup, opened, retries } = windows();
  const retry = 'about:blank#retry';
  assert.equal(primary.prevented('will-navigate', retry), true);
  primary.getURL = popup.getURL = () => 'data:text/html,offline';
  assert.equal(popup.prevented('will-navigate', retry), true);
  assert.equal(primary.prevented('will-redirect', retry), true);
  assert.equal(retries(), 0);
  assert.equal(primary.prevented('will-navigate', retry), true);
  assert.equal(retries(), 1);
  assert.deepEqual(opened, []);
});

test('the offline page retries after its navigation to about:blank commits without will-navigate', () => {
  const { primary, popup, retries } = windows();
  const go = (host, url, isMainFrame = true) => {
    host.emit('did-start-navigation', { url, isMainFrame });
    if (isMainFrame) host.emit('did-navigate', {}, url);
  };
  go(primary, 'about:blank#retry');
  primary.getURL = popup.getURL = () => 'data:text/html,offline';
  go(popup, 'about:blank#retry');
  go(primary, 'about:blank#retry', false);
  go(primary, 'about:blank');
  primary.emit('did-start-navigation', { url: 'about:blank#retry', isMainFrame: true });
  assert.equal(retries(), 0);
  primary.emit('did-navigate', {}, 'about:blank#retry');
  assert.equal(retries(), 1);
  primary.emit('did-navigate', {}, 'about:blank#retry');
  assert.equal(retries(), 1);
});

test('the page of a missing interface restarts the app once from the primary window only', () => {
  const { primary, popup, retries, restarts } = windows();
  const restart = 'about:blank#restart';
  assert.equal(primary.prevented('will-navigate', restart), true);
  primary.getURL = popup.getURL = () => 'data:text/html,replaced';
  for (const host of [popup, primary]) {
    host.emit('did-start-navigation', { url: restart, isMainFrame: true });
    host.emit('did-navigate', {}, restart);
    host.emit('did-navigate', {}, restart);
  }
  assert.equal(restarts(), 1);
  assert.equal(retries(), 0);
});
