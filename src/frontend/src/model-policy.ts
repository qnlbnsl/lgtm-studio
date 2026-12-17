// Display helpers for the server's model projections. Launch eligibility belongs to the server.
import { clone } from '@bufbuild/protobuf';
import { ModelComplexity as C, ModelDefaultGroup as G, ModelWorkArea as A, ModelWorkKind as K, ModelRejectionCode, type ModelLaunchPreview,
  ResolvedModelDefaultsSchema, type ModelDefaultsEdit, type ModelGroupSlot, type ModelLadder,
  type ModelWorkKey, type ResolvedModelDefaults, type ScopedModelOverrides, type ModelSelection,
} from '@lgtm/api/model_defaults';

export const groups = [[G.LEADS, 'Leads'], [G.BUILDERS, 'Builders'], [G.TEST_WRITERS, 'Test writers'],
  [G.REVIEWERS, 'Reviewers'], [G.SMALL_JOBS, 'Small jobs']] as const;
export const areas: Record<number, string> = { [A.NONE]: '', [A.ANY]: '', [A.CONTRACTS]: 'Contracts', [A.BACKEND]: 'Server logic',
  [A.MIGRATIONS]: 'Database migrations', [A.MOBILE_UI]: 'Website and mobile screens', [A.NATIVE_IOS]: 'Native Apple apps',
  [A.DEBUGGING]: 'Investigating a fault', [A.INFRA]: 'Infrastructure', [A.PLANNING]: 'Plans and architecture', [A.DOCS_RESEARCH]: 'Documentation and research' };
export const complexities: Record<number, string> = { [C.NONE]: '', [C.LOW]: 'Low', [C.MEDIUM]: 'Medium', [C.HIGH]: 'High' };
const kinds: Record<number, string> = { [K.REPOSITORY_AGENT]: 'Repository agent', [K.PROJECT_LEAD]: 'Project lead', [K.TEAM_LEAD]: 'Team lead',
  [K.BUILDER]: 'Builder', [K.TEST_WRITER]: 'Test writer', [K.REVIEWER]: 'Reviewer', [K.GIT_MESSAGES]: 'Git messages' };
export const keyId = (key?: Pick<ModelWorkKey, 'workKind' | 'workArea' | 'complexity'>) => key ? `${key.workKind}/${key.workArea}/${key.complexity}` : '';
export const slotId = (slot: Pick<ModelGroupSlot, 'group' | 'workArea' | 'complexity'>) => `${slot.group}/${slot.workArea}/${slot.complexity}`;
export const groupOf = (key: Pick<ModelWorkKey, 'workKind'>) => key.workKind >= K.REPOSITORY_AGENT && key.workKind <= K.TEAM_LEAD ? G.LEADS :
  (({ [K.BUILDER]: G.BUILDERS, [K.TEST_WRITER]: G.TEST_WRITERS, [K.REVIEWER]: G.REVIEWERS, [K.GIT_MESSAGES]: G.SMALL_JOBS } as Record<number, G>)[key.workKind] ?? G.UNSPECIFIED);
export const workLabel = (key: Pick<ModelWorkKey, 'workKind' | 'workArea' | 'complexity'>) =>
  [kinds[key.workKind], areas[key.workArea], complexities[key.complexity]].filter(Boolean).join(' · ');
export const slotLabel = (slot: Pick<ModelGroupSlot, 'group' | 'workArea' | 'complexity'>) =>
  [groups.find(([id]) => id === slot.group)?.[1], areas[slot.workArea], complexities[slot.complexity]].filter(Boolean).join(' · ');
export function slotFor(key: Pick<ModelWorkKey, 'workKind' | 'workArea' | 'complexity'>) {
  const group = groupOf(key);
  return { group, workArea: [G.LEADS, G.TEST_WRITERS, G.REVIEWERS].includes(group) ? A.ANY : key.workArea, complexity: key.complexity };
}
export function atScope(scope: ScopedModelOverrides | undefined, key: Pick<ModelWorkKey, 'workKind' | 'workArea' | 'complexity'>) {
  const work = scope?.workOverrides.find((w) => keyId(w.key) === keyId(key));
  if (work) return { ladder: work.ladder, scope: scope?.scope, work: true };
  const slot = scope?.groupSlots.find((s) => slotId(s) === slotId(slotFor(key)));
  return slot ? { ladder: slot.ladder, scope: scope?.scope, work: false } : undefined;
}
/** Show the configured ladder, including empty overrides. A preview separately explains eligibility fallback. */
export function configuredLadder(view: ResolvedModelDefaults, key: Pick<ModelWorkKey, 'workKind' | 'workArea' | 'complexity'>) {
  for (const scope of [view.local, ...view.inherited.filter((s) => s.scope?.target.case !== 'projectId')]) {
    const found = atScope(scope, key);
    if (found) return found;
  }
  return { ladder: view.suggestedUpdates.find((s) => slotId(s) === slotId(slotFor(key)))?.ladder, scope: undefined, work: false };
}
export function applyEdits(view: ResolvedModelDefaults, edits: readonly ModelDefaultsEdit[]): ResolvedModelDefaults {
  const next = clone(ResolvedModelDefaultsSchema, view);
  const local = next.local;
  if (!local) return next;
  for (const { change: c } of edits) {
    if (c.case === 'contextPolicy') local.contextPolicy = c.value;
    if (c.case === 'resetAll') { local.groupSlots = []; local.workOverrides = []; }
    if (c.case === 'groupSlot' || c.case === 'resetGroup') {
      local.groupSlots = local.groupSlots.filter((s) => slotId(s) !== slotId(c.value));
      if (c.case === 'groupSlot') local.groupSlots.push(c.value);
    }
    if (c.case === 'workOverride' || c.case === 'resetWork') {
      const key = c.case === 'workOverride' ? c.value.key : c.value;
      local.workOverrides = local.workOverrides.filter((w) => keyId(w.key) !== keyId(key));
      if (c.case === 'workOverride') local.workOverrides.push(c.value);
    }
  }
  return next;
}
const selectionIdentity = (s?: ModelSelection) => s && [s.harness, s.modelId, s.canonicalModel, s.effort, s.effortId, s.launchTier];
const ladderIdentity = (order?: ModelLadder) => order && JSON.stringify([
  order.rungs.map((r) => selectionIdentity(r.selection)),
  order.testCounterparts.map((rule) => [rule.builderCanonicalModel, rule.builderEffortId,
    order.rungs.findIndex((r) => r.rungId === rule.testRungId)]).sort(),
]);
export const sameLadder = (a?: ModelLadder, b?: ModelLadder) => ladderIdentity(a) === ladderIdentity(b);

