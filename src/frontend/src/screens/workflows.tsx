import { errorText } from '../live/reads';
import { randomId } from '../secure-context';
// Workflow definitions are edited here; project execution remains the build loop.
import { useState, useEffect, useRef } from 'preact/hooks';
import { live, href, ago, Icon, store } from '../lib';
import { Dialog, Menu } from '../ui';
import * as engine from '../engine';
import { confirm } from '../actions';
import { captureSession } from '../server/sync';
import { validateWorkflow as sampleError, workflowRoles as roles } from '../workflow-contracts';
import type { Repo, State } from '../types';
import { t } from '../texts';
import * as wf from '../server/workflows';
import { timestampMs } from '@bufbuild/protobuf/wkt';

// The shape of a workflow file, as packages/contracts/src/workflows.ts defines it.
export interface WorkflowStep { from: string; to: string; when: string; role: string }
export interface WorkflowBlock { id: string; name: string; role: string; steps: WorkflowStep[]; end?: boolean }
export interface WorkflowPhase { id: string; name: string; blocks: WorkflowBlock[] }
export interface WorkflowMove { from: string; to: string; when: string }
export interface WorkflowDefinition { name: string; phases: WorkflowPhase[]; moves: WorkflowMove[]; settings: Record<string, boolean | number | null> }
// `version` counts the saves of a workflow. The first save of a clone is version 1.
export interface WorkflowSummary { scope: string; id: string; name: string; readOnly: boolean; error?: string; canDelete?: boolean; version?: number }
/** One older version of a workflow, kept beside its file. The owner decided on 2026-11-23 to keep them. */
export interface WorkflowVersion { version: number; savedAt: number }
export interface WorkflowRecord extends WorkflowSummary { definition: WorkflowDefinition }
interface WorkflowFolder { scope: string; error?: string; truncated?: boolean; limit?: number }
// `version` on a save is the version that was edited. `version` on `readVersion` is the one to read.
interface WorkflowParams { repoId?: string; scope?: string; id?: string; name?: string; target?: string; definition?: WorkflowDefinition; version?: number }
/** What a workflow request answers. Each request fills only its own fields. */
interface WorkflowReply { items?: WorkflowSummary[]; folders?: WorkflowFolder[]; workflow?: WorkflowRecord; valid?: boolean; error?: string; versions?: WorkflowVersion[] }

const copy = <T,>(value: T): T => JSON.parse(JSON.stringify(value));
const key = 'lgtm-mock:workflows';
// The sample keeps what the engine will keep in a history folder beside each workflow file:
// the number of the current version, and whole copies of the versions before it.
const historyKey = 'lgtm-mock:workflow-history';
const KEPT = 20;
interface Kept { version: number; history: (WorkflowVersion & { definition: WorkflowDefinition })[] }
const id = () => 'item-' + randomId().slice(0, 12);
const label = (role: string) => role.split('-').map((s) => s[0]!.toUpperCase() + s.slice(1)).join(' ');
async function sample(tag: string, p: WorkflowParams): Promise<WorkflowReply | undefined> {
  const workspace = store.state;
  const scope = captureSession();
  const defaultDefinition: WorkflowDefinition = await fetch(new URL('../../assets/build-loop.json', import.meta.url)).then((r) => { if (!r.ok) throw Error(t('workflows.sample.the_default_workflow_is_unavailable')); return r.json(); });
  if (store.state !== workspace || live.on || (scope && !scope.isCurrent())) throw Error(t('workflows.sample.the_workflow_is_unavailable'));
  const data: Record<string, WorkflowDefinition> = JSON.parse(localStorage.getItem(key) || '{}');
  const kept: Record<string, Kept> = JSON.parse(localStorage.getItem(historyKey) || '{}');
  const keyOf = (scope: string, id: string) => (scope === 'user' ? 'user' : p.repoId) + ':' + id;
  const keptOf = (k: string): Kept => kept[k] || { version: 1, history: [] };
  const summary = (scope: string, id: string, definition: WorkflowDefinition): WorkflowSummary => ({ scope, id, name: definition.name, readOnly: scope === 'default', ...(scope === 'default' ? {} : { version: keptOf(keyOf(scope, id)).version }) });
  const records = [{ ...summary('default', 'build-loop', defaultDefinition), definition: defaultDefinition }, ...Object.entries(data).filter(([k]) => k.startsWith((p.repoId || 'user') + ':') || k.startsWith('user:')).map(([k, d]) => ({ ...summary(k.startsWith('user:') ? 'user' : 'repository', k.split(':')[1]!, d), definition: d }))];
  const current = records.find((r) => r.scope === p.scope && r.id === p.id);
  const save = () => {
    if (workspace.server.repositoryMode) throw Error(t('workflows.sample.the_workflow_is_unavailable'));
    localStorage.setItem(key, JSON.stringify(data));
    localStorage.setItem(historyKey, JSON.stringify(kept));
  };
  if (tag === 'list') return { items: records.map(({ definition, ...r }) => r) };
  if (tag === 'validate') { const error = sampleError(p.definition); return { valid: !error, error }; }
  if (!current) throw Error(t('workflows.sample.the_workflow_is_unavailable'));
  if (tag === 'read') return { workflow: copy(current) };
  if (tag === 'clone') {
    const newId = p.name!.trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '').slice(0, 64) || 'workflow-' + randomId();
    const k = (p.target === 'user' ? 'user' : p.repoId) + ':' + newId;
    if (data[k]) throw Error(t('workflows.sample.that_workflow_already_exists'));
    const definition = { ...copy(current.definition), name: p.name! };
    const error = sampleError(definition); if (error) throw Error(error);
    data[k] = definition; save(); return { workflow: { ...summary(p.target!, newId, definition), definition } };
  }
  if (p.scope === 'default') throw Error(t('workflows.sample.the_default_workflow_is_read_only'));
  const k = (p.scope === 'user' ? 'user' : p.repoId) + ':' + p.id;
  const mine = keptOf(k);
  if (tag === 'versions') return { versions: mine.history.map(({ version, savedAt }) => ({ version, savedAt })).reverse() };
  if (tag === 'readVersion') {
    const old = mine.history.find((h) => h.version === p.version); if (!old) throw Error(t('workflows.sample.that_version_is_no_longer_kept'));
    return { workflow: { ...summary(p.scope!, p.id!, current.definition), definition: copy(old.definition) } };
  }
  if (tag === 'save') {
    const error = sampleError(p.definition); if (error) throw Error(error);
    // A save names the version it edited. A newer version on disk means someone else saved first.
    if (p.version != null && p.version !== mine.version) throw Error(t('workflows.sample.the_workflow_changed_since_you_opened'));
    kept[k] = { version: mine.version + 1, history: [...mine.history, { version: mine.version, savedAt: Date.now(), definition: copy(current.definition) }].slice(-KEPT) };
    data[k] = copy(p.definition!); save(); return { workflow: { ...summary(p.scope!, p.id!, p.definition!), definition: p.definition! } };
  }
  if (tag === 'delete') { delete data[k]; delete kept[k]; save(); return {}; }
}
// Every tag answers with its own fields, so a caller reads only the fields its tag fills.
const request = (tag: string, p: WorkflowParams): Promise<WorkflowReply> => (live.on ? engine.request('client.workflows.' + tag, p) : sample(tag, p)) as Promise<WorkflowReply>;

