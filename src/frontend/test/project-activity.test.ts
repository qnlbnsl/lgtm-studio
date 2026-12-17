import { expect, test } from 'vitest';
import { activityLabel, projectActivity } from '../src/project-activity';
import type { Agent, State } from '../src/types';

const agent = (id: string, state: string, props: Partial<Agent> = {}) =>
  ({ project: 'p', id, name: id, team: 'team', state, ...props } as Agent);

function sample() {
  return {
    conn: { status: 'live' }, repos: [{ id: 'repo' }], machines: [{ id: 'worker', status: 'online' }],
    projects: [{ id: 'p', repo: 'repo', machine: 'worker' }, { id: 'old', repo: 'repo', archived: true }],
    agents: [agent('lead', 'idle'), agent('stopped', 'stopped'), agent('asking', 'working', { dialog: 'Question' }),
      agent('archived', 'working', { project: 'old' }), agent('reviewer', 'working'), agent('builder', 'starting')],
  } as State;
}

test('a working reviewer and starting builder remain visible when their lead is idle', () => {
  const s = sample();
  const { repos, projects, teams } = projectActivity(s);
  for (const group of [repos.get('repo'), projects.get('p'), teams.get('team')]) {
    expect(group?.active.map((a) => a.name)).toEqual(['reviewer', 'builder']);
    expect(activityLabel(group!.active)).toBe('1 working · 1 starting');
  }
  s.machines[0]!.status = 'offline';
  expect(projectActivity(s).projects.get('p')).toMatchObject({ active: [], offline: true });
  s.machines[0]!.status = 'online';
  s.conn.status = 'reconnecting';
  expect(projectActivity(s).repos.get('repo')?.active).toEqual([]);
});

test('repository work and scoped conversations count without including the global chat', () => {
  const s = sample();
  s.agents = [agent('repo lead', 'idle', { project: 'hidden', role: 'repository-agent', repo: 'repo' }),
    agent('repo worker', 'working', { project: 'hidden' }), agent('stalled', 'working', { stalled: true })];
  s.chatAgents = new Map(['p', ''].map((project) => [project, { ...agent('chat', 'working', { project }), chatId: project }]));
  expect(projectActivity(s).repos.get('repo')?.active.map((a) => a.id)).toEqual(['repo worker', 'chat']);
  expect(projectActivity(s).projects.get('p')?.stalled).toBe(true);
});
