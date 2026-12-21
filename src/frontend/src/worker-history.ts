import type { Agent, Id, State } from './types';

// History remains addressable by agent ID, even when the name is back in use.
export const archivedWorker = (a: Agent): boolean =>
  (a.role === 'builder' || a.role === 'reviewer' || a.role === 'test-writer') &&
  (a.state === 'stopped' || a.state === 'failed');
// Stopped workers with outstanding claims still need recovery or reassignment.
export const workerArchive = (s: State) => {
  const holders = new Set(s.tasks.filter((task) =>
    task.state === 'active' || task.state === 'blocked' || task.state === 'review').map((task) => task.owner));
  return (agent: Agent) => archivedWorker(agent) && !holders.has(agent.id);
};

export const agentsOfTeam = (s: State, tid: Id | null | undefined): Agent[] => {
  const archived = workerArchive(s);
  return s.agents.filter((a) => a.team === tid && !archived(a));
};
export const agentsOfProject = (s: State, pid: Id): Agent[] => {
  const archived = workerArchive(s);
  return s.agents.filter((a) => a.project === pid && !archived(a));
};
