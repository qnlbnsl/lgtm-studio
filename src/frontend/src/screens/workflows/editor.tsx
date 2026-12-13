import { useEffect, useRef, useState } from 'preact/hooks';
import { Code, ConnectError } from '@connectrpc/connect';
import { beforeRouteChange, go, Icon } from '../../lib';
import { confirm } from '../../actions';
import { Menu, Resizer } from '../../ui';
import { captureSession } from '../../server/sync';
import { t } from '../../texts';
import type { Route, State } from '../../types';
import * as wf from '../../server/workflows';
import { CopyDialog, removeWorkflow } from './list';
import { History } from './history';
import { LoopSettings } from './loop-settings';
import { WorkflowMap } from './map';
import { EditorToolbar } from './toolbar';
import { RuleDialog, TransitionDetail, type Rule } from './transition';
import { Navigator } from './navigator';
import { PhaseDetail } from './phase';
import { placeName, placeOf, placePath, type Problem, problemTarget, problemText, workflowProblems, type Tab } from './shared';

export function WorkflowEditor({ s, route, place, tab }: { s: State; route: Route; place: wf.WorkflowPlace; tab: Tab }) {
  const [session] = useState(captureSession);
  const current = () => !!session?.isCurrent();
  const [opened, setOpened] = useState<wf.GetWorkflowDefinitionResponse | null>(null), [draft, setDraft] = useState<wf.Workflow | null>(null);
  const [entries, setEntries] = useState<wf.WorkflowEntry[]>([]), [folder, setFolder] = useState('');
  const [error, setError] = useState(''), [problems, setProblems] = useState<Problem[]>([]), [checking, setChecking] = useState(true);
  const [pending, setPending] = useState(false), [status, setStatus] = useState(''), [restored, setRestored] = useState<number | null>(null);
  const [conflict, setConflict] = useState<number | null>(null), [copying, setCopying] = useState(false), [readCount, setReadCount] = useState(0);
  const [showProblems, setShowProblems] = useState(false);
  const [phone, setPhone] = useState(() => matchMedia('(max-width: 860px)').matches);
  useEffect(() => { const media = matchMedia('(max-width: 860px)'); const change = () => setPhone(media.matches); media.addEventListener('change', change); return () => media.removeEventListener('change', change); }, []);
  const view = phone ? 'text' : tab;
  const [labels, setLabels] = useState(true), [zoom, setZoom] = useState(1), [fitKey, setFitKey] = useState(0);
  const [rule, setRule] = useState<{ type?: Rule } | null>(null);
  const panel = useRef<HTMLDivElement>(null), focusPanel = useRef(false), returnTarget = useRef<HTMLElement | SVGElement | null>(null);
  const problemButton = useRef<HTMLButtonElement>(null);
  const problemPanel = useRef<HTMLDivElement>(null);
  const closeProblems = () => { setShowProblems(false); problemButton.current?.focus(); };
  useEffect(() => { if (showProblems) problemPanel.current?.querySelector('button')?.focus(); }, [showProblems]);
  const [editorKey, setEditorKey] = useState(0), [focusName, setFocusName] = useState(''), [navWidth, setNavWidth] = useState(280);
  const generation = useRef(0), permitLeave = useRef(false);
  const readOnly = place.scope === wf.WorkflowScope.SHIPPED;
  const dirty = !!opened?.workflow && !!draft && !wf.sameWorkflow(opened.workflow, draft);
  const base = placePath(place), phaseId = route.query.get('phase') ?? '', blockId = route.query.get('block') ?? '';
  const transitionId = route.query.get('transition');
  const transitionIndex = transitionId !== null && /^\d+$/.test(transitionId) && draft?.moves[Number(transitionId)] ? Number(transitionId) : null;
  const detailView = route.query.has('details') || ['settings', 'history'].includes(route.parts.at(-1) ?? '');
  const phase = draft?.phases.find((p) => p.id === phaseId) ?? (view === 'text' && !detailView && transitionIndex === null ? draft?.phases[0] : undefined);
  const block = phase?.blocks.find((b) => b.id === blockId);
  const savedPlace = (): wf.WorkflowPlace => place.scope === wf.WorkflowScope.SERVICE ? { ...place, folder: opened?.folder ?? folder } : place;
  const accept = (r: wf.GetWorkflowDefinitionResponse) => { setOpened(r); setDraft(wf.copyWorkflow(r.workflow!)); setProblems([]); setError(''); setStatus(''); setRestored(null); setConflict(null); setEditorKey((n) => n + 1); };
  useEffect(() => {
    let active = true; setPending(true); setError('');
    Promise.all([wf.readWorkflow(place), wf.listWorkflowSettings()]).then(([read, list]) => { if (active && current()) { accept(read); setEntries(list.entries); setFolder(list.folder); } }).catch((e) => { if (active && current()) setError(wf.failure(e)); }).finally(() => { if (active && current()) setPending(false); });
    return () => { active = false; };
  }, [readCount]);
  useEffect(() => {
    if (!draft) return; if (readOnly) { setChecking(false); return; }
    let active = true; const gen = ++generation.current; setChecking(true);
    wf.validateWorkflow(draft).then((p) => { if (active && current() && gen === generation.current) setProblems(workflowProblems(draft, p)); }).catch((e) => { if (active && current()) setProblems([{ reason: wf.failure(e) }]); }).finally(() => { if (active && current() && gen === generation.current) setChecking(false); });
    return () => { active = false; };
  }, [draft]);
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
  const edit = (change: (draft: wf.Workflow) => void) => { if (!draft || readOnly || pending) return; const copy = wf.copyWorkflow(draft); change(copy); setDraft(copy); setChecking(true); setStatus(''); setRestored(null); };
  const select = (id: string, b = '') => { const query = new URLSearchParams({ phase: id }); if (b) query.set('block', b); go(base + '/' + view + '?' + query); };
  const selectTransition = (index: number) => go(base + '/' + view + '?transition=' + index);
  const details = () => go(base + '/' + view + '?details=1');
  const focusSelection = () => { focusPanel.current = true; returnTarget.current = document.activeElement as HTMLElement | SVGElement; requestAnimationFrame(() => panel.current?.querySelector<HTMLElement>('.wfb-detail textarea, .wfb-detail input, .wfb-detail select')?.focus()); };
  useEffect(() => { if (focusPanel.current) { focusPanel.current = false; panel.current?.querySelector<HTMLElement>('.wfb-detail textarea, .wfb-detail input, .wfb-detail select')?.focus(); } }, [phaseId, blockId, transitionId]);
  const connect = (from: string, to: string) => { if (!draft) return; const [a = '', ab = ''] = from.split('|'), [b = '', bb = ''] = to.split('|'); if (!draft.phases.some((p) => p.id === a) || !draft.phases.some((p) => p.id === b)) return; edit((d) => { d.moves.push(wf.newMove({ phase: a, block: ab }, { phase: b, block: bb }, t('workflows.moves.default_label'), wf.MoveActor.LEAD, '')); }); focusSelection(); selectTransition(draft.moves.length); };
  const leave = (action: () => void) => dirty ? confirm({ title: t('workflows.editor.discard_title'), body: t('workflows.editor.discard_body'), action: t('workflows.editor.discard'), onConfirm: action }) : action();
  const save = async () => {
    if (!opened || !draft || pending || checking || problems.length || readOnly || !dirty) return;
    setPending(true); setError('');
    try {
      const version = await wf.saveWorkflow(savedPlace(), opened.version, draft);
      const [read, list] = await Promise.all([wf.readWorkflow(savedPlace()), wf.listWorkflowSettings()]);
      if (current()) { accept(read); setEntries(list.entries); setStatus(t('workflows.editor.saved', { version })); }
    } catch (e) {
      if (current()) {
        const list = await wf.listWorkflowSettings().catch(() => undefined); if (!current()) return;
        if (list) setEntries(list.entries);
        if (e instanceof ConnectError && e.code === Code.Aborted) { const latest = list?.entries.find((e) => placePath(placeOf(e)) === base)?.version; setConflict(latest ?? opened.version + 1); setStatus(''); } else setError(wf.failure(e));
      }
    } finally { if (current()) setPending(false); }
  };
  const saveNow = useRef(save); saveNow.current = save;
  useEffect(() => { const key = (e: KeyboardEvent) => { if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') { e.preventDefault(); void saveNow.current(); } }; addEventListener('keydown', key); return () => removeEventListener('keydown', key); }, []);
  const restore = (version: number) => leave(() => {
    setPending(true); setError(''); wf.readWorkflow(savedPlace(), version).then((r) => { if (current()) { setDraft(wf.copyWorkflow(r.workflow!)); setRestored(version); setStatus(''); setChecking(true); setEditorKey((n) => n + 1); go(base + '/diagram'); } }).catch((e) => current() && setError(wf.failure(e))).finally(() => current() && setPending(false));
  });
  const reorder = (id: string, delta: number) => edit((d) => { const index = d.phases.findIndex((p) => p.id === id); if (index + delta < 0 || index + delta >= d.phases.length) return; const [p] = d.phases.splice(index, 1); d.phases.splice(index + delta, 0, p!); });
  const add = (scope: wf.PhaseScope) => {
    if (!draft) return; const after = draft.phases.filter((p) => p.scope === scope).at(-1);
    const p = wf.newPhase(draft, after, t('workflows.phase.new'), t('workflows.phase.new_block')); p.scope = scope; p.first = !draft.phases.some((p) => p.scope === scope); p.blocks = [];
    edit((d) => { d.phases.splice(after ? d.phases.findIndex((p) => p.id === after.id) + 1 : d.phases.length, 0, p); }); setFocusName(p.id); focusSelection(); select(p.id);
  };
  const state = checking ? t('workflows.editor.checking') : status || (restored !== null ? t('workflows.editor.restored', { version: restored }) : dirty ? t('workflows.editor.unsaved') : '');
  const blocked = pending || checking || problems.length > 0 || !dirty;
  const saveReason = problems.length ? t('workflows.editor.fix_problems', { count: problems.length }) : checking ? t('workflows.editor.checking') : pending ? t('workflows.editor.saving') : !dirty ? t('workflows.editor.no_changes') : undefined;
  const saveControls = () => <><span class="wfb-state" role="status" aria-live="polite">{state}</span>{dirty && <button class="btn" type="button" disabled={pending} onClick={() => opened && accept(opened)}>{t('workflows.editor.discard')}</button>}<span class="wfb-save-reason" title={saveReason}><button class="btn primary" type="button" disabled={blocked} onClick={save}>{t('workflows.editor.save_version', { version: (opened?.version ?? 0) + 1 })}</button></span></>;

  const currentEntry = entries.find((e) => placePath(placeOf(e)) === base);
  return <div class="wfb" aria-busy={pending}>
    <header class="wfb-editor-header"><div class="wfb-editor-title"><h1>{draft?.name ?? placeName(place, s)}</h1>{opened && <span class="muted">{t('workflows.editor.version', { version: opened.version })}</span>}</div><span class="grow" />
      {opened && <div class="wfb-toolbar">{problems.length > 0 && draft && <button ref={problemButton} type="button" class="btn wfb-warn" aria-expanded={showProblems} aria-controls="wfb-problems" onClick={() => setShowProblems(!showProblems)}><Icon name="triangle-alert" size={14} />{t('workflows.common.problems', { count: problems.length })}</button>}
        {readOnly ? <><span class="wfb-read-only muted"><Icon name="lock" size={14} />{t('workflows.editor.read_only')}</span><button class="btn primary" type="button" onClick={() => setCopying(true)}>{entries.some((e) => e.scope === wf.WorkflowScope.SERVICE) ? t('workflows.editor.copy_repository') : t('workflows.editor.copy_server')}</button></> : <><div class="wfb-desktop-save">{saveControls()}</div>{!dirty && status && <span class="wfb-state wfb-phone-status muted" role="status">{status}</span>}<Menu class="btn icon" label={t('workflows.common.actions')} align="end" trigger={<Icon name="ellipsis" size={15} />} items={[{ label: t('workflows.list.copy'), onSelect: () => leave(() => setCopying(true)) }, { sep: true }, { label: t('workflows.list.delete'), danger: true, onSelect: () => currentEntry && removeWorkflow(currentEntry, entries, opened.folder || folder, s, () => { permitLeave.current = true; go('/workflows'); }) }]} /></>}
      </div>}
    </header>
    {draft && <EditorToolbar draft={draft} tab={view} view={(tab) => go(base + "/" + tab + (route.query.toString() ? "?" + route.query : ""))} selected={phase?.id ?? ""} transition={transitionIndex !== null} add={add} connect={connect} rule={() => setRule({})} readOnly={readOnly} labels={labels} setLabels={setLabels} zoom={zoom} setZoom={setZoom} fit={() => setFitKey((n) => n + 1)} details={details} />}
    {showProblems && problems.length > 0 && draft && <div ref={problemPanel} id="wfb-problems" class="wfb-problems-panel" role="region" aria-label={t('workflows.common.problem_list')} onKeyDown={(e) => { if (e.key === 'Escape') { e.preventDefault(); closeProblems(); } }}>
      <div class="wfb-section-head"><h2>{t('workflows.common.problems', { count: problems.length })}</h2><button class="btn" type="button" onClick={closeProblems}>{t('workflows.common.close_problems')}</button></div>
      <ul>{problems.map((p, i) => <li key={i}>{problemTarget(draft, p) ? <button type="button" class="link wfb-problem-text" onClick={() => { const target = problemTarget(draft, p)!; setShowProblems(false); focusSelection(); if (target.move !== undefined) selectTransition(target.move); else select(target.phase, target.block); }}>{problemText(draft, p)}</button> : <span>{problemText(draft, p)}</span>}</li>)}</ul>
    </div>}
    {conflict !== null && <div class="wfb-conflict" role="alert"><span>{t('workflows.editor.conflict', { version: conflict })}</span><button class="btn" type="button" onClick={() => leave(() => { setConflict(null); setReadCount((n) => n + 1); })}>{t('workflows.editor.open_version', { version: conflict })}</button><button class="btn" type="button" onClick={() => setConflict(null)}>{t('workflows.editor.keep')}</button></div>}
    {error && <div class="wfb-error-banner" role="alert">{error}{!draft && <button class="btn" type="button" onClick={() => setReadCount((n) => n + 1)}>{t('workflows.common.retry')}</button>}</div>}
    {!draft && pending && <div class="wfb-loading"><div class="wfb-skeleton">{[0, 1, 2, 3, 4, 5].map((n) => <div key={n} />)}</div><div class="wfb-skeleton">{[0, 1, 2].map((n) => <div key={n} />)}</div></div>}
    {draft && opened && <div class={'wfb-editor-body wfb-view-' + view + ((phaseId || transitionIndex !== null || detailView) ? ' wfb-show-detail' : '')} style={{ '--wfb-nav': navWidth + 'px' }}>
      {view === 'diagram' ? <WorkflowMap draft={draft} selected={phase?.id ?? ''} selectedTransition={transitionIndex} select={(id) => { focusSelection(); select(id); }} selectTransition={(i) => { focusSelection(); selectTransition(i); }} problems={problems} labels={labels} zoom={zoom} setZoom={setZoom} fitKey={fitKey} connect={connect} readOnly={readOnly} /> : <div class="wfb-nav-pane"><Navigator draft={draft} selected={phase?.id ?? ''} block={blockId} select={select} problems={problems} readOnly={readOnly} add={add} reorder={reorder} /><Resizer side="right" class="wfb-resizer" label={t('workflows.phase.resize')} min={240} max={400} value={navWidth} reset={280} onChange={setNavWidth} /></div>}
      <aside class="wfb-panel" ref={panel} onFocusCapture={(e) => { if (e.target instanceof HTMLElement && e.target.matches('button, input, textarea, select')) { const target = e.target; const reveal = () => { if (document.activeElement === target) target.scrollIntoView({ block: 'nearest', inline: 'nearest' }); }; reveal(); requestAnimationFrame(reveal); } }} aria-label={transitionIndex !== null ? t('workflows.moves.label') : phase && !detailView ? t('workflows.phase.name') : t('workflows.editor.details')} onKeyDown={(e) => { if (e.key === 'Escape' && returnTarget.current?.isConnected) { e.preventDefault(); e.stopPropagation(); returnTarget.current.focus(); } }}>
        <div class="wfb-panel-head"><h2>{transitionIndex !== null ? t('workflows.moves.transition') : phase && !detailView ? (block ? t('workflows.phase.block_name') : t('workflows.phase.name')) : t('workflows.editor.details')}</h2><button type="button" class="btn icon" aria-label={t('workflows.details.close')} title={t('workflows.details.close')} onClick={() => { if (view === 'text') go(base + '/text'); else go(base + '/diagram'); }}><Icon name="x" size={14} /></button></div>
        {transitionIndex !== null ? <TransitionDetail draft={draft} index={transitionIndex} edit={edit} readOnly={readOnly} problems={problems} rule={(type) => setRule({ type })} remove={() => { edit((d) => { d.moves.splice(transitionIndex, 1); }); select(draft.moves[transitionIndex]!.fromPhaseId); }} /> : phase && !detailView ? <PhaseDetail key={editorKey} draft={draft} phase={phase} block={block} edit={edit} select={select} selectTransition={selectTransition} problems={problems} readOnly={readOnly} save={save} reorder={reorder} backToList={() => go(base + '/' + view)} focusName={focusName} /> : <div class="wfb-workflow-details">
          <section class="wfb-used"><h3>{t('workflows.details.repositories')}</h3>{(() => { const own = new Set(entries.filter((e) => e.scope === wf.WorkflowScope.REPOSITORY && e.name).map((e) => e.repositoryId)); const hasServer = entries.some((e) => e.scope === wf.WorkflowScope.SERVICE); const repos = s.repos.filter((r) => place.scope === wf.WorkflowScope.REPOSITORY ? r.id === place.repositoryId : !own.has(r.id) && (place.scope === wf.WorkflowScope.SERVICE || !hasServer)); return repos.length ? <ul>{repos.map((r) => <li key={r.id}>{r.name}</li>)}</ul> : <p class="muted">{t('workflows.details.none')}</p>; })()}</section>
          <h3 class="wfb-details-heading">{t('workflows.editor.settings')}</h3><LoopSettings draft={draft} readOnly={readOnly} edit={edit} />
          <h3 class="wfb-details-heading">{t('workflows.editor.history')}</h3><History opened={opened} readOnly={readOnly} restore={restore} pending={pending} />
        </div>}
      </aside>
    </div>}
    {rule && transitionIndex !== null && draft && <RuleDialog key={transitionIndex} draft={draft} index={transitionIndex} initial={rule.type} edit={edit} close={() => setRule(null)} />}
    {dirty && !readOnly && <div class="wfb-phone-save">{saveControls()}</div>}
    {copying && <CopyDialog s={s} entries={entries} folder={folder} source={savedPlace()} close={() => setCopying(false)} />}
  </div>;
}