interface CloneDialogProps { repositories: Repo[]; repoId: string; onClone: (name: string, target: string) => void; close: () => void; pending: boolean; error: string }
function CloneDialog({ repositories, repoId, onClone, close, pending, error }: CloneDialogProps) {
  const [name, setName] = useState(''); const [target, setTarget] = useState('user');
  return <Dialog title={t('workflows.clone_dialog.clone_workflow')} onClose={() => !pending && close()} onSubmit={() => onClone(name, target)} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{t('workflows.clone_dialog.cancel')}</button>
      <button class="btn primary" type="submit" disabled={pending || !name.trim()}>{t('workflows.clone_dialog.create_copy')}</button>
    </>}>
    <div class="field">
      <label for="wfl-clone-name">{t('workflows.clone_dialog.workflow_name')}</label>
      <input id="wfl-clone-name" class="input" value={name} onInput={(e) => setName(e.currentTarget.value)} disabled={pending} autofocus />
    </div>
    <div class="field">
      <label for="wfl-target">{t('workflows.clone_dialog.save_in')}</label>
      <select id="wfl-target" class="input" value={target} disabled={pending} onChange={(e) => setTarget(e.currentTarget.value)}>
        <option value="user">{t('workflows.clone_dialog.your_workflows')}</option>
        <option value="repository" disabled={!repoId}>
          {repoId ? t('workflows.clone_dialog.this_repository_name', { name: String(repositories.find((r) => r.id === repoId)?.name) }) : t('workflows.clone_dialog.this_repository_choose_a_repository_first')}
        </option>
      </select>
    </div>
    {error && <p role="alert">{error}</p>}
  </Dialog>;
}
function OrderButtons({ name, index, count, move }: { name: string; index: number; count: number; move: (delta: number) => void }) {
  return <>
    <button type="button" class="btn sm" aria-label={t('workflows.order_buttons.move_name_earlier', { name })} disabled={index === 0} onClick={() => move(-1)}>
      {t('workflows.order_buttons.earlier')}
    </button>
    <button type="button" class="btn sm" aria-label={t('workflows.order_buttons.move_name_later', { name })} disabled={index === count - 1} onClick={() => move(1)}>
      {t('workflows.order_buttons.later')}
    </button>
  </>;
}
/** The Workflows page: the server's workflows when it has them, else the sample's or the old engine's. */
export function Workflows({ s }: { s: State }) {
  return !live.on && s.server.repositoryMode && wf.workflowsOffered() ? <ServerWorkflows s={s} /> : <SampleWorkflows s={s} />;
}
function SampleWorkflows({ s }: { s: State }) {
  const [folders, setFolders] = useState<WorkflowFolder[]>([]);
  const [items, setItems] = useState<WorkflowSummary[]>([]), [record, setRecord] = useState<WorkflowRecord | null>(null), [draft, setDraft] = useState<WorkflowDefinition | null>(null);
  const [selected, setSelected] = useState<string | null | undefined>(null), [repoId, setRepoId] = useState('');
  const [error, setError] = useState(''), [invalid, setInvalid] = useState(''), [checking, setChecking] = useState(false), [pending, setPending] = useState(false), [status, setStatus] = useState('');
  const [cloning, setCloning] = useState(false), [cloneError, setCloneError] = useState('');
  const [from, setFrom] = useState(''), [to, setTo] = useState(''), [when, setWhen] = useState('');
  // The older versions of the open workflow, newest first, and the one that was put into the editor.
  const [versions, setVersions] = useState<WorkflowVersion[]>([]), [restored, setRestored] = useState<number | null>(null);
  const generation = useRef(0), editor = useRef<HTMLFieldSetElement>(null), loadedLocation = useRef<string | null>(null);
  const connected = !live.on || s.conn.status === 'live';
  const dirty = !!record && !!draft && JSON.stringify(record.definition) !== JSON.stringify(draft);
  const location: WorkflowParams = repoId ? { repoId } : {};
  const loadVersions = (r: WorkflowRecord) => { setVersions([]); if (live.on || r.readOnly) return; request('versions', { ...(repoId ? { repoId } : {}), scope: r.scope, id: r.id }).then((x) => setVersions(x.versions || []), () => {}); };
  const accept = (r: WorkflowRecord) => { setRecord(r); setDraft(copy(r.definition)); setSelected(r.definition.phases[0]?.blocks[0]?.id); setInvalid(''); setError(''); setStatus(''); setRestored(null); loadVersions(r); };
  // An older version goes into the editor as an unsaved change. Saving it makes it the newest version.
  const restore = async (v: number) => {
    setPending(true); setError('');
    try { const r = await request('readVersion', { ...location, scope: record!.scope, id: record!.id, version: v }); setDraft(copy(r.workflow!.definition)); setSelected(r.workflow!.definition.phases[0]?.blocks[0]?.id); setRestored(v); setStatus(''); }
    catch (e) { setError(errorText(e)); } finally { setPending(false); }
  };
  const loadList = async () => { const r = await request('list', location); setItems(r.items!); setFolders(r.folders || []); return r.items!; };
  const open = async (item: WorkflowSummary | undefined) => {
    // A workflow that failed to load stands in as the record, without a definition.
    if (item!.error) { setRecord(item as WorkflowRecord); setDraft(null); setError(item!.error); return; }
    setPending(true); setError('');
    try { accept((await request('read', { ...location, scope: item!.scope, id: item!.id })).workflow!); } catch (e) { setError(errorText(e)); } finally { setPending(false); }
  };
  const leave = (action: () => unknown) => dirty ? confirm({ title: t('workflows.workflows.discard_changes'), body: t('workflows.workflows.your_unsaved_workflow_changes_will_be'), action: t('workflows.workflows.discard_changes_2'), onConfirm: action }) : action();
  useEffect(() => {
    if (!connected || loadedLocation.current === repoId) return;
    let active = true; setPending(true); setRecord(null); setDraft(null); setError('');
    request('list', repoId ? { repoId } : {}).then(async (r) => {
      const first = r.items!.find((i) => !i.error);
      const read = first && await request('read', { ...(repoId ? { repoId } : {}), scope: first.scope, id: first.id });
      if (active) { loadedLocation.current = repoId; setItems(r.items!); setFolders(r.folders || []); if (read) accept(read.workflow!); }
    }).catch((e) => active && setError(errorText(e))).finally(() => active && setPending(false));
    return () => { active = false; };
  }, [repoId, connected]);
  useEffect(() => {
    if (!draft || record?.readOnly) return;
    const g = ++generation.current; setChecking(true);
    request('validate', { definition: draft }).then((r) => { if (g === generation.current) setInvalid(r.valid ? '' : r.error || 'The workflow is invalid.'); }).catch((e) => { if (g === generation.current) setInvalid(errorText(e)); }).finally(() => { if (g === generation.current) setChecking(false); });
    return () => { generation.current++; };
  }, [draft]);
  useEffect(() => { const f = (e: BeforeUnloadEvent) => { if (dirty) { e.preventDefault(); e.returnValue = ''; } }; window.addEventListener('beforeunload', f); return () => window.removeEventListener('beforeunload', f); }, [dirty]);
  const edit = (fn: (d: WorkflowDefinition) => unknown) => { if (record!.readOnly) return; const d = copy(draft!); fn(d); setDraft(d); setStatus(''); setChecking(true); };
  const phase = draft?.phases.find((p) => p.id === selected || p.blocks.some((b) => b.id === selected)) || draft?.phases[0];
  const block = phase?.blocks.find((b) => b.id === selected);
  const allBlocks = draft?.phases.flatMap((p) => p.blocks.map((b) => ({ ...b, phase: p.name }))) || [];
  const order = new Map(allBlocks.map((b, i) => [b.id, i]));
  const moveName = (m: string) => allBlocks.find((b) => b.id === m)?.name || m;
  const reorder = <T,>(array: T[], index: number, delta: number) => { const [item] = array.splice(index, 1); array.splice(index + delta, 0, item!); };
  const save = async () => {
    if (pending || checking || invalid || !dirty || record!.readOnly) return;
    setPending(true); setError('');
    try { const r = await request('save', { ...location, scope: record!.scope, id: record!.id, definition: draft!, ...(record!.version != null ? { version: record!.version } : {}) }); accept(r.workflow!); await loadList(); setStatus(r.workflow!.version != null ? t('workflows.workflows.saved_as_version', { version: r.workflow!.version }) : t('workflows.actions.saved')); }
    catch (e) { setError(errorText(e)); } finally { setPending(false); }
  };
  const clone = async (name: string, target: string) => {
    if (pending) return; setPending(true); setCloneError('');
    try { const r = await request('clone', { ...location, scope: record!.scope, id: record!.id, target, name }); accept(r.workflow!); await loadList(); setCloning(false); }
    catch (e) { setCloneError(errorText(e)); } finally { setPending(false); }
  };
  const remove = () => confirm({ title: t('workflows.workflows.delete_workflow'), body: t('workflows.workflows.delete_this_workflow_file_permanently'), action: t('workflows.workflows.delete_workflow_2'), danger: true, waitForReply: true,
    onConfirm: async () => { setPending(true); try { await request('delete', { ...location, scope: record!.scope, id: record!.id }); const list = await loadList(); await open(list[0]); return true; } catch (e) { setError(errorText(e)); return false; } finally { setPending(false); } } });
  return <div class="wfl" data-main>
    <div class="page-head"><h1>{t('workflows.workflows.workflows')}</h1></div>
    <div class="wfl-toolbar">
      <label for="wfl-repository">{t('workflows.workflows.repository')}</label>
      <select id="wfl-repository" class="input" disabled={pending} value={repoId} onChange={(e) => { const value = e.currentTarget.value; e.currentTarget.value = repoId; leave(() => setRepoId(value)); }}>
        <option value="">{t('workflows.workflows.your_workflows')}</option>
        {(s.repos || []).map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}
      </select>
    </div>
    {error && <p role="alert">{error}</p>}
    {folders.map((folder) => <p role="status">
      {folder.scope === 'user' ? t('workflows.workflows.your_workflows') : t('workflows.workflows.repository_workflows')}
      {': '}
      {folder.error || (folder.truncated ? t('workflows.workflows.only_the_first_limit_folder_entries', { limit: String(folder.limit) }) : '')}
    </p>)}
    <div class="wfl-layout" aria-busy={pending}>
      <ul class="wfl-list" aria-label={t('workflows.workflows.workflows')}>
        {items.map((item) => <li key={item.scope + item.id}>
        <button type="button" disabled={pending} aria-current={record?.id === item.id && record?.scope === item.scope ? 'true' : undefined} onClick={() => leave(() => open(item))}>
          {item.name}
        </button>
        <small>{item.readOnly ? t('workflows.workflows.default_read_only') : item.scope === 'repository' ? t('workflows.workflows.repository_workflow') : t('workflows.workflows.your_workflow')}</small>
        {item.error && <p>{item.error}</p>}
      </li>)}
      </ul>
      <div class="wfl-content">
        {record?.error && record.canDelete && <button type="button" class="btn danger" disabled={pending} onClick={remove}>{t('workflows.workflows.delete')}</button>}
        {draft && record && <>
        <div class="wfl-toolbar">
          <h2>{draft.name}</h2>
          {record.version != null && (versions.length > 0
            ? <Menu class="btn sm" align="start" width={240} disabled={pending} trigger={<><Icon name="history" size={14} />{t('workflows.workflows.version', { version: record.version })}<Icon name="chevron-down" size={13} /></>}
              items={versions.map((v) => ({ label: t('workflows.workflows.version', { version: v.version }), hint: Date.now() - v.savedAt < 60000 ? t('workflows.workflows.just_now') : t('workflows.workflows.ago', { ago: ago(v.savedAt, Date.now()) }), checked: restored === v.version, onSelect: () => leave(() => restore(v.version)) }))} />
            : <span class="muted">{t('workflows.workflows.version', { version: record.version })}</span>)}
          <span class="grow" />
          <button class="btn" type="button" disabled={pending} onClick={() => leave(() => { setCloneError(''); setCloning(true); })}>
            {t('workflows.workflows.clone')}
          </button>
          {!record.readOnly && <>
            <button type="button" class="btn primary" disabled={pending || checking || !!invalid || !dirty} onClick={save}>{record.version != null ? t('workflows.workflows.save_as_version', { version: record.version + 1 }) : t('workflows.workflows.save')}</button>
            <button type="button" class="btn" disabled={pending || !dirty} onClick={() => { accept(record); }}>{t('workflows.workflows.discard_changes_2')}</button>
            <button type="button" class="btn danger" disabled={pending} onClick={remove}>{t('workflows.workflows.delete')}</button>
          </>}
        </div>
        <p class="wfl-state" role="status">
          {record.readOnly ? t('workflows.workflows.default_read_only') : invalid || (checking ? t('workflows.workflows.validating') : status || (dirty ? (restored != null ? t('workflows.workflows.version_restored_is_in_the_editor', { restored }) : t('workflows.workflows.unsaved_changes')) : t('workflows.workflows.no_unsaved_changes')))}
        </p>
        <p class="muted">{t('workflows.workflows.forward_back')}</p>
        <div class="wfl-picture" tabindex={0} role="region" aria-label={t('workflows.workflows.workflow_phases')}>
          {draft.phases.map((p, pi) => <section class="wfl-phase" key={p.id}>
            <h3><button type="button" onClick={() => setSelected(p.id)}>{pi + 1}. <span>{p.name}</span> →</button></h3>
            <ol>
              {p.blocks.map((b) => <li key={b.id}>
              <button id={'wfl-' + b.id} class="wfl-block" type="button" aria-pressed={selected === b.id} onClick={() => setSelected(b.id)}>
                <b>{b.name}</b>
                <small>{label(b.role)}</small>
                {b.steps.length > 0 && <small>{t('workflows.workflows.steps_inner_moves', { steps: b.steps.length })}</small>}
              </button>
              {draft.moves.filter((m) => m.from === b.id).map((m, mi) => <div class="wfl-edge" key={mi}>
                <span aria-label={order.get(m.to)! <= order.get(m.from)! ? t('workflows.workflows.go_back') : t('workflows.workflows.go_forward')}>
                  {order.get(m.to)! <= order.get(m.from)! ? '↶' : '→'}
                </span>
                {' '}
                <button type="button" onClick={() => { setSelected(m.to); document.getElementById('wfl-' + m.to)?.scrollIntoView({ block: 'nearest', inline: 'center' }); }}>
                  {moveName(m.to)}
                </button>
                <small>{m.when}</small>
              </div>)}
            </li>)}
            </ol>
          </section>)}
        </div>
        <fieldset class="wfl-editor" ref={editor} disabled={pending}>
          <legend>{record.readOnly ? t('workflows.workflows.block_details') : t('workflows.workflows.visual_editor')}</legend>
          {!record.readOnly && <>
            <div class="field">
              <label for="wfl-name">{t('workflows.workflows.workflow_name')}</label>
              <input id="wfl-name" class="input" value={draft.name} onInput={(e) => edit((d) => { d.name = e.currentTarget.value; })} />
            </div>
            <div class="wfl-toolbar">
              <button type="button" class="btn" onClick={() => { const p: WorkflowPhase = { id: id(), name: t('workflows.actions.new_phase'), blocks: [{ id: id(), name: t('workflows.actions.new_block'), role: 'builder', steps: [] }] }; edit((d) => d.phases.push(p)); setSelected(p.blocks[0]!.id); }}>
                {t('workflows.workflows.add_phase')}
              </button>
            </div>
          </>}
          {phase && <section class="wfl-section">
            <h3>{(t('workflows.workflows.phase') + " ")}{phase.name}</h3>
            {!record.readOnly && <>
            <div class="field">
              <label for="wfl-phase-name">{t('workflows.workflows.phase_name')}</label>
              <input id="wfl-phase-name" class="input" value={phase.name} onInput={(e) => edit((d) => { d.phases.find((p) => p.id === phase!.id)!.name = e.currentTarget.value; })} />
            </div>
            <div class="wfl-toolbar">
              <OrderButtons name="phase" index={draft.phases.indexOf(phase)} count={draft.phases.length} move={(delta) => edit((d) => reorder(d.phases, draft.phases.indexOf(phase), delta))} />
              <button type="button" class="btn" onClick={() => { const ids = new Set(phase.blocks.map((b) => b.id)); edit((d) => { d.phases = d.phases.filter((p) => p.id !== phase.id); d.moves = d.moves.filter((m) => !ids.has(m.from) && !ids.has(m.to)); }); setSelected(null); }}>
                {t('workflows.workflows.remove_phase')}
              </button>
              <button type="button" class="btn" onClick={() => { const b: WorkflowBlock = { id: id(), name: t('workflows.actions.new_block'), role: 'builder', steps: [] }; edit((d) => d.phases.find((p) => p.id === phase!.id)!.blocks.push(b)); setSelected(b.id); }}>
                {t('workflows.workflows.add_block')}
              </button>
            </div>
          </>}
          </section>}
          {block && <section class="wfl-section">
            <h3>{(t('workflows.workflows.block') + " ")}{block.name}</h3>
            {!record.readOnly && <>
            <div class="field">
              <label for="wfl-block-name">{t('workflows.workflows.block_name')}</label>
              <input id="wfl-block-name" class="input" value={block.name} onInput={(e) => edit((d) => { d.phases.find((p) => p.id === phase!.id)!.blocks.find((b) => b.id === block.id)!.name = e.currentTarget.value; })} />
            </div>
            <div class="field">
              <label for="wfl-role">{t('workflows.workflows.role')}</label>
              <select id="wfl-role" class="input" value={block.role} onChange={(e) => edit((d) => { d.phases.find((p) => p.id === phase!.id)!.blocks.find((b) => b.id === block.id)!.role = e.currentTarget.value; })}>
                {roles.map((r) => <option key={r} value={r}>{label(r)}</option>)}
              </select>
            </div>
            <div class="wfl-toolbar">
              <OrderButtons name="block" index={phase!.blocks.indexOf(block)} count={phase!.blocks.length} move={(delta) => edit((d) => reorder(d.phases.find((p) => p.id === phase!.id)!.blocks, phase!.blocks.indexOf(block), delta))} />
              <button type="button" class="btn" onClick={() => { edit((d) => { d.phases.find((p) => p.id === phase!.id)!.blocks = d.phases.find((p) => p.id === phase!.id)!.blocks.filter((b) => b.id !== block.id); d.moves = d.moves.filter((m) => m.from !== block.id && m.to !== block.id); }); setSelected(phase!.id); }}>
                {t('workflows.workflows.remove_block')}
              </button>
            </div>
          </>}
            <h3>{t('workflows.workflows.moves_from_this_block')}</h3>
            <ul>
              {draft.moves.filter((m) => m.from === block.id).map((m) => <li class="wfl-toolbar">
              <span>{order.get(m.to)! <= order.get(m.from)! ? '↶' : '→'} {moveName(m.to)}: {m.when}</span>
              {!record.readOnly && <button type="button" class="btn sm" aria-label={t('workflows.workflows.remove_move_to_move_name', { move_name: moveName(m.to) })} onClick={() => edit((d) => { d.moves.splice(d.moves.findIndex((x) => x.from === m.from && x.to === m.to && x.when === m.when), 1); })}>
              {t('workflows.workflows.remove_move')}
            </button>}
            </li>)}
            </ul>
            {block.steps.length > 0 && <details>
              <summary>{t('workflows.workflows.inner_moves_in_name', { name: block.name })}</summary>
              <ol>{block.steps.map((st) => <li>{st.from} → {st.to}: {st.when} · {label(st.role)}</li>)}</ol>
            </details>}
          </section>}
          {!record.readOnly && <section class="wfl-section">
            <h3>{t('workflows.workflows.add_a_move')}</h3>
            <div class="wfl-toolbar">
              <label>
                {(t('workflows.workflows.from') + " ")}
                <select class="input" aria-label={t('workflows.workflows.move_from')} value={from} onChange={(e) => setFrom(e.currentTarget.value)}>
                  <option value="">{t('workflows.workflows.choose_a_block')}</option>
                  {allBlocks.map((b) => <option key={b.id} value={b.id}>{b.phase}: {b.name}</option>)}
                </select>
              </label>
              <span>→</span>
              <label>
                {(t('workflows.workflows.to') + " ")}
                <select class="input" aria-label={t('workflows.workflows.move_to')} value={to} onChange={(e) => setTo(e.currentTarget.value)}>
                  <option value="">{t('workflows.workflows.choose_a_block')}</option>
                  {allBlocks.map((b) => <option key={b.id} value={b.id}>{b.phase}: {b.name}</option>)}
                </select>
              </label>
            </div>
            <div class="field">
              <label for="wfl-when">{t('workflows.workflows.move_when')}</label>
              <input id="wfl-when" class="input" value={when} onInput={(e) => setWhen(e.currentTarget.value)} />
            </div>
            <button type="button" class="btn" disabled={!allBlocks.some((b) => b.id === from) || !allBlocks.some((b) => b.id === to) || !when.trim()} onClick={() => { edit((d) => d.moves.push({ from, to, when })); setWhen(''); }}>
              {t('workflows.workflows.add_move')}
            </button>
          </section>}
          <section class="wfl-section">
            <h3>{t('workflows.workflows.settings')}</h3>
            {Object.entries(draft.settings).map(([k, v]) => <div class="field" key={k}>
            <label for={'wfl-setting-' + k}>
              {({ tests: t('workflows.workflows.tests'), agentReview: t('workflows.workflows.agent_review'), fullReviewRounds: t('workflows.workflows.full_review_rounds'), approvalAfterRound: t('workflows.workflows.approval_after_round'), maxReviewRounds: t('workflows.workflows.max_review_rounds'), stuckPoints: t('workflows.workflows.stuck_points'), stuckShare: t('workflows.workflows.stuck_share'), stuckRounds: t('workflows.workflows.stuck_rounds'), autoMergeFix: t('workflows.workflows.auto_merge_fix') } as Record<string, string>)[k]}
            </label>
            {typeof v === 'boolean' ? <input id={'wfl-setting-' + k} type="checkbox" checked={v} disabled={record.readOnly} onChange={(e) => edit((d) => { d.settings[k] = e.currentTarget.checked; })} /> : <input id={'wfl-setting-' + k} class="input" type="number" value={v ?? ''} disabled={record.readOnly} onInput={(e) => edit((d) => { d.settings[k] = k === 'maxReviewRounds' && e.currentTarget.value === '' ? null : Number(e.currentTarget.value); })} />}
          </div>)}
          </section>
        </fieldset>
      </>}
      </div>
    </div>
    {cloning && <CloneDialog repositories={s.repos || []} repoId={repoId} pending={pending} error={cloneError} close={() => setCloning(false)} onClone={clone} />}
  </div>;
}

