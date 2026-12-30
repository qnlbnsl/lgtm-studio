// The desktop Browser opens an address. Previews shows a product running on a Studio runner.
// A preview uses a checkout command or a registered site. The server passes the product's
// pages on, so the owner sees the product from any device. The page comes through the contract
// only; see src/contracts/proto/lgtm/v1/preview.proto.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import { PreviewService, type PreviewCandidate } from '@lgtm/api/preview';
import { Icon, cx, href, store, swap, uid } from '../lib';
import * as act from '../actions';
import * as server from '../server/sync';
import { openPreviewTab } from '../server/preview-tabs';
import { displayAnswers, relayFrame } from '../server/display';
import { machineRoles } from '../server/tests';
import { offers, type Api } from '../server/api';
import { actionOptions, requestKey } from '../server/agent-actions';
import { agentActionUnresolved } from '../server/agent-copy';
import { AddressBrowser } from './address-browser';
import { Menu } from '../ui';
import { Section } from './service';
import { MAIN, placePath } from '../data';
import type { Project, Route, State } from '../types';
import { t } from '../texts';

// The sizes are words, because the icon set has no tablet.
const SIZES: { id: string; label: string; w: number; h: number }[] = [
  { id: 'phone', label: t('browser.viewport.phone'), w: 390, h: 844 },
  { id: 'tablet', label: t('browser.viewport.tablet'), w: 820, h: 1180 },
  { id: 'full', label: t('browser.viewport.full'), w: 0, h: 0 },
];
export const previewsOffered = (): boolean => offers(PreviewService.typeName);
export const browserAvailable = () => !!window.studioBrowser || previewsOffered();

export function browserTabs(): [string, string][] {
  const tabs: [string, string][] = [];
  if (window.studioBrowser) tabs.push(['browser', t('mocks.repository_tabs.browser')]);
  if (previewsOffered()) tabs.push(['previews', t('browser.preview_settings.previews')]);
  return tabs;
}

// Old preview links used the Browser route. The website has no native address bar.
export function designPage(route: Route) {
  const page = route.parts[3];
  return page === 'browser' && previewsOffered() && (!window.studioBrowser || route.query.has('show')) ? 'previews' : page;
}

// A call that changes a preview or a map carries a request key. A call that got no answer keeps its key, so a second
// click with the same request is answered from the server's receipt. Any other outcome gives the next click a new key.
const sessionKeys = new WeakMap<server.SessionScope, Map<string, string>>();
export async function keyedCall(scope: server.SessionScope | null, intent: string, call: (clients: Api, options: CallOptions) => Promise<unknown>, supersedes?: string): Promise<void> {
  if (!scope?.isCurrent()) throw new Error(t('browser.labels.the_website_has_no_server_yet'));
  let keys = sessionKeys.get(scope);
  if (!keys) {
    keys = new Map();
    sessionKeys.set(scope, keys);
  }
  if (supersedes !== undefined) keys.delete(supersedes);
  const key = keys.get(intent) ?? requestKey();
  keys.set(intent, key);
  try {
    await call(scope.clients, actionOptions(scope, key, scope.signal));
    if (keys.get(intent) === key) keys.delete(intent);
  } catch (e) {
    if (keys.get(intent) === key && !agentActionUnresolved(e)) keys.delete(intent);
    server.expireSession(scope, e);
    throw e;
  }
}
/** A project, or the main checkout of a repository, as the calls name it. */
export const placeOf = (id: string) => (id.startsWith(MAIN) ? { projectId: '', repositoryId: id.slice(MAIN.length) } : { projectId: id, repositoryId: '' });
// Keep the returned order and script digests together until the owner presses Start.
export async function findPreviews(scope: server.SessionScope | null, id: string): Promise<PreviewCandidate[]> {
  if (!scope?.isCurrent()) return [];
  try {
    const reply = await scope.clients.previews.findPreviews(placeOf(id), { signal: scope.signal });
    return scope.isCurrent() ? reply.candidates : [];
  } catch (e) {
    server.expireSession(scope, e);
    throw e;
  }
}

