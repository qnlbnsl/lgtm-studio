// How the Extras step answers the Import lead's questions about tests, design and previews, and stores the As you go
// choice. A selection of cells answers the questions the lead has open. The server's own answers are the option indexes
// of shapeImportForm in src/server/internal/requests/import_choice.go.
import * as act from '../../actions';
import { update } from '../../lib';
import { openRequests } from '../../data';
import { setProjectSettings } from '../../server/settings';
import { t } from '../../texts';
import type { Project, Request, State } from '../../types';
import { isServerRequest } from '../../thread';
import type { QuestionReply } from '../../server/requests';
import { create } from '@bufbuild/protobuf';
import { ImportExtraChoiceSchema } from '@lgtm/api/projects';
import type { ImportPart } from '@lgtm/api/checkouts';
import type { Item } from './extras-model';

/** What the owner chose to import up front. A choice of As you go or Skip extras imports nothing up front. */
export interface Scope { tests: boolean; screens: 'all' | 'some' | 'none'; names: string[] }
export const NOTHING: Scope = { tests: false, screens: 'none', names: [] };

/** The scope of a selection. Every component that has screens counts toward all of them. */
export function scopeOf(items: Item[], withScreens: string[]): Scope {
  const picked = items.filter(i => i.cap === 'ui').map(i => i.component.name);
  return {
    tests: items.some(i => i.cap === 'tests'),
    screens: !picked.length ? 'none' : picked.length === withScreens.length ? 'all' : 'some',
    names: picked,
  };
}

type Plan = { id: string; replies: QuestionReply[] } | { id: string; optionId: string | null; text?: string };

/** The answer to one open question, or none when the question is not about tests, design or previews. */
function planOf(r: Request, scope: Scope): Plan | undefined {
  const ui = scope.screens !== 'none';
  if (isServerRequest(r)) {
    const form = r.record.body.case === 'question' ? r.record.body.value : undefined;
    if (!form) return;
    const only = (index: number, text?: string): Plan => ({ id: r.id, replies: [{ options: [index], ...(text && { text }) }] });
    switch (form.importChoice) {
      case 'testing': return only(scope.tests ? 2 : 0);
      case 'coverage': return scope.screens === 'all' ? only(0) : scope.screens === 'some' ? only(2, t('import_center.extras.answer_some_screens', { names: scope.names.join(', ') })) : only(3);
      case 'design_source': return only(ui ? 1 : 2);
      case 'previews': return ui ? only(form.suggestedOptions[0] ?? 0) : { id: r.id, replies: [{ options: [], text: t('import_center.extras.answer_no_previews') }] };
      default: return;
    }
  }
  const options = r.options ?? [];
  const pick = (yes: boolean) => (yes ? options.find(o => o.primary) ?? options[0] : options[options.length - 1])?.id ?? null;
  switch (r.importChoice) {
    case 'testing': return { id: r.id, optionId: pick(scope.tests) };
    case 'previews': return { id: r.id, optionId: pick(ui) };
    case 'coverage': return { id: r.id, optionId: options[scope.screens === 'all' ? 0 : scope.screens === 'some' ? 2 : 3]?.id ?? null };
    case 'design_source': return { id: r.id, optionId: options[ui ? 1 : 2]?.id ?? null };
    default: return;
  }
}

/** Answers every question of the Import lead about tests, design and previews that is open. False when the server refused one. */
export async function answerLead(s: State, project: Project, scope: Scope): Promise<boolean> {
  const open = openRequests(s, { project: project.id }).filter(r => r.kind === 'question' && !!r.importChoice && r.status === 'open');
  let sent = true;
  for (const r of open) {
    const plan = planOf(r, scope);
    if (!plan) continue;
    if ('replies' in plan) { if (await act.answerQuestions(plan.id, plan.replies) === false) sent = false; }
    else if (plan.optionId !== null) act.answerRequest(plan.id, plan.optionId, plan.text);
  }
  return sent;
}

/** The owner's choice for one cell of the grid. */
export interface CellChoice { component: string; part: ImportPart; selected: boolean }

/**
 * Stores what the owner chose as settings of the import project, which unit 8 and the Import progress view read:
 * the As you go switches, and a choice for each cell that the owner saw (ProjectSettings.import_extras).
 */
export async function storeChoice(s: State, project: Project, tests: boolean, screens: boolean, cells: CellChoice[]): Promise<boolean> {
  if (!s.server.agentMode) {
    update(st => {
      const p = st.projects.find(x => x.id === project.id);
      if (p) { p.importTestsAsYouGo = tests; p.importScreensAsYouGo = screens; p.importExtras = cells; }
    });
    return true;
  }
  try {
    return !!await setProjectSettings(project.id, next => {
      next.importTestsAsYouGo = tests;
      next.importScreensAsYouGo = screens;
      next.importExtras = cells.map(c => create(ImportExtraChoiceSchema, c));
    });
  } catch { return false; }
}
