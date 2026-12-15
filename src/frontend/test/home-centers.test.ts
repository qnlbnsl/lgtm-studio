import { expect, test } from 'vitest';
import {
  centerTabs, pickCenter, countRows, inScope, joinWords, landingIndex, mergeShown, moveTo, nearestSize, newCenterName, nextSort,
  offeredSizes, shownColumns, sizeForSpan, snapSize, spanAt, compareBy, durationMs, PHONE_STEP,
} from '../src/screens/home/layout.ts';

test('a widget offers its listed sizes in the order S, M, L, and Medium when it lists none', () => {
  expect(offeredSizes(['L', 'M'])).toEqual(['M', 'L']);
  expect(offeredSizes(['S', 'M', 'L'])).toEqual(['S', 'M', 'L']);
  expect(offeredSizes(['X'])).toEqual(['M']);
  expect(offeredSizes([])).toEqual(['M']);
});

test('a wanted size snaps to the nearest size the widget offers', () => {
  expect(nearestSize('S', ['M', 'L'])).toBe('M');
  expect(nearestSize('L', ['S', 'M'])).toBe('M');
  expect(nearestSize('M', ['S', 'L'])).toBe('S');
  expect(nearestSize('L', ['S', 'M', 'L'])).toBe('L');
});

test('a corner drag covers columns of four on a desk and two on a phone', () => {
  expect(sizeForSpan(0.4, 4, 'M')).toBe('S');
  expect(sizeForSpan(1, 4, 'M')).toBe('S');
  expect(sizeForSpan(2, 4, 'S')).toBe('M');
  expect(sizeForSpan(3, 4, 'S')).toBe('M');
  expect(sizeForSpan(3.6, 4, 'S')).toBe('L');
  expect(sizeForSpan(9, 4, 'S')).toBe('L');
  expect(sizeForSpan(1, 2, 'L')).toBe('S');
  expect(sizeForSpan(2, 2, 'S')).toBe('M');
  expect(sizeForSpan(2, 2, 'L')).toBe('L');
  // A grid 1000 pixels wide with a 12-pixel gap has columns of 253 pixels. Dragging to 500 pixels covers two.
  expect(Math.round(spanAt(500, 0, 1000, 4, 12))).toBe(2);
  expect(snapSize(spanAt(240, 0, 1000, 4, 12), 4, 'L', ['M', 'L'])).toBe('M');
  expect(snapSize(spanAt(990, 0, 1000, 4, 12), 4, 'M', ['M', 'L'])).toBe('L');
});

test('moving and dropping keep every item once', () => {
  expect(moveTo(['a', 'b', 'c', 'd'], 0, 2)).toEqual(['b', 'c', 'a', 'd']);
  expect(moveTo(['a', 'b', 'c'], 2, 0)).toEqual(['c', 'a', 'b']);
  expect(moveTo(['a', 'b', 'c'], 1, 9)).toEqual(['a', 'c', 'b']);
  expect(moveTo(['a', 'b'], 5, 0)).toEqual(['a', 'b']);
  // Dropping "a" after "c" puts it at index 2; dropping "d" before "b" puts it at index 1.
  expect(landingIndex(0, 2, true)).toBe(2);
  expect(landingIndex(3, 1, false)).toBe(1);
  expect(landingIndex(1, 1, false)).toBe(1);
  expect(landingIndex(1, 0, true)).toBe(1);
  expect(moveTo(['a', 'b', 'c', 'd'], 0, landingIndex(0, 2, true))).toEqual(['b', 'c', 'a', 'd']);
});

test('a placement whose add-on is off keeps its place when the shown ones change', () => {
  const shown = (key: string) => !key.startsWith('off/');
  expect(mergeShown(['a', 'off/x', 'b', 'c'], shown, ['c', 'a', 'b'])).toEqual(['c', 'off/x', 'a', 'b']);
  expect(mergeShown(['a', 'off/x', 'b'], shown, ['b'])).toEqual(['b', 'off/x']);
  expect(mergeShown(['off/x', 'a'], shown, ['a', 'new'])).toEqual(['off/x', 'a', 'new']);
  expect(mergeShown(['off/x'], shown, [])).toEqual(['off/x']);
});

test('tabs show Default first, then add-on dashboards that are on, then the ones the person made', () => {
  const c = (key: string, origin: string, shown = true) => ({ key, name: key, by: '', origin, shown });
  const tabs = centerTabs([c('mine', 'person'), c('release', 'addon'), c('default', 'studio'), c('night', 'addon', false), c('standup', 'addon')]);
  expect(tabs.map((tab) => tab.key)).toEqual(['default', 'release', 'standup', 'mine']);
});

test('a new command center gets a name no other one has, within 24 characters', () => {
  expect(newCenterName('My command center', [])).toBe('My command center');
  expect(newCenterName('My command center', ['My command center'])).toBe('My command center 2');
  expect(newCenterName('My command center', ['My command center', 'My command center 2'])).toBe('My command center 3');
  expect(newCenterName('My command center', ['My Command Center'])).toBe('My command center 2');
  const long = 'A name of exactly 24 chr';
  expect(newCenterName(long, [long])).toBe('A name of exactly 24 c 2');
  expect(newCenterName(long, [long]).length).toBe(24);
});

