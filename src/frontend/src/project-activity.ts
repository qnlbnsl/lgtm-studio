import type { Agent, Id, State } from './types';
import { t } from './texts';

export interface Activity {
  active: Agent[];
  offline: boolean;
  stalled: boolean;
}

/** The agent watch covers all projects, including conversations the owner has never opened. */
export function projectActivity(s: State) {
  const repos = new Map<Id, Activity>();
  const projects = new Map<Id, Activity>();
  const teams = new Map<Id, Activity>();
  const scopes = new Map(s.projects.filter((p) => !p.archived).map((p) => [p.id, p]));
  const repositoryProjects = new Map<Id, Id>();
  for (const a of s.agents) {
    if (a.role === 'repository-agent' && typeof a.repo === 'string') repositoryProjects.set(a.project, a.repo);
  }
  for (const r of s.repos) repositoryProjects.set('repository:' + r.id, r.id);
  const offline = new Set(s.machines.filter((m) => m.status === 'offline').map((m) => m.id));
  function record(index: Map<Id, Activity>, key: Id, a: Agent, disconnected: boolean) {
    let group = index.get(key);
    if (!group) {
      group = { active: [], offline: false, stalled: false };
      index.set(key, group);
    }
    if (disconnected) group.offline = true;
    else if (a.stalled) group.stalled = true;
    else group.active.push(a);
  }
  function visit(a: Agent) {
    if ((a.state !== 'working' && a.state !== 'starting') || a.crashed || a.dialog !== undefined) return;
    const project = scopes.get(a.project);
    const repo = project?.repo ?? repositoryProjects.get(a.project);
    if (!repo) return;
    const machine = typeof a.clientId === 'string' ? a.clientId : project?.machine;
    const disconnected = s.conn.status !== 'live' || !!machine && offline.has(machine);
    record(repos, repo, a, disconnected);
    if (project) record(projects, project.id, a, disconnected);
    if (a.team) record(teams, a.team, a, disconnected);
  }
  s.agents.forEach(visit);
  s.chatAgents?.forEach(visit);
  return { repos, projects, teams };
}

export function activityLabel(active: Agent[]): string {
  const working = active.filter((a) => a.state === 'working').length;
  const starting = active.length - working;
  return [working && t('center.projects.working', { working }), starting && t('center.projects.starting', { starting })].filter(Boolean).join(' · ');
}
