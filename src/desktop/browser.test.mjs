import { test } from 'node:test';
import assert from 'node:assert/strict';
import { webAddress } from './browser.mjs';

const address = text => webAddress(text, url => new URL(url).origin === 'http://localhost:1234');

test('browser permits development servers and HTTPS sites', () => {
  assert.equal(address(' localhost:5173/app '), 'http://localhost:5173/app');
  assert.equal(address('127.0.0.1:4200'), 'http://127.0.0.1:4200/');
  assert.equal(address('[::1]:3000'), 'http://[::1]:3000/');
  assert.equal(address('example.com/path?q=a#page'), 'https://example.com/path?q=a#page');
  assert.equal(address('http://dev.local/'), 'http://dev.local/');
});
test('browser rejects Studio, embedded credentials and non-web protocols', () => {
  for (const text of [undefined, '', 'localhost:1234', 'http://LOCALHOST:1234/path', 'file:///tmp/site',
    'data:text/html,hello', 'javascript:void(0)', 'chrome://settings', 'about:blank', 'https://user:pass@example.com',
    'app://open', 'https://', 'https://example.com\n/path', 'a'.repeat(8200)]) assert.equal(address(text), null, text);
});