test('a scope with no repositories and no kinds holds every request', () => {
  expect(inScope(undefined, 'lgtm', 'merge')).toBe(true);
  expect(inScope({ repositoryIds: [], kinds: [] }, undefined, 'question')).toBe(true);
  const release = { repositoryIds: ['lgtm', 'billing-api'], kinds: ['merge', 'failed'] };
  expect(inScope(release, 'lgtm', 'merge')).toBe(true);
  expect(inScope(release, 'billing-api', 'failed')).toBe(true);
  expect(inScope(release, 'atlas-docs', 'merge')).toBe(false);
  expect(inScope(release, 'lgtm', 'question')).toBe(false);
  expect(inScope(release, undefined, 'merge')).toBe(false);
});

test('scope words join as a sentence', () => {
  expect(joinWords([], 'and')).toBe('');
  expect(joinWords(['Merge'], 'and')).toBe('Merge');
  expect(joinWords(['Merge', 'Errored start'], 'and')).toBe('Merge and Errored start');
  expect(joinWords(['A', 'B', 'C'], 'and')).toBe('A, B and C');
});

test('Needs attention drops columns at Medium and while the Widgets panel is open', () => {
  expect(shownColumns('L', false)).toEqual(['title', 'type', 'repo', 'project', 'stage', 'agent', 'waiting']);
  expect(shownColumns('L', true)).toEqual(['title', 'type', 'stage', 'waiting']);
  expect(shownColumns('M', false)).toEqual(['title', 'type', 'waiting']);
  expect(shownColumns('M', true)).toEqual(['title', 'type', 'waiting']);
});

test('a column title sorts, and a second click turns the order around', () => {
  expect(nextSort({ col: 'waiting', dir: 'desc' }, 'waiting', true)).toEqual({ col: 'waiting', dir: 'asc' });
  expect(nextSort({ col: 'waiting', dir: 'desc' }, 'title', false)).toEqual({ col: 'title', dir: 'asc' });
  expect(nextSort({ col: 'title', dir: 'asc' }, 'waiting', true)).toEqual({ col: 'waiting', dir: 'desc' });
  // The wait is sorted by the negative of the time asked, so descending puts the longest wait first.
  const asked = [300, 100, 200].map((at) => -at);
  expect([...asked].sort(compareBy('desc')).map((v) => -v)).toEqual([100, 200, 300]);
});

test('a figure counts sample rows through the tone map', () => {
  const rows = [{ tone: 'failed', text: 'a', end: '' }, { tone: 'idle', text: 'b', end: '' }, { tone: 'failed', text: 'c', end: '' }];
  const tone = { field: 'state', map: { passed: 'idle', failed: 'failed', running: 'working' } };
  const failed = { field: 'state', operator: '=', value: { kind: { case: 'stringValue', value: 'failed' } } };
  const either = { field: 'state', operator: 'in', value: { kind: { case: 'listValue', value: { values: [
    { kind: { case: 'stringValue', value: 'failed' } }, { kind: { case: 'stringValue', value: 'passed' } }] } } } };
  expect(countRows(rows, [], tone)).toBe(3);
  expect(countRows(rows, [failed], tone)).toBe(2);
  expect(countRows(rows, [either], tone)).toBe(3);
  expect(countRows(rows, [{ field: 'asked', operator: 'older', value: { kind: { case: 'stringValue', value: '1h' } } }], tone)).toBe(3);
  expect(countRows(rows, [failed])).toBe(3);
});

test('on a phone the corner chooses Medium or Large by height, since both fill the row', () => {
  expect(sizeForSpan(2, 2, 'M', PHONE_STEP)).toBe('L');
  expect(sizeForSpan(2, 2, 'L', -PHONE_STEP)).toBe('M');
  expect(sizeForSpan(2, 2, 'L', PHONE_STEP - 1)).toBe('L');
  expect(sizeForSpan(2, 2, 'S', 0)).toBe('M');
  expect(sizeForSpan(1, 2, 'L', PHONE_STEP)).toBe('S');
  // A desk ignores the height.
  expect(sizeForSpan(2, 4, 'M', 500)).toBe('M');
});

test('a CSS duration in seconds or milliseconds becomes milliseconds', () => {
  expect(durationMs('.12s')).toBe(120);
  expect(durationMs(' 120ms ')).toBe(120);
  expect(durationMs('0.2s')).toBe(200);
  expect(durationMs('90')).toBe(90);
  expect(durationMs('')).toBe(120);
  expect(durationMs('fast', 80)).toBe(80);
});

test('with no shown command center, none is picked, and Home draws its empty state', () => {
  const c = (key: string, shown = true) => ({ key, name: key, by: '', origin: 'addon', shown });
  expect(pickCenter(centerTabs([]), 'default')).toBeUndefined();
  expect(pickCenter(centerTabs([c('release', false), c('night', false)]), 'release')).toBeUndefined();
  expect(pickCenter(centerTabs([c('release'), c('night')]), 'gone')?.key).toBe('release');
  expect(pickCenter(centerTabs([c('release'), c('night')]), 'night')?.key).toBe('night');
});
