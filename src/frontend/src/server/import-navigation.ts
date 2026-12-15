// The answer and the project can arrive in either order. Only the window which
// submitted the answer should open Define. Replayed snapshots are inert.
import type { Project } from '../types';
import type { SessionScope } from './sync';

type Pending = { requestId: string; from: string; until: number };
const pending = new WeakMap<SessionScope, Pending>();

export function expectImport(scope: SessionScope, requestId: string, from: string) {
  pending.set(scope, { requestId, from, until: Date.now() + 60_000 });
}

export function takeImport(scope: SessionScope, projects: readonly Project[], current: string) {
  const expected = pending.get(scope);
  if (!expected) return;
  if (expected.from !== current || expected.until < Date.now() || !scope.isCurrent()) {
    pending.delete(scope);
    return;
  }
  const project = projects.find(p => !p.archived && p.importRequestId === expected.requestId);
  if (!project) return;
  pending.delete(scope);
  return project.id;
}
