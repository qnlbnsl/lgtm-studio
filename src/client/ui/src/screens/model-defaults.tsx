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
import { changedCell, fallingBack, harnessName, matrixGroups, ownWork, suggestionFor, type Cell } from './models/projection';
import '../css/models.css';
import { t as tx } from '../texts';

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
  const scopeLabel = projectId ? tx('model_defaults.models_page.project_id', { project_id: project?.name || projectId }) : repositoryId ? tx('model_defaults.models_page.repository_id', { repository_id: repo?.name || repositoryId }) : tx('model_defaults.models_page.service_settings');
  const sourceName = (scope?: ModelDefaultsScope): string => {
    const t = scope?.target;
    return t?.case === 'projectId' ? tx('models.source.project', { name: s.projects.find((p) => p.id === t.value)?.name || t.value }) :
      t?.case === 'repositoryId' ? tx('models.source.repository', { name: s.repos.find((r) => r.id === t.value)?.name || t.value }) :
      t?.case === 'serviceId' ? tx('models.source.service') : tx('model_defaults.models_page.studio_s_shipped_choices');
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
        if (confirm(tx('model_defaults.models_page.discard_unsaved_model_choices_before_leaving'))) { unsavedChanges.current = false; model.discard(); clearSelection(); }
        else { event.preventDefault(); event.stopImmediatePropagation(); }
      }
    };
    const here = location.hash;
    const hereState = history.state;
    const removeGuard = beforeRouteChange(() => {
      if (location.hash === here || !unsavedChanges.current) return true;
      if (!model.saving && !model.pending && confirm(tx('model_defaults.models_page.discard_unsaved_model_choices_before_leaving'))) { unsavedChanges.current = false; model.discard(); clearSelection(); return true; }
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
  const draftStatus = dirty ? tx('model_defaults.models_page.edits_unsaved_changes', { count: model.edits.length, edits: model.edits.length }) : saved || continueSaved ? tx('model_defaults.models_page.model_choices_saved') : tx('model_defaults.models_page.no_unsaved_changes');
  const status = model.pending && !model.saving ? tx('model_defaults.models_page.draft_status_the_save_outcome_is', { draft_status: draftStatus }) : draftStatus;
  const footer = <div class="model-save-bar">
    <p role="status">{status}</p><div class="model-save-actions">
      {onBack && <button type="button" class="btn" onClick={onBack}>{tx('model_defaults.models_page.back')}</button>}
      {!model.readOnly && <button type="button" class="btn ghost" disabled={!dirty || disabled} onClick={() => { if (confirm(tx('model_defaults.models_page.discard_unsaved_model_choices'))) { model.discard(); setSaved(false); } }}>{tx('model_defaults.models_page.discard')}</button>}
      {view && !model.readOnly && (!onContinue || !!live?.signedInHarnesses.length) && <button type="button" class="btn primary" disabled={model.saving || (model.changedElsewhere && !model.pending) || (!onContinue && !dirty && !model.pending)} onClick={() => void save()}>
        {onContinue ? dirty ? tx('model_defaults.models_page.save_and_continue') : continueSaved ? tx('model_defaults.models_page.continue_with_saved_choices') : tx('model_defaults.models_page.keep_defaults_and_continue') : tx('model_defaults.models_page.save')}
      </button>}
      {onContinue && (model.error || !live || !live.signedInHarnesses.length) && <button type="button" class="btn" onClick={onContinue}>{tx('model_defaults.models_page.continue_without_changing_models')}</button>}
    </div>
  </div>;
  const panel = view && live && base && cells.length ? <SelectedWork s={s} view={view} live={live} base={base} edits={model.edits} cells={cells}
    scopeKind={scopeKind} scopeLabel={scopeLabel} sourceName={sourceName} readOnly={!!model.readOnly} disabled={disabled} bulkLeads={selectedGroup === G.LEADS}
    showHeading={!sheet} onOrder={setOrder} onReset={resetSelected} onClose={clearSelection} /> :
    <div class="model-panel-empty">{guide ? <><h2>{tx('model_defaults.models_page.studio_s_guide')}</h2><p>{tx('model_defaults.models_page.guide_is_the_evaluation_what_runs')}</p><details class="model-list-note"><summary>{live?.sources?.listVersion ? tx('model_defaults.models_page.based_on_studio_s_model_evaluation', { list_version: live?.sources?.listVersion }) : tx('model_defaults.models_page.based_on_studio_s_model_evaluation_2')}</summary><p>{tx('model_defaults.models_page.the_list_records_reviewed_recommendations_provis')}</p></details></> : <><h2>{tx('model_defaults.models_page.nothing_selected')}</h2><p>{tx('model_defaults.models_page.pick_the_work_you_want_to')}</p><dl>
      <dt>{tx('model_defaults.models_page.click_a_cell')}</dt><dd>{tx('model_defaults.models_page.one_kind_of_work_at_one')}</dd><dt>{tx('model_defaults.models_page.click_a_name')}</dt><dd>{tx('model_defaults.models_page.a_whole_row_or_a_whole')}</dd><dt>{tx('model_defaults.models_page.ctrl_click')}</dt><dd>{tx('model_defaults.models_page.add_or_remove_single_cells')}</dd>
    </dl></>}</div>;
  return <fieldset ref={root} class={`models-page${scoped ? ' model-contained' : ''}${onContinue ? ' model-guided' : ''}`} data-layout={layout} aria-label={tx('model_defaults.models_page.model_choices')} disabled={model.saving} aria-busy={model.saving}>
    <header class="model-heading"><h1>{onContinue ? tx('model_defaults.models_page.models_for_your_work') : tx('model_defaults.models_page.models')}</h1><span class="model-scope"><span>{scopeLabel}</span>{live && <span>{' ' + tx('model_defaults.models_page.signed_in_to') + ' '}{live.signedInHarnesses.map(harnessName).join(' and ') || tx('model_defaults.models_page.no_agents')}</span>}</span>
      {(machine.length > 1 || machineId || repositoryId) && <div class="model-scope-controls">
        {(machine.length > 1 || machineId) && <div class="field"><label for={id + '-machine'}>{tx('model_defaults.models_page.on_machine')}</label><select id={id + '-machine'} class="select" value={machineId} onChange={(e) => setMachineId(e.currentTarget.value)}><option value="">{tx('model_defaults.models_page.any_eligible_machine')}</option>{machineId && !machine.some((m) => m.id === machineId) && <option value={machineId}>{tx('model_defaults.models_page.disconnected_machine')}</option>}{machine.map((m) => <option key={m.id} value={m.id} disabled={m.status !== 'online'}>{m.name}{m.status !== 'online' ? ' ' + tx('model_defaults.models_page.disconnected') : ''}</option>)}</select></div>}
        {repositoryId && <div class="field"><label for={id + '-project'}>{tx('model_defaults.models_page.preview_in_project')}</label><select id={id + '-project'} class="select" value={previewProject} onChange={(e) => setPreviewProject(e.currentTarget.value)}><option value="">{tx('model_defaults.models_page.repository_only')}</option>{s.projects.filter((p) => p.repo === repositoryId).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}</select></div>}
      </div>}
      {!scoped && !onContinue && live && <TeamReview s={s} model={model} />}
      <div class="seg model-view-switch" role="group" aria-label={tx('model_defaults.models_page.models_view')}>{[tx('model_defaults.models_page.what_runs'), tx('model_defaults.models_page.studio_s_guide')].map((label, i) => <button type="button" key={label} aria-pressed={guide === !!i} onClick={() => { setGuide(!!i); clearSelection(); }}>{label}</button>)}</div>
    </header>
    {(model.error || model.changedElsewhere) && <div class="model-notice error" role="alert"><p>{model.changedElsewhere ? tx('model_defaults.models_page.model_settings_changed_elsewhere_your_draft') : model.error}</p>
      <button class="btn" type="button" onClick={model.refresh}>{tx('model_defaults.models_page.refresh')}</button><button class="btn" type="button" onClick={() => setConflicts(true)}>{tx('model_defaults.models_page.review_latest_choices')}</button>
    </div>}
    {!live && <div class="model-loading"><p role="status">{tx('model_defaults.models_page.reading_the_models_your_agents_offer')}</p><div class="model-skeleton" aria-hidden="true">{Array.from({ length: 12 }, (_, i) => <div key={i} />)}</div></div>}
    {previewProject && <p class="model-preview-note">{tx('model_defaults.models_page.previewing_project') + ' '}{tx('model_defaults.models_page.preview_project_the_project_s_eligible', { preview_project: <span>{s.projects.find((p) => p.id === previewProject)?.name || previewProject}</span> })}</p>}
    <div class="model-filter-bar">{guide ? <>
      <div class="seg" role="group" aria-label={tx('model_defaults.models_page.guide_harness')}>{live?.signedInHarnesses.map((h) => <button type="button" key={h} aria-pressed={harness === h} onClick={() => setGuideHarness(h)}>{harnessName(h)}</button>)}</div>
      <span class="model-list-note">{live?.sources?.listVersion ? tx('model_defaults.models_page.based_on_studio_s_model_evaluation', { list_version: live?.sources?.listVersion }) : tx('model_defaults.models_page.based_on_studio_s_model_evaluation_2')}</span>
    </> : <>
      <div class="seg model-filters" role="group" aria-label={tx('model_defaults.models_page.filter_work')}>{[['all', tx('model_defaults.models_page.all_work'), allCells.length], ['changed', scoped ? tx('model_defaults.models_page.set_for_this_scope_kind', { scope_kind: scopeKind }) : tx('model_defaults.models_page.changed_by_you'), changedCount], ['fallback', tx('model_defaults.models_page.falling_back_today'), fallbackCount]].map(([value, label, count]) => <button key={value} type="button" aria-pressed={filter === value} onClick={() => { setFilter(String(value)); clearSelection(); }}>{label} <span>{count}</span></button>)}</div>
    </>}
    {!guide && !model.readOnly && !onContinue && <button type="button" class="btn sm" disabled={disabled || !view} onClick={() => setContextOpen(true)}>{tx('model_defaults.models_page.context_management')}</button>}
    <div class="model-matrix-options"><label class="model-check"><input type="checkbox" checked={leadAreas} onChange={(e) => { setLeadAreas(e.currentTarget.checked); clearSelection(); }} />{tx('model_defaults.models_page.show_lead_work_areas')}</label>
      {oneColumn && <div class="seg" role="group" aria-label={tx('model_defaults.models_page.complexity')}>{[[C.LOW, tx('models.label.low')], [C.MEDIUM, tx('models.label.medium')], [C.HIGH, tx('models.label.high')]].map(([value, label]) => <button key={value} type="button" aria-pressed={complexity === value} onClick={() => { setComplexity(Number(value)); clearSelection(); }}>{label}</button>)}</div>}
    </div>
    {!guide && !model.readOnly && <button type="button" class="model-text-action model-reset-all" disabled={disabled || !view} onClick={() => setReset(true)}>{scoped ? tx('model_defaults.models_page.inherit_model_choices') : tx('model_defaults.models_page.use_all_of_studio_s_picks')}</button>}
    </div>
    <div class="model-workspace">
      <div class="model-matrix-column">
        {live && !live.signedInHarnesses.length && <div class="model-empty"><p>{tx('model_defaults.models_page.sign_in_to_an_agent_to')}</p><a class="link" href={href('/harnesses')}>{tx('model_defaults.models_page.manage_agent_sign_ins')}</a></div>}
        <div class="model-table-scroll">{view && live && <ModelsMatrix view={view} live={live} matrix={matrix} edits={model.edits} filter={filter} scoped={scoped} scopeKind={scopeKind} selection={selection} guide={guide} harness={harness} complexity={oneColumn ? complexity : 0} sourceName={sourceName} onCell={selectCell} onSelect={select} />}</div>
        <div class="model-legend"><span>{tx('model_defaults.models_page.harness_tags')}</span>{live?.signedInHarnesses.map((h) => <span key={h}><HarnessTag harness={h} />{harnessName(h)}</span>)}
          <span>{tx('model_defaults.models_page.i_filled_dot_differs_from_studio', { i: <i class="model-mark changed" /> })}</span><span>{tx('model_defaults.models_page.i_filled_square_own_setting', { i: <i class="model-mark own" /> })}</span><span>{tx('model_defaults.models_page.i_ring_not_saved_yet', { i: <i class="model-mark unsaved" /> })}</span><span>{tx('model_defaults.models_page.next_choice_if_the_first_cannot')}</span><span class="model-badge fallback">{tx('model_defaults.models_page.falling_back')}</span>
        </div>
        {!onContinue && <div class="model-secondary-actions">
          <span class="model-meta">{tx('model_defaults.models_page.list_version') + ' '}{live?.sources?.listVersion || tx('model_defaults.models_page.loading')}</span>
          {!model.readOnly && <><button type="button" class="model-text-action" disabled={disabled || !view} onClick={() => { setAccepted(changedSlots.map(slotId)); setCompare(true); }}>{tx('model_defaults.models_page.compare_with_studio_s_suggestions')}</button>
            {!scoped && <button type="button" class="model-text-action" disabled={model.saving || dirty || !!model.pending} onClick={() => void model.save(false, true)}>{tx('model_defaults.models_page.acknowledge_list_version')}</button>}</>}
          <a class="link" href={href('/harnesses')}>{tx('model_defaults.models_page.manage_agent_sign_ins')}</a>
        </div>}
      </div>
      {!sheet && <aside class="model-panel" aria-label={tx('model_defaults.models_page.selected_work')}><div class="model-panel-scroll">{panel}</div>{!onContinue && footer}</aside>}
    </div>
    {sheet && guide && <aside aria-label={tx('model_defaults.models_page.selected_work')}>{panel}</aside>}
    {(sheet || onContinue) && footer}
    {contextOpen && view && <ContextSettings s={s} view={view} label={scopeLabel} stage={stage} close={() => setContextOpen(false)} />}
    {sheet && !guide && cells.length > 0 && <Dialog title={panelTitle(cells)} context={panelContext(cells)} size="model-sheet" onClose={clearSelection} foot={<button class="btn primary" type="button" onClick={clearSelection}>{tx('model_defaults.models_page.done')}</button>}>{panel}</Dialog>}
    {compare && view && <Dialog title={tx('model_defaults.models_page.compare_studio_s_suggestions')} size="model-editor" onClose={() => setCompare(false)} foot={<>
      <button class="btn" type="button" onClick={() => setCompare(false)}>{tx('model_defaults.models_page.cancel')}</button><button class="btn primary" type="button" disabled={!accepted.length || disabled} onClick={() => {
        stage(slots.filter((slot) => accepted.includes(slotId(slot))).map((slot) => create(ModelDefaultsEditSchema, { change: { case: 'groupSlot', value: slot } }))); setCompare(false);
      }}>{tx('model_defaults.models_page.accept_selected_suggestions')}</button></>}>
      <p>{tx('model_defaults.models_page.guide_already_reflects_the_current_evaluation')}</p><p>{tx('model_defaults.models_page.explicit_work_overrides_remain_unchanged')}</p>
      {slots.map((slot) => <div class="model-comparison" key={slotId(slot)}><label class="model-check"><input type="checkbox" checked={accepted.includes(slotId(slot))} onChange={(e) => setAccepted((old) => e.currentTarget.checked ? [...old, slotId(slot)] : old.filter((id) => id !== slotId(slot)))} />{slotLabel(slot)}</label>
        <h3>{tx('model_defaults.models_page.saved_order')}</h3><ReadOnlyOrder ladder={configuredGroup(view, slot).ladder} /><h3>{tx('model_defaults.models_page.studio_s_suggestion')}</h3><ReadOnlyOrder ladder={slot.ladder} />
      </div>)}
      {!!view.local?.workOverrides.length && <><h3>{tx('model_defaults.models_page.preserved_work_overrides')}</h3><ul>{view.local.workOverrides.map((w) => <li key={keyId(w.key)}>{workLabel(w.key!)}</li>)}</ul></>}
    </Dialog>}
    {conflicts && view && model.latest && <Dialog title={tx('model_defaults.models_page.review_model_changes')} size="model-editor" onClose={() => setConflicts(false)} foot={<>
      <button type="button" class="btn" onClick={() => setConflicts(false)}>{tx('model_defaults.models_page.cancel')}</button>
      <button type="button" class="btn" disabled={!!model.pending} onClick={() => { model.discard(); setConflicts(false); }}>{tx('model_defaults.models_page.use_latest_saved_choices')}</button>
      <button type="button" class="btn primary" onClick={() => { model.rebase(); setConflicts(false); }}>{tx('model_defaults.models_page.keep_draft_with_latest_revisions')}</button>
    </>}>
      {model.pending && <p>{tx('model_defaults.models_page.the_save_outcome_is_unknown_keeping')}</p>}
      <p>{tx('model_defaults.models_page.review_each_change_before_saving_against')}</p>
      {contextSummary(view.local?.contextPolicy) !== contextSummary(model.latest.local?.contextPolicy) &&
        <div class="model-comparison"><h3>{tx('model_defaults.models_page.context_management')}</h3>
          <h4>{tx('model_defaults.models_page.your_draft')}</h4><p>{contextSummary(view.local?.contextPolicy)}</p>
          <h4>{tx('model_defaults.models_page.latest_saved_settings')}</h4><p>{contextSummary(model.latest.local?.contextPolicy)}</p>
        </div>}
      {slots.filter((slot) => !sameLadder(configuredGroup(view, slot).ladder, configuredGroup(model.latest!, slot).ladder)).map((slot) => <div class="model-comparison" key={slotId(slot)}><h3>{slotLabel(slot)}</h3><h4>{tx('model_defaults.models_page.your_draft')}</h4><ReadOnlyOrder ladder={configuredGroup(view, slot).ladder} /><h4>{tx('model_defaults.models_page.latest_saved_order')}</h4><ReadOnlyOrder ladder={configuredGroup(model.latest!, slot).ladder} /></div>)}
      {live?.previews.flatMap((p) => p.key ? [p.key] : []).filter((key) => !sameLadder(configuredLadder(view, key).ladder, configuredLadder(model.latest!, key).ladder)).map((key) => <div class="model-comparison" key={keyId(key)}><h3>{workLabel(key)}</h3><h4>{tx('model_defaults.models_page.your_draft')}</h4><ReadOnlyOrder ladder={configuredLadder(view, key).ladder} /><h4>{tx('model_defaults.models_page.latest_saved_order')}</h4><ReadOnlyOrder ladder={configuredLadder(model.latest!, key).ladder} /></div>)}
    </Dialog>}
    {reset && view && <Dialog title={scoped ? tx('model_defaults.models_page.inherit_model_choices') : tx('model_defaults.models_page.use_all_of_studio_s_picks')} onClose={() => setReset(false)} foot={<>
      <button class="btn" type="button" onClick={() => setReset(false)}>{tx('model_defaults.models_page.cancel')}</button><button class="btn primary" type="button" disabled={disabled} onClick={() => {
        const edits = [create(ModelDefaultsEditSchema, { change: { case: 'resetAll', value: true } })];
        if (!scoped) edits.push(...slots.map((slot) => create(ModelDefaultsEditSchema, { change: { case: 'groupSlot', value: slot } })));
        stage(edits); setReset(false);
      }}>{scoped ? tx('model_defaults.models_page.inherit') : tx('model_defaults.models_page.reset')}</button></>}>
      <p>{tx('model_defaults.models_page.these_local_choices_will_be_removed')}</p><ul>{view.local?.groupSlots.map((slot) => <li key={slotId(slot)}>{slotLabel(slot)}</li>)}{view.local?.workOverrides.map((w) => <li key={keyId(w.key)}>{workLabel(w.key!)}</li>)}</ul>
      <p>{scoped ? tx('model_defaults.models_page.the_next_available_repository_service_or') : tx('model_defaults.models_page.the_current_studio_s_picks_will')}</p>
    </Dialog>}
  </fieldset>;
}
