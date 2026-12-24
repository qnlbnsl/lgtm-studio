import { expect, test } from '@playwright/test';
import { stripActionLogEscapes } from '../src/server/action-log';

test('Log text strips terminal escapes without retaining the bytes of a partial sequence', () => {
  const strip = stripActionLogEscapes();
  expect(strip('→ \x1b[38;')).toBe('→ ');
  expect(strip('5;203mError\x1b[0m\x1b]8;;hidden\x1b')).toBe('Error');
  expect(strip('\\See details\x1b]8;;\x07\r\n')).toBe('See details\r\n');
  expect(strip('\x1b(B\x9b2K✓\tfinished\x1b')).toBe('✓\tfinished');
  expect(strip('[m\n')).toBe('\n');
});
