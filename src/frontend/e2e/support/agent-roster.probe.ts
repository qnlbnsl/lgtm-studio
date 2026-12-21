import * as data from '../../src/data';
import * as messages from '../../src/screens/messages';
import type { Agent, State } from '../../src/types';

const agent: Agent = {
  id: 'worker', name: 'Worker', project: 'project', team: 'team', harness: 'claude', role: 'builder',
  state: 'working', activity: 'Reading', model: '', effort: null, subscription: null, permission: '',
  task: null, context: 0, turns: 0, tokens: 0, workState: '', startedAt: 0,
};
const state = data.emptyState() as State;
state.server.agentMode = true;
state.agents = [agent];
state.tasks = [{
  id: 'task', project: agent.project, sprint: 'sprint', label: '1.1', title: 'Draw the page',
  team: agent.team, owner: agent.id, state: 'blocked', size: 'low', files: [], history: [],
}];
const snapshot = (patch: Partial<Agent> = {}) => messages.situation(state, { ...agent, ...patch }, 0);
const workerLink = (id: string) => data.routeForAgent(state, { ...agent, id });

declare global {
  interface Window { agentRosterProbe: { snapshot: typeof snapshot; workerLink: typeof workerLink } }
}
window.agentRosterProbe = { snapshot, workerLink };
