import { useEffect, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { go, href, Icon } from '../../lib';
import { confirm, toast } from '../../actions';
import { Dialog, Empty, Menu } from '../../ui';
import { ProjectSettingRow } from '../service';
import { captureSession } from '../../server/sync';
import * as wf from '../../server/workflows';
import { t } from '../../texts';
import type { State } from '../../types';
import { placeName, placeOf, placePath, savedAgo, workflowProblems } from './shared';

export function removeWorkflow(entry: wf.WorkflowEntry, entries: wf.WorkflowEntry[], folder: string, s: State, done: () => void) {
  const fallback = entry.scope === wf.WorkflowScope.REPOSITORY && entries.some((e) => e.scope === wf.WorkflowScope.SERVICE) ? t('workflows.place.server') : t('workflows.place.shipped');
  confirm({ title: t('workflows.list.delete_title', { name: entry.name }), body: entry.scope === wf.WorkflowScope.REPOSITORY ? t('workflows.list.delete_repo', { repository: placeName(placeOf(entry), s), fallback }) : t('workflows.list.delete_server', { fallback }), action: t('workflows.list.delete'), danger: true, waitForReply: true,
    onConfirm: async () => { try { await wf.deleteWorkflow(placeOf(entry, folder)); toast(t('workflows.list.deleted', { name: entry.name })); done(); return true; } catch (e) { toast(wf.failure(e), 'error'); return false; } } });
}

export function CopyDialog({ s, entries, folder, source, close }: { s: State; entries: wf.WorkflowEntry[]; folder: string; source?: wf.WorkflowPlace | undefined; close: () => void }) {
  const [session] = useState(captureSession);
  const sources = entries.filter((e) => e.name);
  const [from, setFrom] = useState(source ? placePath(source) : placePath(placeOf(sources.find((e) => e.scope === wf.WorkflowScope.SERVICE) ?? sources.find((e) => e.scope === wf.WorkflowScope.SHIPPED)!)));
  const hasServer = entries.some((e) => e.scope === wf.WorkflowScope.SERVICE);
  const [target, setTarget] = useState(hasServer ? 'repository' : 'server');
  const takenRepo = (id: string) => entries.some((e) => e.scope === wf.WorkflowScope.REPOSITORY && e.repositoryId === id);
  const [repo, setRepo] = useState(s.repos.find((r) => !takenRepo(r.id))?.id ?? '');
  const chosen = sources.find((e) => placePath(placeOf(e)) === from);
  const [name, setName] = useState(chosen?.name ?? '');
  const [busy, setBusy] = useState(false), [error, setError] = useState('');
  const create = async () => {
    if (!chosen || busy) return;
    setBusy(true); setError('');
    try {
      const read = await wf.readWorkflow(placeOf(chosen, folder));
      if (!session?.isCurrent()) return;
      const draft = wf.copyWorkflow(read.workflow!); draft.name = name.trim();
      const place: wf.WorkflowPlace = target === 'server' ? { scope: wf.WorkflowScope.SERVICE, folder } : { scope: wf.WorkflowScope.REPOSITORY, repositoryId: repo };
      await wf.saveWorkflow(place, 0, draft);
      if (!session.isCurrent()) return;
      close(); go(placePath(place) + '/diagram');
    } catch (e) { if (session?.isCurrent()) setError(wf.failure(e)); } finally { if (session?.isCurrent()) setBusy(false); }
  };
  return <Dialog title={source ? t('workflows.list.copy') : t('workflows.list.new')} onClose={() => !busy && close()} onSubmit={create} foot={<>
    <button type="button" class="btn" disabled={busy} onClick={close}>{t('workflows.common.cancel')}</button>
    <button type="submit" class="btn primary" disabled={busy || !name.trim() || !chosen || (target === 'server' ? hasServer : !repo || takenRepo(repo))}>{t('workflows.list.create')}</button>
  </>}>
    <div class="field"><label for="wfb-source">{t('workflows.list.start')}</label><select id="wfb-source" class="input" value={from} disabled={!!source || busy} onChange={(e) => { setFrom(e.currentTarget.value); setName(sources.find((x) => placePath(placeOf(x)) === e.currentTarget.value)?.name ?? ''); }}>{sources.map((e) => <option value={placePath(placeOf(e))} key={placePath(placeOf(e))}>{e.name} · {placeName(placeOf(e), s)}</option>)}</select></div>
    <div class="field"><label>{t('workflows.list.for')}</label><div class="seg" role="group" aria-label={t('workflows.list.for')}><button type="button" aria-pressed={target === 'server'} disabled={hasServer || busy} onClick={() => setTarget('server')}>{t('workflows.place.server')}</button><button type="button" aria-pressed={target === 'repository'} disabled={busy} onClick={() => setTarget('repository')}>{t('workflows.list.repository')}</button></div>
      {hasServer && <small class="muted">{t('workflows.list.server_taken')}</small>}
      {target === 'repository' && <select class="input" aria-label={t('workflows.list.repository')} disabled={busy} value={repo} onChange={(e) => setRepo(e.currentTarget.value)}><option value="">{t('workflows.list.choose_repository')}</option>{s.repos.map((r) => <option value={r.id} key={r.id} disabled={takenRepo(r.id)}>{r.name}{takenRepo(r.id) ? ' · ' + t('workflows.list.has_own') : ''}</option>)}</select>}
    </div>
    <div class="field"><label for="wfb-copy-name">{t('workflows.list.name')}</label><input id="wfb-copy-name" class="input" value={name} disabled={busy} onInput={(e) => setName(e.currentTarget.value)} /></div>
    {error && <p role="alert" class="error-text">{error}</p>}
  </Dialog>;
}

type Health = { problems: string[]; error?: string };
export function WorkflowList({ s }: { s: State }) {
  const [session] = useState(captureSession);
  const [entries, setEntries] = useState<wf.WorkflowEntry[]>([]), [folder, setFolder] = useState('');
  const [health, setHealth] = useState<Record<string, Health>>({});
  const [error, setError] = useState(''), [loading, setLoading] = useState(true), [filter, setFilter] = useState('');
  const [copy, setCopy] = useState<wf.WorkflowPlace | null | false>(false), [changing, setChanging] = useState(false), [path, setPath] = useState(''), [busy, setBusy] = useState(false);
  const [revision, refresh] = useState(0);
  useEffect(() => {
    let active = true; const current = () => active && !!session?.isCurrent(); setLoading(true); setError('');
    wf.listWorkflowSettings().then(async (list) => {
      if (!current()) return;
      setEntries(list.entries); setFolder(list.folder); setLoading(false);
      // A bounded queue keeps a long repository list from issuing all reads at once.
      let index = 0; const found: Record<string, Health> = {};
      await Promise.all(Array.from({ length: Math.min(4, list.entries.length) }, async () => {
        while (index < list.entries.length && current()) {
          const entry = list.entries[index++]!; const place = placeOf(entry, list.folder); const key = placePath(place);
          if (entry.scope === wf.WorkflowScope.SHIPPED) { found[key] = { problems: [] }; continue; }
          try { const read = await wf.readWorkflow(place); const problems = workflowProblems(read.workflow!, await wf.validateWorkflow(read.workflow!)).map((p) => p.reason); found[key] = { problems }; }
          catch (e) { found[key] = { problems: [], error: wf.failure(e) }; }
          if (current()) setHealth({ ...found });
        }
      }));
    }).catch((e) => { if (current()) { setError(wf.failure(e)); setLoading(false); } });
    return () => { active = false; };
  }, [revision]);
  const ordered = [...entries].sort((a, b) => b.scope - a.scope);
  const shown = ordered.filter((e) => (e.name + ' ' + placeName(placeOf(e), s)).toLowerCase().includes(filter.toLowerCase()));
  const changeFolder = async () => {
    if (busy) return; setBusy(true);
    try { await wf.setWorkflowFolder(path.trim(), folder); if (session?.isCurrent()) { setChanging(false); refresh(revision + 1); } }
    catch (e) { if (session?.isCurrent()) setError(wf.failure(e)); } finally { if (session?.isCurrent()) setBusy(false); }
  };
  const state = (e: wf.WorkflowEntry) => {
    const h = health[placePath(placeOf(e))];
    const failed = h?.error;
    return <div class="wfb-file-state"><span class={failed ? 'wfb-health wfb-error' : h?.problems.length ? 'wfb-health wfb-warn' : e.scope === wf.WorkflowScope.SHIPPED ? 'wfb-health muted' : 'wfb-health wfb-valid'} title={failed || h?.problems.join('\n')}><Icon size={14} name={failed ? 'circle-x' : h?.problems.length ? 'triangle-alert' : e.scope === wf.WorkflowScope.SHIPPED ? 'lock' : h ? 'circle-check' : 'ellipsis'} />{failed ? <><span class="wfb-invalid-desktop">{t('workflows.list.invalid')}</span><span class="wfb-invalid-phone">{t('workflows.list.invalid')}</span></> : h?.problems.length ? t('workflows.common.problems', { count: h.problems.length }) : e.scope === wf.WorkflowScope.SHIPPED ? t('workflows.common.read_only') : h ? t('workflows.common.valid') : t('workflows.editor.checking')}</span>{failed && <small class="wfb-invalid-phone wfb-error">{failed.split('\n')[0]}</small>}</div>;
  };
  const used = (e: wf.WorkflowEntry) => !health[placePath(placeOf(e))]?.error && e.projects ? t('workflows.list.projects', { count: e.projects }) : t('workflows.list.unused');
  const saved = (e: wf.WorkflowEntry) => e.scope === wf.WorkflowScope.SHIPPED ? t('workflows.list.shipped') : e.savedAt ? savedAgo(timestampMs(e.savedAt)) : '—';
  return <div class="svc-pane wfb-list">
    <div class="page-head"><h1 class="page-title">{t('workflows.list.title')}</h1><span class="grow" /><button type="button" class="btn primary" disabled={loading || !entries.length} onClick={() => setCopy(null)}><Icon name="plus" size={14} />{t('workflows.list.new')}</button></div>
    <p class="wfb-precedence muted">{t('workflows.list.precedence')}</p>
    {error && <Empty title={error}><button type="button" class="btn" onClick={() => refresh(revision + 1)}>{t('workflows.common.retry')}</button></Empty>}
    {loading ? <div class="wfb-skeleton" aria-label={t('workflows.common.loading')} aria-busy="true">{[0, 1, 2].map((n) => <div key={n} />)}</div> : <>

      <table class="table wfb-table" data-main aria-label={t('workflows.list.title')}><caption class="wfb-filter-caption">{entries.length > 12 && <label class="wfb-filter"><span>{t('workflows.list.filter_label')}</span><input class="input" type="search" aria-label={t('workflows.list.filter')} placeholder={t('workflows.list.filter')} value={filter} onInput={(e) => setFilter(e.currentTarget.value)} /></label>}</caption><thead><tr><th>{t('workflows.list.workflow')}</th><th class="wfb-secondary">{t('workflows.list.used')}</th><th class="wfb-secondary">{t('workflows.list.version')}</th><th class="wfb-secondary">{t('workflows.list.saved')}</th><th>{t('workflows.list.state')}</th><th aria-label={t('workflows.common.actions')} /></tr></thead><tbody>
        {shown.map((e) => { const place = placeOf(e, folder), url = placePath(place); return [<tr key={url} class="wfb-place-row" onClick={() => go(url + '/diagram')}><td><div class="wfb-workflow-name"><Icon name={e.scope === wf.WorkflowScope.SHIPPED ? 'lock' : 'workflow'} size={16} /><div><a href={href(url + '/diagram')} onClick={(ev) => ev.stopPropagation()}>{e.name || placeName(place, s)}</a>{e.name && e.name !== placeName(place, s) && <small class={e.scope === wf.WorkflowScope.REPOSITORY ? 'mono muted' : 'muted'}>{placeName(place, s)}</small>}<small class="wfb-phone-meta muted">{used(e)} · {e.version ? t('workflows.list.short_version', { version: e.version }) + ' · ' : ''}{saved(e)}</small>{health[url]?.error && <small class="wfb-phone-file-reason wfb-error">{health[url]!.error!.split('\n')[0]}</small>}</div></div></td>
          <td class="wfb-secondary">{used(e)}{e.scope === wf.WorkflowScope.SERVICE && <small class="muted">{t('workflows.list.other')}</small>}</td><td class="wfb-secondary num">{e.version ? t('workflows.list.short_version', { version: e.version }) : '—'}</td><td class="wfb-secondary" title={e.savedAt ? new Date(timestampMs(e.savedAt)).toLocaleString() : undefined}>{saved(e)}</td><td>{state(e)}</td><td><div class="wfb-row-actions"><Menu class="btn icon" label={t('workflows.common.actions')} align="end" trigger={<Icon name="ellipsis" size={15} />} items={[{ label: t('workflows.list.open'), onSelect: () => go(url + '/diagram') }, { label: t('workflows.list.copy'), onSelect: () => setCopy(place) }, { label: t('workflows.editor.history'), onSelect: () => go(url + '/history') }, ...(e.scope !== wf.WorkflowScope.SHIPPED ? [{ sep: true }, { label: t('workflows.list.delete'), danger: true, onSelect: () => removeWorkflow(e, entries, folder, s, () => refresh(revision + 1)) }] : [])]} /><Icon name="chevron-right" size={14} /></div></td></tr>, ...(health[url]?.error ? [<tr key={url + '-problem'} class="wfb-file-problem"><td colSpan={6}><span class="wfb-error">{t('workflows.list.file_invalid', { reason: health[url]!.error!.split('\n')[0]! })}</span></td></tr>] : [])]; })}
        {!shown.length && <tr data-empty><td colSpan={6}>{t('workflows.list.no_matches')}</td></tr>}
        {!filter && !entries.some((e) => e.scope === wf.WorkflowScope.SERVICE) && <tr><td colSpan={6}><span class="muted">{t('workflows.list.no_server')}</span> <button type="button" class="link" onClick={() => setCopy({ scope: wf.WorkflowScope.SHIPPED })}>{t('workflows.list.make_server')}</button></td></tr>}
      </tbody></table>
      <div class="wfb-folder"><ProjectSettingRow label={t('workflows.list.folder')}><div class="wfb-folder-control"><code>{folder || '—'}</code><button type="button" class="btn" onClick={() => { setPath(folder); setChanging(true); }}>{t('workflows.list.change')}</button></div></ProjectSettingRow></div>
    </>}
    {copy !== false && <CopyDialog s={s} entries={entries} folder={folder} source={copy ?? undefined} close={() => setCopy(false)} />}
    {changing && <Dialog title={t('workflows.list.folder')} onClose={() => !busy && setChanging(false)} onSubmit={changeFolder} foot={<><button type="button" class="btn" disabled={busy} onClick={() => setChanging(false)}>{t('workflows.common.cancel')}</button><button type="submit" class="btn primary" disabled={busy || !path.trim()}>{t('workflows.list.change_folder')}</button></>}><label class="field">{t('workflows.list.folder')}<input class="input" value={path} onInput={(e) => setPath(e.currentTarget.value)} /></label>{error && <p role="alert">{error}</p>}</Dialog>}
  </div>;
}
