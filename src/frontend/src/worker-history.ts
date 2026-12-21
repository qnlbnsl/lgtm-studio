import type { Agent, Id, State } from './types';

// History remains addressable by agent ID, even when the name is back in use.
export const archivedWorker = (a: Agent): boolean =>
  (a.role === 'builder' || a.role === 'reviewer' || a.role === 'test-writer') &&
  (a.state === 'stopped' || a.state === 'failed');
export const agentsOfTeam = (s: State, tid: Id | null | undefined): Agent[] => s.agents.filter((a) => a.team === tid && !archivedWorker(a));
export const agentsOfProject = (s: State, pid: Id): Agent[] => s.agents.filter((a) => a.project === pid && !archivedWorker(a));
