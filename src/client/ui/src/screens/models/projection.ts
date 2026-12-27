import { ModelDefaultGroup as G, ModelWorkArea as A, ModelComplexity as C, ModelEffort,
  type ModelDefaultsEdit, type ModelEditorChoice, type ModelGroupSlot, type ModelLadder, type ModelSelection,
  type ModelWorkKey, type ResolvedModelDefaults } from '@lgtm/api/model_defaults';
import { areas, atScope, awaitingAssignment, configuredGroup, configuredLadder, groupOf, groups, keyId, modelName, sameLadder, slotFor, slotId, workLabel } from '../../model-policy';
import { HARNESSES } from '../../data';
import { t } from '../../texts';

export const harnessName = (id: string) => HARNESSES[id]?.name ?? id;
export const effortName = (s?: ModelSelection) => s ? (({ [ModelEffort.LOW]: t('models.label.low'), [ModelEffort.MEDIUM]: t('models.label.medium'), [ModelEffort.HIGH]: t('models.label.high'), [ModelEffort.FIXED]: t('models.label.fixed') } as Record<number, string>)[s.effort] ?? s.effortId) : '';
export const selectionId = (s?: ModelSelection) => s ? JSON.stringify([s.harness, s.modelId, s.canonicalModel, s.effort, s.effortId, s.launchTier]) : '';
export const sameModel = (a?: ModelSelection, b?: ModelSelection) => !!a && !!b && a.harness === b.harness && a.modelId === b.modelId;
export const selectionLabel = (s?: ModelSelection) => s ? t('models.choice.effort', { model: modelName(s.harness, s.modelId), effort: effortName(s) }) : t('models.projection.selection_label.no_model_set');
export interface Cell { id: string; key: ModelWorkKey; label: string; slot?: ModelGroupSlot }
export interface Row { id: string; label: string; cells: Cell[]; area: boolean }
export interface MatrixGroup { group: G; name: string; rows: Row[]; allLeads?: Cell; rule: string }
export function matrixGroups(view: ResolvedModelDefaults, leadAreas: boolean): MatrixGroup[] {
  const keys = view.previews.flatMap((p) => p.key ? [p.key] : []);
  return groups.map(([group, name]) => {
    const groupKeys = keys.filter((k) => groupOf(k) === group);
    const rows = new Map<string, Row>();
    for (const key of groupKeys) {
      // Lead role keys use NONE. ANY is the Leads group slot, not a role key.
      if (group === G.LEADS && !leadAreas && key.workArea !== A.NONE) continue;
      const id = `${key.workKind}/${key.workArea}`;
      const role = workLabel({ ...key, workArea: A.ANY, complexity: C.NONE });
      const label = group === G.LEADS ? [role, areas[key.workArea]].filter(Boolean).join(' · ') :
        group === G.SMALL_JOBS ? t('models.projection.matrix_groups.commit_and_pull_request_messages') : areas[key.workArea] || t('models.projection.matrix_groups.any_area');
      const row = rows.get(id) ?? { id, label, cells: [], area: group === G.LEADS && key.workArea !== A.NONE };
      row.cells.push({ id: keyId(key), key, label: group === G.SMALL_JOBS ? label : workLabel(key) });
      rows.set(id, row);
    }
    const slot = view.suggestedUpdates.find((s) => s.group === G.LEADS);
    return { group, name, rows: [...rows.values()], allLeads: group === G.LEADS && slot && groupKeys[0]
      ? { id: `group/${slotId(slot)}`, label: t('models.projection.matrix_groups.all_leads'), key: groupKeys[0], slot } : undefined,
      rule: group === G.TEST_WRITERS ? t('models.projection.matrix_groups.never_the_same_model_as_the') : group === G.REVIEWERS ? t('models.projection.matrix_groups.another_vendor_than_the_builder') : '' };
  });
}
export const orderOf = (view: ResolvedModelDefaults, cell: Cell) => cell.slot ? configuredGroup(view, cell.slot) : configuredLadder(view, cell.key);
export const suggestionFor = (view: ResolvedModelDefaults, cell: Cell) => view.suggestedUpdates.find((s) => slotId(s) === slotId(cell.slot ?? slotFor(cell.key)))?.ladder;
export const ownWork = (view: ResolvedModelDefaults, cell: Cell) => !cell.slot && view.local?.workOverrides.find((w) => keyId(w.key) === keyId(cell.key));
export const localCell = (view: ResolvedModelDefaults, cell: Cell) => cell.slot
  ? !!view.local?.groupSlots.some((s) => slotId(s) === slotId(cell.slot!)) : !!atScope(view.local, cell.key);
