import { clone, create } from '@bufbuild/protobuf';
import { useEffect, useId, useMemo, useRef, useState } from 'preact/hooks';
import { ModelDefaultsEditSchema, ModelGroupSlotSchema, ModelLadderSchema, ModelLadderRungSchema,
  ModelOrigin, ModelWorkOverrideSchema, ModelGuideStatus, ModelEffort, ModelCapability,
  type ModelDefaultsEdit, type ModelGroupSlot, type ModelLadder, type ModelSelection,
  type ModelWorkKey, type ResolvedModelDefaults, type ModelGuideCell, type ModelResolution,
  type ModelDefaultsScope, type ModelEditorChoice,
} from '@lgtm/api/model_defaults';
import { HARNESSES } from '../data';
import { Dialog } from '../ui';
import { beforeRouteChange, href } from '../lib';
import { serviceSettings } from '../server/settings';
import { modelScope, useModelDefaults } from '../server/model-defaults';
import { applyEdits, atScope, configuredGroup, configuredLadder, groupOf, groups, keyId, sameLadder, slotFor, slotId, slotLabel, workLabel } from '../model-policy';
import type { State } from '../types';
import '../css/models.css';

const harnessName = (id: string) => HARNESSES[id]?.name ?? id;
const effortName = (s: ModelSelection) => (({ [ModelEffort.LOW]: 'Low', [ModelEffort.MEDIUM]: 'Medium', [ModelEffort.HIGH]: 'High', [ModelEffort.FIXED]: 'Fixed' } as Record<number, string>)[s.effort] ?? s.effortId);
const selectionLabel = (s?: ModelSelection) => s ? `${harnessName(s.harness)} · ${s.modelId} · ${effortName(s)} effort` : 'No configured model.';
const originLabel = (origin: ModelOrigin) => (({ [ModelOrigin.EVALUATION]: 'Studio evaluation', [ModelOrigin.OWNER_PREFERENCE]: 'Owner preference',
  [ModelOrigin.INITIAL_FILL]: "Prefilled from Studio’s list", [ModelOrigin.USER_EDIT]: 'Your override', [ModelOrigin.PROFILE]: 'Approved profile' } as Record<number, string>)[origin] ?? 'Group choice');
function scopeName(s: State, scope?: ModelDefaultsScope) {
  const t = scope?.target;
  return t?.case === 'projectId' ? `project “${s.projects.find((p) => p.id === t.value)?.name || t.value}”` :
    t?.case === 'repositoryId' ? `repository “${s.repos.find((r) => r.id === t.value)?.name || t.value}”` : t?.case === 'serviceId' ? 'service defaults' : 'Studio’s shipped ladder';
}
function Ladder({ ladder }: { ladder?: ModelLadder }) {
  return ladder?.rungs.length ? <ol class="model-ladder">{ladder.rungs.map((r) => <li key={r.rungId}>
    <strong>{selectionLabel(r.selection)}</strong>
    <span class="model-meta">{originLabel(r.origin || ladder.origin)}{r.provisional && ' · Provisional'}</span>
  </li>)}</ol> : <p>This level has no configured model.</p>;
}
function Preview({ s, value, dirty }: { s: State; value?: ModelResolution; dirty: boolean }) {
  if (!value) return <p>Reading model availability…</p>;
  const machine = s.machines.find((m) => m.id === value.placement?.machineId)?.name ?? value.placement?.machineId;
  return <div class="model-preview">
    {dirty && <p>Saved preview. Save this draft to refresh availability.</p>}
    {value.scopeFallbacks.map((fallback, i) => <div key={i}>
      <p>Unusable override from {scopeName(s, fallback.source?.scope)}.</p>
      <ul>{fallback.rejections.map((r, j) => <li key={j}>{r.rank > 0 && `Rung ${r.rank}: `}{r.detail || 'No eligible choice.'}</li>)}</ul>
    </div>)}
    {!!value.scopeFallbacks.length && <p>Using fallback from {scopeName(s, value.winningSource?.scope)}. A real fallback raises an attention item.</p>}
    {!!value.rejections.length && <ul>{value.rejections.map((r, i) => <li key={i}>Rung {r.rank}: {r.detail || 'This choice is unavailable.'}</li>)}</ul>}
    {value.selection ? <p>Studio would use {harnessName(value.selection.harness)}, {value.selection.modelId}, at {effortName(value.selection).toLowerCase()} effort, rung {value.rungRank}, on {machine}{value.placement?.signInId ? `, account ${value.placement.signInId}` : ''}.</p>
      : <p>Studio cannot start this work. Sign in to an eligible agent or add a usable rung.</p>}
    {!!value.unavailableShippedSuggestions.length && <ul>{value.unavailableShippedSuggestions.map((r, i) => <li key={i}>{r.detail || 'A shipped suggestion is unavailable.'}</li>)}</ul>}
  </div>;
}
function GuideCell({ cell, choices }: { cell?: ModelGuideCell; choices?: ModelEditorChoice[] }) {
  const best = cell?.best?.selection;
  const availability = choices?.find((c) => selectionLabel(c.selection) === selectionLabel(best));
  return <div class="model-cell"><strong>{cell?.best?.selection ? selectionLabel(cell.best.selection) : 'Not evaluated'}</strong>
    {best && !!choices?.length && !availability?.allowed && <span>Unavailable now: {availability?.unavailableReason || 'This choice is not offered for this work.'}</span>}
    {cell?.status === ModelGuideStatus.EVALUATED_PROVISIONAL && <span>Provisional</span>}
    {cell && (cell.limitation || cell.evidenceIds.length > 0) && <details><summary>Evidence</summary>
      {cell.limitation && <p>{cell.limitation}</p>}<p>{cell.evidenceIds.join(', ')}</p>
    </details>}
  </div>;
}
interface Editor { title: string; ladder: ModelLadder; slots?: ModelGroupSlot[]; key?: ModelWorkKey }
const capabilityName = (tag: ModelCapability) => ({ [ModelCapability.WRITES_CODE]: 'Writes code', [ModelCapability.WRITES_TESTS]: 'Writes tests',
  [ModelCapability.WRITES_MESSAGES]: 'Writes messages', [ModelCapability.READ_ONLY_SCOUTING]: 'Read-only scouting',
  [ModelCapability.COORDINATES]: 'Coordinates', [ModelCapability.REVIEWS]: 'Reviews', [ModelCapability.UNSPECIFIED]: 'Unknown capability' })[tag] ?? 'Unknown capability';