// ---- the workflows of a server (stage 2, part 9, sprint D) -----------------------------------------------------------
// The server keeps the shipped workflow, the service's override and one override for each repository. The editor edits
// the contract's workflow: phases that hold blocks, each block with a role and its steps, and moves between phases or
// their blocks, with a condition, a gate and who makes them. Each save is a version, and discarding edits belongs to the page.
const ROLE_LABEL: Record<number, () => string> = {
  [wf.AgentRole.PROJECT_LEAD]: () => t('workflows.server.role_project_lead'),
  [wf.AgentRole.TEAM_LEAD]: () => t('workflows.server.role_team_lead'),
  [wf.AgentRole.BUILDER]: () => t('workflows.server.role_builder'),
  [wf.AgentRole.TEST_WRITER]: () => t('workflows.server.role_test_writer'),
  [wf.AgentRole.REVIEWER]: () => t('workflows.server.role_reviewer'),
};
const roleLabel = (role: number) => ROLE_LABEL[role]?.() ?? '';
const VENDOR_LABEL: [wf.ReviewVendorRule, () => string][] = [
  [wf.ReviewVendorRule.OTHER_PREFERRED, () => t('workflows.server.vendor_other_preferred')],
  [wf.ReviewVendorRule.OTHER_REQUIRED, () => t('workflows.server.vendor_other_required')],
  [wf.ReviewVendorRule.ANY, () => t('workflows.server.vendor_any')],
];
type Place = wf.WorkflowPlace;
interface Opened { place: Place; name: string; version: number; versions: WorkflowVersion[]; workflow: wf.Workflow }
// A side of a move in the editor's selects: a phase, or a phase and one of its blocks.
const sideKey = (phase: string, block: string) => block ? phase + '/' + block : phase;
const sideOf = (key: string) => { const [phase = '', block = ''] = key.split('/'); return { phase, block }; };
const samePlace = (a: Place | undefined, b: Place | undefined) => !!a && !!b && a.scope === b.scope && (a.repositoryId ?? '') === (b.repositoryId ?? '');
const placeOfEntry = (e: wf.WorkflowEntry): Place => ({ scope: e.scope, repositoryId: e.repositoryId });

