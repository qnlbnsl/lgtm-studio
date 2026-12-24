import { expect, test } from 'vitest';
import { Orders } from './Orders';

test('the orders screen is a function', () => {
  expect(typeof Orders).toBe('function');
});
