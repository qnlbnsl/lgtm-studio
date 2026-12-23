import assert from 'node:assert/strict';
import test from 'node:test';
import { installDebugShipping } from '../../frontend/src/debug-shipping.ts';

class Page extends EventTarget { location = { href: 'https://localhost/' }; }
test('an ordinary website installs no error hooks', () => {
 const page = new Page(); let listeners = 0; page.addEventListener = () => listeners++;
 installDebugShipping(page)(); assert.equal(listeners, 0);
});
test('desktop errors preserve stacks, causes, arbitrary tool text, and default behavior', () => {
 const page = new Page(); page.location.href += '?lgtmDesktopDebug=on';
 const logs = [], original = console.error; console.error = (...args) => logs.push(args.join(' '));
 try {
  const dispose = installDebugShipping(page);
  const cause = new Error('synthetic source: function example() { return 4; }');
  const error = new Error('uncatalogued diagnostic', { cause });
  const event = new Event('error', { cancelable: true }); Object.defineProperty(event, 'error', { value: error });
  page.dispatchEvent(event);
  const rejected = new Event('unhandledrejection', { cancelable: true }); Object.defineProperty(rejected, 'reason', { value: error });
  page.dispatchEvent(rejected);
  assert.equal(event.defaultPrevented, false); assert.equal(rejected.defaultPrevented, false);
  assert.ok(logs[0].includes(error.stack)); assert.ok(logs[0].includes(cause.stack)); assert.match(logs[1], /Unhandled rejection:/);
  dispose(); page.dispatchEvent(event); assert.equal(logs.length, 2);
 } finally { console.error = original; }
});
