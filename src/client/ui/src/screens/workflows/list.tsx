// The workflows and the agent profiles: the shipped ones, the owner's, and those of each repository.
import { useEffect, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { go, href, Icon } from '../../lib';
import { toast } from '../../actions';
import { Dialog, Empty, Menu } from '../../ui';
import { captureSession } from '../../server/sync';
import * as wf from '../../server/workflows';
import { t } from '../../texts';
import type { State } from '../../types';
import { Beside, decide, FilesToWrite, ProposalButtons, Together } from './history';
import { placeName, placePath, savedAgo } from './shared';

const isAgent = (kind: wf.DefinitionKind) => kind === wf.DefinitionKind.AGENT;
const nameOf = (e: wf.DefinitionEntry) => e.name || e.ref!.id;

/** Saves a copy of a definition as a global one or as a repository's own. */
export function CopyDialog({ s, kind, source, close }: { s: State; kind: wf.DefinitionKind; source?: wf.Ref | undefined; close: () => void }) {
  const [session] = useState(captureSession);
  const [entries, setEntries] = useState<wf.DefinitionEntry[]>([]), [existing, setExisting] = useState<string[]>([]);
  const [copy, setCopy] = useState<{ ref: wf.Ref; base: wf.Base | undefined; value: wf.Definition; writes: wf.Writes } | null>(null), [tries, setTries] = useState(0);
  const [from, setFrom] = useState(source ? placePath(source) : ''), [name, setName] = useState('');
  const [target, setTarget] = useState(''), [replace, setReplace] = useState(false);
  const [busy, setBusy] = useState(false), [error, setError] = useState('');
  useEffect(() => {
    wf.listDefinitions().then((r) => {
      if (!session?.isCurrent()) return;
      const all = r.entries.filter((e) => e.ref!.kind === kind && (e.current || e.ref!.scope === wf.DefinitionScope.SHIPPED));
      setEntries(all); setExisting(r.entries.map((e) => placePath(wf.refOf(e))));
      const first = all.find((e) => placePath(wf.refOf(e)) === from) ?? all.find((e) => e.ref!.id === (isAgent(kind) ? 'builder' : 'one-writer')) ?? all[0];
      if (first) { setFrom(placePath(wf.refOf(first))); setName((n) => n || t('workflows.list.copy_of', { name: nameOf(first) })); }
    }, (e) => { if (session?.isCurrent()) setError(wf.failure(e)); });
  }, []);
  const chosen = entries.find((e) => placePath(wf.refOf(e)) === from);
  const id = replace && chosen ? chosen.ref!.id : wf.idFrom(name);
  const scope = target ? wf.DefinitionScope.REPOSITORY : wf.DefinitionScope.GLOBAL;
  const taken = existing.includes(placePath({ kind, scope, repositoryId: target, id }));
  // The copy as a save sends it, with the version that it takes the place of and the files that the save writes.
  useEffect(() => {
    setCopy(null);
    if (!chosen || !id || taken || !name.trim()) return;
    let active = true; const live = () => active && !!session?.isCurrent();
    const timer = setTimeout(() => void (async () => {
      const [read, list] = await Promise.all([wf.readDefinition(wf.refOf(chosen)), wf.listDefinitions()]);
      const ref: wf.Ref = { kind, scope, repositoryId: target, id };
      const value = read.value.case === 'profile' ? { case: 'profile' as const, value: wf.copyProfile(read.value.value) } : { case: 'workflow' as const, value: wf.copyWorkflow(read.value.value) };
      value.value.id = id; value.value.name = name.trim();
      const wider = list.entries.filter((e) => e.ref!.kind === kind && e.ref!.id === id && e.current && e.ref!.scope < scope).sort((a, b) => b.ref!.scope - a.ref!.scope)[0];
      const writes = await wf.checkDefinition(ref, value);
      // A copy that takes the place of its own source starts from the version that was read.
      if (live()) setCopy({ ref, value, writes, base: wider && placePath(wf.refOf(wider)) === placePath(wf.refOf(chosen)) ? read.base : wider && { ref: wf.refOf(wider), version: wider.current!.version, sha256: wider.current!.sha256 } });
    })().catch((e) => { if (live()) setError(wf.failure(e)); }), 200);
    return () => { active = false; clearTimeout(timer); };
  }, [chosen, id, taken, name, target, tries]);
  const create = async () => {
    if (!copy || busy) return;
    setBusy(true); setError('');
    try {
      await wf.saveDefinition(copy.ref, copy.base, copy.value, copy.writes);
      if (!session?.isCurrent()) return;
      close(); go(placePath(copy.ref));
    } catch (e) { if (session?.isCurrent()) { setError(wf.failure(e)); setTries((n) => n + 1); } } finally { if (session?.isCurrent()) setBusy(false); }
  };
  return <Dialog title={isAgent(kind) ? t('workflows.list.new_agent') : t('workflows.list.new')} onClose={() => !busy && close()} onSubmit={create} foot={<>
    <button type="button" class="btn" disabled={busy} onClick={close}>{t('workflows.common.cancel')}</button>
    <button type="submit" class="btn primary" disabled={busy || !copy}>{t('workflows.list.create')}</button></>}>
    <div class="field"><label for="wfb-source">{t('workflows.list.start')}</label><select id="wfb-source" class="input" value={from} disabled={!!source || busy} onChange={(e) => { const next = e.currentTarget.value; setFrom(next); const entry = entries.find((x) => placePath(wf.refOf(x)) === next); if (entry) setName(replace ? nameOf(entry) : t('workflows.list.copy_of', { name: nameOf(entry) })); }}>{entries.map((e) => <option value={placePath(wf.refOf(e))} key={placePath(wf.refOf(e))}>{nameOf(e)} · {placeName(wf.refOf(e), s)}</option>)}</select></div>
    <div class="field"><label for="wfb-target">{t('workflows.list.for')}</label><select id="wfb-target" class="input" value={target} disabled={busy} onChange={(e) => setTarget(e.currentTarget.value)}><option value="">{t('workflows.place.global')}</option>{s.repos.map((r) => <option value={r.id} key={r.id}>{r.name}</option>)}</select></div>
    <div class="field"><label for="wfb-copy-name">{t('workflows.list.name')}</label><input id="wfb-copy-name" class="input" value={name} disabled={busy || !chosen} onInput={(e) => setName(e.currentTarget.value)} /></div>
    <label class="row"><input type="checkbox" checked={replace} disabled={busy || !chosen} onChange={(e) => { const on = e.currentTarget.checked; setReplace(on); if (chosen) setName(on ? nameOf(chosen) : t('workflows.list.copy_of', { name: nameOf(chosen) })); }} />{t('workflows.list.replace', { name: chosen ? nameOf(chosen) : '' })}</label>
    <div class="field"><span class="label">{t('workflows.agents.id')}</span><code>{id || '—'}</code></div>
    <FilesToWrite writes={copy && copy.writes} />
    {taken && <p role="alert" class="error-text">{t('workflows.list.taken', { id })}</p>}
    {error && <p role="alert" class="error-text">{error}</p>}
  </Dialog>;
}

export function WorkflowList({ s }: { s: State }) {
  const [session] = useState(captureSession);
  const [entries, setEntries] = useState<wf.DefinitionEntry[]>([]), [choices, setChoices] = useState<Record<string, string>>({});
  const [error, setError] = useState(''), [loading, setLoading] = useState(true), [filter, setFilter] = useState('');
  const [copy, setCopy] = useState<{ kind: wf.DefinitionKind; source?: wf.Ref } | null>(null), [revision, setRevision] = useState(0);
  const [reading, setReading] = useState(''), [read, setRead] = useState<Record<string, { commit: string; changes: number; problems: string[] }>>({});
  const refresh = () => setRevision((n) => n + 1);
  useEffect(() => {
    let active = true; const live = () => active && !!session?.isCurrent();
    wf.listDefinitions().then((r) => { if (!live()) return; setEntries(r.entries); setChoices(Object.fromEntries(r.choices.map((c) => [c.repositoryId, c.workflowId]))); setError(''); }, (e) => { if (live()) setError(wf.failure(e)); }).finally(() => { if (live()) setLoading(false); });
    return () => { active = false; };
  }, [revision]);
  const readFiles = async (id: string) => {
    if (reading) return; setReading(id);
    try { const r = await wf.readRepositoryDefinitions(id); if (session?.isCurrent()) { setRead({ ...read, [id]: { commit: r.commit, changes: r.proposed.length, problems: r.problems } }); refresh(); } }
    catch (e) { if (session?.isCurrent()) toast(wf.failure(e), 'error'); } finally { if (session?.isCurrent()) setReading(''); }
  };
  const choose = async (repositoryId: string, workflowId: string) => {
    const before = choices; setChoices({ ...choices, [repositoryId]: workflowId });
    try { await wf.chooseWorkflow({ repositoryId }, workflowId); } catch (e) { if (session?.isCurrent()) { setChoices(before); toast(wf.failure(e), 'error'); } }
  };
  const proposals = entries.filter((e) => e.proposed);
  const table = (kind: wf.DefinitionKind) => {
    const shown = entries.filter((e) => e.ref!.kind === kind && (nameOf(e) + ' ' + placeName(wf.refOf(e), s)).toLowerCase().includes(filter.toLowerCase()));
    return <table class="table wfb-table" data-main aria-label={isAgent(kind) ? t('workflows.list.agents') : t('workflows.list.title')}><thead><tr><th>{isAgent(kind) ? t('workflows.list.agent') : t('workflows.list.workflow')}</th><th class="wfb-secondary">{t('workflows.list.where')}</th><th class="wfb-secondary">{t('workflows.list.used')}</th><th class="wfb-secondary">{t('workflows.list.version')}</th><th class="wfb-secondary">{t('workflows.list.saved')}</th><th aria-label={t('workflows.common.actions')} /></tr></thead><tbody>
      {shown.map((e) => { const ref = wf.refOf(e), url = placePath(ref) + (e.current || ref.scope === wf.DefinitionScope.SHIPPED ? '' : `?version=${e.proposed?.version ?? 0}`), shipped = ref.scope === wf.DefinitionScope.SHIPPED;
        return <tr key={url} class="wfb-place-row" onClick={() => go(url)}><td><div class="wfb-workflow-name"><Icon name={shipped ? 'lock' : isAgent(kind) ? 'bot' : 'workflow'} size={16} /><div><a href={href(url)} onClick={(ev) => ev.stopPropagation()}>{nameOf(e)}</a>{e.purpose ? <small class="muted">{e.purpose}</small> : nameOf(e) !== ref.id && <small class="mono muted">{ref.id}</small>}</div></div></td>
          <td class="wfb-secondary">{placeName(ref, s)}</td><td class="wfb-secondary">{e.runs ? t('workflows.list.runs', { count: e.runs }) : t('workflows.list.unused')}</td><td class="wfb-secondary num">{shipped ? '—' : e.current ? t('workflows.list.short_version', { version: e.current.version }) : <span class="badge warn">{t('workflows.state.proposed')}</span>}</td>
          <td class="wfb-secondary">{shipped ? t('workflows.list.shipped') : e.current?.savedAt ? savedAgo(timestampMs(e.current.savedAt)) : '—'}</td>
          <td onClick={(ev) => ev.stopPropagation()}><div class="wfb-row-actions"><Menu class="btn icon" label={t('workflows.common.actions')} align="end" trigger={<Icon name="ellipsis" size={15} />} items={[{ label: t('workflows.list.open'), onSelect: () => go(url) }, { label: t('workflows.list.copy'), onSelect: () => setCopy({ kind, source: ref }) },
            ...(!shipped ? [{ sep: true }, { label: t('workflows.list.delete'), danger: true, onSelect: () => decide(ref, nameOf(e), { version: 0, runningAgents: 0 }, wf.DefinitionDecision.RETIRE, refresh) }] : [])]} /></div></td></tr>; })}
      {!shown.length && <tr data-empty><td colSpan={6}>{t('workflows.list.no_matches')}</td></tr>}</tbody></table>;
  };
  return <div class="svc-pane wfb-list">
    <div class="page-head"><h1 class="page-title">{t('workflows.list.title')}</h1><span class="grow" />{entries.length > 12 && <input class="input wfb-filter" type="search" aria-label={t('workflows.list.filter')} placeholder={t('workflows.list.filter')} value={filter} onInput={(e) => setFilter(e.currentTarget.value)} />}
      <button type="button" class="btn" disabled={loading || !entries.length} onClick={() => setCopy({ kind: wf.DefinitionKind.AGENT })}><Icon name="plus" size={14} />{t('workflows.list.new_agent')}</button><button type="button" class="btn primary" disabled={loading || !entries.length} onClick={() => setCopy({ kind: wf.DefinitionKind.WORKFLOW })}><Icon name="plus" size={14} />{t('workflows.list.new')}</button></div>
    {error && <Empty title={error}><button type="button" class="btn" onClick={refresh}>{t('workflows.common.retry')}</button></Empty>}
    {loading ? <div class="wfb-skeleton" aria-label={t('workflows.common.loading')} aria-busy="true">{[0, 1, 2].map((n) => <div key={n} />)}</div> : entries.length > 0 && <>
      {proposals.length > 0 && <section class="wfb-list-section" aria-label={t('workflows.list.waiting')}><h2>{t('workflows.list.waiting')}</h2><ul class="wfb-proposals">{proposals.map((e) => { const ref = wf.refOf(e); return <li key={placePath(ref)}><Icon name={isAgent(ref.kind) ? 'bot' : 'workflow'} size={16} /><a href={href(`${placePath(ref)}?version=${e.proposed!.version}`)}>{nameOf(e)}</a><span class="muted">{placeName(ref, s)} · {t('workflows.list.short_version', { version: e.proposed!.version })}{' · '}{e.proposed!.sourceCommit ? <code>{e.proposed!.sourceCommit.slice(0, 9)}</code> : t('workflows.decision.not_committed')}</span><Together version={e.proposed!} /><Beside version={e.proposed!} /><span class="grow" />
        <ProposalButtons place={ref} name={nameOf(e)} version={e.proposed!} done={refresh} /></li>; })}</ul></section>}
      <section class="wfb-list-section">{table(wf.DefinitionKind.WORKFLOW)}</section>
      <section class="wfb-list-section"><h2>{t('workflows.list.agents')}</h2>{table(wf.DefinitionKind.AGENT)}</section>
      <section class="wfb-list-section"><h2>{t('workflows.list.repositories')}</h2><table class="table wfb-repositories" aria-label={t('workflows.list.repositories')}><thead><tr><th>{t('workflows.list.repository')}</th><th>{t('workflows.list.for_projects')}</th><th>{t('workflows.list.files')}</th></tr></thead><tbody>
        {s.repos.map((r) => <tr key={r.id}><td>{r.name}</td><td><select class="input" aria-label={t('workflows.list.choice', { name: r.name })} value={choices[r.id] || 'build-loop'} onChange={(e) => void choose(r.id, e.currentTarget.value)}>{wf.workflowsFor(entries, r.id).map((e) => <option key={e.ref!.id} value={e.ref!.id}>{nameOf(e)}</option>)}</select></td>
          <td>{<div class="wfb-read"><button type="button" class="btn" disabled={!!reading} aria-busy={reading === r.id} onClick={() => void readFiles(r.id)}>{t('workflows.list.read')}</button>{read[r.id] && <span role="status">{read[r.id]!.changes ? t('workflows.list.read_changes', { count: read[r.id]!.changes }) : t('workflows.list.read_same')} · <code>{read[r.id]!.commit.slice(0, 9)}</code></span>}{read[r.id]?.problems.map((p) => <small class="wfb-error" role="alert" key={p}>{p}</small>)}</div>}</td></tr>)}</tbody></table></section>
    </>}
    {copy && <CopyDialog s={s} kind={copy.kind} source={copy.source} close={() => setCopy(null)} />}
  </div>;
}