function editorChoices(edit: Editor, view: ResolvedModelDefaults): ModelEditorChoice[] {
  const previews = view.previews.filter((p) => edit.key ? keyId(p.key) === keyId(edit.key) :
    p.key && edit.slots?.some((s) => slotId(s) === slotId(slotFor(p.key!))));
  // A group choice must be permitted for every slot it changes. Missing permission never allows it.
  return (previews[0]?.editorChoices ?? []).map((choice) => {
    const peers = previews.map((p) => p.editorChoices.find((c) => selectionLabel(c.selection) === selectionLabel(choice.selection)));
    const unavailable = peers.find((c) => !c?.allowed);
    return peers.every((c) => c?.allowed) ? choice : { ...choice, allowed: false,
      unavailableReason: unavailable?.unavailableReason || 'Studio has not supplied permission for this work.' };
  });
}
function LadderEditor({ edit, view, onApply, onClose, onDirty }: { edit: Editor; view: ResolvedModelDefaults;
  onApply: (edits: ModelDefaultsEdit[]) => void; onClose: () => void; onDirty: (dirty: boolean) => void }) {
  const [ladder, setLadder] = useState(() => clone(ModelLadderSchema, edit.ladder));
  const [pick, setPick] = useState('');
  const id = useId();
  useEffect(() => { onDirty(!sameLadder(ladder, edit.ladder)); }, [ladder, edit.ladder]);
  const choices = editorChoices(edit, view);
  const options = choices.flatMap((c) => c.allowed && c.selection ? [c.selection] : []);
  const optionLabel = (c: ModelEditorChoice) => `${selectionLabel(c.selection)}${c.allowed ? '' : ` · ${c.unavailableReason || 'Unavailable'}`}`;
  const change = (fn: (next: ModelLadder) => void) => setLadder((old) => { const next = clone(ModelLadderSchema, old); fn(next); return next; });
  const group = edit.slots?.[0]?.group;
  const overrides = view.local?.workOverrides.filter((w) => w.key && groupOf(w.key) === group) ?? [];
  const inheriting = view.previews.flatMap((p) => p.key && groupOf(p.key) === group && !overrides.some((w) => keyId(w.key) === keyId(p.key)) ? [workLabel(p.key)] : []);
  const masked = view.inherited.filter((scope) => scope.scope?.target.case !== 'projectId').flatMap((scope) =>
    [...scope.workOverrides.filter((w) => w.key && groupOf(w.key) === group).map((w) => workLabel(w.key!)),
      ...scope.groupSlots.filter((slot) => slot.group === group).map(slotLabel)]);
  const apply = () => {
    const edits = edit.key ? [create(ModelDefaultsEditSchema, { change: { case: 'workOverride', value: create(ModelWorkOverrideSchema, { key: edit.key, ladder }) } })]
      : edit.slots!.map((slot) => create(ModelDefaultsEditSchema, { change: { case: 'groupSlot', value: create(ModelGroupSlotSchema, { ...slot, ladder }) } }));
    onApply(edits);
  };
  const close = () => { if (sameLadder(ladder, edit.ladder) || confirm('Discard this ladder edit?')) onClose(); };
  return <Dialog title={`Edit ${edit.title}`} size="model-editor" onClose={close} foot={<>
    <button type="button" class="btn" onClick={close}>Cancel</button><button type="button" class="btn primary" onClick={apply}>Apply to draft</button>
  </>}>
    {edit.slots && <details open><summary>Slots that will change</summary><ul>{edit.slots.map((slot) => <li key={slotId(slot)}>{slotLabel(slot)}</li>)}</ul></details>}
    <ol class="model-edit-rungs">{ladder.rungs.map((r, i) => <li key={r.rungId}>
      <div class="field"><label for={`${id}-${i}-model`}>Model for {edit.title}, rung {i + 1}</label>
        <select class="select" id={`${id}-${i}-model`} value={selectionLabel(r.selection)} onChange={(e) => {
          const selected = options.find((s) => selectionLabel(s) === e.currentTarget.value);
          if (selected) change((next) => { next.rungs[i]!.selection = { ...selected }; next.rungs[i]!.origin = ModelOrigin.USER_EDIT; });
        }}>
          {!choices.some((c) => selectionLabel(c.selection) === selectionLabel(r.selection)) && <option disabled value={selectionLabel(r.selection)}>{selectionLabel(r.selection)} · Saved choice, currently unavailable</option>}
          {choices.map((c) => <option key={selectionLabel(c.selection)} value={selectionLabel(c.selection)} disabled={!c.allowed}>{optionLabel(c)}</option>)}
        </select>
      </div>
      <div class="field"><label for={`${id}-${i}-effort`}>Effort for {edit.title}, rung {i + 1}</label>
        <select class="select" id={`${id}-${i}-effort`} value={r.selection?.effortId} onChange={(e) => {
          const selected = options.find((s) => s.harness === r.selection?.harness && s.modelId === r.selection?.modelId && s.effortId === e.currentTarget.value);
          if (selected) change((next) => { next.rungs[i]!.selection = { ...selected }; });
        }}>
          {!choices.some((c) => selectionLabel(c.selection) === selectionLabel(r.selection)) && <option disabled value={r.selection?.effortId}>{effortName(r.selection!)}</option>}
          {choices.filter((c) => c.selection?.harness === r.selection?.harness && c.selection?.modelId === r.selection?.modelId)
            .map((c) => <option value={c.selection!.effortId} disabled={!c.allowed}>{effortName(c.selection!)}{!c.allowed && ` · ${c.unavailableReason || 'Unavailable'}`}</option>)}
        </select>
      </div>
      {!options.some((s) => selectionLabel(s) === selectionLabel(r.selection)) && <p>{choices.find((c) => selectionLabel(c.selection) === selectionLabel(r.selection))?.unavailableReason || 'This model is not currently offered by a signed-in agent.'} Your saved choice remains.</p>}
      <div class="model-controls">
        <button type="button" class="btn" disabled={i === 0} aria-label={`Move up: ${edit.title}, rung ${i + 1}`} onClick={() => change((next) => { [next.rungs[i - 1], next.rungs[i]] = [next.rungs[i]!, next.rungs[i - 1]!]; })}>Move up</button>
        <button type="button" class="btn" disabled={i === ladder.rungs.length - 1} aria-label={`Move down: ${edit.title}, rung ${i + 1}`} onClick={() => change((next) => { [next.rungs[i + 1], next.rungs[i]] = [next.rungs[i]!, next.rungs[i + 1]!]; })}>Move down</button>
        <button type="button" class="btn" aria-label={`Remove: ${edit.title}, rung ${i + 1}`} onClick={() => change((next) => { next.rungs.splice(i, 1); })}>Remove</button>
      </div>
    </li>)}</ol>
    {!ladder.rungs.length && <p>This override has no configured model. Studio will try the next scope.</p>}
    <div class="field"><label for={id + '-add'}>Add a model to {edit.title}</label>
      <select class="select" id={id + '-add'} value={pick} onChange={(e) => setPick(e.currentTarget.value)}><option value="">Choose a model</option>
        {choices.map((c) => <option value={selectionLabel(c.selection)} disabled={!c.allowed}>{optionLabel(c)}</option>)}
      </select>
      <button type="button" class="btn" disabled={!pick || ladder.rungs.length >= 32} onClick={() => {
        const selection = options.find((s) => selectionLabel(s) === pick);
        if (selection) change((next) => { next.rungs.push(create(ModelLadderRungSchema, { rungId: `user-${crypto.randomUUID()}`, selection, origin: ModelOrigin.USER_EDIT })); });
      }}>Add rung</button>
    </div>
    {!choices.length && <p>Studio has not supplied any permitted choices for this work.</p>}
    <details><summary>Choice capabilities and availability</summary><ul>{choices.map((c) => <li key={selectionLabel(c.selection)}>
      {selectionLabel(c.selection)}. Tags: {c.capabilities.map(capabilityName).join(', ') || 'None supplied'}. {c.allowed ? 'Available for this work.' : c.unavailableReason || 'Unavailable.'}
    </li>)}</ul></details>
    <p>Studio rechecks capability tags, effort limits, and availability when you save.</p>
    {edit.slots && <div class="model-change-preview" aria-label="Group change preview">
      <details><summary>Inherited work that will change ({inheriting.length})</summary><ul>{inheriting.map((name) => <li key={name}>{name}</li>)}</ul></details>
      <h3>Preserved overrides</h3>{overrides.length ? <ul>{overrides.map((w) => <li key={keyId(w.key)}>{workLabel(w.key!)}</li>)}</ul> : <p>No explicit work overrides.</p>}
      {!!masked.length && <details><summary>Lower-scope choices that remain stored</summary><ul>{masked.map((name, i) => <li key={i}>{name}</li>)}</ul></details>}
    </div>}
  </Dialog>;
}

