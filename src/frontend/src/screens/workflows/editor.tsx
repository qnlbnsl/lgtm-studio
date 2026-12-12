import { useEffect, useRef, useState } from 'preact/hooks';
import { Code, ConnectError } from '@connectrpc/connect';
import { beforeRouteChange, go, href, Icon } from '../../lib';
import { confirm } from '../../actions';
import { Empty, Menu, Resizer, Tabs } from '../../ui';
import { captureSession } from '../../server/sync';
import { t } from '../../texts';
import type { Route, State } from '../../types';
import * as wf from '../../server/workflows';
import { CopyDialog, removeWorkflow } from './list';
import { History } from './history';
import { LoopSettings } from './loop-settings';
import { WorkflowMap } from './map';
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
  const problemButton = useRef<HTMLButtonElement>(null);
  const problemPanel = useRef<HTMLDivElement>(null);
  const closeProblems = () => { setShowProblems(false); problemButton.current?.focus(); };
  useEffect(() => { if (showProblems) problemPanel.current?.querySelector('button')?.focus(); }, [showProblems]);
  const [editorKey, setEditorKey] = useState(0), [focusName, setFocusName] = useState(''), [navWidth, setNavWidth] = useState(280);
  const generation = useRef(0), permitLeave = useRef(false);
  const readOnly = place.scope === wf.WorkflowScope.SHIPPED;
  const dirty = !!opened?.workflow && !!draft && !wf.sameWorkflow(opened.workflow, draft);
  const base = placePath(place), phaseId = route.query.get('phase') ?? '', blockId = route.query.get('block') ?? '';
  const lastSelection = useRef(''); if (phaseId) lastSelection.current = phaseId;
  const phase = draft?.phases.find((p) => p.id === (phaseId || lastSelection.current)) ?? draft?.phases[0];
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
  const select = (id: string, b = '') => { const query = new URLSearchParams({ phase: id }); if (b) query.set('block', b); go(base + '/phases?' + query); };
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
    setPending(true); setError(''); wf.readWorkflow(savedPlace(), version).then((r) => { if (current()) { setDraft(wf.copyWorkflow(r.workflow!)); setRestored(version); setStatus(''); setChecking(true); setEditorKey((n) => n + 1); go(base + '/phases'); } }).catch((e) => current() && setError(wf.failure(e))).finally(() => current() && setPending(false));
  });
  const reorder = (id: string, delta: number) => edit((d) => { const index = d.phases.findIndex((p) => p.id === id); if (index + delta < 0 || index + delta >= d.phases.length) return; const [p] = d.phases.splice(index, 1); d.phases.splice(index + delta, 0, p!); });
  const add = (scope: wf.PhaseScope) => {
    if (!draft) return; const after = phase?.scope === scope ? phase : draft.phases.filter((p) => p.scope === scope).at(-1);
    const p = wf.newPhase(draft, after, t('workflows.phase.new'), t('workflows.phase.new_block')); p.scope = scope;
    edit((d) => { d.phases.splice(after ? d.phases.findIndex((p) => p.id === after.id) + 1 : d.phases.length, 0, p); }); setFocusName(p.id); select(p.id);
  };
  const state = checking ? t('workflows.editor.checking') : status || (restored !== null ? t('workflows.editor.restored', { version: restored }) : dirty ? t('workflows.editor.unsaved') : '');
  const blocked = pending || checking || problems.length > 0 || !dirty;
  const saveReason = problems.length ? t('workflows.editor.fix_problems', { count: problems.length }) : checking ? t('workflows.editor.checking') : pending ? t('workflows.editor.saving') : !dirty ? t('workflows.editor.no_changes') : undefined;
  const saveControls = () => <><span class="wfb-state" role="status" aria-live="polite">{state}</span>{dirty && <button class="btn" type="button" disabled={pending} onClick={() => opened && accept(opened)}>{t('workflows.editor.discard')}</button>}<span class="wfb-save-reason" title={saveReason}><button class="btn primary" type="button" disabled={blocked} onClick={save}>{t('workflows.editor.save_version', { version: (opened?.version ?? 0) + 1 })}</button></span></>;

  const currentEntry = entries.find((e) => placePath(placeOf(e)) === base);
  return <div class="wfb" aria-busy={pending}>
    <div class="tabrow wfb-tabs"><Tabs current={tab} base={base + '/'} tabs={[{ id: 'phases', label: t('workflows.editor.phases') }, { id: 'map', label: t('workflows.editor.map') }, { id: 'settings', label: t('workflows.editor.settings') }, { id: 'history', label: t('workflows.editor.history'), count: opened?.versions.length }]} /><span class="grow" />
      {opened && <div class="wfb-toolbar">{problems.length > 0 && draft && <button ref={problemButton} type="button" class="btn wfb-warn" aria-expanded={showProblems} aria-controls="wfb-problems" onClick={() => setShowProblems(!showProblems)}><Icon name="triangle-alert" size={14} />{t('workflows.common.problems', { count: problems.length })}</button>}
        {readOnly ? <><span class="wfb-read-only muted"><Icon name="lock" size={14} />{t('workflows.editor.read_only')}</span><button class="btn primary" type="button" onClick={() => setCopying(true)}>{entries.some((e) => e.scope === wf.WorkflowScope.SERVICE) ? t('workflows.editor.copy_repository') : t('workflows.editor.copy_server')}</button></> : <><div class="wfb-desktop-save">{saveControls()}</div>{!dirty && status && <span class="wfb-state wfb-phone-status muted" role="status">{status}</span>}<Menu class="btn icon" label={t('workflows.common.actions')} align="end" trigger={<Icon name="ellipsis" size={15} />} items={[{ label: t('workflows.list.copy'), onSelect: () => leave(() => setCopying(true)) }, { sep: true }, { label: t('workflows.list.delete'), danger: true, onSelect: () => currentEntry && removeWorkflow(currentEntry, entries, opened.folder || folder, s, () => { permitLeave.current = true; go('/workflows'); }) }]} /></>}
      </div>}
    </div>
    {showProblems && problems.length > 0 && draft && <div ref={problemPanel} id="wfb-problems" class="wfb-problems-panel" role="region" aria-label={t('workflows.common.problem_list')} onKeyDown={(e) => { if (e.key === 'Escape') { e.preventDefault(); closeProblems(); } }}>
      <div class="wfb-section-head"><h2>{t('workflows.common.problems', { count: problems.length })}</h2><button class="btn" type="button" onClick={closeProblems}>{t('workflows.common.close_problems')}</button></div>
      <ul>{problems.map((p, i) => <li key={i}>{problemTarget(draft, p) ? <button type="button" class="link wfb-problem-text" onClick={() => { const target = problemTarget(draft, p)!; setShowProblems(false); select(target.phase, target.block); requestAnimationFrame(() => { const row = target.move !== undefined ? document.querySelector<HTMLElement>(`.wfb-moves [data-move="${target.move}"]`) : document.querySelector<HTMLElement>('.wfb-title'); row?.focus(); }); }}>{problemText(draft, p)}</button> : <span>{problemText(draft, p)}</span>}</li>)}</ul>
    </div>}
    {conflict !== null && <div class="wfb-conflict" role="alert"><span>{t('workflows.editor.conflict', { version: conflict })}</span><button class="btn" type="button" onClick={() => leave(() => { setConflict(null); setReadCount((n) => n + 1); })}>{t('workflows.editor.open_version', { version: conflict })}</button><button class="btn" type="button" onClick={() => setConflict(null)}>{t('workflows.editor.keep')}</button></div>}
    {error && <div class="wfb-error-banner" role="alert">{error}{!draft && <button class="btn" type="button" onClick={() => setReadCount((n) => n + 1)}>{t('workflows.common.retry')}</button>}</div>}
    {!draft && pending && <div class="wfb-loading"><div class="wfb-skeleton">{[0, 1, 2, 3, 4, 5].map((n) => <div key={n} />)}</div><div class="wfb-skeleton">{[0, 1, 2].map((n) => <div key={n} />)}</div></div>}
    {draft && opened && <>{tab === 'phases' && <div class={'wfb-body' + (phaseId ? ' wfb-show-detail' : '')} style={{ '--wfb-nav': navWidth + 'px' }}>
      <div class="wfb-nav-pane"><Navigator draft={draft} selected={phase?.id ?? ''} block={blockId} select={select} problems={problems} readOnly={readOnly} add={add} reorder={reorder} /><Resizer side="right" class="wfb-resizer" label={t('workflows.phase.resize')} min={240} max={400} value={navWidth} reset={280} onChange={setNavWidth} /></div>
      <PhaseDetail key={editorKey} draft={draft} phase={phase} block={block} edit={edit} select={select} problems={problems} readOnly={readOnly} save={save} reorder={reorder} backToList={() => go(base + '/phases')} focusName={focusName} />
    </div>}{tab === 'map' && <WorkflowMap draft={draft} selected={phase?.id ?? ''} select={select} />}{tab === 'settings' && <LoopSettings draft={draft} readOnly={readOnly} edit={edit} />}{tab === 'history' && <History opened={opened} readOnly={readOnly} restore={restore} pending={pending} />}</>}
    {dirty && !readOnly && <div class="wfb-phone-save">{saveControls()}</div>}
    {copying && <CopyDialog s={s} entries={entries} folder={folder} source={savedPlace()} close={() => setCopying(false)} />}
  </div>;
}