export function startFoundPreviews(scope: server.SessionScope | null, id: string, candidates: PreviewCandidate[]) {
  const request = { ...placeOf(id), candidates };
  return keyedCall(scope, 'start-found-previews:' + JSON.stringify(request), (c, o) => c.previews.startFoundPreviews(request, o));
}

// A change of direction ends the previous intent, even if its reply never arrived.
const startPreview = (scope: server.SessionScope | null, id: string) => keyedCall(scope, 'start-preview:' + id, (c, o) => c.previews.startPreview({ id }, o), 'stop-preview:' + id);
const stopPreview = (scope: server.SessionScope | null, id: string) => keyedCall(scope, 'stop-preview:' + id, (c, o) => c.previews.stopPreview({ id }, o), 'start-preview:' + id);
const removePreview = (scope: server.SessionScope | null, id: string) => keyedCall(scope, 'remove-preview:' + id, (c, o) => c.previews.removePreview({ id }, o));
function savePreview(scope: server.SessionScope | null, p: { id?: string; projectId: string; name: string; command: string; useRunningSite: boolean; port: number; machineId: string }) {
  const request = { id: p.id ?? '', ...placeOf(p.projectId), name: p.name, command: p.command, useRunningSite: p.useRunningSite, port: p.port, runnerId: p.machineId };
  return keyedCall(scope, 'save-preview:' + JSON.stringify(request), (c, o) => c.previews.savePreview(request, o));
}
// A frame on a port of its own is its own origin, so it keeps its cookie apart from the website. A frame on the
// website's own address never gets that origin, because it would share the session.
const previewSandbox = (url: string) => /^https?:/.test(url) && new URL(url).origin !== location.origin
  ? 'allow-scripts allow-popups allow-forms allow-same-origin' : 'allow-scripts allow-forms allow-popups';

const STATE_WORD: Record<server.PreviewView['state'], string> = { running: t('browser.state_word.running'), starting: t('browser.state_word.starting'), stopped: t('browser.state_word.stopped'), failed: t('browser.state_word.failed') };

function usePreviews(projectId: string) {
  const [list, setList] = useState<server.PreviewView[] | null>(null);
  const [error, setError] = useState('');
  useEffect(() => server.watchPreviews(projectId, (list) => { setList(list); setError(''); }, setError), [projectId]);
  return { list, error, setError };
}

interface BrowserProps { s: State; project: Project; route: Route }
type Scoped = { scope: server.SessionScope | null };
export function BrowserPage(props: BrowserProps) {
  const scope = server.captureSession();
  const key = useMemo(() => uid('browser'), [props.s, props.project.id, scope]);
  if (window.studioBrowser && designPage(props.route) !== 'previews') return <AddressBrowser key={key} bridge={window.studioBrowser} />;
  return <PreviewView key={key} {...props} scope={scope} />;
}