// The mounted harness catalog supplies labels. Keeping the catalog here avoids
// coupling pure projection helpers to the browser's workspace and routing state.
let modelCatalog: Record<string, { modelLabels?: Record<string, string>; models: string[] }> = {};
const advertisedNames = new Map<string, string>();
export function setModelCatalog(catalog: typeof modelCatalog, names: ResolvedModelDefaults['modelNames'] = []) {
  modelCatalog = catalog;
  advertisedNames.clear();
  for (const { harness, modelId, label } of names) advertisedNames.set(`${harness}/${modelId}`, label);
}
export function modelName(harness: string, modelId: string): string {
  const label = advertisedNames.get(`${harness}/${modelId}`) ?? modelCatalog[harness]?.modelLabels?.[modelId];
  if (label) return label;
  if (modelCatalog[harness]?.models.includes(modelId) && /\s/.test(modelId)) return modelId;
  if (!/^[a-zA-Z]+[a-zA-Z0-9]*(?:[-.][a-zA-Z0-9]+)*$/.test(modelId)) return modelId;
  const readable = modelId.replace(/^(claude|anthropic|openai|google|meta|mistral)-/i, '')
    .replace(/(\d)-(\d)/g, '$1.$2').replace(/(\d)-(\d)/g, '$1.$2');
  return readable.split('-').map((word, i, words) => {
    if (word.toLowerCase() === 'gpt') return `GPT${words[i + 1] && /^\d/.test(words[i + 1]) ? '-' : ''}`;
    return word[0]!.toUpperCase() + word.slice(1);
  }).join(' ').replace(/GPT- /g, 'GPT-');
}

export function configuredGroup(view: ResolvedModelDefaults, slot: Pick<ModelGroupSlot, 'group' | 'workArea' | 'complexity'>) {
  for (const scope of [view.local, ...view.inherited.filter((s) => s.scope?.target.case !== 'projectId')]) {
    const group = scope?.groupSlots.find((s) => slotId(s) === slotId(slot));
    if (group) return { ladder: group.ladder, scope: scope?.scope };
  }
  return { ladder: view.suggestedUpdates.find((s) => slotId(s) === slotId(slot))?.ladder, scope: undefined };
}
/** Keep one final edit per key, within the contract's atomic batch limit. */
export function compactEdits(edits: readonly ModelDefaultsEdit[]) {
  const result = new Map<string, ModelDefaultsEdit>();
  for (const edit of edits) {
    const c = edit.change;
    if (c.case === 'resetAll') {
      const context = result.get('context');
      result.clear(); result.set('all', edit);
      if (context) result.set('context', context);
    }
    else if (c.case === 'contextPolicy') result.set('context', edit);
    else if (c.case === 'groupSlot' || c.case === 'resetGroup') result.set(`group/${slotId(c.value)}`, edit);
    else if (c.case === 'workOverride' || c.case === 'resetWork') result.set(`work/${keyId(c.case === 'workOverride' ? c.value.key : c.value)}`, edit);
  }
  return [...result.values()];
}

// A preview has no builder or reviewed author. Use the server's eligibility
// data to distinguish that missing context from a genuinely unavailable order.
export function awaitingAssignment(preview?: ModelLaunchPreview, order?: ModelLadder) {
  const result = preview?.resolution;
  if (!preview?.key || ![K.TEST_WRITER, K.REVIEWER].includes(preview.key.workKind) || !result || result.selection) return false;
  const unknown = [...result.rejections, ...result.scopeFallbacks.flatMap((item) => item.rejections)]
    .some((r) => r.code === ModelRejectionCode.UNKNOWN_IDENTITY);
  return unknown && !!order?.rungs.some((r) => r.selection && preview.editorChoices.some((c) =>
    c.allowed && JSON.stringify(selectionIdentity(c.selection)) === JSON.stringify(selectionIdentity(r.selection))));
}
