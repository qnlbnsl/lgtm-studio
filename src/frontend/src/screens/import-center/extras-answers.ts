// The real server settles the current question and commits the entire decision in one write.
import * as act from '../../actions';
import { update } from '../../lib';
import { finishImportExtras } from '../../server/settings';
import { t } from '../../texts';
import type { Project, State } from '../../types';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import type { ProductScope } from './extras-model';

/** Sample mode keeps its Products checklist in local requests. */
export function sampleProductScope(s: State, project: Project): ProductScope | undefined {
  const questions = s.requests.filter(r => r.project === project.id && r.kind === 'question' && r.importChoice === 'products');
  if (questions.some(r => r.status === 'open')) return { pending: true, paths: new Set(), shared: new Set() };
  const request = questions.filter(r => r.status === 'answered').sort((a, b) => b.createdAt - a.createdAt)[0];
  if (!request) return;
  const paths = new Set<string>(), shared = new Set<string>(), seen = new Set<string>();
  const add = (components: string[], selected: boolean) => {
    for (const path of new Set(components)) {
      if (seen.has(path)) shared.add(path);
      seen.add(path);
      if (selected) paths.add(path);
    }
  };
  const selected = new Set(request.answerOptionIds);
  if (!request.options?.length) return;
  request.options.forEach(o => add(o.paths ?? [], selected.has(o.id)));
  return { paths, shared, pending: false };
}

export type Decision = NonNullable<Project['importExtras']>;

export async function storeChoice(s: State, project: Project, extras: Decision): Promise<boolean> {
  if (s.server.agentMode) {
    try {
      const result = await finishImportExtras(project.id, extras);
      const cells = result.extras?.cells;
      return cells?.length === extras.cells.length && cells.every((cell, i) => {
        const sent = extras.cells[i];
        return cell.component === sent.component && cell.part === sent.part && cell.timing === sent.timing;
      });
    } catch { return false; }
  }
  if (project.importExtras) return false;
  const selected = (part: ImportPart) => extras.cells.filter(c => c.part === part && c.timing === Timing.NOW).map(c => c.component);
  const ui = selected(ImportPart.INTERFACE);
  const run = selected(ImportPart.TESTS).length > 0;
  for (const r of s.requests.filter(r => r.project === project.id && r.status === 'open' && r.kind === 'question')) {
    switch (r.importChoice) {
      case 'testing': act.answerRequest(r.id, run ? 'on' : 'off'); break;
      case 'previews': act.answerRequest(r.id, null, t(ui.length ? 'import_center.extras.sample_previews' : 'import_center.extras.answer_no_previews')); break;
      case 'coverage': act.answerRequest(r.id, null, ui.join(', ') || t('import_center.extras.answer_no_previews')); break;
      case 'design_source': act.answerRequest(r.id, r.options?.[ui.length ? 1 : 2]?.id ?? null); break;
    }
  }
  update(st => {
    const p = st.projects.find(x => x.id === project.id);
    if (p) p.importExtras = extras;
  });
  return true;
}
