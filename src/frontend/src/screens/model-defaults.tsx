import { ContextSettings, contextSummary } from './models/context';
import { TeamReview } from './models/team-review';
import { create } from '@bufbuild/protobuf';
import { useEffect, useId, useMemo, useRef, useState } from 'preact/hooks';
import { ModelDefaultsEditSchema, ModelGroupSlotSchema, ModelWorkOverrideSchema, ModelDefaultGroup as G, ModelComplexity as C,
  type ModelDefaultsEdit, type ModelDefaultsScope, type ModelLadder } from '@lgtm/api/model_defaults';
import { Dialog } from '../ui';
import { beforeRouteChange, href } from '../lib';
import { serviceSettings } from '../server/settings';
import { modelScope, useModelDefaults } from '../server/model-defaults';
import { applyEdits, configuredGroup, configuredLadder, groupOf, keyId, sameLadder, setModelCatalog, slotFor, slotId, slotLabel, workLabel } from '../model-policy';
import type { State } from '../types';
import { ModelsMatrix } from './models/matrix';
import { useModelsLayout } from './models/layout';
import { HarnessTag } from './models/model-menu';
import { ReadOnlyOrder, SelectedWork, panelContext, panelTitle } from './models/panel';
import { changedCell, fallingBack, harnessName, matrixGroups, orderOf, ownWork, suggestionFor, type Cell } from './models/projection';
import '../css/models.css';

