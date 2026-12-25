import { finishImportExtras } from '../../server/settings';
import type { Project, State } from '../../types';


export type Decision = NonNullable<Project['importExtras']>;

export async function storeChoice(s: State, project: Project, extras: Decision, reconsiderPreviews = false): Promise<boolean> {
  try {
    const result = await finishImportExtras(project.id, extras, reconsiderPreviews);
    const cells = result.extras?.cells;
    return cells?.length === extras.cells.length && cells.every((cell, i) => {
      const sent = extras.cells[i];
      return cell.component === sent.component && cell.part === sent.part && cell.timing === sent.timing;
    });
  } catch { return false; }
}
