import { expect, test } from 'vitest';
import * as data from '../src/data';
import * as messages from '../src/screens/messages';
import type { Agent } from '../src/types';

const agent: Agent = {
  id: 'worker', name: 'Worker', project: 'project', team: 'team', harness: 'claude', role: 'builder',
  state: 'working', activity: 'Reading', model: '', effort: null, subscription: null, permission: '',
  task: null, context: 0, turns: 0, tokens: 0, workState: '', startedAt: 0,
};
const state = data.emptyState();
state.agents = [agent];
state.tasks = [{
  id: 'task', project: agent.project, sprint: 'sprint', label: '1.1', title: 'Draw the page',
  team: agent.team, owner: agent.id, state: 'blocked', size: 'low', files: [], history: [],
}];
const snapshot = (patch: Partial<Agent> = {}) => messages.situation(state, { ...agent, ...patch }, 0);

test('Agent links use the conversation route and encode the agent identifier', () => {
  expect(data.routeForAgent(state, { ...agent, id: 'worker/1' })).toBe('/p/project/conversation/worker%2F1');
});

test('the live situation uses the held task and gives failure precedence', () => {
  const situations = [
    snapshot(),
    snapshot({ state: 'failed', failure: { reason: 'Could not start' } }),
    snapshot({ state: 'stopped' }),
  ];
  expect(situations.map((row) => row.lane)).toEqual(['blocked', 'blocked', 'idle']);
  expect(situations[1]?.why).toBe('Could not start');
});
