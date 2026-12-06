import * as data from '../../src/data';
import * as messages from '../../src/screens/messages';
import type { Agent, Route, State } from '../../src/types';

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
const alias = (parts: string[]) => {
  const route: Route = { parts, path: '/' + parts.join('/'), query: new URLSearchParams('req=request+1') };
  return (data as Partial<typeof data>).legacyChatPath?.(route);
};

declare global {
  interface Window { agentRosterProbe: { snapshot: typeof snapshot; alias: typeof alias } }
}
window.agentRosterProbe = { snapshot, alias };
