// @vitest-environment node
import { expect, test } from 'vitest';
import type { State } from '../src/types';
import { matches, ordered, projectRows, template } from '../src/screens/home/views.ts';

const s = {
  repos: [{ id: 'a', name: 'Library', agent: 'ra' }, { id: 'b', name: 'Library', agent: 'rb' }],
  projects: [{ id: 'pa', name: 'Website', repo: 'a' }, { id: 'pb', name: 'Website', repo: 'b' }],
  agents: [{ id: 'ra', project: '', name: 'Repo' }, { id: 'ab', project: 'pb', name: 'Lead' }],
  requests: [
    { id: '1', project: '', agent: 'ra', kind: 'question', title: 'Hello', status: 'open', createdAt: 1 },
    { id: '2', project: 'pb', agent: 'ab', kind: 'question', title: 'Wrong repo', status: 'open' },
    { id: '3', project: 'pa', kind: 'merge', title: 'Wrong kind', status: 'answered' },
    { id: '4', project: 'pa', kind: 'question', title: 'Cancelled', status: 'cancelled' },
  ],
  sprints: [{ id: 'sa', name: 'Sprint', project: 'pa', phase: 'prepare' }],
  tasks: [{ id: 'ta', title: 'Fetch', project: 'pa', sprint: 'sa', state: 'queue' },
    { id: 'tb', title: 'Test', project: 'pb', state: 'active' }],
} as unknown as State;

test('the projection scopes by identity before joining names and never interpolates internal IDs', () => {
  const scope = { repositoryIds: ['a'], kinds: ['question'] };
  const rows = projectRows(s, 'requests', scope);
  expect(rows).toEqual([{ agent: 'Repo', title: 'Hello', project: '', repository: 'Library', kind: 'question', asked: 1, answered: false }]);
  expect(template(rows[0]!, '{title} {asked} [{id}{constructor}{__proto__}]', at => String(at))).toBe('Hello 1 []');
  expect(projectRows(s, 'tasks', scope)).toEqual([{ title: 'Fetch', project: 'Website', sprint: 'Sprint', state: 'queue' }]);
  expect(projectRows(s, 'agents', scope).map(r => r.name)).toEqual(['Repo']);
  expect(projectRows(s, 'projects', scope)).toHaveLength(1);
  expect(projectRows(s, 'sprints', scope)).toHaveLength(1);
});

test('live views evaluate typed conditions and ignore missing times', () => {
  const row = { answered: false, state: 'failed', asked: 1234, failed_tests: 2 };
  expect(matches(row, [
    { field: 'answered', operator: '=', value: { kind: { case: 'boolValue', value: false } } },
    { field: 'state', operator: 'in', value: { kind: { case: 'listValue', value: { values: [
      { kind: { case: 'stringValue', value: 'failed' } }, { kind: { case: 'stringValue', value: 'errored' } },
    ] } } } },
    { field: 'asked', operator: 'older', value: { kind: { case: 'stringValue', value: '1h' } } },
    { field: 'asked', operator: 'within', value: { kind: { case: 'stringValue', value: '24h' } } },
    { field: 'failed_tests', operator: '>', value: { kind: { case: 'numberValue', value: 1 } } },
  ], 4000000)).toBe(true);
  expect(matches(row, [{ field: 'ended', operator: 'older', value: { kind: { case: 'stringValue', value: '1h' } } }], 4000000)).toBe(false);
});

test('a missing time sorts last in either direction, ties use a second key', () => {
  const rows = [{ ended: undefined, name: 'c' }, { ended: 20, name: 'b' }, { ended: 20, name: 'a' }, { ended: 3, name: 'd' }];
  const order = (direction: string) => ordered(rows, [{ field: 'ended', direction }, { field: 'name', direction: 'asc' }]).map(r => r.name);
  expect(order('desc')).toEqual(['a', 'b', 'd', 'c']);
  expect(order('asc')).toEqual(['d', 'a', 'b', 'c']);
});
