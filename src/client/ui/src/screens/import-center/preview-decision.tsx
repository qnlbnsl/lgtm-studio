// The owner's decision after Skip previews. Studio cannot import an interface without a preview, so the cells that are
// still on Now stay open until the owner moves them to later or selects again.
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import { ImportPart } from '@lgtm/api/checkouts';
import { useState } from 'preact/hooks';
import { Icon, href } from '../../lib';
import { projectStage } from '../../server/work-records';
import { t } from '../../texts';
import type { Project, State } from '../../types';
import { storeChoice, type Decision } from './extras-answers';
import { useServerProgress } from './progress-server';

type Cell = Decision['cells'][number];
const selected = (cell: Cell) => cell.part === ImportPart.INTERFACE && cell.timing === Timing.NOW;

/** The interface cells on Now that the refusal of previews left without a result. */
export function refusedCells(project: Pick<Project, 'importExtras'>, leftOut: readonly { kind: string; label: string }[]): Cell[] {
  const refused = new Set(leftOut.filter(x => x.kind === 'interface').map(x => x.label));
  return (project.importExtras?.cells ?? []).filter(cell => selected(cell) && refused.has(cell.component));
}

export function useRefusedCells(s: State, project: Project): Cell[] {
  const { leftOut } = useServerProgress(s, project);
  // A delivery in flight holds the selection.
  return project.importEndRequested || projectStage(project.id)?.phaseId === 'publishing' ? [] : refusedCells(project, leftOut);
}

/** The saved selection with every interface cell on Now moved to later. */
export const interfaceLater = (saved: Decision): Decision => ({
  suites: [], cells: saved.cells.map(cell => selected(cell) ? { ...cell, timing: Timing.AS_YOU_GO } : cell),
});

export function PreviewDecision({ s, project, cells, selecting }: { s: State; project: Project; cells: Cell[]; selecting: boolean }) {
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const saved = project.importExtras;
  if (!cells.length || !saved) return null;
  const later = async () => {
    setBusy(true); setFailed(false);
    setFailed(!await storeChoice(s, project, interfaceLater(saved), '', true));
    setBusy(false);
  };
  return <div class="ic-preview-failures ic-preview-decision" role="group" aria-label={t('import_center.previews.refused')}>
    <Icon name="triangle-alert" size={16} />
    <div>
      <strong>{t('import_center.previews.refused')}</strong>
      <div>{t('import_center.previews.still_selected', { paths: cells.map(c => c.component).join(', ') })}</div>
      {failed && <div role="alert">{t('import_center.previews.errored')}</div>}
      <div class="ic-stopped-actions">
        <button type="button" class="btn sm primary" disabled={busy} aria-busy={busy} onClick={later}>{t('import_center.previews.later')}</button>
        {!selecting && <a class="btn sm" href={href(`/p/${project.id}/center/extras`)}>{t('import_center.previews.select')}</a>}
      </div>
    </div>
  </div>;
}