function ServerCloneDialog({ repositories, repoId, taken, onClone, close, pending, error }: { repositories: Repo[]; repoId: string; taken: (target: string) => boolean;
  onClone: (name: string, target: string) => void; close: () => void; pending: boolean; error: string }) {
  const [name, setName] = useState(''); const [target, setTarget] = useState('user');
  const repository = repositories.find((r) => r.id === repoId);
  return <Dialog title={t('workflows.clone_dialog.clone_workflow')} onClose={() => !pending && close()} onSubmit={() => onClone(name, target)} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{t('workflows.clone_dialog.cancel')}</button>
      <button class="btn primary" type="submit" disabled={pending || !name.trim() || taken(target)}>{t('workflows.clone_dialog.create_copy')}</button>
    </>}>
    <div class="field">
      <label for="wfl-clone-name">{t('workflows.clone_dialog.workflow_name')}</label>
      <input id="wfl-clone-name" class="input" value={name} onInput={(e) => setName(e.currentTarget.value)} disabled={pending} autofocus />
    </div>
    <div class="field">
      <label for="wfl-target">{t('workflows.clone_dialog.save_in')}</label>
      <select id="wfl-target" class="input" value={target} disabled={pending} onChange={(e) => setTarget(e.currentTarget.value)}>
        <option value="user" disabled={taken('user')}>{t('workflows.clone_dialog.your_workflows')}</option>
        <option value="repository" disabled={!repoId || taken('repository')}>
          {repository ? t('workflows.clone_dialog.this_repository_name', { name: repository.name }) : t('workflows.clone_dialog.this_repository_choose_a_repository_first')}
        </option>
      </select>
    </div>
    {taken(target) && <p class="muted">{t('workflows.sample.that_workflow_already_exists')}</p>}
    {error && <p role="alert">{error}</p>}
  </Dialog>;
}