function PreviewView({ s, project, route, scope }: BrowserProps & Scoped) {
  const { list, error, setError } = usePreviews(project.id);
  const current = () => store.state === s && !!scope?.isCurrent();

  const empty = list?.length === 0;
  const [candidates, setCandidates] = useState<PreviewCandidate[] | null>(null);
  const pressed = useRef<PreviewCandidate[] | null>(null);
  const [requested, setRequested] = useState('');
  const online = s.machines.some((m) => m.id === project.machine && m.status === 'online');
  const [refresh, setRefresh] = useState(0);
  const looked = useRef(project.id);
  useEffect(() => { if (empty) setRequested(''); }, [empty]);
  useEffect(() => {
    if (!empty) { setCandidates(null); return; }
    if (requested) return;
    let closed = false;
    // A new look keeps the button in place, because the click that brings the window back can be on it.
    if (looked.current !== project.id) { looked.current = project.id; setCandidates(null); }
    void findPreviews(scope, project.id).then((found) => {
      if (!closed && current()) setCandidates(found);
    }, () => {
      if (!closed && current()) setCandidates(shown => shown ?? []);
    });
    const returned = () => { if (document.visibilityState === 'visible') setRefresh(n => n + 1); };
    document.addEventListener('visibilitychange', returned);
    window.addEventListener('focus', returned);
    return () => {
      closed = true;
      document.removeEventListener('visibilitychange', returned);
      window.removeEventListener('focus', returned);
    };
  }, [empty, online, refresh, requested, project.id, scope]);

  const startFound = (button: HTMLButtonElement) => {
    // A focus refresh can replace the displayed command between press and release.
    const offer = pressed.current ?? candidates;
    pressed.current = null;
    if (button.disabled || !offer?.[0]) return;
    button.disabled = true;
    setRequested(offer[0].name);
    void startFoundPreviews(scope, project.id, offer).catch((e) => {
      if (current()) { setRequested(''); act.toast(server.reason(e), 'error'); }
    });
  };

  // The watch can deliver the other products before the one just started.
  const cur = list?.find((p) => p.id === route.query.get('show')) || list?.find((p) => p.name === requested)
    || list?.find((p) => p.state === 'running') || list?.find((p) => p.state === 'starting') || list?.[0] || null;
  const size = SIZES.find((x) => x.id === route.query.get('size')) || SIZES[2]!;
  const show = (id: string | undefined, sz: string) => { const q = new URLSearchParams(); if (id) q.set('show', id); if (sz !== 'full') q.set('size', sz);
    swap(`${placePath(project)}/design/previews${q.size ? '?' + q : ''}`); };

  // One address is opened for the running preview, and given back when the page closes. Reload opens a new one.
  const [frame, setFrame] = useState<server.PreviewFrame | null>(null); const [turn, setTurn] = useState(0);
  const running = cur?.state === 'running' ? cur.id : '';
  useEffect(() => {
    setFrame(null);
    if (!running || !scope?.isCurrent()) return undefined;
    let closed = false; let opened: server.PreviewFrame | null = null;
    const viewer = new AbortController();
    const signal = AbortSignal.any([viewer.signal, scope.signal]);
    server.openPreview(scope, running).then(async (f) => {
      if (closed || !current()) void server.releasePreview(scope, f.id);
      else {
        opened = f;
        setFrame(f);
        if (f.url.startsWith('data:') || await displayAnswers(f.url, signal) || closed || !current()) return;
        const local = f.relayPath && await relayFrame(f.relayPath, signal);
        if (closed || !current()) return;
        if (local) setFrame({ ...f, url: local });
        else setError(t('mocks.server.frame_unavailable'));
      }
    }, (e) => { if (!closed && current()) setError(server.reason(e)); });
    // A quiet page may have no socket. Renew it while visible, and recover
    // a frame that expired while the browser was asleep.
    let renewing = false;
    const renew = async () => {
      if (closed || !opened || renewing || !current() || document.visibilityState !== 'visible') return;
      renewing = true;
      try { await server.openPreview(scope, running, opened.id); }
      catch (e) {
        if (!closed && current() && ConnectError.from(e).code === Code.NotFound) setTurn((n) => n + 1);
      } finally { renewing = false; }
    };
    const timer = window.setInterval(renew, 120_000);
    document.addEventListener('visibilitychange', renew);
    return () => {
      closed = true;
      viewer.abort();
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', renew);
      if (opened) void server.releasePreview(scope, opened.id);
    };
  }, [running, turn]);

  // A phone or a tablet is drawn at its own size, and made smaller when the pane is smaller.
  const stage = useRef<HTMLDivElement>(null); const [room, setRoom] = useState({ w: 0, h: 0 });
  useLayoutEffect(() => {
    const el = stage.current; if (!el) return undefined;
    const read = () => setRoom({ w: el.clientWidth, h: el.clientHeight });
    read(); const ro = new ResizeObserver(read); ro.observe(el);
    return () => ro.disconnect();
  }, [!!frame, size.id]);
  const scale = size.w ? Math.min(1, (room.w - 32) / size.w, (room.h - 32) / size.h) : 1;

  const start = () => { if (cur) void startPreview(scope, cur.id).catch((e) => { if (current()) act.toast(server.reason(e), 'error'); }); };
  const openTab = () => { if (cur && scope) void openPreviewTab(scope, cur.id).catch((e) => { if (current()) act.toast(server.reason(e), 'error'); }); };
  const stop = () => { if (cur) void stopPreview(scope, cur.id).catch((e) => { if (current()) act.toast(server.reason(e), 'error'); }); };

  if (error && !list) return <div class="bw"><div class="bw-none"><Icon name="triangle-alert" size={20} class="error-text" /><strong>{error}</strong></div></div>;
  if (!list || (empty && !candidates)) return <div class="bw" aria-busy="true" />;
  if (!cur) return <div class="bw">
    <div class="bw-none" data-empty>
      <Icon name="monitor" size={20} class="faint" />
      {candidates?.[0] ? <>
        <button type="button" class="btn primary" disabled={!!requested}
          onPointerDown={() => { pressed.current = candidates; }}
          onKeyDown={(e) => { if (!e.repeat && (e.key === ' ' || e.key === 'Enter')) pressed.current = candidates; }}
          onPointerCancel={() => { pressed.current = null; }}
          onBlur={() => { pressed.current = null; }}
          onClick={(e) => startFound(e.currentTarget)}><Icon name="play" size={13} />{t('browser.browser_page.start_previews')}</button>
        <span class="mono muted" style="font-size:var(--text-sm);white-space:pre-wrap;overflow-wrap:anywhere">{candidates[0].command}</span>
      </> : <>
        <strong>{t('browser.browser_page.no_previews')}</strong>
        <a class="btn" href={href(`${placePath(project)}/settings/previews`)}><Icon name="plus" size={13} />{t('browser.preview_row.add_preview')}</a>
      </>}
    </div>
  </div>;
  const pick = <>
    <b>{cur.name}</b>
    {list.length > 1 && <Icon name="chevrons-up-down" size={12} class="faint" />}
  </>;
  return <div class="bw">
    <div class="bw-bar">
      {list.length > 1
        ? <Menu class="bw-pick" width={320} trigger={pick} items={list.map((p) => ({ label: p.name, sub: STATE_WORD[p.state], hint: p.useRunningSite ? t('browser.preview_row.running') : p.command, checked: p.id === cur.id, onSelect: () => show(p.id, size.id) }))} />
        : <span class="bw-pick">{pick}</span>}
      <span class={cx('bw-state', cur.state)}><i class={cx('dot', cur.state === 'running' ? 'working' : cur.state === 'failed' ? 'failed' : 'idle')} />{STATE_WORD[cur.state]}</span>
      <span class="mono muted truncate bw-where" title={cur.useRunningSite ? cur.machine : t('browser.browser_page.command_on_machine_in_branch', { command: cur.command, machine: cur.machine, branch: cur.branch })}>{cur.machine}:{cur.port}</span>
      {error && <span class="error-text truncate" role="alert">{error}</span>}
      <span class="grow" />
      {cur.state === 'running' && <>
        <div class="seg bw-sizes" role="group" aria-label={t('browser.browser_page.size')}>
          {SIZES.map((x) => <button key={x.id} type="button" aria-pressed={size.id === x.id} data-tip={x.w ? `${x.w} × ${x.h}` : undefined} onClick={() => show(cur.id, x.id)}>{x.label}</button>)}
        </div>
        <button type="button" class="icon-btn" aria-label={t('browser.browser_page.reload')} data-tip={t('browser.browser_page.reload')} onClick={() => { setError(''); setTurn(turn + 1); }}><Icon name="refresh-cw" size={14} /></button>
        {frame && !frame.url.startsWith('data:') && <button type="button" class="icon-btn" aria-label={t('browser.browser_page.open_in_a_new_tab')} data-tip={t('browser.browser_page.open_in_a_new_tab')} data-tip-side="left" onClick={openTab}>
          <Icon name="external-link" size={14} />
        </button>}
        <button type="button" class="btn sm" onClick={stop}><Icon name="square" size={12} />{t('browser.browser_page.stop')}</button>
      </>}
    </div>
    {cur.state === 'running'
      ? <div class={cx('bw-stage', size.w ? 'sized' : 'full')} ref={stage}>
        {frame && <div class="bw-device" style={size.w ? { width: size.w * scale + 'px', height: size.h * scale + 'px' } : undefined}>
          {/* The product's page is code that agents wrote. It runs without this page's origin, so it cannot use the session. */}
          <iframe key={frame.id} class="bw-frame" src={frame.url} title={t('browser.browser_page.name_of_name_2', { name: cur.name, name_2: project.name })} sandbox={previewSandbox(frame.url)} referrerpolicy="no-referrer"
            style={size.w ? { width: size.w + 'px', height: size.h + 'px', transform: `scale(${scale})` } : undefined} />
        </div>}
      </div>
      : <div class="bw-none">
        {cur.state === 'starting' ? <>
          <strong>{t('browser.browser_page.starting_name', { name: cur.name })}</strong>
          <span class="bw-busy" role="status"><Icon name="loader-circle" size={14} class="auth-spin" /><span class="mono">{cur.useRunningSite ? cur.machine : cur.command}</span></span>
        </> : <>
          <strong>{cur.state === 'failed' ? t('browser.browser_page.name_failed_to_start', { name: cur.name }) : t('browser.browser_page.name_is_not_running', { name: cur.name })}</strong>
          {cur.error && <span class="error-text">{cur.error}</span>}
          {cur.useRunningSite && <label>{t('browser.preview_row.registration')} <code>lgtm-runner share-preview {cur.id} {cur.port}</code></label>}
          <button type="button" class="btn primary" onClick={start}><Icon name="play" size={13} />{cur.useRunningSite ? t('browser.preview_row.share') : t('browser.browser_page.run_command', { command: <span class="mono">{cur.command}</span> })}</button>
        </>}
      </div>}
  </div>;
}

