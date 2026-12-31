import { expect, it } from 'vitest';
import { budget, importLevels, parallelism } from '../src/resource-usage';

it('inherits a shared machine budget and can only lower it', () => {
  expect(budget().level).toBe('balanced');
  expect(importLevels('low')).toEqual([]);
  expect(importLevels('maximum').map(r => r.level)).toEqual(['low', 'balanced', 'high']);
  expect(budget('high', 'low').level).toBe('low');
  expect(budget('low', 'high').level).toBe('low');
  expect(budget('maximum', '').level).toBe('maximum');
  expect(budget('maximum')).toMatchObject({ cpu: 90, memory: 90, stall: 30 });
});

it('estimates concurrent work from the level, memory and the threads outside the service core', () => {
  expect(parallelism({ cores: 8, reservedThreads: 2, ram: 16, resourceUsage: 'high' })).toBe(4);
  expect(parallelism({ cores: 16, workerCores: 4, reservedThreads: 2, ram: 16, resourceUsage: 'high' })).toBe(3);
  expect(parallelism({ cores: 8, reservedThreads: 2, ram: 16, resourceUsage: 'high' }, 'low')).toBe(2);
  expect(parallelism({ cores: 32, ram: 4, resourceUsage: 'high' })).toBe(3);
  expect(parallelism({ cores: 2, ram: 1, resourceUsage: 'high' })).toBe(1);
  expect(parallelism(undefined)).toBe(1);
});
