// The components of a sample repository, for the Extras step in sample mode. The ranges follow the rates of the scan
// (2 to 5 minutes for 100 tests, 3 to 8 minutes for each screen) and the complexity follows the longest time.
import type { Cell, ExtrasComponent, Level } from './extras-model';

const levelOf = (high: number): Level => high <= 10 ? 1 : high <= 30 ? 2 : high <= 90 ? 3 : high <= 240 ? 4 : 5;
const tests = (count: number): Cell => {
  const low = Math.max(1, Math.ceil(2 * count / 100)), high = Math.max(low + 1, Math.ceil(5 * count / 100));
  return { estimate: { level: levelOf(high), low, high, count } };
};
const screens = (count: number): Cell => ({ estimate: { level: levelOf(count * 8), low: count * 3, high: count * 8, count } });

export const sampleExtras: ExtrasComponent[] = [
  { name: 'Frontend', path: 'apps/web', signIn: true, shared: false, tests: tests(232), ui: screens(38) },
  { name: 'API server', path: 'services/api', database: true, shared: false, tests: tests(162), ui: { absent: 'none' } },
  { name: 'UI kit', path: 'packages/ui', shared: true, tests: tests(61), ui: screens(14) },
  { name: 'SDK', path: 'packages/sdk', shared: true, tests: tests(88), ui: { absent: 'none' } },
];
