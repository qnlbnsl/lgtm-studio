import { expect, test } from 'vitest';
import { agentsOfTeam, agentsOfProject, archivedWorker } from '../src/worker-history';
import type { Agent, State } from '../src/types';

test('a team keeps its live workers and lead while past sessions remain addressable', () => {
  const history = Array.from({ length: 250 }, (_, i) => ({
    id: String(i), project: 'p', team: 't', name: 'Reviewer 1',
    role: ['builder', 'reviewer', 'test-writer'][i % 3], state: i % 2 ? 'stopped' : 'failed',
  } as Agent));
  const current = { ...history[0], id: 'new', role: 'reviewer', state: 'idle' } as Agent;
  const lead = { ...history[0], id: 'lead', role: 'team-lead' };
  const other = { ...current, id: 'other', team: 'other' };
  const s = { agents: [...history, current, lead, other] } as State;
  expect(agentsOfTeam(s, 't')).toEqual([current, lead]);
  expect(agentsOfProject(s, 'p')).toEqual([current, lead, other]);
  expect(s.agents.filter(archivedWorker)).toEqual(history);
});
