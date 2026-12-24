// One agent profile: who the agent is, its instructions, and the tools and permissions that it has.
import { useEffect, useRef, useState } from 'preact/hooks';
import { Code, ConnectError } from '@connectrpc/connect';
import { DiffView } from '../../agent-files';
import { CodeEditor } from '../../editor';
import { beforeRouteChange, go, Icon } from '../../lib';
import { confirm } from '../../actions';
import { captureSession } from '../../server/sync';
import { t } from '../../texts';
import type { Route, State } from '../../types';
import * as wf from '../../server/workflows';
import { useActions } from './agents';
import { CopyDialog } from './list';
import { History, Proposal } from './history';
import { placeName, placePath } from './shared';

const list = (items: string[], id: string, on: boolean) => on ? [...items, id] : items.filter((x) => x !== id);

export function ProfileEditor({ s, route, place }: { s: State; route: Route; place: wf.Ref }) {
  const [session] = useState(captureSession);
  const current = () => !!session?.isCurrent();
  const actions = useActions();
  const [opened, setOpened] = useState<wf.Opened<wf.AgentProfile> | null>(null), [draft, setDraft] = useState<wf.AgentProfile | null>(null);
  const [approved, setApproved] = useState<wf.Definition | null>(null);
  const [error, setError] = useState(''), [problems, setProblems] = useState<string[]>([]), [checking, setChecking] = useState(false);
  const [pending, setPending] = useState(false), [status, setStatus] = useState(''), [copying, setCopying] = useState(false), [reads, setReads] = useState(0);
  const [editorKey, setEditorKey] = useState(0);
  // The earlier version in the editor, and what the return to it starts from.
  const [restored, setRestored] = useState<{ version: number; value: wf.AgentProfile; base: wf.Draft } | null>(null);
  const permitLeave = useRef(false), generation = useRef(0);
  const asked = route.query.get('version'), wanted = asked && /^\d+$/.test(asked) ? Number(asked) : undefined;
  // The link of a run opens the text that this run uses, which no later version changes.
  const run = route.query.get('run'), runAgent = route.query.get('agent') ?? '';
  const shown = opened?.versions.find((v) => v.version === opened.version);
  const proposed = shown?.state === wf.DefinitionState.PROPOSED;
  const readOnly = place.scope === wf.DefinitionScope.SHIPPED || proposed || !!run;
  const dirty = !!opened && !!draft && !wf.sameProfile(opened.value, draft);
  const reverts = !!restored && !!draft && wf.sameProfile(restored.value, draft);
  const base = placePath(place);
  useEffect(() => {
    let active = true; const live = () => active && current(); setPending(true); setError('');
    void (async () => {
      try {
        const read = run ? await wf.readRunProfile(run, runAgent) : await wf.readDefinition(place, wanted);
        const own = read.versions.find((v) => v.version === read.version)?.state === wf.DefinitionState.PROPOSED ? await wf.readDefinition(place).then((r) => r.value, () => null) : null;
        if (!live() || read.value.case !== 'profile') return;
        setOpened({ ...read, value: read.value.value }); setDraft(wf.copyProfile(read.value.value)); setApproved(own); setRestored(null); setProblems([]); setEditorKey((n) => n + 1);
      } catch (e) { if (live()) setError(wf.failure(e)); } finally { if (live()) setPending(false); }
    })();
    return () => { active = false; };
  }, [reads, wanted, run, runAgent]);
  useEffect(() => {
    if (!draft || readOnly) return;
    let active = true; const gen = ++generation.current; setChecking(true);
    const timer = setTimeout(() => wf.checkDefinition(place, { case: 'profile', value: draft }).then((r) => { if (active && current() && gen === generation.current) setProblems(r.problems); }, (e) => { if (active && current()) setProblems([wf.failure(e)]); })
      .finally(() => { if (active && current() && gen === generation.current) setChecking(false); }), 200);
    return () => { active = false; clearTimeout(timer); };
  }, [draft]);
  useEffect(() => {
    const here = location.hash, state = history.state;
    const remove = beforeRouteChange(() => {
      if (!dirty || permitLeave.current || location.hash.split('?')[0] === '#' + base) return true;
      const target = location.hash; history.replaceState(state, '', here);
      confirm({ title: t('workflows.editor.discard_title'), body: t('workflows.editor.discard_body'), action: t('workflows.editor.discard'), onConfirm: () => { permitLeave.current = true; go(target.slice(1)); } });
      return false;
    });
    const before = (e: BeforeUnloadEvent) => { if (dirty) { e.preventDefault(); e.returnValue = ''; } };
    addEventListener('beforeunload', before); return () => { remove(); removeEventListener('beforeunload', before); };
  }, [dirty, route.path, route.query.toString()]);
  const edit = (change: (d: wf.AgentProfile) => void) => { if (!draft || readOnly || pending) return; const next = wf.copyProfile(draft); change(next); setDraft(next); setStatus(''); };
  const save = async () => {
    if (!opened || !draft || pending || checking || problems.length || readOnly || !dirty) return;
    setPending(true); setError('');
    try {
      const version = reverts ? await wf.saveCaused(place, restored.base, draft, { case: 'revertsTo', value: restored.version }) : await wf.saveDefinition(place, opened.version, { case: 'profile', value: draft });
      if (!current()) return;
      setStatus(t('workflows.editor.saved', { version }));
      // A repository's version is proposed, and its page has the files that the owner commits.
      const next = reverts && place.scope === wf.DefinitionScope.REPOSITORY ? `${base}?version=${version}` : base;
      if (wanted !== undefined || next !== base) { permitLeave.current = true; go(next); permitLeave.current = false; }
      setReads((n) => n + 1);
    } catch (e) {
      if (current()) setError(e instanceof ConnectError && e.code === Code.Aborted ? e.rawMessage : wf.failure(e));
    } finally { if (current()) setPending(false); }
  };
  const restore = (version: number) => {
    const load = () => Promise.all([wf.readDefinition(place, version), wf.readDraft(place)]).then(([r, from]) => { if (current() && r.value.case === 'profile') { setDraft(wf.copyProfile(r.value.value)); setRestored({ version, value: r.value.value, base: from }); setStatus(t('workflows.editor.restored', { version })); setEditorKey((n) => n + 1); } }, (e) => current() && setError(wf.failure(e)));
    if (dirty) confirm({ title: t('workflows.editor.discard_title'), body: t('workflows.editor.discard_body'), action: t('workflows.editor.discard'), onConfirm: () => { void load(); } }); else void load();
  };
  const changed = () => { permitLeave.current = true; go(base); permitLeave.current = false; setReads((n) => n + 1); };
  const tools = actions.filter((a) => a.tool), permissions = [...new Map(actions.map((a) => [a.permission, a])).values()].filter((a) => a.permission);
  const lacks = draft ? tools.filter((a) => draft.tools.includes(a.tool) && a.permission && !draft.permissions.includes(a.permission)) : [];
  const reason = problems.length ? t('workflows.editor.fix_problems', { count: problems.length }) : checking ? t('workflows.editor.checking') : pending ? t('workflows.editor.saving') : !dirty ? t('workflows.editor.no_changes') : undefined;
  const text = (id: string, label: string, value: string, set: (d: wf.AgentProfile, v: string) => void) => <label class="field" for={id}><span>{label}</span>{readOnly ? <span>{value || '—'}</span> : <input id={id} class="input" value={value} onInput={(e) => { const v = e.currentTarget.value; edit((d) => set(d, v)); }} />}</label>;
  return <div class="wfb wfb-profile" aria-busy={pending}>
    <header class="wfb-editor-header"><div class="wfb-editor-title"><h1>{draft?.name ?? place.id}</h1><span class="muted">{placeName(place, s)}{opened && opened.version > 0 && ' · ' + t('workflows.editor.version', { version: opened.version })}{run && ' · ' + t('workflows.profile.of_run')}</span></div><span class="grow" />
      <div class="wfb-toolbar">{readOnly ? <span class="wfb-read-only muted"><Icon name="lock" size={14} />{t('workflows.editor.read_only')}</span> : <><span class="wfb-state" role="status">{checking ? '' : status || (dirty ? t('workflows.editor.unsaved') : '')}</span>
        {dirty && <button type="button" class="btn" disabled={pending} onClick={() => { setDraft(wf.copyProfile(opened!.value)); setEditorKey((n) => n + 1); }}>{t('workflows.editor.discard')}</button>}
        <span class="wfb-save-reason" title={reason}><button type="button" class="btn primary" disabled={!!reason} onClick={() => void save()}>{t('workflows.editor.save_version', { version: Math.max(0, ...(opened?.versions.map((v) => v.version) ?? [])) + 1 })}</button></span></>}
        {opened && !run && <button type="button" class="btn" onClick={() => setCopying(true)}>{t('workflows.list.copy')}</button>}</div></header>
    {error && <div class="wfb-error-banner" role="alert">{error}<button type="button" class="btn" onClick={() => setReads((n) => n + 1)}>{t('workflows.common.retry')}</button></div>}
    {proposed && draft && opened && <Proposal place={place} name={draft.name} version={shown!} before={approved} after={{ case: 'profile', value: draft }} files={opened.files} reread={() => setReads((n) => n + 1)} done={changed} />}
    {reverts && dirty && <section class="wfb-proposal" aria-label={t('workflows.decision.changes')}><span class="muted">{t('workflows.change.base', { place: placeName(restored.base.base, s) })}{restored.base.version > 0 && ' · ' + t('workflows.history.version', { version: restored.base.version })}</span>
      <div class="wfb-proposal-diff"><DiffView before={wf.textOf({ case: 'profile', value: restored.base.profile })} after={wf.textOf({ case: 'profile', value: draft })} label={t('workflows.decision.changes')} /></div></section>}
    {draft && opened && <div class="wfb-pane">
      {problems.map((p) => <p class="wfb-error" role="alert" key={p}><Icon name="triangle-alert" size={14} /> {p}</p>)}
      <div class="wfb-agent-fields">{text('wfb-p-name', t('workflows.list.name'), draft.name, (d, v) => { d.name = v; })}{text('wfb-p-label', t('workflows.profile.label'), draft.label, (d, v) => { d.label = v; })}</div>
      {text('wfb-p-purpose', t('workflows.profile.purpose'), draft.purpose, (d, v) => { d.purpose = v; })}
      <section class="wfb-section"><div class="wfb-section-head"><h2>{t('workflows.agents.instructions')}</h2></div><div class="wfb-steps"><CodeEditor key={editorKey} doc={draft.prompt} path="prompt.md" scrollLabel={t('workflows.agents.instructions')} wrap readOnly={readOnly} onSave={() => void save()} onChange={(v) => edit((d) => { d.prompt = v; })} /></div></section>
      <section class="wfb-section"><div class="wfb-section-head"><h2>{t('workflows.profile.permissions')}</h2></div><div class="wfb-actions-grid">{permissions.map((a) => <label key={a.permission} title={a.description}><input type="checkbox" disabled={readOnly} checked={draft.permissions.includes(a.permission)} onChange={(e) => { const on = e.currentTarget.checked; edit((d) => { d.permissions = list(d.permissions, a.permission, on); }); }} /><span><code>{a.permission}</code><small class="muted">{a.description}</small></span></label>)}</div></section>
      <section class="wfb-section"><div class="wfb-section-head"><h2>{t('workflows.profile.tools')}</h2></div>
        {lacks.map((a) => <p class="wfb-warn" key={a.tool}><Icon name="triangle-alert" size={14} /> {t('workflows.profile.lacks', { tool: a.tool, permission: a.permission })}</p>)}
        <div class="wfb-actions-grid">{tools.map((a) => <label key={a.tool}><input type="checkbox" disabled={readOnly} checked={draft.tools.includes(a.tool)} onChange={(e) => { const on = e.currentTarget.checked; edit((d) => { d.tools = list(d.tools, a.tool, on); }); }} /><span><code>{a.tool}</code>{a.permission && <small class="muted">{a.permission}</small>}</span></label>)}</div></section>
      {!run && <section class="wfb-section"><div class="wfb-section-head"><h2>{t('workflows.editor.history')}</h2></div><History place={place} name={draft.name} opened={opened} restore={restore} readOnly={readOnly} pending={pending} changed={changed} /></section>}
    </div>}
    {copying && opened && <CopyDialog s={s} kind={wf.DefinitionKind.AGENT} source={place} close={() => setCopying(false)} />}
  </div>;
}
