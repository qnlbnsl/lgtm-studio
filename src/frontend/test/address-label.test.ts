import { afterEach, expect, it } from 'vitest';
import { addressLabel, pageHost } from '../src/server/address';

afterEach(() => { delete window.studioServer; });

it('names the server itself when the desktop loads it from a loopback address', () => {
  expect(addressLabel(location.origin)).toBe(location.host);
  window.studioServer = { host: '192.0.2.9:8790' };
  expect(pageHost()).toBe('192.0.2.9:8790');
  expect(addressLabel(location.origin)).toBe('192.0.2.9:8790');
  expect(addressLabel(location.origin + '/studio/')).toBe('192.0.2.9:8790/studio');
  expect(addressLabel('https://other.example:9443')).toBe('other.example:9443');
});
