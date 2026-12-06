// The fallbacks for a page that is not a secure context, such as a page over plain HTTP on the local network.
import { createHash } from 'node:crypto';
import { expect, test } from '@playwright/test';
import { randomId, sha256, sha256Hex } from '../src/secure-context';

test('the SHA-256 fallback equals the standard digest at every padding boundary', async () => {
  for (const length of [0, 1, 55, 56, 63, 64, 65, 119, 120, 1000]) {
    const data = new Uint8Array(length).map((_, i) => (i * 31 + 7) & 0xff);
    const want = createHash('sha256').update(data).digest('hex');
    expect(Buffer.from(sha256(data)).toString('hex'), `length ${length}`).toBe(want);
  }
  expect(await sha256Hex('é text')).toBe(createHash('sha256').update('é text', 'utf8').digest('hex'));
});

test('without crypto.subtle and crypto.randomUUID, the digest and the identifier still come', async () => {
  const real = globalThis.crypto;
  Object.defineProperty(globalThis, 'crypto', {
    configurable: true,
    value: { getRandomValues: real.getRandomValues.bind(real) },
  });
  try {
    expect(await sha256Hex('token')).toBe(createHash('sha256').update('token').digest('hex'));
    const ids = new Set(Array.from({ length: 50 }, () => randomId()));
    expect(ids.size).toBe(50);
    for (const id of ids) expect(id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  } finally {
    Object.defineProperty(globalThis, 'crypto', { configurable: true, value: real });
  }
});
