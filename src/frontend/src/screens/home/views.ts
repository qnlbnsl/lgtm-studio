// Each view receives just its collection's documented fields. IDs are used only
// while joining records and applying scope, never in the template evaluator.
import type { State, Request } from '../../types';
import type { ConditionLike, ScopeLike } from './layout';

export type Value = string | number | boolean | undefined;
export type Row = Record<string, Value>;
export type Order = { field: string; direction: string };
const times = new Set(['asked', 'started', 'ended']);
const intervals = new Map([['1h', 3600000], ['24h', 86400000], ['7d', 604800000]]);

export function requestRepositoryId(s: State, r: Request): string | undefined {
  const direct = r.repositoryId ?? r.repo;
  return s.projects.find(p => p.id === r.project)?.repo
    ?? (typeof direct === 'string' ? direct : s.repos.find(repo => repo.agent === r.agent)?.id);
}

export function projectRows(s: State, collection: string, scope: ScopeLike): Row[] {
  const projects = new Map(s.projects.map(p => [p.id, p]));
  const repos = new Map(s.repos.map(r => [r.id, r.name]));
  const included = (id: string | undefined) => !scope.repositoryIds.length || !!id && scope.repositoryIds.includes(id);
  const belongs = (p: { project: string }) => included(projects.get(p.project)?.repo);
  const name = (id: string) => projects.get(id)?.name ?? '';
  switch (collection) {
    case 'projects':
      return s.projects.filter(p => included(p.repo)).map(p => ({ name: p.name, repository: repos.get(p.repo), stage: p.stage }));
    case 'agents': {
      const agentRepo = new Map(s.repos.map(r => [r.agent, r.id]));
      return s.agents.filter(a => included(projects.get(a.project)?.repo ?? agentRepo.get(a.id)))
        .map(a => ({ name: a.name, role: a.role, state: a.state, project: name(a.project) }));
    }
    case 'sprints':
      return s.sprints.filter(belongs).map(sp => ({ name: sp.name, project: name(sp.project), phase: sp.phase }));
    case 'tasks': {
      const sprints = new Map(s.sprints.map(sp => [sp.id, sp.name]));
      return s.tasks.filter(belongs).map(t => ({ title: t.title, project: name(t.project), sprint: sprints.get(t.sprint), state: t.state }));
    }
    case 'requests': {
      const agents = new Map(s.agents.map(a => [a.id, a.name]));
      return s.requests.flatMap(r => {
        if (r.status !== 'open' && r.status !== 'answered' || scope.kinds.length && !scope.kinds.includes(r.kind)) return [];
        const id = requestRepositoryId(s, r);
        if (!included(id)) return [];
        return [{ title: r.title, kind: r.kind, repository: repos.get(id ?? ''), project: name(r.project),
          agent: agents.get(r.agent) ?? s.chatAgents?.get(r.agent)?.name, asked: r.createdAt, answered: r.status === 'answered' }];
      });
    }
    default: return [];
  }
}

export function field(row: Row, key: string): Value {
  return Object.hasOwn(row, key) ? row[key] : undefined;
}

export function matches(row: Row, conditions: readonly ConditionLike[], now: number): boolean {
  return conditions.every(c => {
    const actual = field(row, c.field);
    if (actual === undefined) return false;
    const expected = c.value?.kind.value;
    switch (c.operator) {
      case '=': return actual === expected;
      case '!=': return actual !== expected;
      case '>': return typeof actual === 'number' && typeof expected === 'number' && actual > expected;
      case '<': return typeof actual === 'number' && typeof expected === 'number' && actual < expected;
      case 'in':
        return c.value?.kind.case === 'listValue' &&
          (expected as { values: { kind: { value: unknown } }[] }).values.some(v => v.kind.value === actual);
      case 'within':
      case 'older': {
        const span = intervals.get(String(expected));
        if (!span || typeof actual !== 'number' || !times.has(c.field)) return false;
        return c.operator === 'within' ? actual >= now - span : actual < now - span;
      }
      default: return false;
    }
  });
}

export function ordered(rows: Row[], order: readonly Order[]): Row[] {
  return rows.sort((a, b) => {
    for (const { field: key, direction } of order) {
      const x = field(a, key), y = field(b, key);
      if (x === y) continue;
      if (x === undefined) return 1;
      if (y === undefined) return -1;
      return (x < y ? -1 : 1) * (direction === 'asc' ? 1 : -1);
    }
    return 0;
  });
}

export function renderField(row: Row, key: string, age: (at: number) => string): string {
  const value = field(row, key);
  if (typeof value !== 'number') return String(value ?? '');
  if (times.has(key)) return age(value);
  if (key === 'cost') return value.toLocaleString(undefined, { style: 'currency', currency: 'USD' });
  return value.toLocaleString();
}

export function template(row: Row, text: string, age: (at: number) => string): string {
  return text.replace(/\{([a-z_]+)\}/g, (_, key: string) => renderField(row, key, age));
}
