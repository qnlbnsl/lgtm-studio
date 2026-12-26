import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Code, ConnectError } from '@connectrpc/connect';
import { beforeRouteChange, go, Icon } from '../../lib';
import { confirm } from '../../actions';
import { Menu, Resizer } from '../../ui';
import { captureSession } from '../../server/sync';
import { t } from '../../texts';
import type { Route, State } from '../../types';
import * as wf from '../../server/workflows';
import { WorkflowAgents, WorkflowSteps } from './agents';
import { CopyDialog } from './list';
import { decide, FilesToWrite, History, Proposal } from './history';
import { LoopSettings } from './loop-settings';
import { WorkflowMap } from './map';
import { EditorToolbar } from './toolbar';
import { NextPicker } from './next-picker';
import { applyNextStep, type NextStepChoice, type NextStepRequest } from './next-step';
import { RuleDialog, TransitionDetail, type Rule } from './transition';
import { Navigator } from './navigator';
import { PhaseDetail } from './phase';
import { placeName, placePath, type Problem, problemTarget, problemText, workflowProblems, type Tab } from './shared';

export function WorkflowEditor({ s, route, place, tab }: { s: State; route: Route; place: wf.Ref; tab: Tab }) {
  const [session] = useState(captureSession);
  const current = () => !!session?.isCurrent();
  const [opened, setOpened] = useState<wf.Opened<wf.Workflow> | null>(null), [draft, setDraft] = useState<wf.Workflow | null>(null);
  const [entries, setEntries] = useState<wf.DefinitionEntry[]>([]), [choices, setChoices] = useState<Record<string, string>>({});
  const [diagnostics, setDiagnostics] = useState<wf.WorkflowDiagnostic[]>([]);
  const [error, setError] = useState(''), [problems, setProblems] = useState<Problem[]>([]), [checking, setChecking] = useState(true);
  const [pending, setPending] = useState(false), [status, setStatus] = useState(''), [restored, setRestored] = useState<number | null>(null);
  const [conflict, setConflict] = useState<number | null>(null), [copying, setCopying] = useState(false), [readCount, setReadCount] = useState(0);
  const [showProblems, setShowProblems] = useState(false);
  const [templates, setTemplates] = useState<wf.Workflow | null>(null), [templateLoading, setTemplateLoading] = useState(true), [templateFailed, setTemplateFailed] = useState(false);
  const [picker, setPicker] = useState<NextStepRequest | null>(null), [focusSteps, setFocusSteps] = useState('');
  const [added, setAdded] = useState<{ message: string; before: wf.Workflow; query: string } | null>(null);
  useEffect(() => { let active = true; wf.readDefinition({ kind: wf.DefinitionKind.WORKFLOW, scope: wf.DefinitionScope.SHIPPED, repositoryId: '', id: 'build-loop' }).then((r) => { if (active && current()) setTemplates(r.value.case === 'workflow' ? r.value.value : null); }).catch(() => { if (active && current()) setTemplateFailed(true); }).finally(() => { if (active && current()) setTemplateLoading(false); }); return () => { active = false; }; }, []);
  const [phone, setPhone] = useState(() => matchMedia('(max-width: 860px)').matches);
  useEffect(() => { const media = matchMedia('(max-width: 860px)'); const change = () => setPhone(media.matches); media.addEventListener('change', change); return () => media.removeEventListener('change', change); }, []);
  // A workflow of steps has no diagram of phases.
  const flat = !!draft && !draft.phases.length && !!draft.steps.length;
  const view: Tab = tab === 'agents' || tab === 'steps' ? tab : flat && !route.parts[4] ? 'steps' : phone ? 'text' : tab;
  const asked = route.query.get('version'), wanted = asked && /^\d+$/.test(asked) ? Number(asked) : undefined;
  const [labels, setLabels] = useState(true), [zoom, setZoom] = useState(1), [fitKey, setFitKey] = useState(0);
  const [rule, setRule] = useState<{ type?: Rule } | null>(null);
  const panel = useRef<HTMLDivElement>(null), focusPanel = useRef(false), returnTarget = useRef<HTMLElement | SVGElement | null>(null);
  const problemButton = useRef<HTMLButtonElement>(null);
  const problemPanel = useRef<HTMLDivElement>(null);
  const closeProblems = () => { setShowProblems(false); problemButton.current?.focus(); };
  useLayoutEffect(() => { if (showProblems) problemPanel.current?.querySelector('button')?.focus(); }, [showProblems]);
  const [editorKey, setEditorKey] = useState(0), [focusName, setFocusName] = useState(''), [navWidth, setNavWidth] = useState(280);
  const [writes, setWrites] = useState<wf.Writes | null>(null), [checks, setChecks] = useState(0), [showFiles, setShowFiles] = useState(false);
  const generation = useRef(0), permitLeave = useRef(false), unsaved = useRef(false), replace = useRef(false);
  const shown = opened?.versions.find((v) => v.version === opened.version);
  const proposed = shown?.state === wf.DefinitionState.PROPOSED;
  const readOnly = place.scope === wf.DefinitionScope.SHIPPED;
  const dirty = !!opened && !!draft && !wf.sameWorkflow(opened.value, draft);
  unsaved.current = dirty;
  const next = Math.max(0, ...(opened?.versions.map((v) => v.version) ?? [])) + 1;
  const base = placePath(place), phaseId = route.query.get('phase') ?? '', blockId = route.query.get('block') ?? '';
  const transitionId = route.query.get('transition');
  const transitionIndex = transitionId !== null && /^\d+$/.test(transitionId) && draft?.moves[Number(transitionId)] ? Number(transitionId) : null;
  const detailView = route.query.has('details') || ['settings', 'history'].includes(route.parts[4] ?? '');
  const phase = draft?.phases.find((p) => p.id === phaseId) ?? (view === 'text' && !detailView && transitionIndex === null ? draft?.phases[0] : undefined);
  const block = phase?.blocks.find((b) => b.id === blockId);
  const load = async (version?: number) => {
    const read = await wf.openDefinition(place, version);
    if (read.value.case !== 'workflow') throw new Error(t('server.sync.reason.the_server_did_not_answer'));
    return { ...read, value: read.value.value };
  };
  const listed = (r: Awaited<ReturnType<typeof wf.listDefinitions>>) => { setEntries(r.entries); setChoices(Object.fromEntries(r.choices.map((c) => [c.repositoryId, c.workflowId]))); };
  const accept = (r: wf.Opened<wf.Workflow>) => { setAdded(null); setPicker(null); setOpened(r); setDraft(wf.copyWorkflow(r.value)); setProblems([]); setError(''); setStatus(''); setRestored(null); setConflict(null); setEditorKey((n) => n + 1); };
  useEffect(() => {
    let active = true; setPending(true); setError('');
    Promise.all([load(wanted), wf.listDefinitions()]).then(([read, list]) => {
      if (!active || !current()) return;
      listed(list);
      // A reading never takes the text that the owner has not saved.
      if (unsaved.current && !replace.current) setOpened(read); else accept(read);
      replace.current = false;
    }).catch((e) => { if (active && current()) setError(wf.failure(e)); }).finally(() => { if (active && current()) setPending(false); });
    return () => { active = false; };
  }, [readCount, wanted]);
  useEffect(() => {
    if (!draft) return;
    let active = true; const gen = ++generation.current; setChecking(true);
    wf.checkDefinition(place, { case: 'workflow', value: draft }).then((r) => { if (active && current() && gen === generation.current) { setProblems(readOnly ? [] : workflowProblems(draft, r.problems)); setDiagnostics(r.diagnostics); setWrites(r); } }).catch((e) => { if (active && current()) setProblems([{ reason: wf.failure(e) }]); }).finally(() => { if (active && current() && gen === generation.current) setChecking(false); });
    return () => { active = false; };
  }, [draft, checks]);
  // Tabs and phase choices stay in this editor. Every other route must decide about its draft.
  useEffect(() => {
    const here = location.hash, state = history.state;
    const within = (hash: string) => hash.split('?')[0]?.startsWith('#' + base + '/');
    const remove = beforeRouteChange(() => {
      if (!dirty || permitLeave.current || within(location.hash)) return true;
      const target = location.hash;
      history.replaceState(state, '', here);
      confirm({ title: t('workflows.editor.discard_title'), body: t('workflows.editor.discard_body'), action: t('workflows.editor.discard'), onConfirm: () => { permitLeave.current = true; go(target.slice(1)); } });
      return false;
    });
    const before = (e: BeforeUnloadEvent) => { if (dirty) { e.preventDefault(); e.returnValue = ''; } };
    addEventListener('beforeunload', before); return () => { remove(); removeEventListener('beforeunload', before); };
  }, [dirty, route.path, route.query.toString()]);
  const edit = (change: (draft: wf.Workflow) => void) => { if (!draft || readOnly || pending) return; const copy = wf.copyWorkflow(draft); change(copy); setAdded(null); setDraft(copy); setChecking(true); setStatus(''); setRestored(null); };
  const select = (id: string, b = '') => { const query = new URLSearchParams({ phase: id }); if (b) query.set('block', b); go(base + '/' + view + '?' + query); };
  const selectTransition = (index: number) => go(base + '/' + view + '?transition=' + index);
  const details = () => go(base + '/' + (view === 'diagram' ? view : 'text') + '?details=1');
  const focusSelection = () => { focusPanel.current = true; returnTarget.current = document.activeElement as HTMLElement | SVGElement; requestAnimationFrame(() => panel.current?.querySelector<HTMLElement>('.wfb-detail textarea, .wfb-detail input, .wfb-detail select')?.focus()); };
  useEffect(() => { if (focusPanel.current) { focusPanel.current = false; panel.current?.querySelector<HTMLElement>('.wfb-detail textarea, .wfb-detail input, .wfb-detail select')?.focus(); } }, [phaseId, blockId, transitionId]);
  const connect = (from: string, to: string) => { if (!draft) return; const [a = '', ab = ''] = from.split('|'), [b = '', bb = ''] = to.split('|'); if (!draft.phases.some((p) => p.id === a) || !draft.phases.some((p) => p.id === b)) return; edit((d) => { d.moves.push(wf.newMove({ phase: a, block: ab }, { phase: b, block: bb }, t('workflows.moves.default_label'), wf.MoveActor.LEAD, '')); }); focusSelection(); selectTransition(draft.moves.length); };
  const leave = (action: () => void) => dirty ? confirm({ title: t('workflows.editor.discard_title'), body: t('workflows.editor.discard_body'), action: t('workflows.editor.discard'), onConfirm: action }) : action();
  const save = async () => {
    if (!opened || !draft || pending || checking || problems.length || readOnly || !dirty) return;
    setPending(true); setError(''); setShowFiles(false);
    try {
      const version = await wf.saveDefinition(place, opened.base, { case: 'workflow', value: draft }, writes ?? undefined);
      const [read, list] = await Promise.all([load(), wf.listDefinitions()]);
      if (current()) {
        accept(read); listed(list); setStatus(t('workflows.editor.saved', { version }));
        if (wanted !== undefined) { permitLeave.current = true; go(base + '/' + view); permitLeave.current = false; }
      }
    } catch (e) {
      if (current()) {
        // Another version came first, or the repository's file has changes that Studio did not write.
        const latest = e instanceof ConnectError && e.code === Code.Aborted ? await load().then((r) => r.version, () => undefined) : undefined; if (!current()) return;
        if (latest !== undefined && latest !== opened.version) { setConflict(latest); setStatus(''); } else { setError(wf.failure(e)); setChecks((n) => n + 1); }
      }
    } finally { if (current()) setPending(false); }
  };
  const saveNow = useRef(save); saveNow.current = save;
  useEffect(() => { const key = (e: KeyboardEvent) => { if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') { e.preventDefault(); void saveNow.current(); } }; addEventListener('keydown', key); return () => removeEventListener('keydown', key); }, []);
  const restore = (version: number) => leave(() => {
    setPending(true); setError(''); load(version).then((r) => { if (current()) { setDraft(wf.copyWorkflow(r.value)); setRestored(version); setStatus(''); setChecking(true); setEditorKey((n) => n + 1); go(base + '/diagram'); } }).catch((e) => current() && setError(wf.failure(e))).finally(() => current() && setPending(false));
  });
  const reorder = (id: string, delta: number) => edit((d) => { const index = d.phases.findIndex((p) => p.id === id); if (index + delta < 0 || index + delta >= d.phases.length) return; const [p] = d.phases.splice(index, 1); d.phases.splice(index + delta, 0, p!); });
  const openPicker = (request: NextStepRequest) => { if (!readOnly && !pending) setPicker(request); };
  const closePicker = (restoreFocus = true) => { const trigger = picker?.trigger; setPicker(null); if (restoreFocus) requestAnimationFrame(() => { if (trigger?.isConnected) trigger.focus(); }); };
  const pickNext = (choice: NextStepChoice, request = picker, rules = false) => {
    if (!draft || !request || readOnly || pending || (choice.agent !== undefined && draft.phases.find((p) => p.id === request.source)!.blocks.length >= 32)) return;
    const result = applyNextStep(draft, templates, request, choice);
    setDraft(result.next); setChecking(true); setStatus(''); setRestored(null);
    setAdded({ message: result.message, before: wf.copyWorkflow(draft), query: route.query.toString() });
    setPicker(rules && result.transition !== undefined ? { ...request, rules: result.transition } : null);
    returnTarget.current = request.trigger;
    if (result.transition !== undefined) selectTransition(result.transition);
    else { setFocusName(result.blank ? result.phase : ''); setFocusSteps(result.block ?? ''); select(result.phase, result.block); }
    if (!rules) { focusPanel.current = true; requestAnimationFrame(() => panel.current?.querySelector<HTMLElement>(result.block ? '.cm-content' : '.wfb-detail textarea, .wfb-detail input')?.focus()); }
  };
  const dropOnPhase = (request: NextStepRequest, target: string) => {
    const p = draft?.phases.find((p) => p.id === target); if (!p) return;
    pickNext({ id: 'existing-' + target, group: 'existing', name: p.name, description: '', existing: target }, request, true);
  };
  const undoAddition = () => { if (!added) return; setDraft(wf.copyWorkflow(added.before)); setChecking(true); setAdded(null); setPicker(null); setFocusSteps(''); setFocusName(''); go(base + '/' + view + (added.query ? '?' + added.query : '')); };

  const state = checking ? t('workflows.editor.checking') : status || (restored !== null ? t('workflows.editor.restored', { version: restored }) : dirty ? t('workflows.editor.unsaved') : '');
  const blocked = pending || checking || problems.length > 0 || !dirty;
  const saveReason = problems.length ? t('workflows.editor.fix_problems', { count: problems.length }) : checking ? t('workflows.editor.checking') : pending ? t('workflows.editor.saving') : !dirty ? t('workflows.editor.no_changes') : undefined;
  const saveControls = () => <><span class="wfb-state" role="status" aria-live="polite">{state}</span>{dirty && <button class="btn" type="button" disabled={pending} onClick={() => opened && accept(opened)}>{t('workflows.editor.discard')}</button>}<span class="wfb-save-reason" title={saveReason}><button class="btn primary" type="button" disabled={blocked} onClick={save}>{t('workflows.editor.save_version', { version: next })}</button></span></>;

  const changed = () => { permitLeave.current = true; go(base); permitLeave.current = false; setReadCount((n) => n + 1); };
  return <div class="wfb" aria-busy={pending}>
    <header class="wfb-editor-header"><div class="wfb-editor-title"><h1>{draft?.name ?? placeName(place, s)}</h1>{opened && <span class="muted">{placeName(place, s)}{opened.version > 0 && ' · ' + t('workflows.editor.version', { version: opened.version })}</span>}</div><span class="grow" />
      {opened && <div class="wfb-toolbar">{problems.length + diagnostics.length > 0 && draft && <button ref={problemButton} type="button" class="btn wfb-warn" aria-expanded={showProblems} aria-controls="wfb-problems" onClick={() => setShowProblems(!showProblems)}><Icon name="triangle-alert" size={14} />{t('workflows.common.problems', { count: problems.length + diagnostics.length })}</button>}
        {dirty && !readOnly && writes && writes.files.length > 0 && <button type="button" class="btn" aria-expanded={showFiles} title={writes.files.map((f) => f.path).join('\n')} onClick={() => setShowFiles(!showFiles)}><Icon name="file" size={14} />{t('workflows.change.count', { count: writes.files.length })}</button>}
        {readOnly ? <><span class="wfb-read-only muted"><Icon name="lock" size={14} />{t('workflows.editor.read_only')}</span><button class="btn primary" type="button" onClick={() => setCopying(true)}>{t('workflows.list.copy')}</button></> : <><div class="wfb-desktop-save">{saveControls()}</div>{!dirty && status && <span class="wfb-state wfb-phone-status muted" role="status">{status}</span>}<Menu class="btn icon" label={t('workflows.common.actions')} align="end" trigger={<Icon name="ellipsis" size={15} />} items={[{ label: t('workflows.list.copy'), onSelect: () => leave(() => setCopying(true)) }, { sep: true }, { label: t('workflows.list.delete'), danger: true, disabled: dirty, onSelect: () => decide(place, draft?.name ?? place.id, { version: 0, runningAgents: 0 }, wf.DefinitionDecision.RETIRE, () => { permitLeave.current = true; go('/workflows'); }) }]} /></>}
      </div>}
    </header>
    {draft && <EditorToolbar draft={draft} tab={view} view={(tab) => go(base + "/" + tab + (route.query.toString() ? "?" + route.query : ""))} selected={phase?.id ?? ""} transition={transitionIndex !== null} add={openPicker} connect={connect} rule={() => setRule({})} readOnly={readOnly} labels={labels} setLabels={setLabels} zoom={zoom} setZoom={setZoom} fit={() => setFitKey((n) => n + 1)} details={details} />}
    {proposed && opened && draft && <Proposal s={s} place={place} name={opened.value.name} version={shown!} before={opened.active} after={{ case: 'workflow', value: opened.value }} writes={opened} held={dirty || pending} reread={() => setReadCount((n) => n + 1)} done={changed} />}
    {showProblems && problems.length + diagnostics.length > 0 && draft && <div ref={problemPanel} id="wfb-problems" class="wfb-problems-panel" role="region" aria-label={t('workflows.common.problem_list')} onKeyDown={(e) => { if (e.key === 'Escape') { e.preventDefault(); closeProblems(); } }}>
      <div class="wfb-section-head"><h2>{t('workflows.common.problems', { count: problems.length + diagnostics.length })}</h2><button class="btn" type="button" onClick={closeProblems}>{t('workflows.common.close_problems')}</button></div>
      <ul>{problems.map((p, i) => <li key={i}>{problemTarget(draft, p) ? <button type="button" class="link wfb-problem-text" onClick={() => { const target = problemTarget(draft, p)!; setShowProblems(false); focusSelection(); if (target.move !== undefined) selectTransition(target.move); else select(target.phase, target.block); }}>{problemText(draft, p)}</button> : <span>{problemText(draft, p)}</span>}</li>)}{diagnostics.map((d, i) => <li key={'d' + i}><button type="button" class="link wfb-problem-text" onClick={() => { setShowProblems(false); const at = draft.phases.find((p) => p.id === d.stepId || p.blocks.some((b) => b.id === d.stepId)); if (!at) go(base + '/steps'); else select(at.id, at.id === d.stepId ? '' : d.stepId); }}>{d.sentence}</button></li>)}</ul>
    </div>}
    {conflict !== null && <div class="wfb-conflict" role="alert"><span>{t('workflows.editor.conflict', { version: conflict })}</span><button class="btn" type="button" onClick={() => leave(() => { replace.current = true; setConflict(null); setReadCount((n) => n + 1); })}>{t('workflows.editor.open_version', { version: conflict })}</button><button class="btn" type="button" onClick={() => setConflict(null)}>{t('workflows.editor.keep')}</button></div>}
    {error && <div class="wfb-error-banner" role="alert">{error}{!draft && <button class="btn" type="button" onClick={() => setReadCount((n) => n + 1)}>{t('workflows.common.retry')}</button>}</div>}
    {dirty && !readOnly && writes && (showFiles || writes.filesProblem) && <FilesToWrite writes={writes} open={showFiles} />}
    {!draft && pending && <div class="wfb-loading"><div class="wfb-skeleton">{[0, 1, 2, 3, 4, 5].map((n) => <div key={n} />)}</div><div class="wfb-skeleton">{[0, 1, 2].map((n) => <div key={n} />)}</div></div>}
    {draft && opened && view === 'agents' && <WorkflowAgents draft={draft} profiles={entries.filter((e) => e.ref!.kind === wf.DefinitionKind.AGENT && (!e.ref!.repositoryId || e.ref!.repositoryId === place.repositoryId))} edit={edit} readOnly={readOnly} />}
    {draft && opened && view === 'steps' && <WorkflowSteps draft={draft} startable={wf.workflowsFor(entries, place.repositoryId).filter((e) => e.canBeStarted)} edit={edit} readOnly={readOnly} />}
    {draft && opened && view !== 'agents' && view !== 'steps' && <div class={'wfb-editor-body wfb-view-' + view + ((phaseId || transitionIndex !== null || detailView) ? ' wfb-show-detail' : '')} style={{ '--wfb-nav': navWidth + 'px' }}>
      {view === 'diagram' ? <WorkflowMap draft={draft} selected={phase?.id ?? ''} selectedTransition={transitionIndex} select={(id) => { focusSelection(); select(id); }} selectTransition={(i) => { focusSelection(); selectTransition(i); }} problems={problems} labels={labels} zoom={zoom} setZoom={setZoom} fitKey={fitKey} add={openPicker} dropOnPhase={dropOnPhase} ghost={picker?.ghost ? picker : null} readOnly={readOnly} /> : <div class="wfb-nav-pane"><Navigator draft={draft} selected={phase?.id ?? ''} block={blockId} select={select} problems={problems} readOnly={readOnly} add={openPicker} reorder={reorder} /><Resizer side="right" class="wfb-resizer" label={t('workflows.phase.resize')} min={240} max={400} value={navWidth} reset={280} onChange={setNavWidth} /></div>}
      <aside class="wfb-panel" ref={panel} onFocusCapture={(e) => { if (e.target instanceof HTMLElement && e.target.matches('button, input, textarea, select')) { const target = e.target; const reveal = () => { if (document.activeElement === target) target.scrollIntoView({ block: 'nearest', inline: 'nearest' }); }; reveal(); requestAnimationFrame(reveal); } }} aria-label={transitionIndex !== null ? t('workflows.moves.label') : phase && !detailView ? t('workflows.phase.name') : t('workflows.editor.details')} onKeyDown={(e) => { if (e.key === 'Escape' && returnTarget.current?.isConnected) { e.preventDefault(); e.stopPropagation(); returnTarget.current.focus(); } }}>
        <div class="wfb-panel-head"><h2>{transitionIndex !== null ? t('workflows.moves.transition') : phase && !detailView ? (block ? t('workflows.phase.block_name') : t('workflows.phase.name')) : t('workflows.editor.details')}</h2><button type="button" class="btn icon" aria-label={t('workflows.details.close')} title={t('workflows.details.close')} onClick={() => { if (view === 'text') go(base + '/text'); else go(base + '/diagram'); }}><Icon name="x" size={14} /></button></div>
        {added && <div class="wfb-added" role="status"><span>{added.message}</span><button class="btn" type="button" onClick={undoAddition}>{t('workflows.next.undo')}</button></div>}
        {transitionIndex !== null ? <TransitionDetail draft={draft} index={transitionIndex} edit={edit} readOnly={readOnly} problems={problems} rule={(type) => setRule({ type })} remove={() => { edit((d) => { d.moves.splice(transitionIndex, 1); }); select(draft.moves[transitionIndex]!.fromPhaseId); }} /> : phase && !detailView ? <PhaseDetail key={editorKey} draft={draft} phase={phase} block={block} edit={edit} select={select} selectTransition={selectTransition} problems={problems} readOnly={readOnly} save={save} reorder={reorder} backToList={() => go(base + '/' + view)} focusName={focusName} focusSteps={focusSteps} /> : <div class="wfb-workflow-details">
          <section class="wfb-used"><h3>{t('workflows.details.repositories')}</h3>{(() => { const repos = s.repos.filter((r) => (choices[r.id] || 'build-loop') === place.id && (!place.repositoryId || place.repositoryId === r.id)); return repos.length ? <ul>{repos.map((r) => <li key={r.id}>{r.name}</li>)}</ul> : <p class="muted">{t('workflows.details.none')}</p>; })()}</section>
          <h3 class="wfb-details-heading">{t('workflows.editor.settings')}</h3><LoopSettings draft={draft} readOnly={readOnly} edit={edit} />
          <h3 class="wfb-details-heading">{t('workflows.editor.history')}</h3><History place={place} name={draft.name} opened={opened} readOnly={readOnly} restore={restore} pending={pending} held={dirty} leave={(open) => leave(() => { replace.current = true; open(); })} changed={changed} />
        </div>}
      </aside>
    </div>}
    {picker && draft && <NextPicker key={picker.trigger.dataset.after ?? String(picker.insert ?? "toolbar")} draft={draft} templates={templates} loading={templateLoading} failed={templateFailed} request={picker} phone={phone} close={closePicker} changeRequest={setPicker} pick={pickNext} edit={edit} />}
    {rule && transitionIndex !== null && draft && <RuleDialog key={transitionIndex} draft={draft} index={transitionIndex} initial={rule.type} edit={edit} close={() => setRule(null)} />}
    {dirty && !readOnly && <div class="wfb-phone-save">{saveControls()}</div>}
    {copying && <CopyDialog s={s} kind={wf.DefinitionKind.WORKFLOW} source={place} close={() => setCopying(false)} />}
  </div>;
}