export function ModelsPage({ s, projectId, repositoryId, onBack, onContinue }: { s: State; projectId?: string; repositoryId?: string;
  onBack?: () => void; onContinue?: () => void }) {
  const [machineId, setMachineId] = useState('');
  const [previewProject, setPreviewProject] = useState('');
  const target = useMemo(() => modelScope(projectId, repositoryId), [projectId, repositoryId]);
  const model = useModelDefaults(target, machineId, previewProject);
  const [guideFilter, setGuideFilter] = useState('');
  const [defaultFilter, setDefaultFilter] = useState('');
  const [leadAreas, setLeadAreas] = useState(false);
  const [expand, setExpand] = useState(false);
  const [changedOnly, setChangedOnly] = useState(false);
  const [edit, setEdit] = useState<Editor>();
  const [editorDirty, setEditorDirty] = useState(false);
  const [compare, setCompare] = useState(false);
  const [conflicts, setConflicts] = useState(false);
  const [accepted, setAccepted] = useState<string[]>([]);
  const [reset, setReset] = useState(false);
  const [inherit, setInherit] = useState<{ title: string; key: ModelWorkKey; edits: ModelDefaultsEdit[] }>();
  const [saved, setSaved] = useState(false);
  const base = model.base;
  // Refresh untouched suggestions while retaining the draft’s original write revisions.
  const live = model.latest ?? base;
  const view = base && applyEdits({ ...base, suggestedUpdates: live?.suggestedUpdates ?? base.suggestedUpdates, previews: live?.previews ?? base.previews }, model.edits);
  const keys = live?.previews.flatMap((p) => p.key ? [p.key] : []) ?? [];
  const dirty = model.edits.length > 0;
  const unsavedChanges = useRef(false);
  unsavedChanges.current = dirty || editorDirty || !!model.pending;
  const slots = view?.suggestedUpdates ?? [];
  const machine = s.machines.filter((m) => m.status === 'online' || m.id === machineId);
  const project = s.projects.find((p) => p.id === projectId);
  const repo = s.repos.find((r) => r.id === repositoryId);
  const scopeKind = projectId ? 'project' : repositoryId ? 'repository' : 'service';
  const visibleKeys = keys.filter((k) => leadAreas || k.workKind > 3 || k.workArea === 1);
  const matches = (k: ModelWorkKey, filter: string) => workLabel(k).toLowerCase().includes(filter.toLowerCase());
  const filterKeys = visibleKeys.filter((k) => matches(k, guideFilter));
  useEffect(() => {
    if (!dirty && !editorDirty && !model.pending) return;
    const before = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = ''; };
    const navigate = (event: MouseEvent) => {
      const anchor = (event.target as Element)?.closest?.('a[href]');
      if (anchor && unsavedChanges.current) {
        if (model.saving || model.pending) { event.preventDefault(); event.stopImmediatePropagation(); return; }
        if (confirm('Discard unsaved model choices before leaving this scope?')) { unsavedChanges.current = false; model.discard(); setEdit(undefined); setEditorDirty(false); }
        else { event.preventDefault(); event.stopImmediatePropagation(); }
      }
    };
    const here = location.hash;
    const hereState = history.state;
    const removeGuard = beforeRouteChange(() => {
      if (location.hash === here || !unsavedChanges.current) return true;
      if (!model.saving && !model.pending && confirm('Discard unsaved model choices before leaving this scope?')) { unsavedChanges.current = false; model.discard(); setEdit(undefined); setEditorDirty(false); return true; }
      history.replaceState(hereState, '', here);
      return false;
    });
    addEventListener('beforeunload', before);
    document.addEventListener('click', navigate, true);
    return () => { removeEventListener('beforeunload', before); document.removeEventListener('click', navigate, true); removeGuard(); };
  }, [dirty, editorDirty, model.saving, model.pending, target]);
  const stage = (edits: ModelDefaultsEdit[]) => { model.stage(edits); setSaved(false); setEdit(undefined); setEditorDirty(false); };
  const save = async () => {
    const initialFill = !!onContinue && scopeKind === 'service' && !serviceSettings()?.settings.modelDefaults?.initialSignInSnapshotId;
    const ok = await model.save(initialFill);
    if (ok) { setSaved(true); onContinue?.(); }
  };
  const open = (title: string, ladder?: ModelLadder, selectedSlots?: ModelGroupSlot[], key?: ModelWorkKey) => { setEditorDirty(false); setEdit({ title, ladder: ladder ? clone(ModelLadderSchema, ladder) : create(ModelLadderSchema), slots: selectedSlots, key }); };
  const label = (key: ModelWorkKey, isGroup = false) => {
    if (!view) return '';
    const own = isGroup ? (view.local?.groupSlots.some((s) => slotId(s) === slotId(slotFor(key))) ? { work: false, ladder: configuredGroup(view, slotFor(key)).ladder } : undefined) : atScope(view.local, key);
    const configured = isGroup ? configuredGroup(view, slotFor(key)) : configuredLadder(view, key);
    const group = groups.find(([id]) => id === groupOf(key))?.[1];
    if (own && (isGroup || own.work)) return scopeKind === 'service' ? originLabel(own.ladder?.origin ?? ModelOrigin.USER_EDIT) : `Overridden for this ${scopeKind}`;
    if (own) return `Inherits from this ${scopeKind}’s ${group}`;
    return `Inherits from ${scopeName(s, configured.scope)}${scopeKind === 'service' ? ` · ${group}` : ''}`;
  };
  const changedSlots = slots.filter((slot) => !sameLadder(view?.local?.groupSlots.find((own) => slotId(own) === slotId(slot))?.ladder, slot.ladder));
  return <fieldset class="models-page" aria-label="Model choices" disabled={model.saving} aria-busy={model.saving}>
    <header class="model-heading"><h1 class="gs-title">Models for your work</h1>
      <p>Guide shows Studio’s evaluation. Defaults sets what Studio launches.</p>
      {(projectId || repositoryId) && <strong>{projectId ? `Project: ${project?.name || projectId}` : `Repository: ${repo?.name || repositoryId}`}</strong>}
      <details><summary>Based on Studio’s model evaluation · {live?.sources?.listVersion || 'Loading'}</summary>
        <p>The list records reviewed recommendations. Provisional choices have limited evidence. Unevaluated work has no guessed winner.</p>
      </details>
    </header>
    {(machine.length > 1 || machineId) && <div class="field"><label for="models-machine">On machine</label><select id="models-machine" class="select" value={machineId} onChange={(e) => setMachineId(e.currentTarget.value)}>
      <option value="">Any eligible machine</option>{machineId && !machine.some((m) => m.id === machineId) && <option value={machineId}>Disconnected machine</option>}{machine.map((m) => <option value={m.id} disabled={m.status !== 'online'}>{m.name}{m.status !== 'online' ? ' · Disconnected' : ''}</option>)}
    </select></div>}
    {repositoryId && <div class="field"><label for="models-project">Preview in project</label><select id="models-project" class="select" value={previewProject} onChange={(e) => setPreviewProject(e.currentTarget.value)}>
      <option value="">Repository only</option>{s.projects.filter((p) => p.repo === repositoryId).map((p) => <option value={p.id}>{p.name}</option>)}
    </select>{previewProject && <p>Previewing project: {s.projects.find((p) => p.id === previewProject)?.name || previewProject}</p>}</div>}
    {model.error && <div role="alert"><p>{model.error}</p><button class="btn" type="button" onClick={model.refresh}>Refresh</button><button class="btn" type="button" onClick={() => setConflicts(true)}>Review latest choices</button></div>}
    {model.pending && !model.saving && <p role="status">The save outcome is unknown. Try again to recover the original save before editing or discarding this draft.</p>}
    {model.changedElsewhere && <p role="alert">Model settings changed elsewhere. Your draft remains. Review the latest choices before saving. <button type="button" class="btn" onClick={() => setConflicts(true)}>Review latest choices</button></p>}
    {!live && <p role="status">Reading the models your agents offer…</p>}
    <section aria-label="Guide" class="model-section">
      <div class="model-section-head"><h2>Guide</h2><button class="btn" type="button" onClick={() => { setExpand(true); setLeadAreas(true); }}>Expand all</button></div>
      <label class="field">Filter Guide by work<input class="input" type="search" value={guideFilter} onInput={(e) => setGuideFilter(e.currentTarget.value)} /></label>
      <label class="model-check"><input type="checkbox" checked={leadAreas} onChange={(e) => setLeadAreas(e.currentTarget.checked)} />Show lead work areas</label>
      {live && !live.signedInHarnesses.length ? <p>Sign in to an agent to see its evaluation.</p> : <>
        <div class="model-guide-table"><table class="table"><thead><tr><th scope="col">Kind of work</th>{live?.signedInHarnesses.map((h) => <th scope="col">{harnessName(h)}</th>)}</tr></thead>
          <tbody>{filterKeys.map((k) => <tr key={keyId(k)}><th scope="row">{workLabel(k)}</th>{live?.signedInHarnesses.map((h) => <td><GuideCell choices={live.previews.find((p) => keyId(p.key) === keyId(k))?.editorChoices} cell={live.guide.find((c) => c.harness === h && keyId(c.key) === keyId(k))} /></td>)}</tr>)}</tbody>
        </table></div>
        <div class="model-guide-cards">{filterKeys.map((k) => <details key={keyId(k)} open={expand || k.workKind <= 3}><summary>{workLabel(k)}</summary>
          {live?.signedInHarnesses.map((h) => <div class="model-guide-line"><b>{harnessName(h)}</b><GuideCell choices={live.previews.find((p) => keyId(p.key) === keyId(k))?.editorChoices} cell={live.guide.find((c) => c.harness === h && keyId(c.key) === keyId(k))} /></div>)}
        </details>)}</div>
      </>}
    </section>
    <section aria-label="Defaults" class="model-section">
      <div class="model-section-head"><h2>Defaults</h2><button type="button" class="btn" onClick={() => { setExpand(true); setLeadAreas(true); }}>Expand all</button></div>
      <label class="field">Filter Defaults by work<input class="input" type="search" value={defaultFilter} onInput={(e) => setDefaultFilter(e.currentTarget.value)} /></label>
      {!onContinue && <label class="model-check"><input type="checkbox" checked={changedOnly} onChange={(e) => setChangedOnly(e.currentTarget.checked)} />Changed from Studio’s suggestions</label>}
      <p role="status">{dirty ? `${model.edits.length} unsaved ${model.edits.length === 1 ? 'change' : 'changes'}.` : saved ? 'Model choices saved.' : 'No unsaved changes.'}</p>
      {live && !live.signedInHarnesses.length && <p>No eligible rungs can be prefilled. You can continue to repository setup.</p>}
      <fieldset class="model-draft-controls" disabled={model.saving || !!model.pending}>
      {view && groups.map(([group, name]) => {
        const groupKeys = visibleKeys.filter((k) => groupOf(k) === group);
        const shownKeys = groupKeys.filter((k) => matches(k, defaultFilter) && (!changedOnly || !sameLadder(configuredLadder(view, k).ladder, slots.find((slot) => slotId(slot) === slotId(slotFor(k)))?.ladder)));
        if ((defaultFilter || changedOnly) && !shownKeys.length) return null;
        const groupSlots = slots.filter((slot) => slot.group === group);
        const firstKey = groupKeys[0];
        if (!firstKey) return null;
        const ownSlots = view.local?.groupSlots.filter((slot) => slot.group === group) ?? [];
        const overrides = view.local?.workOverrides.filter((w) => w.key && groupOf(w.key) === group) ?? [];
        const groupLadder = groupSlots[0] && configuredGroup(view, groupSlots[0]).ladder;
        return <details class="model-group" open={expand || group === 1 || !!defaultFilter || changedOnly} key={group}>
          <summary><h3>{name}</h3><span>{groupKeys.length - overrides.length} inherited kinds of work · {overrides.length} explicit work overrides</span></summary>
          <div role="group" aria-label={name}>
            <p>{ownSlots.length ? scopeKind === 'service' ? originLabel(ownSlots[0]?.ladder?.origin ?? ModelOrigin.USER_EDIT) : `Overridden for this ${scopeKind}` : (scopeKind === 'service' && !view.local?.groupSlots.length ? 'Prefilled from Studio’s list' : `Inherits from ${scopeName(s, groupSlots[0] && configuredGroup(view, groupSlots[0]).scope)}`)}</p>
            {!model.readOnly && <div class="model-controls"><button class="btn" type="button" onClick={() => open(name, groupLadder, groupSlots)} aria-label={`${ownSlots.length || scopeKind === 'service' ? 'Edit' : 'Override'} group: ${name}`}>{ownSlots.length || scopeKind === 'service' ? 'Edit group' : 'Override group'}</button>
              {!!ownSlots.length && scopeKind !== 'service' && <button class="btn" type="button" onClick={() => setInherit({ title: name, key: firstKey, edits: ownSlots.map((slot) => create(ModelDefaultsEditSchema, { change: { case: 'resetGroup', value: slot } })) })} aria-label={`Inherit group: ${name}`}>Inherit</button>}
              <button class="btn" type="button" onClick={() => { setAccepted(groupSlots.map(slotId)); setCompare(true); }}>Use Studio’s suggestions</button>
            </div>}
            <p>Required capability tags: {({ 1: 'Coordinates', 2: 'Writes code, or read-only scouting for a read-only task', 3: 'Writes tests', 4: 'Reviews', 5: 'Writes messages' } as Record<number, string>)[group]}.</p>
            {group === 3 && <p>The test writer uses a different model from the builder. Studio checks this when it pairs the tasks.</p>}
            {group === 4 && <p>Reviews require another vendor by default. An exception applies only to its recorded scope.</p>}
            {group === 5 && <p>This ladder chooses one writer for commit and pull request messages.</p>}
            {groupSlots.length === 1 && <><Ladder ladder={groupLadder} />
            <Preview s={s} value={live?.previews.find((p) => keyId(p.key) === keyId(firstKey))?.resolution} dirty={dirty} /></>}
            {groupSlots.length > 1 && <details open={expand || !!defaultFilter || changedOnly}><summary>Classification slots</summary>{groupSlots.map((slot) => {
              const key = keys.find((key) => slotId(slotFor(key)) === slotId(slot))!;
              return <div class="model-work" key={slotId(slot)}><h4>{slotLabel(slot)}</h4><p>{label(key, true)}</p>
                <Ladder ladder={configuredGroup(view, slot).ladder} />
                <Preview s={s} value={live?.previews.find((p) => keyId(p.key) === keyId(key))?.resolution} dirty={dirty} />
                {!model.readOnly && <button class="btn" type="button" aria-label={`Edit slot: ${slotLabel(slot)}`} onClick={() => open(slotLabel(slot), configuredGroup(view, slot).ladder, [slot])}>Edit slot</button>}
              </div>;
            })}</details>}
            <details open={expand || group === 1}><summary>Kinds of work</summary>{group === 1 && !leadAreas && <button type="button" class="btn" onClick={() => setLeadAreas(true)}>Show lead work-area overrides</button>}{shownKeys.map((key) => {
              const configured = configuredLadder(view, key);
              const own = view.local?.workOverrides.find((w) => keyId(w.key) === keyId(key));
              return <div class="model-work" key={keyId(key)}><h4>{workLabel(key)}</h4><p>{label(key)}</p>
                {own && <Ladder ladder={own.ladder} />}
                {!model.readOnly && <div class="model-controls"><button class="btn" type="button" aria-label={`${own ? 'Edit' : 'Override this work'}: ${workLabel(key)}`} onClick={() => open(workLabel(key), configured.ladder, undefined, key)}>{own ? 'Edit override' : 'Override this work'}</button>
                  {own && <button class="btn" type="button" onClick={() => setInherit({ title: workLabel(key), key, edits: [create(ModelDefaultsEditSchema, { change: { case: 'resetWork', value: key } })] })} aria-label={`Use group default: ${workLabel(key)}`}>Use group default</button>}
                </div>}
                <Preview s={s} value={live?.previews.find((p) => keyId(p.key) === keyId(key))?.resolution} dirty={dirty} />
              </div>;
            })}</details>
            {previewProject && <p>The project’s eligible override takes precedence. The repository ladder remains stored.</p>}
          </div>
        </details>;
      })}
      {!onContinue && view && !model.readOnly && <div class="model-controls">
        <button type="button" class="btn" onClick={() => { setAccepted(changedSlots.map(slotId)); setCompare(true); }}>Compare with Studio’s suggestions</button>
        <button type="button" class="btn" onClick={() => setReset(true)}>{scopeKind === 'service' ? 'Use all Studio suggestions' : 'Inherit all'}</button>
        {scopeKind === 'service' && <button type="button" class="btn" disabled={model.saving || dirty} onClick={() => void model.save(false, true)}>Acknowledge list version</button>}
      </div>}
      </fieldset>
    </section>
    <div class="model-footer">
      {onBack && <button type="button" class="btn" onClick={onBack}>Back</button>}
      {dirty && <button class="btn" type="button" disabled={model.saving || !!model.pending} onClick={() => { if (confirm('Discard unsaved model choices?')) model.discard(); }}>Discard draft</button>}
      {view && !model.readOnly && (!onContinue || !!live?.signedInHarnesses.length) && <button type="button" class="btn primary" disabled={model.saving || (model.changedElsewhere && !model.pending) || (!onContinue && !dirty && !model.pending)} onClick={() => void save()}>
        {onContinue ? dirty ? 'Save and continue' : 'Keep defaults and continue' : 'Save model choices'}
      </button>}
      {onContinue && (model.error || !live || !live.signedInHarnesses.length) && <button type="button" class="btn" onClick={onContinue}>Continue without changing models</button>}
      {!onContinue && <a class="link" href={href('/harnesses')}>Manage agent sign-ins</a>}
    </div>
    {edit && view && <LadderEditor key={edit.title} edit={edit} view={view} onApply={stage} onDirty={setEditorDirty} onClose={() => { setEdit(undefined); setEditorDirty(false); }} />}
    {compare && view && <Dialog title="Compare Studio’s suggestions" size="model-editor" onClose={() => setCompare(false)} foot={<>
      <button class="btn" type="button" onClick={() => setCompare(false)}>Cancel</button><button class="btn primary" type="button" disabled={!accepted.length} onClick={() => {
        stage(slots.filter((slot) => accepted.includes(slotId(slot))).map((slot) => create(ModelDefaultsEditSchema, { change: { case: 'groupSlot', value: slot } }))); setCompare(false);
      }}>Accept selected suggestions</button></>}>
      <p>Guide already reflects the current evaluation. Saved ladders change only after you accept and save.</p>
      <p>Explicit work overrides remain unchanged.</p>
      {slots.map((slot) => <div class="model-comparison" key={slotId(slot)}><label class="model-check"><input type="checkbox" checked={accepted.includes(slotId(slot))} onChange={(e) => setAccepted((old) => e.currentTarget.checked ? [...old, slotId(slot)] : old.filter((id) => id !== slotId(slot)))} />{slotLabel(slot)}</label>
        <h3>Saved ladder</h3><Ladder ladder={configuredGroup(view, slot).ladder} />
        <h3>Studio’s suggestion</h3><Ladder ladder={slot.ladder} />
      </div>)}
      {!!view.local?.workOverrides.length && <><h3>Preserved work overrides</h3><ul>{view.local.workOverrides.map((w) => <li>{workLabel(w.key!)}</li>)}</ul></>}
    </Dialog>}
    {conflicts && view && model.latest && <Dialog title="Review model changes" size="model-editor" onClose={() => setConflicts(false)} foot={<>
      <button type="button" class="btn" onClick={() => setConflicts(false)}>Cancel</button>
      <button type="button" class="btn" disabled={!!model.pending} onClick={() => { model.discard(); setConflicts(false); }}>Use latest saved choices</button>
      <button type="button" class="btn primary" onClick={() => { model.rebase(); setConflicts(false); }}>Keep draft with latest revisions</button>
    </>}>
      {model.pending && <p>The save outcome is unknown. Keeping the draft preserves the original request so the next save recovers its outcome.</p>}
      <p>Review each changed group or work override before saving against the latest settings.</p>
      {slots.filter((slot) => !sameLadder(configuredGroup(view, slot).ladder, configuredGroup(model.latest!, slot).ladder)).map((slot) =>
        <div class="model-comparison"><h3>{slotLabel(slot)}</h3><h4>Your draft</h4><Ladder ladder={configuredGroup(view, slot).ladder} />
          <h4>Latest saved ladder</h4><Ladder ladder={configuredGroup(model.latest!, slot).ladder} /></div>)}
      {keys.filter((key) => !sameLadder(configuredLadder(view, key).ladder, configuredLadder(model.latest!, key).ladder)).map((key) =>
        <div class="model-comparison"><h3>{workLabel(key)}</h3><h4>Your draft</h4><Ladder ladder={configuredLadder(view, key).ladder} />
          <h4>Latest saved ladder</h4><Ladder ladder={configuredLadder(model.latest!, key).ladder} /></div>)}
    </Dialog>}
    {inherit && view && <Dialog title={`Inherit: ${inherit.title}`} onClose={() => setInherit(undefined)} foot={<>
      <button class="btn" type="button" onClick={() => setInherit(undefined)}>Cancel</button>
      <button class="btn primary" type="button" onClick={() => { stage(inherit.edits); setInherit(undefined); }}>Apply to draft</button>
    </>}>
      <p>This removes only the local override. The configured replacement comes from {scopeName(s, configuredLadder(applyEdits(view, inherit.edits), inherit.key).scope)}.</p>
      <Ladder ladder={configuredLadder(applyEdits(view, inherit.edits), inherit.key).ladder} />
      <p>Studio rechecks eligibility when you save. Other scopes remain unchanged.</p>
    </Dialog>}
    {reset && view && <Dialog title={scopeKind === 'service' ? 'Use all Studio suggestions' : 'Inherit all'} onClose={() => setReset(false)} foot={<>
      <button class="btn" type="button" onClick={() => setReset(false)}>Cancel</button><button class="btn primary" type="button" onClick={() => {
        const edits = [create(ModelDefaultsEditSchema, { change: { case: 'resetAll', value: true } })];
        if (scopeKind === 'service') edits.push(...slots.map((slot) => create(ModelDefaultsEditSchema, { change: { case: 'groupSlot', value: slot } })));
        stage(edits); setReset(false);
      }}>Apply to draft</button></>}>
      <p>These local choices will be removed when you save. Other scopes remain unchanged.</p>
      <ul>{view.local?.groupSlots.map((slot) => <li>{slotLabel(slot)}</li>)}{view.local?.workOverrides.map((w) => <li>{workLabel(w.key!)}</li>)}</ul>
      <p>{scopeKind === 'service' ? 'The current Studio suggestions will replace the service ladders.' : 'The next available repository, service, or shipped ladder will apply.'}</p>
    </Dialog>}
  </fieldset>;
}
