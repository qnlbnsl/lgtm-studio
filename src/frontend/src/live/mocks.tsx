// Live actions for mock bundles, repository design and local discovery.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { store, engineWrite, live } from '../lib';
import * as engine from '../engine';
import { run, busy } from './board';
import { Dialog, registerDialog } from '../ui';
import { toast, closeDialog, confirm, openDialog } from '../actions';
import type { Agent, Id, Project, State } from '../types';
import type { MockScreen, Mocks } from '../screens/mocks';
import type { RepoDesignRecord } from '../screens/design';
import { t } from '../texts';
export { busy };

/** What a display opens: a recorded screen, a component preview, or the design editor. Its shape belongs to packages/studio. */
export interface DisplaySelection { _tag: 'editor' | 'component' | string; [field: string]: unknown }
interface DisplayFrame { id: string; url: string; expiresAt: number }
/** One page of project.mocks.read. */
interface MockRevision { revisionId: string; [field: string]: unknown }

const S = () => store.state;
const maps = () => engine.connection().mocks!;
const valid = (state: State, connection: engine.Connection) => live.on && S() === state && engine.connection() === connection && state.session.status === 'in';
export async function readMocks(projectId: Id): Promise<Mocks> {
  const items: MockRevision[] = [], cursors = new Set<string>(); let after: string | undefined, approval: unknown;
  const first = await engine.request('client.sequence', {});
  for (;;) {
    const reply = await engine.request('project.mocks.read', { projectId, limit: 200, ...(after ? { after } : {}) });
    if (!Array.isArray(reply.items)) throw new Error(t('live.mocks.labels.mock_history_is_unavailable'));
    for (const r of reply.items as MockRevision[]) { if (items.some((i) => i.revisionId === r.revisionId)) throw new Error(t('live.mocks.labels.mock_history_changed_while_loading_refresh_it')); items.push(r); }
    approval = reply.approval;
    if (!reply.next) break;
    if (!reply.items.length || cursors.has(reply.next)) throw new Error(t('live.mocks.labels.mock_history_did_not_advance'));
    cursors.add(reply.next); after = reply.next;
  }
  const final = await engine.request('client.sequence', {});
  if (first.sequence !== final.sequence) throw new Error(t('live.mocks.labels.mock_history_changed_while_loading_refresh_it'));
  return maps().mapMocks(items, approval);
}
export function loadMocks(projectId: Id): Promise<unknown> {
  const initial = S(), connection = engine.connection(), revision = S().boardRevision;
  return run('read-mocks:' + projectId, async () => {
    const state = S(), connection = engine.connection();
    const m = await readMocks(projectId);
    if (valid(state, connection)) engineWrite({ mocks: { ...S().mocks, [projectId]: m } });
    return m;
  }).finally(() => { if (valid(initial, connection) && revision !== S().boardRevision) void loadMocks(projectId); });
}
export function approveMocks(project: Project): void {
  const revisionId = S().mocks[project.id]?.revisionId;
  if (!revisionId) return;
  confirm({ title: t('live.mocks.approve_mocks.approve_the_mocks'), action: t('live.mocks.approve_mocks.approve_mocks'), danger: false,
    body: t('live.mocks.approve_mocks.approve_revision_id_its_screens_become', { revision_id: revisionId }),
    onConfirm: () => run('approve-mocks:' + project.id, async () => {
      const current = await readMocks(project.id);
      if (current.revisionId !== revisionId) throw new Error(t('live.mocks.labels.the_mock_revision_changed_refresh_and_review'));
      for (const source of current.sources as { sourceId: string }[]) {
        const reply = await engine.request('project.mocks.artifact', { projectId: project.id, revisionId, sourceId: source.sourceId });
        if (reply.result?._tag !== 'available' || !(current.artifacts as { sourceId: string; fingerprint: string }[]).some((a) => a.sourceId === source.sourceId && a.fingerprint === reply.result.fingerprint))
          throw new Error(t('live.mocks.labels.a_mock_artifact_is_unavailable_or_changed'));
      }
      await engine.request('project.mocks.approve', { projectId: project.id, revisionId });
      await loadMocks(project.id);
    }, 'Mocks approved. The worklist goes to the project lead.') });
}
export function requestChanges(project: Project, screen: MockScreen | undefined, text: string, designer: Agent): Promise<unknown> {
  return run('mock-changes:' + project.id, async () => {
    await engine.request('prompt', { agentId: designer.id, text: screen ? t('live.mocks.request_changes.change_the_name_screen_text', { name: screen.name, text: text.trim() }) : t('live.mocks.request_changes.change_the_mocks_text', { text: text.trim() }) });
    closeDialog();
    return true;
  }, 'Change request sent');
}
export function loadDesign(repoId: Id): Promise<unknown> {
  const initial = S(), connection = engine.connection(), revision = S().boardRevision;
  return run('read-design:' + repoId, async () => {
    const state = S(), connection = engine.connection();
    const reply = await engine.request('project.design.read', { repoId });
    if (!reply.result) throw new Error(t('live.mocks.labels.repository_design_is_unavailable'));
    const d: RepoDesignRecord = maps().mapDesign(reply.result);
    if (valid(state, connection)) engineWrite({ design: { ...S().design, [repoId]: d } });
    return d;
  }).finally(() => { if (valid(initial, connection) && revision !== S().boardRevision) void loadDesign(repoId); });
}
export function loadMachines(): Promise<unknown> {
  const initial = S(), connection = engine.connection(), revision = S().boardRevision;
  return run('read-machines', async () => {
    const state = S(), connection = engine.connection();
    const [discovery, settings, web] = await Promise.all([engine.request('project.setup.discover', {}), engine.request('project.settings', {}), engine.request('client.web.settings', {})]);
    const details = maps().mapMachineDetails(discovery.result, settings.settings, web.port);
    if (valid(state, connection)) engineWrite({ machineDetails: details });
    if (details.reason) toast(details.reason, 'error');
  }).finally(() => { if (valid(initial, connection) && revision !== S().boardRevision) void loadMachines(); });
}