// ---- the previews of a project, in its Settings -----------------------------------------
// A preview is set here and shown on the Previews page. Each field saves when it loses the cursor,
// or on Enter. The list comes through the contract, as it does on the Previews page.
interface Draft { existing: boolean; name: string; command: string; port: string; machineId: string }
// A refused value is named on the field that holds it. The reason comes from the server.
const fieldOf = (reason: string): 'name' | 'command' | 'port' => /port/i.test(reason) ? 'port' : /command/i.test(reason) ? 'command' : 'name';
function PreviewRow({ s, project, p, scope }: { s: State; project: Project; p: server.PreviewView | null } & Scoped) {
  const current = () => store.state === s && !!scope?.isCurrent();
  const [refused, setRefused] = useState<{ field: 'name' | 'command' | 'port'; text: string } | null>(null);
  const eligible = s.machines.filter((m) => machineRoles(m)?.runsPreviews && (!p || p.useRunningSite || machineRoles(m)?.runsAgents));
  const initial = eligible.find((m) => m.id === project.machine) ?? eligible[0];
  const blank: Draft = { existing: !!initial && machineRoles(initial)?.runsAgents === false, name: '', command: '', port: '', machineId: initial?.id ?? '' };
  const from = (): Draft => p ? { existing: p.useRunningSite, name: p.name, command: p.command, port: String(p.port), machineId: p.machineId } : blank;
  const [d, setD] = useState<Draft>(from);
  // The row follows the server, except while the owner types in it.
  useEffect(() => { setD(from()); }, [p?.name, p?.command, p?.port, p?.machineId, p?.useRunningSite]);
  const chosen = eligible.find((m) => m.id === d.machineId);
  const needsSite = !!chosen && machineRoles(chosen)?.runsAgents === false;
  useEffect(() => {
    if (p) return;
    if (!chosen) setD((prev) => ({ ...prev, machineId: blank.machineId, existing: prev.existing || blank.existing }));
    else if (needsSite) setD((prev) => ({ ...prev, existing: true }));
  }, [p?.id, chosen?.id, blank.machineId, needsSite]);
  const changed = !p || d.name.trim() !== p.name || d.command.trim() !== p.command || d.port !== String(p.port) || d.machineId !== p.machineId;
  const ready = !!chosen && !!d.name.trim() && (d.existing || !!d.command.trim()) && /^\d+$/.test(d.port);
  const save = (next: Draft = d) => {
    if (!next.machineId || !next.name.trim() || (!next.existing && !next.command.trim()) || !/^\d+$/.test(next.port)) { if (p) setD(from()); return; }
    void savePreview(scope, { ...(p ? { id: p.id } : {}), projectId: project.id, name: next.name.trim(), useRunningSite: next.existing, command: next.existing ? '' : next.command.trim(), port: Number(next.port), machineId: next.machineId })
      .then(() => {
        if (!current()) return;
        setRefused(null);
        if (!p) setD(blank);
        act.toast(p ? t('browser.preview_row.preview_saved') : t('browser.preview_row.added_name', { name: next.name.trim() }));
      }, (e) => {
        if (!current()) return;
        const text = server.reason(e);
        setRefused({ field: fieldOf(text), text });
      });
  };
  // An existing preview saves a field when the cursor leaves it. A new one waits for its button.
  const field = (k: 'name' | 'command' | 'port', label: string, cls: string, placeholder: string) => <input class={cx('input', cls, refused?.field === k && 'invalid')} aria-invalid={refused?.field === k || undefined} aria-label={p ? t('browser.preview_row.label_of_name', { label, name: p.name }) : t('browser.preview_row.label_of_the_new_preview', { label })} placeholder={p ? undefined : placeholder}
    inputMode={k === 'port' ? 'numeric' : undefined} maxLength={k === 'port' ? 5 : k === 'name' ? 64 : 1024} value={d[k]} onInput={(e) => { if (refused?.field === k) setRefused(null); setD({ ...d, [k]: k === 'port' ? e.currentTarget.value.replace(/\D/g, '') : e.currentTarget.value }); }}
    onBlur={() => { if (p && changed) save(); }} onKeyDown={(e) => { if (e.key === 'Enter') { if (p) e.currentTarget.blur(); else if (ready) save(); } else if (e.key === 'Escape' && p && changed) { e.stopPropagation(); setRefused(null); setD(from()); } }} />;
  const machines = eligible.some((m) => m.id === d.machineId) || !p ? eligible : [...eligible, { id: p.machineId, name: p.machine, status: 'online' } as State['machines'][number]];
  return <><tr class={cx(refused && 'pv-bad')}>
    <td><span class="table-key" aria-hidden="true" data-label={t('browser.preview_settings.name')} />{field('name', t('browser.preview_settings.name'), '', t('browser.preview_settings.name'))}</td>
    <td><span class="table-key" aria-hidden="true" data-label={t('browser.preview_settings.command')} />{!d.existing && field('command', t('browser.preview_settings.command'), 'mono', t('browser.preview_row.command_such_as_pnpm_dev'))}
      {p ? d.existing && t('browser.preview_row.running') : <label class="row"><input type="checkbox" checked={d.existing}
        disabled={needsSite}
        onChange={(e) => setD({ ...d, existing: e.currentTarget.checked })} />{t('browser.preview_row.running')}</label>}</td>
    <td><span class="table-key" aria-hidden="true" data-label={t('browser.preview_settings.port')} />{field('port', t('browser.preview_settings.port'), 'mono pv-port', t('browser.preview_settings.port'))}</td>
    <td><span class="table-key" aria-hidden="true" data-label={t('browser.preview_settings.machine')} />
      <select class="select" aria-label={p ? t('browser.preview_row.machine_of_name', { name: p.name }) : t('browser.preview_row.machine_of_the_new_preview')} value={d.machineId} onChange={(e) => { const machineId = e.currentTarget.value; const next = { ...d, machineId, existing: d.existing || (!p && eligible.some((m) => m.id === machineId && machineRoles(m)?.runsAgents === false)) }; setD(next); if (p) save(next); }}>
        {machines.map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
      </select>
    </td>
    <td class="pv-state">
      {p ? <a class={cx('bw-state', p.state)} href={href(`${placePath(project)}/design/previews?show=${p.id}`)} data-tip={t('browser.preview_row.open_preview')}><i class={cx('dot', p.state === 'running' ? 'working' : p.state === 'failed' ? 'failed' : 'idle')} />{STATE_WORD[p.state]}</a>
        : <button type="button" class="btn sm" disabled={!ready} onClick={() => save()}><Icon name="plus" size={13} />{t('browser.preview_row.add_preview')}</button>}
    </td>
    <td class="c-act">
      {p && <button type="button" class="icon-btn sm" aria-label={t('browser.preview_row.remove_name', { name: p.name })} data-tip={t('browser.preview_row.remove_preview')} data-tip-side="left"
        onClick={() => act.confirm({ title: t('browser.preview_row.remove_name_2', { name: p.name }), body: p.useRunningSite ? t('browser.preview_row.remove_site') : p.state === 'running' ? t('browser.preview_row.it_stops_first_the_command_and') : t('browser.preview_row.the_command_and_the_port_are'), action: t('browser.preview_row.remove_preview'), danger: true,
          onConfirm: () => { void removePreview(scope, p.id).catch((e) => { if (current()) act.toast(server.reason(e), 'error'); }); } })}>
        <Icon name="trash-2" size={14} />
      </button>}
    </td>
  </tr>
    {refused && <tr class="pv-refused"><td colSpan={6} role="alert"><span><Icon name="circle-alert" size={13} />{refused.text}{refused.field === 'name' ? (" " + t('browser.preview_row.give_this_one_another_name')) : ''}</span></td></tr>}
  </>;
}
type PreviewSettingsProps = { s: State; project: Project };
export function PreviewSettings(props: PreviewSettingsProps) {
  const scope = server.captureSession();
  const key = useMemo(() => uid('preview-settings'), [props.s, props.project.id, scope]);
  return <PreviewSettingsView key={key} {...props} scope={scope} />;
}

function PreviewSettingsView({ s, project, scope }: PreviewSettingsProps & Scoped) {
  const { list, error } = usePreviews(project.id);
  return <div class="page svc-project" aria-busy={!list && !error}>
    <Section title={t('browser.preview_settings.previews')} sub={list ? (list.length ? null : t('browser.preview_settings.none')) : error ? <span class="error-text">{error}</span> : null}>
      {list && <div class="table-wrap pv-table">
        <table class="table">
          <thead><tr><th>{t('browser.preview_settings.name')}</th><th>{t('browser.preview_settings.command')}</th><th>{t('browser.preview_settings.port')}</th><th>{t('browser.preview_settings.machine')}</th><th>{t('browser.preview_settings.state')}</th><th class="c-act" aria-label={t('browser.preview_settings.remove')} /></tr></thead>
          <tbody>
            {list.map((p) => <PreviewRow key={p.id} s={s} project={project} p={p} scope={scope} />)}
            <PreviewRow key="new" s={s} project={project} p={null} scope={scope} />
          </tbody>
        </table>
      </div>}
    </Section>
  </div>;
}
