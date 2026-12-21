import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtras_Path, type ProjectSettings } from '@lgtm/api/projects';
import type { Project } from '../../types';
import type { Capability, Cell, Scope } from './progress-scope';

export const kindOf = (part: ImportPart): Capability | undefined =>
  part === ImportPart.TESTS ? 'tests' : part === ImportPart.INTERFACE ? 'interface' : undefined;

// A confirmed path is meaningful even for a repository with no offered cells.
export function decisionOf(settings: ProjectSettings | Project): Pick<Scope, 'decision' | 'cells'> {
  const extras = settings.importExtras;
  if (!extras || extras.path === ImportExtras_Path.UNSPECIFIED) return { cells: [] };
  const later = extras.path === ImportExtras_Path.AS_YOU_GO;
  const tests = later && !!settings.importTestsAsYouGo;
  const screens = later && !!settings.importScreensAsYouGo;
  const path = later ? 'go' : extras.path === ImportExtras_Path.SKIP ? 'skip' : 'now';
  const cells: Cell[] = [];
  for (const cell of extras.cells) {
    const kind = kindOf(cell.part);
    if (kind) cells.push({ kind, component: cell.component, selected: path === 'now' && cell.selected,
      asYouGo: kind === 'tests' ? tests : screens });
  }
  return { decision: { path, tests, screens, suites: extras.suites }, cells };
}
