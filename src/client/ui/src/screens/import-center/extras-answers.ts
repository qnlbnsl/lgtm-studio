import { finishImportExtras } from '../../server/settings';
import type { Project, State } from '../../types';


export type Decision = NonNullable<Project['importExtras']>;

export async function storeChoice(s: State, project: Project, extras: Decision, definition: string, reconsiderPreviews = false): Promise<boolean> {
  try {
    const result = await finishImportExtras(project.id, extras, definition, reconsiderPreviews);
    const cells = result.extras?.cells;
    if (!reconsiderPreviews && result.extras?.resourceUsage !== extras.resourceUsage) return false;
    return cells?.length === extras.cells.length && cells.every((cell, i) => {
      const sent = extras.cells[i];
      return cell.component === sent.component && cell.part === sent.part && cell.timing === sent.timing;
    });
  } catch { return false; }
}