function ServerWorkflows({ s }: { s: State }) {
  const [entries, setEntries] = useState<wf.WorkflowEntry[]>([]);
  const [folder, setFolder] = useState('');
  const [repoId, setRepoId] = useState('');
  const [record, setRecord] = useState<Opened | null>(null), [draft, setDraft] = useState<wf.Workflow | null>(null);
  // The selection: a phase, and one of its blocks or none for the phase itself.
  const [selected, setSelected] = useState<{ phase: string; block: string } | null>(null);
  const [error, setError] = useState(''), [problems, setProblems] = useState<string[]>([]), [checking, setChecking] = useState(false);
  const [pending, setPending] = useState(false), [status, setStatus] = useState(''), [restored, setRestored] = useState<number | null>(null);
  const [cloning, setCloning] = useState(false), [cloneError, setCloneError] = useState('');
  const [from, setFrom] = useState(''), [to, setTo] = useState(''), [when, setWhen] = useState(''), [gate, setGate] = useState(''), [by, setBy] = useState<wf.MoveActor>(wf.MoveActor.LEAD);
  const generation = useRef(0);
  const [scope] = useState(captureSession);
  const current = () => !!scope?.isCurrent();
  const readOnly = record?.place.scope === wf.WorkflowScope.SHIPPED;
  const dirty = !!record && !!draft && !wf.sameWorkflow(record.workflow, draft);
  // The list shows the shipped workflow, the service's override, and the chosen repository's.
  const shown = entries.filter((e) => e.scope !== wf.WorkflowScope.REPOSITORY || e.repositoryId === repoId);
  const accept = (o: Opened) => {
    setRecord(o); setDraft(wf.copyWorkflow(o.workflow));
    const first = o.workflow.phases[0];
    setSelected(first ? { phase: first.id, block: first.blocks[0]?.id ?? '' } : null);
    setProblems([]); setError(''); setStatus(''); setRestored(null);
  };
  const read = async (place: Place, name: string): Promise<Opened> => {
    const r = await wf.readWorkflow(place);
    return { place: place.scope === wf.WorkflowScope.SERVICE ? { ...place, folder: r.folder } : place, name, version: r.version, versions: r.versions.map((v) => ({ version: v.version, savedAt: v.savedAt ? timestampMs(v.savedAt) : 0 })), workflow: r.workflow! };
  };
  const loadList = async () => {
    const list = await wf.listWorkflowSettings();
    if (current()) { setEntries(list.entries); setFolder(list.folder); }
    return list.entries;
  };
  const open = async (entry: wf.WorkflowEntry | undefined) => {
    if (!entry) { setRecord(null); setDraft(null); return; }
    setPending(true); setError('');
    try { const o = await read(placeOfEntry(entry), entry.name); if (current()) accept(o); } catch (e) { if (current()) setError(wf.failure(e)); } finally { if (current()) setPending(false); }
  };
  const leave = (action: () => unknown) => dirty ? confirm({ title: t('workflows.workflows.discard_changes'), body: t('workflows.workflows.your_unsaved_workflow_changes_will_be'), action: t('workflows.workflows.discard_changes_2'), onConfirm: action }) : action();
  useEffect(() => {
    let active = true; setPending(true); setError('');
    wf.listWorkflowSettings().then(async ({ entries: list, folder: activeFolder }) => {
      if (!active || !current()) return;
      setEntries(list); setFolder(activeFolder);
      // The open workflow stays open when the chosen repository still lists it; otherwise the first one opens.
      const visible = list.filter((e) => e.scope !== wf.WorkflowScope.REPOSITORY || e.repositoryId === repoId);
      if (record && visible.some((e) => samePlace(placeOfEntry(e), record.place)) &&
        (record.place.scope !== wf.WorkflowScope.SERVICE || record.place.folder === activeFolder)) return;
      const first = visible[0];
      const o = first && await read(placeOfEntry(first), first.name);
      if (active && current()) { if (o) accept(o); else { setRecord(null); setDraft(null); } }
    }).catch((e) => active && current() && setError(wf.failure(e))).finally(() => active && current() && setPending(false));
    return () => { active = false; };
  }, [repoId]);
  // The server checks every draft and returns every problem with its place.
  useEffect(() => {
    if (!draft || readOnly) return;
    const g = ++generation.current; setChecking(true);
    wf.validateWorkflow(draft).then((list) => { if (g === generation.current && current()) setProblems(list); })
      .catch((e) => { if (g === generation.current && current()) setProblems([wf.failure(e)]); })
      .finally(() => { if (g === generation.current && current()) setChecking(false); });
    return () => { generation.current++; };
  }, [draft]);
  useEffect(() => { const f = (e: BeforeUnloadEvent) => { if (dirty) { e.preventDefault(); e.returnValue = ''; } }; window.addEventListener('beforeunload', f); return () => window.removeEventListener('beforeunload', f); }, [dirty]);
  const edit = (fn: (d: wf.Workflow) => unknown) => { if (readOnly || !draft) return; const d = wf.copyWorkflow(draft); fn(d); setDraft(d); setStatus(''); setChecking(true); };
  const restore = async (v: number) => {
    if (!record) return;
    setPending(true); setError('');
    try {
      const r = await wf.readWorkflow(record.place, v);
      if (!current()) return;
      const w = wf.copyWorkflow(r.workflow!); setDraft(w); setRestored(v); setStatus('');
      const first = w.phases[0]; setSelected(first ? { phase: first.id, block: first.blocks[0]?.id ?? '' } : null);
    } catch (e) { if (current()) setError(wf.failure(e)); } finally { if (current()) setPending(false); }
  };
  // Restoring a version is an ordinary save of its copy, on the latest version.
  const save = async () => {
    if (!record || !draft || pending || checking || problems.length || !dirty || readOnly) return;
    setPending(true); setError('');
    try {
      const version = await wf.saveWorkflow(record.place, record.version, draft);
      const [o] = await Promise.all([read(record.place, draft.name), loadList()]);
      if (!current()) return;
      accept(o); setStatus(t('workflows.workflows.saved_as_version', { version }));
    } catch (e) {
      // A refused save may mean that another page saved first, so the list shows the newer version.
      if (current()) { setError(wf.failure(e)); await loadList().catch(() => {}); }
    } finally { if (current()) setPending(false); }
  };
  const targetOf = (target: string): Place => target === 'repository' ? { scope: wf.WorkflowScope.REPOSITORY, repositoryId: repoId } : { scope: wf.WorkflowScope.SERVICE, folder };
  const taken = (target: string) => entries.some((e) => samePlace(placeOfEntry(e), targetOf(target)));
  // A clone copies the open workflow into a scope that has no override, as its version 1.
  const clone = async (name: string, target: string) => {
    if (pending || !record) return;
    setPending(true); setCloneError('');
    try {
      const place = targetOf(target);
      const copy = wf.copyWorkflow(record.workflow); copy.name = name.trim();
      await wf.saveWorkflow(place, 0, copy);
      const [o] = await Promise.all([read(place, copy.name), loadList()]);
      if (!current()) return;
      accept(o); setCloning(false);
    } catch (e) { if (current()) setCloneError(wf.failure(e)); } finally { if (current()) setPending(false); }
  };
  const remove = () => confirm({ title: t('workflows.workflows.delete_workflow'), body: t('workflows.workflows.delete_this_workflow_file_permanently'), action: t('workflows.workflows.delete_workflow_2'), danger: true, waitForReply: true,
    onConfirm: async () => {
      if (!record) return true;
      setPending(true);
      try {
        await wf.deleteWorkflow(record.place);
        const list = await loadList();
        if (current()) await open(list.find((e) => e.scope !== wf.WorkflowScope.REPOSITORY || e.repositoryId === repoId));
        return true;
      } catch (e) { if (current()) setError(wf.failure(e)); return false; } finally { if (current()) setPending(false); }
    } });

  const phaseIndex = new Map(draft?.phases.map((p, i) => [p.id, i]) ?? []);
  const phase = draft?.phases.find((p) => p.id === selected?.phase) ?? draft?.phases[0];
  const block = phase?.blocks.find((b) => b.id === selected?.block);
  const phaseName = (id: string) => draft?.phases.find((p) => p.id === id)?.name ?? id;
  const sideName = (phaseId: string, blockId: string) => blockId ? draft?.phases.find((p) => p.id === phaseId)?.blocks.find((b) => b.id === blockId)?.name ?? blockId : phaseName(phaseId);
  const back = (m: wf.WorkflowMove) => (phaseIndex.get(m.toPhaseId) ?? 0) <= (phaseIndex.get(m.fromPhaseId) ?? 0);
  const sides = draft?.phases.flatMap((p) => [{ key: sideKey(p.id, ''), label: p.name }, ...p.blocks.map((b) => ({ key: sideKey(p.id, b.id), label: `${p.name}: ${b.name}` }))]) ?? [];
  const movesFrom = (phaseId: string, blockId: string) => draft?.moves.map((m, i) => ({ m, i })).filter(({ m }) => m.fromPhaseId === phaseId && m.fromBlockId === blockId) ?? [];
  const select = (phaseId: string, blockId: string) => setSelected({ phase: phaseId, block: blockId });
  const reorder = <T,>(array: T[], index: number, delta: number) => { const [item] = array.splice(index, 1); array.splice(index + delta, 0, item!); };
  const inPhase = (d: wf.Workflow) => d.phases.find((p) => p.id === phase!.id)!;
  const inBlock = (d: wf.Workflow) => inPhase(d).blocks.find((b) => b.id === block!.id)!;
  const edge = (m: wf.WorkflowMove, i: number) => <div class="wfl-edge" key={i}>
    <span aria-label={back(m) ? t('workflows.workflows.go_back') : t('workflows.workflows.go_forward')}>{back(m) ? '↶' : '→'}</span>
    {' '}
    <button type="button" onClick={() => { select(m.toPhaseId, m.toBlockId); document.getElementById(`wfl-${m.toPhaseId}-${m.toBlockId}`)?.scrollIntoView({ block: 'nearest', inline: 'center' }); }}>
      {sideName(m.toPhaseId, m.toBlockId)}
    </button>
    <small>{m.label}{m.gate && <> · <span class="mono">{m.gate}</span></>}</small>
  </div>;
  const settings = draft ? wf.settingsOf(draft) : undefined;
  const flags: [keyof NonNullable<typeof settings>, string][] = [
    ['tests', t('workflows.workflows.tests')], ['testsFirst', t('workflows.server.tests_first')],
    ['agentReview', t('workflows.workflows.agent_review')], ['planReview', t('workflows.server.plan_review')],
    ['mockupApprovalBeforePlanning', t('workflows.server.mockup_approval_before_planning')],
  ];
  const counts: [keyof NonNullable<typeof settings>, string][] = [['fullRounds', t('workflows.workflows.full_review_rounds')], ['approvalFromRound', t('workflows.workflows.approval_after_round')],
    ['stuckPoints', t('workflows.workflows.stuck_points')], ['stuckSharePercent', t('workflows.workflows.stuck_share')], ['stuckRounds', t('workflows.workflows.stuck_rounds')], ['leadCapPoints', t('settings.workflow.lead_cap')]];
  const setSetting = (k: string, v: unknown) => edit((d) => { d.settings = wf.settingsOf(d); (d.settings as unknown as Record<string, unknown>)[k] = v; });
  const older = record?.versions.filter((v) => v.version !== record.version) ?? [];
  const entryNote = (e: wf.WorkflowEntry) => e.scope === wf.WorkflowScope.SHIPPED ? t('workflows.workflows.default_read_only') : e.scope === wf.WorkflowScope.REPOSITORY ? t('workflows.workflows.repository_workflow') : t('workflows.workflows.your_workflow');

  return <div class="wfl" data-main>
    <div class="page-head"><h1>{t('workflows.workflows.workflows')}</h1></div>
    <div class="wfl-toolbar">
      <label for="wfl-repository">{t('workflows.workflows.repository')}</label>
      <select id="wfl-repository" class="input" disabled={pending} value={repoId} onChange={(e) => { const value = e.currentTarget.value; e.currentTarget.value = repoId; leave(() => setRepoId(value)); }}>
        <option value="">{t('workflows.workflows.your_workflows')}</option>
        {(s.repos || []).map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}
      </select>
    </div>
    {error && <p role="alert">{error}</p>}
    <div class="wfl-layout" aria-busy={pending}>
      <ul class="wfl-list" aria-label={t('workflows.workflows.workflows')}>
        {shown.map((e) => <li key={e.scope + ':' + (e.repositoryId ?? '')}>
          <button type="button" disabled={pending} aria-current={samePlace(record?.place, placeOfEntry(e)) ? 'true' : undefined} onClick={() => leave(() => open(e))}>{e.name}</button>
          <small>{entryNote(e)}</small>
        </li>)}
      </ul>
      <div class="wfl-content">
        {draft && record && settings && <>
        <div class="wfl-toolbar">
          <h2>{draft.name}</h2>
          {!readOnly && (older.length > 0
            ? <Menu class="btn sm" align="start" width={240} disabled={pending} trigger={<><Icon name="history" size={14} />{t('workflows.workflows.version', { version: record.version })}<Icon name="chevron-down" size={13} /></>}
              items={older.map((v) => ({ label: t('workflows.workflows.version', { version: v.version }), hint: Date.now() - v.savedAt < 60000 ? t('workflows.workflows.just_now') : t('workflows.workflows.ago', { ago: ago(v.savedAt, Date.now()) }), checked: restored === v.version, onSelect: () => leave(() => restore(v.version)) }))} />
            : <span class="muted">{t('workflows.workflows.version', { version: record.version })}</span>)}
          <span class="grow" />
          <button class="btn" type="button" disabled={pending} onClick={() => leave(() => { setCloneError(''); setCloning(true); })}>{t('workflows.workflows.clone')}</button>
          {!readOnly && <>
            <button type="button" class="btn primary" disabled={pending || checking || problems.length > 0 || !dirty} onClick={save}>{t('workflows.workflows.save_as_version', { version: record.version + 1 })}</button>
            <button type="button" class="btn" disabled={pending || !dirty} onClick={() => accept(record)}>{t('workflows.workflows.discard_changes_2')}</button>
            <button type="button" class="btn danger" disabled={pending} onClick={remove}>{t('workflows.workflows.delete')}</button>
          </>}
        </div>
        <p class="wfl-state" role="status">
          {readOnly ? t('workflows.workflows.default_read_only') : problems[0] || (checking ? t('workflows.workflows.validating') : status || (dirty ? (restored != null ? t('workflows.workflows.version_restored_is_in_the_editor', { restored }) : t('workflows.workflows.unsaved_changes')) : t('workflows.workflows.no_unsaved_changes')))}
        </p>
        {!readOnly && problems.length > 1 && <ul class="wfl-problems">{problems.slice(1).map((p, i) => <li key={i}>{p}</li>)}</ul>}
        <p class="muted">{t('workflows.workflows.forward_back')}</p>
        <div class="wfl-picture" tabindex={0} role="region" aria-label={t('workflows.workflows.workflow_phases')}>
          {draft.phases.map((p, pi) => <section class="wfl-phase" key={p.id}>
            <h3><button type="button" onClick={() => select(p.id, '')}>{pi + 1}. <span>{p.name}</span> →</button></h3>
            <ol>
              {wf.blocksOf(p).map((b) => { const blockId = b.implicit ? '' : b.id; return <li key={b.id}>
                <button id={`wfl-${p.id}-${blockId}`} class="wfl-block" type="button" aria-pressed={selected?.phase === p.id && selected.block === blockId} onClick={() => select(p.id, blockId)}>
                  <b>{b.name}</b>
                  <small>{roleLabel(b.role)}</small>
                </button>
                {movesFrom(p.id, blockId).map(({ m, i }) => edge(m, i))}
              </li>; })}
            </ol>
            {p.blocks.length > 0 && movesFrom(p.id, '').map(({ m, i }) => edge(m, i))}
          </section>)}
        </div>
        <fieldset class="wfl-editor" disabled={pending}>
          <legend>{readOnly ? t('workflows.workflows.block_details') : t('workflows.workflows.visual_editor')}</legend>
          {!readOnly && <>
            <div class="field">
              <label for="wfl-name">{t('workflows.workflows.workflow_name')}</label>
              <input id="wfl-name" class="input" value={draft.name} onInput={(e) => { const v = e.currentTarget.value; edit((d) => { d.name = v; }); }} />
            </div>
            <div class="wfl-toolbar">
              <button type="button" class="btn" onClick={() => {
                const p = wf.newPhase(draft, phase, t('workflows.server.new_phase'), t('workflows.server.new_block'));
                edit((d) => { const at = phase ? d.phases.findIndex((x) => x.id === phase.id) + 1 : d.phases.length; d.phases.splice(at, 0, p); });
                select(p.id, p.blocks[0]!.id);
              }}>{t('workflows.workflows.add_phase')}</button>
            </div>
          </>}
          {phase && <section class="wfl-section">
            <h3>{(t('workflows.workflows.phase') + " ")}{phase.name}</h3>
            {readOnly ? phase.steps && <pre class="wfl-steps">{phase.steps}</pre> : <>
              <div class="field">
                <label for="wfl-phase-name">{t('workflows.workflows.phase_name')}</label>
                <input id="wfl-phase-name" class="input" value={phase.name} onInput={(e) => { const v = e.currentTarget.value; edit((d) => { inPhase(d).name = v; }); }} />
              </div>
              <div class="field">
                <label for="wfl-phase-steps">{t('workflows.server.phase_steps')}</label>
                <textarea id="wfl-phase-steps" class="input" rows={6} value={phase.steps} onInput={(e) => { const v = e.currentTarget.value; edit((d) => { inPhase(d).steps = v; }); }} />
              </div>
              <div class="wfl-toolbar">
                <OrderButtons name="phase" index={draft.phases.indexOf(phase)} count={draft.phases.length} move={(delta) => edit((d) => reorder(d.phases, draft.phases.indexOf(phase), delta))} />
                <button type="button" class="btn" onClick={() => { edit((d) => { d.phases = d.phases.filter((p) => p.id !== phase.id); d.moves = d.moves.filter((m) => m.fromPhaseId !== phase.id && m.toPhaseId !== phase.id); }); setSelected(null); }}>
                  {t('workflows.workflows.remove_phase')}
                </button>
                <button type="button" class="btn" onClick={() => { const b = wf.newBlock(draft, t('workflows.server.new_block')); edit((d) => { inPhase(d).blocks.push(b); }); select(phase.id, b.id); }}>
                  {t('workflows.workflows.add_block')}
                </button>
              </div>
            </>}
          </section>}
          {phase && block && <section class="wfl-section">
            <h3>{(t('workflows.workflows.block') + " ")}{block.name}</h3>
            {readOnly ? <><p>{roleLabel(block.role)}</p>{block.steps && <pre class="wfl-steps">{block.steps}</pre>}</> : <>
              <div class="field">
                <label for="wfl-block-name">{t('workflows.workflows.block_name')}</label>
                <input id="wfl-block-name" class="input" value={block.name} onInput={(e) => { const v = e.currentTarget.value; edit((d) => { inBlock(d).name = v; }); }} />
              </div>
              <div class="field">
                <label for="wfl-role">{t('workflows.workflows.role')}</label>
                <select id="wfl-role" class="input" value={String(block.role)} onChange={(e) => { const v = Number(e.currentTarget.value); edit((d) => { inBlock(d).role = v; }); }}>
                  {wf.BLOCK_ROLES.map((r) => <option key={r} value={String(r)}>{roleLabel(r)}</option>)}
                </select>
              </div>
              <div class="field">
                <label for="wfl-block-steps">{t('workflows.server.block_steps')}</label>
                <textarea id="wfl-block-steps" class="input" rows={6} value={block.steps} onInput={(e) => { const v = e.currentTarget.value; edit((d) => { inBlock(d).steps = v; }); }} />
              </div>
              <div class="wfl-toolbar">
                <OrderButtons name="block" index={phase.blocks.indexOf(block)} count={phase.blocks.length} move={(delta) => edit((d) => reorder(inPhase(d).blocks, phase.blocks.indexOf(block), delta))} />
                <button type="button" class="btn" onClick={() => { edit((d) => { const p = inPhase(d); p.blocks = p.blocks.filter((b) => b.id !== block.id); d.moves = d.moves.filter((m) => m.fromBlockId !== block.id && m.toBlockId !== block.id); }); select(phase.id, ''); }}>
                  {t('workflows.workflows.remove_block')}
                </button>
              </div>
            </>}
          </section>}
          {phase && <section class="wfl-section">
            <h3>{t('workflows.workflows.moves_from_this_block')}</h3>
            <ul>
              {movesFrom(phase.id, block?.id ?? '').map(({ m, i }) => <li class="wfl-toolbar" key={i}>
                <span>{back(m) ? '↶' : '→'} {sideName(m.toPhaseId, m.toBlockId)}: {m.label}{m.gate && <> · <span class="mono">{m.gate}</span></>} · {m.by === wf.MoveActor.OWNER ? t('workflows.server.by_owner') : t('workflows.server.by_lead')}</span>
                {!readOnly && <button type="button" class="btn sm" aria-label={t('workflows.workflows.remove_move_to_move_name', { move_name: sideName(m.toPhaseId, m.toBlockId) })} onClick={() => edit((d) => { d.moves.splice(i, 1); })}>
                  {t('workflows.workflows.remove_move')}
                </button>}
              </li>)}
            </ul>
          </section>}
          {!readOnly && <section class="wfl-section">
            <h3>{t('workflows.workflows.add_a_move')}</h3>
            <div class="wfl-toolbar">
              <label>
                {(t('workflows.workflows.from') + " ")}
                <select class="input" aria-label={t('workflows.workflows.move_from')} value={from} onChange={(e) => setFrom(e.currentTarget.value)}>
                  <option value="">{t('workflows.workflows.choose_a_block')}</option>
                  {sides.map((x) => <option key={x.key} value={x.key}>{x.label}</option>)}
                </select>
              </label>
              <span>→</span>
              <label>
                {(t('workflows.workflows.to') + " ")}
                <select class="input" aria-label={t('workflows.workflows.move_to')} value={to} onChange={(e) => setTo(e.currentTarget.value)}>
                  <option value="">{t('workflows.workflows.choose_a_block')}</option>
                  {sides.map((x) => <option key={x.key} value={x.key}>{x.label}</option>)}
                </select>
              </label>
            </div>
            <div class="field">
              <label for="wfl-when">{t('workflows.workflows.move_when')}</label>
              <input id="wfl-when" class="input" value={when} onInput={(e) => setWhen(e.currentTarget.value)} />
            </div>
            <div class="wfl-toolbar">
              <label>
                {t('workflows.server.gate')}
                <select class="input" aria-label={t('workflows.server.gate')} value={gate} onChange={(e) => setGate(e.currentTarget.value)}>
                  <option value="">{t('workflows.server.no_gate')}</option>
                  {wf.GATES.map((g) => <option key={g} value={g}>{g}</option>)}
                </select>
              </label>
              <label>
                {t('workflows.server.moved_by')}
                <select class="input" aria-label={t('workflows.server.moved_by')} value={String(by)} onChange={(e) => setBy(Number(e.currentTarget.value))}>
                  <option value={String(wf.MoveActor.LEAD)}>{t('workflows.server.by_lead')}</option>
                  <option value={String(wf.MoveActor.OWNER)}>{t('workflows.server.by_owner')}</option>
                </select>
              </label>
            </div>
            <button type="button" class="btn" disabled={!sides.some((x) => x.key === from) || !sides.some((x) => x.key === to) || !when.trim()}
              onClick={() => { const m = wf.newMove(sideOf(from), sideOf(to), when.trim(), by, gate); edit((d) => { d.moves.push(m); }); setWhen(''); setGate(''); }}>
              {t('workflows.workflows.add_move')}
            </button>
          </section>}
          <section class="wfl-section">
            <h3>{t('workflows.workflows.settings')}</h3>
            {flags.map(([k, name]) => <div class="field" key={k}>
              <label for={'wfl-setting-' + k}>{name}</label>
              <input id={'wfl-setting-' + k} type="checkbox" checked={!!settings[k]} disabled={readOnly} onChange={(e) => setSetting(k, e.currentTarget.checked)} />
            </div>)}
            <div class="field">
              <label for="wfl-setting-reviewVendor">{t('workflows.server.review_vendor')}</label>
              <select id="wfl-setting-reviewVendor" class="input" value={String(settings.reviewVendor)} disabled={readOnly} onChange={(e) => setSetting('reviewVendor', Number(e.currentTarget.value))}>
                {VENDOR_LABEL.map(([v, name]) => <option key={v} value={String(v)}>{name()}</option>)}
              </select>
            </div>
            {counts.map(([k, name]) => <div class="field" key={k}>
              <label for={'wfl-setting-' + k}>{name}</label>
              <input id={'wfl-setting-' + k} class="input" type="number" min={0} value={String(settings[k] ?? 0)} disabled={readOnly}
                onInput={(e) => { const v = Number(e.currentTarget.value); if (e.currentTarget.value !== '' && Number.isInteger(v) && v >= 0) setSetting(k, v); }} />
            </div>)}
          </section>
        </fieldset>
      </>}
      </div>
    </div>
    {cloning && <ServerCloneDialog repositories={s.repos || []} repoId={repoId} taken={taken} pending={pending} error={cloneError} close={() => setCloning(false)} onClone={clone} />}
  </div>;
}