export function ModelsPage({ s, projectId, repositoryId, onBack, onContinue }: { s: State; projectId?: string; repositoryId?: string;
  onBack?: () => void; onContinue?: () => void }) {
  const id = useId();
  const [machineId, setMachineId] = useState('');
  const [previewProject, setPreviewProject] = useState('');
  const target = useMemo(() => modelScope(projectId, repositoryId), [projectId, repositoryId]);
  const model = useModelDefaults(target, machineId, previewProject);
  const [contextOpen, setContextOpen] = useState(false);
  const [guide, setGuide] = useState(false);
  const [guideHarness, setGuideHarness] = useState('');
  const [filter, setFilter] = useState('all');
  const [leadAreas, setLeadAreas] = useState(false);
  const [selection, setSelection] = useState<string[]>([]);
  const [selectedGroup, setSelectedGroup] = useState<G>();
  const [compare, setCompare] = useState(false);
  const [conflicts, setConflicts] = useState(false);
  const [accepted, setAccepted] = useState<string[]>([]);
  const [reset, setReset] = useState(false);
  const [saved, setSaved] = useState(false);
  const [complexity, setComplexity] = useState<number>(C.MEDIUM);
  const { root, layout, sheet, oneColumn } = useModelsLayout();
  const base = model.base;
  const live = model.latest ?? base;
  setModelCatalog(s.harnessCatalog, live?.modelNames);
  // A preview describes saved settings. Only the configured orders receive draft edits.
  const view = base && applyEdits({ ...base, suggestedUpdates: live?.suggestedUpdates ?? base.suggestedUpdates, previews: live?.previews ?? base.previews }, model.edits);
  const dirty = model.edits.length > 0;
  const disabled = model.saving || !!model.pending;
  const scoped = !!(projectId || repositoryId);
  const scopeKind = projectId ? 'project' : repositoryId ? 'repository' : 'service';
  const project = s.projects.find((p) => p.id === projectId);
  const repo = s.repos.find((r) => r.id === repositoryId);
  const scopeLabel = projectId ? `Project: ${project?.name || projectId}` : repositoryId ? `Repository: ${repo?.name || repositoryId}` : 'Service settings';
  const sourceName = (scope?: ModelDefaultsScope): string => {
    const t = scope?.target;
    return t?.case === 'projectId' ? `project “${s.projects.find((p) => p.id === t.value)?.name || t.value}”` :
      t?.case === 'repositoryId' ? `repository “${s.repos.find((r) => r.id === t.value)?.name || t.value}”` :
      t?.case === 'serviceId' ? 'service defaults' : 'Studio’s shipped choices';
  };
  const matrix = view ? matrixGroups(view, leadAreas) : [];
  const allCells = matrix.flatMap((g) => g.rows.flatMap((r) => r.cells));
  const bulkSlot = matrix.find((g) => g.group === G.LEADS)?.allLeads;
  const cells = selection.flatMap((id) => { const cell = bulkSlot?.id === id ? bulkSlot : allCells.find((c) => c.id === id); return cell ? [cell] : []; });
  const clearSelection = () => { setSelection([]); setSelectedGroup(undefined); };
  const unsavedChanges = useRef(false);
  unsavedChanges.current = dirty || !!model.pending;
  useEffect(() => {
    const key = (event: KeyboardEvent) => { if (event.key === 'Escape' && !document.querySelector('[role="menu"], [role="dialog"]')) clearSelection(); };
    document.addEventListener('keydown', key);
    return () => document.removeEventListener('keydown', key);
  }, []);
  useEffect(() => {
    if (!dirty && !model.pending) return;
    const before = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = ''; };
    const navigate = (event: MouseEvent) => {
      const anchor = (event.target as Element)?.closest?.('a[href]');
      if (anchor && unsavedChanges.current) {
        if (model.saving || model.pending) { event.preventDefault(); event.stopImmediatePropagation(); return; }
        if (confirm('Discard unsaved model choices before leaving this scope?')) { unsavedChanges.current = false; model.discard(); clearSelection(); }
        else { event.preventDefault(); event.stopImmediatePropagation(); }
      }
    };
    const here = location.hash;
    const hereState = history.state;
    const removeGuard = beforeRouteChange(() => {
      if (location.hash === here || !unsavedChanges.current) return true;
      if (!model.saving && !model.pending && confirm('Discard unsaved model choices before leaving this scope?')) { unsavedChanges.current = false; model.discard(); clearSelection(); return true; }
      history.replaceState(hereState, '', here); return false;
    });
    addEventListener('beforeunload', before); document.addEventListener('click', navigate, true);
    return () => { removeEventListener('beforeunload', before); document.removeEventListener('click', navigate, true); removeGuard(); };
  }, [dirty, model.saving, model.pending, target]);
  const stage = (edits: ModelDefaultsEdit[]) => { model.stage(edits); setSaved(false); };
  const filled = !!serviceSettings()?.settings.modelDefaults?.initialSignInSnapshotId;
  const continueSaved = !!onContinue && filled && !dirty && !model.pending;
  const save = async () => {
    if (continueSaved) { onContinue?.(); return; }
    const initialFill = !!onContinue && scopeKind === 'service' && !filled;
    if (await model.save(initialFill)) { setSaved(true); onContinue?.(); }
  };
  const setOrder = (ladder: ModelLadder, replace: boolean) => {
    if (!view || !base || model.readOnly) return;
    const edits: ModelDefaultsEdit[] = [];
    for (const cell of cells) {
      const own = ownWork(view, cell);
      if (cells.length > 1 && own && !replace) continue;
      // A Leads group edit changes its one slot and preserves role/area overrides.
      const writeWork = !cell.slot && (own || groupOf(cell.key) === G.LEADS && selectedGroup !== G.LEADS);
      if (selectedGroup === G.LEADS && !cell.slot && !own) continue;
      const scopedOrder = groupOf(cell.key) === G.TEST_WRITERS ? ladder : { ...ladder, testCounterparts: [] };
      edits.push(create(ModelDefaultsEditSchema, { change: writeWork
        ? { case: 'workOverride', value: create(ModelWorkOverrideSchema, { key: cell.key, ladder: scopedOrder }) }
        : { case: 'groupSlot', value: create(ModelGroupSlotSchema, { ...cell.slot ?? slotFor(cell.key), ladder: scopedOrder }) } }));
    }
    stage(edits);
  };
  const resetSelected = () => {
    if (!view) return;
    const edits = cells.flatMap((cell): ModelDefaultsEdit[] => {
      if (selectedGroup === G.LEADS && !cell.slot) return [];
      if (ownWork(view, cell)) return [create(ModelDefaultsEditSchema, { change: { case: 'resetWork', value: cell.key } })];
      if (scoped) return [create(ModelDefaultsEditSchema, { change: { case: 'resetGroup', value: cell.slot ?? slotFor(cell.key) } })];
      const suggestion = suggestionFor(view, cell);
      return suggestion ? [create(ModelDefaultsEditSchema, { change: { case: 'groupSlot', value: { ...cell.slot ?? slotFor(cell.key), ladder: suggestion } } })] : [];
    });
    stage(edits);
  };
  const select = (next: Cell[], group?: G) => { setSelection((group === G.LEADS && bulkSlot ? [bulkSlot, ...next] : next).map((c) => c.id)); setSelectedGroup(group); };
  const selectCell = (cell: Cell, additive: boolean) => {
    setSelectedGroup(undefined);
    setSelection((old) => {
      const visible = old.filter((id) => id !== bulkSlot?.id);
      if (additive) return visible.includes(cell.id) ? visible.filter((id) => id !== cell.id) : [...visible, cell.id];
      return visible.length === 1 && visible[0] === cell.id ? [] : [cell.id];
    });
  };
  const slots = view?.suggestedUpdates ?? [];
  const changedSlots = slots.filter((slot) => !sameLadder(view && configuredGroup(view, slot).ladder, slot.ladder));
  const harness = live?.signedInHarnesses.includes(guideHarness) ? guideHarness : live?.signedInHarnesses[0] ?? '';
  const machine = s.machines.filter((m) => m.status === 'online' || m.id === machineId);
  const changedCount = allCells.filter((c) => view && changedCell(view, c, scoped)).length;
  const fallbackCount = allCells.filter((c) => live && fallingBack(live, c)).length;
  const draftStatus = dirty ? `${model.edits.length} unsaved ${model.edits.length === 1 ? 'change' : 'changes'}.` : saved || continueSaved ? 'Model choices saved.' : 'No unsaved changes.';
  const status = model.pending && !model.saving ? `${draftStatus} The save outcome is unknown. Try again to recover the original save before editing or discarding this draft.` : draftStatus;
  const footer = <div class="model-save-bar">
    <p role="status">{status}</p><div class="model-save-actions">
      {onBack && <button type="button" class="btn" onClick={onBack}>Back</button>}
      {!model.readOnly && <button type="button" class="btn ghost" disabled={!dirty || disabled} onClick={() => { if (confirm('Discard unsaved model choices?')) { model.discard(); setSaved(false); } }}>Discard</button>}
      {view && !model.readOnly && (!onContinue || !!live?.signedInHarnesses.length) && <button type="button" class="btn primary" disabled={model.saving || (model.changedElsewhere && !model.pending) || (!onContinue && !dirty && !model.pending)} onClick={() => void save()}>
        {onContinue ? dirty ? 'Save and continue' : continueSaved ? 'Continue with saved choices' : 'Keep defaults and continue' : 'Save'}
      </button>}
      {onContinue && (model.error || !live || !live.signedInHarnesses.length) && <button type="button" class="btn" onClick={onContinue}>Continue without changing models</button>}
    </div>
  </div>;
  const panel = view && live && base && cells.length ? <SelectedWork s={s} view={view} live={live} base={base} edits={model.edits} cells={cells}
    scopeKind={scopeKind} scopeLabel={scopeLabel} sourceName={sourceName} readOnly={!!model.readOnly} disabled={disabled} bulkLeads={selectedGroup === G.LEADS}
    showHeading={!sheet} onOrder={setOrder} onReset={resetSelected} onClose={clearSelection} /> :
    <div class="model-panel-empty">{guide ? <><h2>Studio’s guide</h2><p>Guide is the evaluation. “What runs” changes what Studio launches.</p><details class="model-list-note"><summary>Based on Studio’s model evaluation · {live?.sources?.listVersion || 'Loading'}</summary><p>The list records reviewed recommendations. Provisional choices have limited evidence. Unevaluated work has no guessed winner.</p></details></> : <><h2>Nothing selected</h2><p>Pick the work you want to change. One edit applies to everything selected.</p><dl>
      <dt>Click a cell</dt><dd>One kind of work at one complexity</dd><dt>Click a name</dt><dd>A whole row, or a whole group</dd><dt>Ctrl-click</dt><dd>Add or remove single cells</dd>
    </dl></>}</div>;
  return <fieldset ref={root} class={`models-page${scoped ? ' model-contained' : ''}${onContinue ? ' model-guided' : ''}`} data-layout={layout} aria-label="Model choices" disabled={model.saving} aria-busy={model.saving}>
    <header class="model-heading"><h1>{onContinue ? 'Models for your work' : 'Models'}</h1><span class="model-scope"><span>{scopeLabel}</span>{live && <span> · signed in to {live.signedInHarnesses.map(harnessName).join(' and ') || 'no agents'}</span>}</span>
      {(machine.length > 1 || machineId || repositoryId) && <div class="model-scope-controls">
        {(machine.length > 1 || machineId) && <div class="field"><label for={id + '-machine'}>On machine</label><select id={id + '-machine'} class="select" value={machineId} onChange={(e) => setMachineId(e.currentTarget.value)}><option value="">Any eligible machine</option>{machineId && !machine.some((m) => m.id === machineId) && <option value={machineId}>Disconnected machine</option>}{machine.map((m) => <option key={m.id} value={m.id} disabled={m.status !== 'online'}>{m.name}{m.status !== 'online' ? ' · Disconnected' : ''}</option>)}</select></div>}
        {repositoryId && <div class="field"><label for={id + '-project'}>Preview in project</label><select id={id + '-project'} class="select" value={previewProject} onChange={(e) => setPreviewProject(e.currentTarget.value)}><option value="">Repository only</option>{s.projects.filter((p) => p.repo === repositoryId).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}</select></div>}
      </div>}
      {!scoped && !onContinue && live && <TeamReview s={s} model={model} />}
      <div class="seg model-view-switch" role="group" aria-label="Models view">{['What runs', 'Studio’s guide'].map((label, i) => <button type="button" key={label} aria-pressed={guide === !!i} onClick={() => { setGuide(!!i); clearSelection(); }}>{label}</button>)}</div>
    </header>
    {(model.error || model.changedElsewhere) && <div class="model-notice error" role="alert"><p>{model.changedElsewhere ? 'Model settings changed elsewhere. Your draft remains. Review the latest choices before saving.' : model.error}</p>
      <button class="btn" type="button" onClick={model.refresh}>Refresh</button><button class="btn" type="button" onClick={() => setConflicts(true)}>Review latest choices</button>
    </div>}
    {!live && <div class="model-loading"><p role="status">Reading the models your agents offer…</p><div class="model-skeleton" aria-hidden="true">{Array.from({ length: 12 }, (_, i) => <div key={i} />)}</div></div>}
    {previewProject && <p class="model-preview-note">Previewing project: <span>{s.projects.find((p) => p.id === previewProject)?.name || previewProject}</span>. The project’s eligible choice takes precedence. The repository’s choice remains stored.</p>}
    <div class="model-filter-bar">{guide ? <>
      <div class="seg" role="group" aria-label="Guide harness">{live?.signedInHarnesses.map((h) => <button type="button" key={h} aria-pressed={harness === h} onClick={() => setGuideHarness(h)}>{harnessName(h)}</button>)}</div>
      <span class="model-list-note">Based on Studio’s model evaluation · {live?.sources?.listVersion || 'Loading'}</span>
    </> : <>
      <div class="seg model-filters" role="group" aria-label="Filter work">{[['all', 'All work', allCells.length], ['changed', scoped ? `Set for this ${scopeKind}` : 'Changed by you', changedCount], ['fallback', 'Falling back today', fallbackCount]].map(([value, label, count]) => <button key={value} type="button" aria-pressed={filter === value} onClick={() => { setFilter(String(value)); clearSelection(); }}>{label} <span>{count}</span></button>)}</div>
    </>}
    {!guide && !model.readOnly && !onContinue && <button type="button" class="btn sm" disabled={disabled || !view} onClick={() => setContextOpen(true)}>Context management</button>}
    <div class="model-matrix-options"><label class="model-check"><input type="checkbox" checked={leadAreas} onChange={(e) => { setLeadAreas(e.currentTarget.checked); clearSelection(); }} />Show lead work areas</label>
      {oneColumn && <div class="seg" role="group" aria-label="Complexity">{[[C.LOW, 'Low'], [C.MEDIUM, 'Medium'], [C.HIGH, 'High']].map(([value, label]) => <button key={value} type="button" aria-pressed={complexity === value} onClick={() => { setComplexity(Number(value)); clearSelection(); }}>{label}</button>)}</div>}
    </div>
    {!guide && !model.readOnly && <button type="button" class="model-text-action model-reset-all" disabled={disabled || !view} onClick={() => setReset(true)}>{scoped ? 'Inherit model choices' : 'Use all of Studio’s picks'}</button>}
    </div>
    <div class="model-workspace">
      <div class="model-matrix-column">
        {live && !live.signedInHarnesses.length && <div class="model-empty"><p>Sign in to an agent to choose models.</p><a class="link" href={href('/harnesses')}>Manage agent sign-ins</a></div>}
        <div class="model-table-scroll">{view && live && <ModelsMatrix view={view} live={live} matrix={matrix} edits={model.edits} filter={filter} scoped={scoped} scopeKind={scopeKind} selection={selection} guide={guide} harness={harness} complexity={oneColumn ? complexity : 0} sourceName={sourceName} onCell={selectCell} onSelect={select} />}</div>
        <div class="model-legend"><span>Harness tags:</span>{live?.signedInHarnesses.map((h) => <span key={h}><HarnessTag harness={h} />{harnessName(h)}</span>)}
          <span><i class="model-mark changed" />Filled dot: Differs from Studio’s pick</span><span><i class="model-mark own" />Filled square: Own setting</span><span><i class="model-mark unsaved" />Ring: Not saved yet</span><span>→ Next choice if the first cannot run</span><span class="model-badge fallback">Falling back</span>
        </div>
        {!onContinue && <div class="model-secondary-actions">
          <span class="model-meta">List version: {live?.sources?.listVersion || 'Loading'}</span>
          {!model.readOnly && <><button type="button" class="model-text-action" disabled={disabled || !view} onClick={() => { setAccepted(changedSlots.map(slotId)); setCompare(true); }}>Compare with Studio’s suggestions</button>
            {!scoped && <button type="button" class="model-text-action" disabled={model.saving || dirty || !!model.pending} onClick={() => void model.save(false, true)}>Acknowledge list version</button>}</>}
          <a class="link" href={href('/harnesses')}>Manage agent sign-ins</a>
        </div>}
      </div>
      {!sheet && <aside class="model-panel" aria-label="Selected work"><div class="model-panel-scroll">{panel}</div>{!onContinue && footer}</aside>}
    </div>
    {sheet && guide && <aside aria-label="Selected work">{panel}</aside>}
    {(sheet || onContinue) && footer}
    {contextOpen && view && <ContextSettings s={s} view={view} label={scopeLabel} stage={stage} close={() => setContextOpen(false)} />}
    {sheet && !guide && cells.length > 0 && <Dialog title={panelTitle(cells)} context={panelContext(cells)} size="model-sheet" onClose={clearSelection} foot={<button class="btn primary" type="button" onClick={clearSelection}>Done</button>}>{panel}</Dialog>}
    {compare && view && <Dialog title="Compare Studio’s suggestions" size="model-editor" onClose={() => setCompare(false)} foot={<>
      <button class="btn" type="button" onClick={() => setCompare(false)}>Cancel</button><button class="btn primary" type="button" disabled={!accepted.length || disabled} onClick={() => {
        stage(slots.filter((slot) => accepted.includes(slotId(slot))).map((slot) => create(ModelDefaultsEditSchema, { change: { case: 'groupSlot', value: slot } }))); setCompare(false);
      }}>Accept selected suggestions</button></>}>
      <p>Guide already reflects the current evaluation. Saved orders change only after you accept and save.</p><p>Explicit work overrides remain unchanged.</p>
      {slots.map((slot) => <div class="model-comparison" key={slotId(slot)}><label class="model-check"><input type="checkbox" checked={accepted.includes(slotId(slot))} onChange={(e) => setAccepted((old) => e.currentTarget.checked ? [...old, slotId(slot)] : old.filter((id) => id !== slotId(slot)))} />{slotLabel(slot)}</label>
        <h3>Saved order</h3><ReadOnlyOrder ladder={configuredGroup(view, slot).ladder} /><h3>Studio’s suggestion</h3><ReadOnlyOrder ladder={slot.ladder} />
      </div>)}
      {!!view.local?.workOverrides.length && <><h3>Preserved work overrides</h3><ul>{view.local.workOverrides.map((w) => <li key={keyId(w.key)}>{workLabel(w.key!)}</li>)}</ul></>}
    </Dialog>}
    {conflicts && view && model.latest && <Dialog title="Review model changes" size="model-editor" onClose={() => setConflicts(false)} foot={<>
      <button type="button" class="btn" onClick={() => setConflicts(false)}>Cancel</button>
      <button type="button" class="btn" disabled={!!model.pending} onClick={() => { model.discard(); setConflicts(false); }}>Use latest saved choices</button>
      <button type="button" class="btn primary" onClick={() => { model.rebase(); setConflicts(false); }}>Keep draft with latest revisions</button>
    </>}>
      {model.pending && <p>The save outcome is unknown. Keeping the draft preserves the original request so the next save recovers its outcome.</p>}
      <p>Review each change before saving against the latest settings.</p>
      {contextSummary(view.local?.contextPolicy) !== contextSummary(model.latest.local?.contextPolicy) &&
        <div class="model-comparison"><h3>Context management</h3>
          <h4>Your draft</h4><p>{contextSummary(view.local?.contextPolicy)}</p>
          <h4>Latest saved settings</h4><p>{contextSummary(model.latest.local?.contextPolicy)}</p>
        </div>}
      {slots.filter((slot) => !sameLadder(configuredGroup(view, slot).ladder, configuredGroup(model.latest!, slot).ladder)).map((slot) => <div class="model-comparison" key={slotId(slot)}><h3>{slotLabel(slot)}</h3><h4>Your draft</h4><ReadOnlyOrder ladder={configuredGroup(view, slot).ladder} /><h4>Latest saved order</h4><ReadOnlyOrder ladder={configuredGroup(model.latest!, slot).ladder} /></div>)}
      {live?.previews.flatMap((p) => p.key ? [p.key] : []).filter((key) => !sameLadder(configuredLadder(view, key).ladder, configuredLadder(model.latest!, key).ladder)).map((key) => <div class="model-comparison" key={keyId(key)}><h3>{workLabel(key)}</h3><h4>Your draft</h4><ReadOnlyOrder ladder={configuredLadder(view, key).ladder} /><h4>Latest saved order</h4><ReadOnlyOrder ladder={configuredLadder(model.latest!, key).ladder} /></div>)}
    </Dialog>}
    {reset && view && <Dialog title={scoped ? 'Inherit model choices' : 'Use all of Studio’s picks'} onClose={() => setReset(false)} foot={<>
      <button class="btn" type="button" onClick={() => setReset(false)}>Cancel</button><button class="btn primary" type="button" disabled={disabled} onClick={() => {
        const edits = [create(ModelDefaultsEditSchema, { change: { case: 'resetAll', value: true } })];
        if (!scoped) edits.push(...slots.map((slot) => create(ModelDefaultsEditSchema, { change: { case: 'groupSlot', value: slot } })));
        stage(edits); setReset(false);
      }}>{scoped ? 'Inherit' : 'Reset'}</button></>}>
      <p>These local choices will be removed when you save. Other scopes remain unchanged.</p><ul>{view.local?.groupSlots.map((slot) => <li key={slotId(slot)}>{slotLabel(slot)}</li>)}{view.local?.workOverrides.map((w) => <li key={keyId(w.key)}>{workLabel(w.key!)}</li>)}</ul>
      <p>{scoped ? 'The next available repository, service, or shipped order will apply.' : 'The current Studio’s picks will replace the service orders.'}</p>
    </Dialog>}
  </fieldset>;
}