export const changedCell = (view: ResolvedModelDefaults, cell: Cell, scoped: boolean) => scoped ? localCell(view, cell) : !sameLadder(orderOf(view, cell).ladder, suggestionFor(view, cell));
export function dirtyCell(view: ResolvedModelDefaults, cell: Cell, edits: ModelDefaultsEdit[]) {
  return edits.some(({ change: c }) => {
    if (c.case === 'resetAll') return true;
    if (c.case === 'workOverride' || c.case === 'resetWork') return !cell.slot && keyId(c.case === 'workOverride' ? c.value.key : c.value) === keyId(cell.key);
    if (c.case === 'groupSlot' || c.case === 'resetGroup') return !ownWork(view, cell) && slotId(c.value) === slotId(cell.slot ?? slotFor(cell.key));
    return false;
  });
}
export const previewFor = (view: ResolvedModelDefaults, cell: Cell) => view.previews.find((p) => keyId(p.key) === keyId(cell.key));
export const awaitsAssignment = (view: ResolvedModelDefaults, cell: Cell) =>
  awaitingAssignment(previewFor(view, cell), orderOf(view, cell).ladder);

export const fallingBack = (view: ResolvedModelDefaults, cell: Cell) => {
  const resolution = previewFor(view, cell)?.resolution;
  return !!resolution && !awaitsAssignment(view, cell) && (!resolution.selection || resolution.rungRank > 1 || resolution.scopeFallbacks.length > 0);
};
/** Intersect server permissions for all work affected by this selection. Never infer eligibility here. */
export function choicesFor(view: ResolvedModelDefaults, cells: Cell[]): ModelEditorChoice[] {
  const previews = view.previews.filter((p) => p.key && cells.some((c) => c.slot ? slotId(slotFor(p.key!)) === slotId(c.slot) : keyId(p.key) === keyId(c.key)));
  const all = new Map<string, ModelEditorChoice>();
  for (const preview of previews) for (const c of preview.editorChoices) all.set(selectionId(c.selection), c);
  return [...all.values()].map((choice) => {
    const peers = previews.map((p) => p.editorChoices.find((c) => selectionId(c.selection) === selectionId(choice.selection)));
    if (peers.length && peers.every((c) => c?.allowed)) return choice;
    return { ...choice, allowed: false, unavailableReason: peers.find((c) => !c?.allowed)?.unavailableReason || t('models.projection.choices_for.studio_has_not_supplied_permission_for') };
  });
}
export function nearestEffort(choices: ModelEditorChoice[], current?: ModelSelection): ModelSelection | undefined {
  const allowed = choices.flatMap((c) => c.allowed && c.selection ? [c.selection] : []);
  return allowed.find((s) => current && s.effort === current.effort && s.effortId === current.effortId) ??
    allowed.sort((a, b) => Math.abs(a.effort - (current?.effort ?? ModelEffort.MEDIUM)) - Math.abs(b.effort - (current?.effort ?? ModelEffort.MEDIUM)))[0];
}
export function nextFallback(choices: ModelEditorChoice[], order?: ModelLadder) {
  const allowed = choices.filter((c) => c.allowed && c.selection);
  const unused = allowed.find((c) => !order?.rungs.some((r) => sameModel(r.selection, c.selection)));
  const first = unused ?? allowed[0];
  return allowed.find((c) => sameModel(c.selection, first?.selection) && c.selection?.effort === ModelEffort.MEDIUM)?.selection ?? first?.selection;
}
