import { clone, create } from '@bufbuild/protobuf';
import { useEffect, useRef, useState } from 'preact/hooks';
import { ModelDefaultGroup as G, ModelEffort, ModelGuideStatus, ModelLadderSchema, ModelLadderRungSchema, ModelOrigin,
  type ModelDefaultsEdit, type ModelLadder, type ModelSelection, type ResolvedModelDefaults } from '@lgtm/api/model_defaults';
import { areas, complexities, configuredGroup, groupOf, groups, modelName, sameLadder, slotFor, workLabel } from '../../model-policy';
import { Icon } from '../../lib';
import type { State } from '../../types';
import { Counterparts } from './counterparts';
import { awaitsAssignment, changedCell, choicesFor, dirtyCell, effortName, harnessName, nextFallback, orderOf, ownWork, previewFor,
  sameModel, selectionId, type Cell } from './projection';
import { HarnessTag, ModelMenu } from './model-menu';

export function ReadOnlyOrder({ ladder }: { ladder?: ModelLadder }) {
  return ladder?.rungs.length ? <ol class="model-order model-read-order">{ladder.rungs.map((r, i) => <li key={r.rungId}>
    <span class="model-choice-number" aria-hidden="true">{i + 1}</span><div class="model-choice-card"><div class="model-choice-model">
      {r.selection && <HarnessTag harness={r.selection.harness} />}<strong>{r.selection ? modelName(r.selection.harness, r.selection.modelId) : 'No model set'}</strong>
      <span class="model-meta">{effortName(r.selection)} effort</span></div>
      <span class="model-meta">{r.origin === ModelOrigin.USER_EDIT ? 'Your choice' : 'Studio’s list'}</span>
    </div></li>)}</ol> : <p>No model set</p>;
}
export function panelTitle(cells: Cell[]) {
  const cell = cells[0];
  if (!cell) return 'Nothing selected';
  if (cells.length > 1) return `${cells.filter((c) => !c.slot).length} kinds of work`;
  if (cell.slot) return 'All leads';
  if (groupOf(cell.key) === G.LEADS || groupOf(cell.key) === G.SMALL_JOBS) return cell.label;
  return areas[cell.key.workArea] || (groupOf(cell.key) === G.TEST_WRITERS ? 'Test writer' : 'Reviewer');
}
export function panelContext(cells: Cell[]) {
  const first = cells[0];
  return !first ? '' : cells.length > 1 ? 'Selection' : [groups.find(([g]) => g === groupOf(first.key))?.[1],
    complexities[first.key.complexity] && `${complexities[first.key.complexity]} complexity`].filter(Boolean).join(' · ');
}
export function SelectedWork({ s, view, live, base, edits, cells, readOnly, disabled, scopeKind, scopeLabel,
  sourceName, onOrder, onReset, onClose, bulkLeads, showHeading = true }: {
  s: State; view: ResolvedModelDefaults; live: ResolvedModelDefaults; base: ResolvedModelDefaults; edits: ModelDefaultsEdit[];
  cells: Cell[]; readOnly: boolean; disabled: boolean; scopeKind: string; scopeLabel: string;
  sourceName: (scope: ReturnType<typeof orderOf>['scope']) => string;
  onOrder: (order: ModelLadder, replace: boolean) => void; onReset: () => void; onClose: () => void;
  bulkLeads: boolean; showHeading?: boolean;
}) {
  const [replace, setReplace] = useState(false);
  const signature = cells.map((c) => c.id).join(',');
  useEffect(() => setReplace(false), [signature]);
  const list = useRef<HTMLOListElement>(null);
  const focusRung = useRef<string | undefined>(undefined);
  const first = cells[0]!;
  const order = orderOf(view, first).ladder ?? create(ModelLadderSchema);
  const preserved = cells.length > 1 ? cells.filter((c) => ownWork(view, c)) : [];
  const affected = replace ? cells : cells.filter((c) => !preserved.includes(c));
  const choices = choicesFor(live, affected);
  const dirty = cells.some((c) => dirtyCell(view, c, edits));
  const many = cells.length > 1;
  const pending = awaitsAssignment(live, first);
  const preview = pending ? undefined : previewFor(live, first)?.resolution;
  const source = orderOf(view, first);
  const scopeId = (scope: typeof source.scope) => `${scope?.target.case}/${scope?.target.value}`;
  const skippedScope = preview?.scopeFallbacks.find((fallback) => scopeId(fallback.source?.scope) === scopeId(source.scope));
  const previewUsesOrder = !!preview && scopeId(preview.winningSource?.scope) === scopeId(source.scope) && !skippedScope;
  // A fallback's rank belongs to its own scope. Keep rejections beside the
  // configured order that the server rejected, rather than the replacement.
  const rejections = skippedScope?.rejections ?? (previewUsesOrder ? preview?.rejections : []);
  const scoped = scopeKind !== 'service';
  const own = ownWork(view, first);
  const changed = cells.filter((cell) => changedCell(view, cell, scoped)).length;
  const differs = changed > 0;
  const hasGroup = !!configuredGroup(view, first.slot ?? slotFor(first.key)).ladder;
  const ownStatus = !many && own && hasGroup;
  const resetView = { ...view, local: view.local && { ...view.local,
    groupSlots: view.local.groupSlots.filter((slot) => !cells.some((c) => slot.group === (c.slot ?? slotFor(c.key)).group && slot.workArea === (c.slot ?? slotFor(c.key)).workArea && slot.complexity === (c.slot ?? slotFor(c.key)).complexity)),
    workOverrides: view.local.workOverrides.filter((w) => !cells.some((c) => !c.slot && w.key && workLabel(w.key) === workLabel(c.key))),
  } };
  const inheritedSources = [...new Set(cells.map((cell) => sourceName(orderOf(resetView, cell).scope)))];
  const inheritedSource = inheritedSources.length > 1 ? 'their source scopes' : inheritedSources[0];
  const currentSources = [...new Set(cells.map((cell) => sourceName(orderOf(view, cell).scope)))];
  const currentSource = currentSources.length > 1 ? 'their source scopes' : currentSources[0];
  const status = ownStatus ? 'Own setting, apart from its group' : scoped
    ? changed ? `${many && changed < cells.length ? 'Some set' : 'Set'} for this ${scopeKind}` : `Inherited from ${currentSource}`
    : differs ? `${many && changed < cells.length ? 'Some differ' : 'Differs'} from Studio’s pick` : 'Matches Studio’s pick';
  const action = ownStatus ? 'Use group default' : scoped ? changed ? `Inherit from ${inheritedSource}` : '' : differs ? 'Reset' : '';
  const differentOrders = many && cells.some((c) => !sameLadder(orderOf(view, c).ladder, order));
  const guideFor = (cell: Cell) => live.guide.filter((g) => g.key && workLabel(g.key) === workLabel(cell.key));
  const guide = guideFor(first);
  const guideSignature = (cell: Cell) => JSON.stringify(live.signedInHarnesses.map((h) => {
    const g = guideFor(cell).find((g) => g.harness === h); return [h, selectionId(g?.best?.selection), g?.status];
  }));
  const differentGuide = cells.some((c) => guideSignature(c) !== guideSignature(first));
  useEffect(() => {
    if (!focusRung.current) return;
    const index = order.rungs.findIndex((r) => r.rungId === focusRung.current);
    list.current?.querySelectorAll<HTMLButtonElement>('.model-choice-model')[index]?.focus();
    focusRung.current = undefined;
  }, [order]);
  const change = (fn: (next: ModelLadder) => void) => {
    const next = clone(ModelLadderSchema, order);
    fn(next);
    // Moving a choice keeps its pairings. Removing it or replacing it with
    // the builder itself drops the preference and keeps the normal order.
    next.testCounterparts = next.testCounterparts.filter((rule) =>
      next.rungs.some((r) => r.rungId === rule.testRungId && r.selection?.canonicalModel !== rule.builderCanonicalModel));
    next.origin = ModelOrigin.USER_EDIT;
    onOrder(next, replace);
  };
  const add = nextFallback(choices, order);
  const modelEfforts = (selection?: ModelSelection) => {
    const efforts = choices.filter((c) => sameModel(c.selection, selection));
    const unique = new Map(efforts.map((c) => [c.selection!.effortId, c]));
    return [...unique.values()];
  };
  return <>
    <div class="model-panel-heading">
      {showHeading && <div class="model-panel-context">{panelContext(cells)}</div>}
      {showHeading && <div class="model-panel-title"><h2>{panelTitle(cells)}</h2><button type="button" class="icon-btn" aria-label="Close" onClick={onClose}><Icon name="x" size={16} /></button></div>}
      <div class="model-panel-status"><span>{status}</span>{dirty && <span> · not saved yet</span>}
        {!readOnly && action && <button type="button" class="model-text-action" disabled={disabled} aria-label={ownStatus ? `Use group default: ${first.label}` : scoped ? action : `Reset to Studio’s pick: ${first.label}`} onClick={onReset}>{action}</button>}
      </div>
      {scoped && !changed && <p class="model-meta">An edit sets it for this {scopeKind} only.</p>}
    </div>
    {differentOrders && <div class="model-panel-section"><p role="status" class="model-notice warning">These have different orders today. An edit replaces all {cells.length} with the order below, which starts from {first.label}.</p></div>}
    {!!preserved.length && <section class="model-panel-section"><h3>Kept as they are</h3><ul>{preserved.map((c) => <li key={c.id}>{c.label}</li>)}</ul>
      {!readOnly && <label class="model-check"><input type="checkbox" checked={replace} disabled={disabled} onChange={(e) => setReplace(e.currentTarget.checked)} />Also replace these</label>}
    </section>}
    <section class="model-panel-section">
      <div class="model-section-label"><h3>Order</h3><span>Studio starts the first one that can run</span></div>
      {dirty && <p class="model-meta">Save to check what runs.</p>}
      {!dirty && !many && pending && <p class="model-meta">Determined when assigned. Studio checks {groupOf(first.key) === G.TEST_WRITERS ? 'the actual builder’s model' : 'the author’s vendor'} before choosing.</p>}
      {!many && !dirty && preview?.scopeFallbacks.map((fallback, i) => <div class="model-notice warning" key={i}>
        <p>Skipped {sourceName(fallback.source?.scope)}.</p>{fallback.rejections.map((r, j) => <p key={j}>{r.detail}</p>)}
        <p>Using {sourceName(preview.winningSource?.scope)}.</p>
      </div>)}
      {!many && !dirty && preview && !preview.selection && <p class="model-notice error">Nothing in this order can run. Sign in to an eligible agent or add a choice that can run.</p>}
      <ol ref={list} class="model-order" aria-label="Order">{order.rungs.map((rung, i) => {
        const selected = rung.selection;
        const allowedChoice = choices.find((c) => selectionId(c.selection) === selectionId(selected));
        const rejected = !many && !dirty ? rejections?.find((r) => r.rungId ? r.rungId === rung.rungId : r.rank === i + 1) : undefined;
        const refused = !!rejected || !!allowedChoice && !allowedChoice.allowed;
        const skipped = rejected?.detail || (allowedChoice && !allowedChoice.allowed ? allowedChoice.unavailableReason : '');
        const runs = !many && !dirty && !refused && preview?.selection && previewUsesOrder && preview.rungRank === i + 1;
        const machine = s.machines.find((m) => m.id === preview?.placement?.machineId)?.name ?? preview?.placement?.machineId;
        const efforts = modelEfforts(selected);
        return <li key={rung.rungId} class={runs ? 'runs' : refused ? 'skipped' : ''}>
          <span class="model-choice-number" aria-hidden="true">{i + 1}</span>
          <div class="model-choice-card">
            <div class="model-choice-top"><ModelMenu selection={selected} choices={choices} guide={guide} index={i} readOnly={readOnly} disabled={disabled}
              onChange={(selection) => change((next) => { next.rungs[i]!.selection = { ...selection }; next.rungs[i]!.origin = ModelOrigin.USER_EDIT; })} />
              {!readOnly && <div class="model-choice-actions">
                <button class="icon-btn" type="button" disabled={disabled || i === 0} aria-label={`Move choice ${i + 1} up`} title="Move up" onClick={() => { focusRung.current = rung.rungId; change((next) => { [next.rungs[i - 1], next.rungs[i]] = [next.rungs[i]!, next.rungs[i - 1]!]; }); }}><Icon name="arrow-up" size={14} /></button>
                <button class="icon-btn" type="button" disabled={disabled || i === order.rungs.length - 1} aria-label={`Move choice ${i + 1} down`} title="Move down" onClick={() => { focusRung.current = rung.rungId; change((next) => { [next.rungs[i + 1], next.rungs[i]] = [next.rungs[i]!, next.rungs[i + 1]!]; }); }}><Icon name="arrow-down" size={14} /></button>
                <button class="icon-btn" type="button" disabled={disabled} aria-label={`Remove choice ${i + 1}`} title="Remove" onClick={() => { focusRung.current = order.rungs[Math.max(0, i - 1)]?.rungId === rung.rungId ? order.rungs[i + 1]?.rungId : order.rungs[Math.max(0, i - 1)]?.rungId; change((next) => { next.rungs.splice(i, 1); }); }}><Icon name="x" size={14} /></button>
              </div>}
            </div>
            <div class="model-effort-line">
              {readOnly ? <span>{effortName(selected)} effort</span> : selected?.effort === ModelEffort.FIXED ? <span class="model-meta">Fixed effort</span> : <>
                <span class="model-meta">Effort</span><div class="seg model-efforts" role="group" aria-label={`Effort, choice ${i + 1}`}>
                  {!efforts.some((c) => c.selection?.effortId === selected?.effortId) && selected && <button type="button" aria-pressed="true" disabled title="Saved choice, currently unavailable">{effortName(selected)}</button>}
                  {efforts.map((c) => <button key={c.selection!.effortId} type="button" aria-pressed={c.selection!.effortId === selected?.effortId} disabled={disabled || !c.allowed} title={!c.allowed ? c.unavailableReason : undefined} onClick={() => change((next) => { next.rungs[i]!.selection = { ...c.selection! }; })}>{effortName(c.selection)}</button>)}
                </div>
              </>}
              {runs && <span class="model-run-status">Runs now</span>}{refused && <span class="model-skip-status">Skipped</span>}
            </div>
            {runs && <p class="model-meta">On {machine} · account {preview?.placement?.signInId}</p>}
            {skipped && <p class="model-skip-detail">{skipped}</p>}
          </div>
        </li>;
      })}</ol>
      {!order.rungs.length && <p>No model set. Studio will try the next scope.</p>}
      {!readOnly && <button type="button" class="model-add" disabled={disabled || !add || order.rungs.length >= 32} onClick={() => add && change((next) => { next.rungs.push(create(ModelLadderRungSchema, { rungId: `user-${crypto.randomUUID()}`, selection: add, origin: ModelOrigin.USER_EDIT })); })}><span class="model-choice-number" aria-hidden="true"><Icon name="plus" size={14} /></span>Add a fallback</button>}
      {groupOf(first.key) === G.TEST_WRITERS && <p class="model-meta">Never the same model as the builder. Studio checks this when it pairs the tasks.</p>}
      {groupOf(first.key) === G.REVIEWERS && <p class="model-meta">Another vendor than the builder. Studio checks this when it pairs the tasks.</p>}
    </section>
    {!many && groupOf(first.key) === G.TEST_WRITERS && <Counterparts key={first.id} live={live} order={order} disabled={disabled || readOnly} change={change} />}
    <section class="model-panel-section"><div class="model-section-label"><h3>Studio’s pick</h3><span>Best rated model and effort per harness</span></div>
      {differentGuide ? <p>Studio’s pick differs across this selection.</p> : live.signedInHarnesses.map((h) => {
        const cell = guide.find((g) => g.harness === h);
        const best = cell?.best?.selection;
        const starts = best && selectionId(best) === selectionId(order.rungs[0]?.selection);
        const allowed = best && choices.some((c) => selectionId(c.selection) === selectionId(best) && c.allowed);
        return <div class="model-pick" key={h}><HarnessTag harness={h} />{best ? <><strong>{modelName(h, best.modelId)}</strong><span class="model-meta">{effortName(best)}</span>
          {cell?.status === ModelGuideStatus.EVALUATED_PROVISIONAL && <span class="model-provisional">Provisional</span>}
          {starts ? <span class="model-first"><Icon name="check" size={14} />First</span> : !readOnly && <button class="model-text-action" type="button" disabled={disabled || !allowed} aria-label={`Use first: ${harnessName(h)}`} onClick={() => change((next) => {
            next.rungs = [create(ModelLadderRungSchema, { rungId: `user-${crypto.randomUUID()}`, selection: best, origin: ModelOrigin.USER_EDIT }), ...next.rungs.filter((r) => !sameModel(r.selection, best))].slice(0, 32);
          })}>Use first</button>}
        </> : <span>Not evaluated</span>}</div>;
      })}
    </section>
    {!!preview?.unavailableShippedSuggestions.length && <section class="model-panel-section model-meta">{preview.unavailableShippedSuggestions.map((r, i) => <p key={i}>{r.detail}</p>)}</section>}
    {scopeLabel && bulkLeads && <span class="sr-only">Editing Leads for {scopeLabel}.</span>}
  </>;
}
