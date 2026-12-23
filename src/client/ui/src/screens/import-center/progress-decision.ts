import { ImportPart } from '@lgtm/api/checkouts';
import type { ProjectSettings } from '@lgtm/api/projects';
import type { Project } from '../../types';
import type { Capability, Cell, Scope } from './progress-scope';

export const kindOf = (part: ImportPart): Capability | undefined =>
  part === ImportPart.TESTS ? 'tests' : part === ImportPart.INTERFACE ? 'interface' : undefined;

// A confirmed grid is meaningful even for a repository with no offered cells.
export function decisionOf(settings: ProjectSettings | Project): Pick<Scope, 'decision' | 'cells'> {
  const extras = settings.importExtras;
  if (!extras) return { cells: [] };
  const cells: Cell[] = [];
  for (const cell of extras.cells) {
    const kind = kindOf(cell.part);
    if (kind) cells.push({ kind, component: cell.component, timing: cell.timing });
  }
  return { decision: { suites: extras.suites }, cells };
}