// Displays use only identities from engine records. The connection validates the URL.
// A late open is closed after navigation, so it cannot leak an editor session.
interface DisplayProps { selection: DisplaySelection | null | undefined; title?: string; action?: string; disabled?: boolean; viewport?: string }
export function Display({ selection, title = t('live.mocks.display.recorded_preview'), action = t('live.mocks.display.open_preview'), disabled = false, viewport }: DisplayProps) {
  const [frame, setFrame] = useState<DisplayFrame | null>(null), [pending, setPending] = useState(false);
  const [unclosed, setUnclosed] = useState(false);
  const closeButton = useRef<HTMLButtonElement>(null), openButton = useRef<HTMLButtonElement>(null);
  const ref = useRef<{ alive: boolean; frame: DisplayFrame | null; generation: number; connection: engine.Connection }>({ alive: true, frame: null, generation: 0, connection: engine.connection() });
  const release = (f: DisplayFrame) => ref.current.connection.request!('display.close', { id: f.id });
  const close = async () => {
    const r = ref.current; r.generation++; setFrame(null);
    if (!r.frame) { setPending(false); return; }
    setPending(true);
    try { await release(r.frame); r.frame = null; if (r.alive) setUnclosed(false); }
    catch (e) { if (r.alive) { setUnclosed(true); toast(e, 'error'); } }
    finally { if (r.alive) setPending(false); }
  };
  const open = async () => {
    const r = ref.current;
    if (pending || r.frame || disabled || !selection) return;
    const generation = ++r.generation; setPending(true);
    try {
      const f: DisplayFrame = await r.connection.request!('display.open', selection);
      if (!r.alive || generation !== r.generation) { await release(f); return; }
      r.frame = f; setFrame(f);
    } catch (e) { if (r.alive) toast(e, 'error'); }
    finally { if (r.alive && generation === r.generation) setPending(false); }
  };
  useEffect(() => { const r = ref.current; r.alive = true; return () => {
    r.alive = false; r.generation++; if (r.frame) void release(r.frame).catch(() => {});
  }; }, []);
  useEffect(() => { if (disabled) void close(); }, [disabled]);
  useEffect(() => { if (!frame) return; const timer = setTimeout(() => void close(), Math.max(0, frame.expiresAt - Date.now())); return () => clearTimeout(timer); }, [frame]);
  useLayoutEffect(() => { if (!pending && !viewport) (frame ? closeButton : openButton).current?.focus(); }, [frame, pending]);
  return <section aria-label={title} aria-busy={pending}>
    {frame ? <>
      <div inert={selection!._tag === 'component'}>
        <iframe tabindex={selection!._tag === 'component' ? -1 : undefined} title={title} src={frame.url} sandbox={selection!._tag === 'editor' ? 'allow-scripts allow-same-origin' : 'allow-scripts allow-forms'} referrerpolicy="same-origin" style={{ border: '0', width: viewport === 'phone' ? '390px' : '100%', maxWidth: '100%', height: '780px', background: 'white' }} />
      </div>
      <button ref={closeButton} type="button" class="btn sm" disabled={pending} onClick={close}>{t('live.mocks.display.close_display')}</button>
    </>
      : <button ref={openButton} type="button" class="btn sm" disabled={pending || disabled || !selection || unclosed} onClick={open}>
        {pending ? t('live.mocks.display.opening') : action}
      </button>}
    {unclosed && <button type="button" class="btn sm" disabled={pending} onClick={close}>{t('live.mocks.display.retry_closing_display')}</button>}
  </section>;
}

export function openDisplay(selection: DisplaySelection, title: string): void { openDialog({ type: 'engine-display', selection, title }); }
registerDialog('engine-display', ({ d }) => <Dialog title={d.title} onClose={closeDialog} closeOnNavigation>
  <Display key={JSON.stringify(d.selection)} selection={d.selection} title={d.title} action="Open display" />
</Dialog>);
export const searchText = (records: unknown): any => maps().mapSearchText(records);
