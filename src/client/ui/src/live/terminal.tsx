import { errorText } from './reads';
import { copyText } from '../secure-context';
// Terminal renderers stay in this page's memory.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { Icon, cx, notify, href } from '../lib';
import { clampTerminalSize, maxTerminalSize, minTerminalSize, terminalFontStack } from '../font-preferences';
import { machineOf } from '../data';
import { Menu } from '../ui';
import { TerminalLaunch } from '../terminal-launch';
import * as engine from '../engine';
import * as act from '../actions';
import type { ITerminalOptions, ITerminalInitOnlyOptions, Terminal as XTerminal } from '@xterm/xterm';
import type { LiveMaps } from '../engine';
import type { Id, Project, State } from '../types';
import { t } from '../texts';

let xtermLoad: Promise<typeof import('@xterm/xterm')> | undefined;

/** The same renderer and theme for server shells and sign-in programs. */
export async function newXterm(options: ITerminalOptions & ITerminalInitOnlyOptions): Promise<XTerminal> {
  const { Terminal } = await (xtermLoad ??= Promise.all([
    import('@xterm/xterm'), import('@xterm/xterm/css/xterm.css'),
  ]).then(([module]) => module));
  const style = getComputedStyle(document.documentElement);
  return new Terminal({
    fontFamily: style.getPropertyValue('--font-mono').trim() || 'monospace', lineHeight: 1.2,
    cursorBlink: true, logLevel: 'off', allowProposedApi: false,
    theme: {
      background: style.getPropertyValue('--color-term-bg').trim() || '#181818',
      foreground: style.getPropertyValue('--color-term-text').trim() || '#dddddd',
    },
    ...options,
  });
}

/** Measures how many terminal cells fit in a visible terminal host. */
export function measureXterm(el: HTMLElement, term: XTerminal, font: number) {
  if (!el.clientWidth || !el.clientHeight) return undefined;
  const cells = term.element?.querySelector<HTMLElement>('.xterm-screen');
  const style = getComputedStyle(el);
  const width = el.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight) - 14;
  const height = el.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom);
  const cellWidth = (cells?.clientWidth ?? 0) / term.cols || font * 0.6;
  const cellHeight = (cells?.clientHeight ?? 0) / term.rows || font * 1.2;
  return { cols: Math.floor(width / cellWidth), rows: Math.floor(height / cellHeight) };
}

/** The parts of an xterm.js terminal this tab uses. The live connection lends the class. */
interface XTerm {
  options: { disableStdin?: boolean; fontFamily?: string; fontSize?: number }; element?: HTMLElement; cols: number; rows: number;
  buffer: { active: { length: number; type: string; getLine(row: number): { translateToString(trimRight?: boolean): string } | undefined } };
  open(el: HTMLElement): void; resize(cols: number, rows: number): void; focus(): void; dispose(): void; clear(): void; write(text: string): void;
  onData(listener: (text: string) => void): unknown;
}
/** A worktree a shell can open in, as terminalWorktrees maps it. */
interface ShellWorktree { id: Id; kind: string; branch: string; folder: string; machine: Id }
interface Shell {
  id: string; terminal: XTerm; label: string; worktree: ShellWorktree; dim: { cols: number; rows: number }; ended: string;
  ctrl?: boolean; readingElsewhere?: boolean; sending?: Promise<void>; cancel?: () => void;
}
interface ProjectShells { sessions: Shell[]; active: string | null; dismissed: Set<string> }
/** The parts of a store patch that change the open shells. */
interface ShellPatch { chatEvent?: { event?: { _tag?: string; settings?: { terminalEnabled?: boolean } } }; conn?: { status: string }; session?: { status: string } }

let mapping: LiveMaps | undefined, enabled: boolean | undefined, loading: Promise<void> | null = null;
const projects = new Map<Id, ProjectShells>();
export function setMapping(value: LiveMaps | undefined): void { mapping = value; }
function end(session: Shell, reason: string): void {
  if (session.ended) return;
  session.ended = reason; session.terminal.options.disableStdin = true; session.cancel?.(); notify();
}
export function observe(patch: ShellPatch): void {
  if (patch.chatEvent?.event?._tag === 'client.WebSettingsChanged') { enabled = patch.chatEvent.event.settings!.terminalEnabled === true; notify(); }
  if (patch.conn && patch.conn.status !== 'live' || patch.session && patch.session.status !== 'in') {
    for (const project of projects.values()) for (const session of project.sessions) end(session, t('live.terminal.observe.the_connection_ended_reconnecting_checks_for'));
  }
  if (patch.session && ['out', 'expired', 'rejected', 'logout-unconfirmed'].includes(patch.session.status)) {
    for (const project of projects.values()) for (const session of project.sessions) session.terminal.dispose();
    projects.clear(); enabled = undefined;
  }
}
export function isConnectionLoss(reason: unknown): boolean { return typeof reason === 'string' && reason.startsWith('The connection ended.'); }
/** The engine's reason when another owner connection reads the output. The website compares it and never shows it. */
const OUTPUT_ELSEWHERE = 'Output is open in another owner connection. Typing still works.';
export function outputEnded(item: Shell, reason: string): void {
  if (reason === OUTPUT_ELSEWHERE) { item.readingElsewhere = true; notify(); }
  else end(item, reason);
}
export function outputClosed(item: Shell): void {
  if (!item.readingElsewhere) end(item, t('live.terminal.output_closed.the_connection_ended_reconnecting_checks_for'));
}
export function reconcileTerminals(state: ProjectShells, rows: { sessionId: string }[]): void {
  const live = new Set(rows.map(row => row.sessionId));
  for (const item of state.sessions) {
    if (live.has(item.id)) continue;
    if (isConnectionLoss(item.ended)) { item.ended = t('live.terminal.reconcile_terminals.this_shell_has_ended_open_a'); notify(); }
    else if (item.readingElsewhere) end(item, t('live.terminal.reconcile_terminals.this_shell_has_ended_open_a'));
  }
}
async function load(): Promise<void> {
  if (loading) return loading;
  loading = engine.request('client.web.settings').then(settings => { enabled = settings.terminalEnabled === true; notify(); }).finally(() => { loading = null; });
  return loading;
}
function textOf(terminal: XTerm): string {
  const buffer = terminal.buffer.active, lines: string[] = [];
  for (let row = 0; row < buffer.length; row++) lines.push(buffer.getLine(row)?.translateToString(true) || '');
  return lines.join('\n');
}
function TerminalView({ session, active, sizeChanged, fontFamily, fontSize }: {
  session: Shell; active: boolean; sizeChanged: () => void; fontFamily: string; fontSize: number;
}) {
  const host = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = host.current!, term = session.terminal;
    term.options.fontFamily = fontFamily;
    term.options.fontSize = fontSize;
    if (!term.element) term.open(el); else if (term.element.parentElement !== el) el.appendChild(term.element);
    const fit = () => {
      if (!active || !el.clientWidth || !el.clientHeight) return;
      const screen = term.element!.querySelector('.xterm-screen')!;
      const style = getComputedStyle(el);
      const width = el.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight) - 14;
      const height = el.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom);
      const dim = mapping!.terminalSize(width, height, screen.clientWidth / term.cols || fontSize * 0.6, screen.clientHeight / term.rows || fontSize * 1.45);
      if (term.cols !== dim.cols || term.rows !== dim.rows) {
        term.resize(dim.cols, dim.rows); session.dim = dim; sizeChanged();
        if (!session.ended) engine.request('client.terminal.resize', { sessionId: session.id, ...dim }).catch(e => end(session, errorText(e)));
      }
    };
    fit(); const observer = new ResizeObserver(fit); observer.observe(el);
    let current = true;
    void document.fonts?.ready.then(() => { if (current) fit(); });
    return () => { current = false; observer.disconnect(); };
  }, [session.id, active, fontFamily, fontSize]);
  useLayoutEffect(() => { if (active) session.terminal.focus(); }, [session.id, active]);
  return <div ref={host} class="term-host" hidden={!active} aria-label={t('live.terminal.terminal_view.shell_in_label', { label: session.label })} />;
}
const keys: [label: string, text: string | null][] = [[t('live.terminal.keyboard.esc'), '\x1b'], [t('live.terminal.keyboard.tab'), '\t'], [t('live.terminal.keyboard.ctrl'), null], [t('live.terminal.keyboard.left_arrow'), '\x1b[D'], [t('live.terminal.keyboard.down_arrow'), '\x1b[B'], [t('live.terminal.keyboard.up_arrow'), '\x1b[A'], [t('live.terminal.keyboard.right_arrow'), '\x1b[C'], [t('live.terminal.keyboard.pipe_symbol'), '|'], [t('live.terminal.keyboard.slash_symbol'), '/'], [t('live.terminal.keyboard.dash_symbol'), '-'], [t('live.terminal.keyboard.tilde_symbol'), '~'], [t('live.terminal.keyboard.colon_symbol'), ':']];
export function LiveTerminalTab({ s, project }: { s: State; project: Project }) {
  const fontSize = s.prefs.termFont;
  const fontFamily = terminalFontStack(s.prefs.terminalFontName);
  const [, changed] = useState(0), [notice, setNotice] = useState(''), [opening, setOpening] = useState(false);
  const redraw = () => changed(n => n + 1);
  if (!projects.has(project.id)) projects.set(project.id, { sessions: [], active: null, dismissed: new Set() });
  const state = projects.get(project.id)!, session = state.sessions.find(x => x.id === state.active) || state.sessions[0];
  useEffect(() => { if (s.conn.status === 'live') load().catch(e => setNotice(errorText(e))); }, [s.conn.status]);
  const worktrees: ShellWorktree[] = mapping!.terminalWorktrees(s, project);
  const close = async (item: Shell) => {
    try { if (!item.ended && s.conn.status === 'live') await engine.request('client.terminal.close', { sessionId: item.id }); }
    catch (e) { setNotice(errorText(e)); }
    state.dismissed.add(item.id); item.cancel?.(); item.terminal.dispose(); state.sessions = state.sessions.filter(x => x !== item);
    if (state.active === item.id) state.active = state.sessions.at(-1)?.id || null;
    redraw();
  };
  const write = (text: string) => {
    if (!session || session.ended || s.conn.status !== 'live') return;
    if (session.ctrl && text.length === 1) { text = String.fromCharCode(text.toUpperCase().charCodeAt(0) & 31); session.ctrl = false; redraw(); }
    engine.request('client.terminal.write', { sessionId: session.id, text }).catch(e => end(session, errorText(e)));
  };
  const attach = (worktree: ShellWorktree, sessionId: string) => {
    const terminal = new (mapping!.Terminal as unknown as new (options: object) => XTerm)({ cols: 80, rows: 24, fontSize, fontFamily, lineHeight: 1.45, scrollback: 1500, cursorBlink: true, logLevel: 'off', theme: { background: getComputedStyle(document.documentElement).getPropertyValue('--color-term-bg').trim() || '#181818', foreground: getComputedStyle(document.documentElement).getPropertyValue('--color-term-text').trim() || '#dddddd' } });
    const item: Shell = { id: sessionId, terminal, label: worktree.kind === 'project' ? project.name : worktree.branch, worktree, dim: { cols: 80, rows: 24 }, ended: '' };
    terminal.onData(text => {
      if (item.ended) return;
      if (item.ctrl && text.length === 1) { text = String.fromCharCode(text.toUpperCase().charCodeAt(0) & 31); item.ctrl = false; notify(); }
      // Bound each API input in bytes, including large pastes. Preserve order.
      item.sending = (item.sending || Promise.resolve()).then(async () => {
        let part = '', bytes = 0;
        for (const ch of text) {
          const length = new TextEncoder().encode(ch).length;
          if (bytes + length > 4096) { await engine.request('client.terminal.write', { sessionId: item.id, text: part }); part = ''; bytes = 0; }
          part += ch; bytes += length;
        }
        if (part) await engine.request('client.terminal.write', { sessionId: item.id, text: part });
      }).catch(e => end(item, errorText(e)));
    });
    state.sessions.push(item); state.active = item.id;
    item.cancel = engine.connection().terminalOutput!(item.id, event => {
      if (event._tag === 'output') terminal.write(event.text);
      else outputEnded(item, event.reason);
    }, () => outputClosed(item));
    redraw();
  };
  const open = async (worktree: ShellWorktree) => {
    const status = mapping!.terminalState(enabled, s.conn.status, worktree.machine);
    if (status !== 'ready') { setNotice(status === 'remote' ? t('live.terminal.live_terminal_tab.project_terminals_are_available_only_on') : status === 'off' ? t('live.terminal.live_terminal_tab.the_project_terminal_is_turned_off') : t('live.terminal.live_terminal_tab.the_machine_is_offline_reconnect_within')); return; }
    setOpening(true); setNotice('');
    try {
      const reply = await engine.request('client.terminal.open', { projectId: project.id, worktreeId: worktree.id, cols: 80, rows: 24 });
      attach(worktree, reply.sessionId);
    } catch (e) { setNotice(errorText(e)); }
    finally { setOpening(false); }
  };
  useEffect(() => {
    if (s.conn.status !== 'live' || !enabled) return;
    let cancelled = false;
    engine.request('client.terminal.list').then((reply) => {
      if (cancelled) return;
      reconcileTerminals(state, reply.sessions);
      for (const { sessionId, worktree } of mapping!.terminalAttachments(reply.sessions, worktrees, project.id)) {
        if (state.dismissed.has(sessionId)) continue;
        const existing = state.sessions.find(item => item.id === sessionId);
        if (existing && !existing.ended && !existing.readingElsewhere) continue;
        if (existing) { existing.cancel?.(); existing.terminal.dispose(); state.sessions = state.sessions.filter(item => item !== existing); }
        attach(worktree, sessionId);
      }
    }).catch(e => { if (!cancelled) setNotice(errorText(e)); });
    return () => { cancelled = true; };
  }, [s.conn.status, enabled, worktrees.map(worktree => worktree.id).join(',')]);
  useEffect(() => {
    if (s.conn.status !== 'live' || !enabled) return;
    let cancelled = false, pending = false;
    // The displaced output stream has ended. Check only status, without
    // subscribing again and taking the other browser's output back.
    const timer = setInterval(async () => {
      if (pending || !state.sessions.some(item => item.readingElsewhere && !item.ended)) return;
      pending = true;
      try {
        const reply = await engine.request('client.terminal.list');
        if (!cancelled) reconcileTerminals(state, reply.sessions);
      } catch {} // Connection and session observers handle transport loss.
      finally { pending = false; }
    }, 1000);
    return () => { cancelled = true; clearInterval(timer); };
  }, [s.conn.status, enabled, project.id]);
  const options = worktrees.map(w => ({ value: w.id, label: (w.kind === 'project' ? project.name : w.branch) + ' · ' + (machineOf(s, w.machine)?.name || w.machine), folder: w.folder, reason: w.machine !== 'local' ? 'Engine work needed: local machine only' : null }));
  const newSession = (className = 'btn sm') => <TerminalLaunch options={options} disabled={opening || s.conn.status !== 'live'} onOpen={(value) => { const place = worktrees.find(w => w.id === value); if (place) open(place); }} className={className} />;
  const font = (n: number) => act.setPref('termFont', clampTerminalSize(n));
  const rename = (item: Shell) => act.openDialog({ type: 'rename', title: t('live.terminal.rename_session.rename_session'), value: item.label, taken: state.sessions.filter(x => x !== item).map(x => x.label), note: t('live.terminal.rename_session.the_name_is_only_a_label_for_this'), onRename: (value: string) => { item.label = value; redraw(); } });
  if (enabled === false) return <div class="term">
    <div class="term-none">
      <Icon name="square-terminal" size={22} class="faint" />
      <strong>{t('live.terminal.live_terminal_tab.the_project_terminal_is_turned_off')}</strong>
      <a class="btn" href={href('/settings?section=remote')}>{t('live.terminal.live_terminal_tab.open_service_settings')}</a>
    </div>
  </div>;
  if (!session) return <div class="term">
    <div class="term-none">
      <Icon name="square-terminal" size={22} class="faint" />
      <strong>
        {enabled === undefined ? t('live.terminal.live_terminal_tab.reading_terminal_settings') : s.conn.status !== 'live' ? t('live.terminal.live_terminal_tab.the_machine_is_offline') : project.machine !== 'local' ? t('live.terminal.live_terminal_tab.project_terminals_are_available_only_on') : t('live.terminal.live_terminal_tab.no_sessions_are_open')}
      </strong>
      <span class="muted">
        {t('live.terminal.live_terminal_tab.a_session_is_a_shell_in')}
      </span>
      {notice && <span role="status">{notice}</span>}
      {enabled && newSession('btn primary')}
    </div>
  </div>;
  const canReattach = !session.ended || isConnectionLoss(session.ended);
  const ended = session.ended || s.conn.status !== 'live';
  return <div class="term">
    <div class="term-tabs">
      <div class="term-tablist" role="tablist" aria-label={t('live.terminal.live_terminal_tab.terminal_sessions')}>
        {state.sessions.map(item => <div key={item.id} class={cx('term-tab', item === session && 'on')}>
        <button type="button" role="tab" aria-selected={item === session} class="term-tab-main" title={item.worktree.folder} onClick={() => { state.active = item.id; redraw(); }} onDblClick={() => rename(item)}>
          <i class={cx('dot', item.ended ? 'waiting' : 'working')} />
          <span class="truncate">{item.label}</span>
        </button>
        <button type="button" class="icon-btn sm term-tab-x" aria-label={t('live.terminal.live_terminal_tab.close_label', { label: item.label })} onClick={() => close(item)}>
          <Icon name="x" size={12} />
        </button>
      </div>)}
      </div>
      {newSession()}
      <span class="grow" />
      <div class="term-tools">
        <div class="term-font not-phone" role="group" aria-label={t('live.terminal.live_terminal_tab.text_size')}>
          <button type="button" class="icon-btn" aria-label={t('live.terminal.live_terminal_tab.smaller_text')} disabled={fontSize <= minTerminalSize} onClick={() => font(fontSize - 1)}>
            <Icon name="minus" size={14} />
          </button>
          <span class="num">{fontSize}</span>
          <button type="button" class="icon-btn" aria-label={t('live.terminal.live_terminal_tab.larger_text')} disabled={fontSize >= maxTerminalSize} onClick={() => font(fontSize + 1)}>
            <Icon name="plus" size={14} />
          </button>
        </div>
        <Menu class="icon-btn" label={t('live.terminal.live_terminal_tab.session_actions')} align="end" width={230} trigger={<Icon name="ellipsis" size={16} />} items={[
      { label: t('live.terminal.live_terminal_tab.rename_session'), icon: 'pencil', onSelect: () => rename(session) },
      { label: t('live.terminal.live_terminal_tab.copy_all_output'), icon: 'copy', onSelect: () => copyText(textOf(session.terminal)).catch(() => setNotice('Copying is blocked in this browser')) },
      { label: t('live.terminal.live_terminal_tab.clear_scrollback'), icon: 'rotate-ccw', disabled: session.terminal.buffer.active.type === 'alternate', onSelect: () => session.terminal.clear() },
      { label: t('live.terminal.live_terminal_tab.larger_text'), icon: 'plus', disabled: fontSize >= maxTerminalSize, onSelect: () => font(fontSize + 1) },
      { label: t('live.terminal.live_terminal_tab.smaller_text'), icon: 'minus', disabled: fontSize <= minTerminalSize, onSelect: () => font(fontSize - 1) },
      { sep: true }, { label: t('live.terminal.live_terminal_tab.close_session'), icon: 'x', danger: true, onSelect: () => close(session) }
    ]} />
      </div>
    </div>
    {ended && <div class="term-bar warn">
      <Icon name="wifi-off" size={14} />
      <span class="grow">
        {session.ended || t('live.terminal.live_terminal_tab.the_machine_is_offline')}
        {canReattach && (" " + t('live.terminal.live_terminal_tab.disconnected_shells_stay_available_for_five'))}
      </span>
      <button type="button" class="btn sm" disabled title={canReattach ? t('live.terminal.live_terminal_tab.reload_to_reattach_within_five_minutes') : t('live.terminal.live_terminal_tab.a_closed_shell_cannot_be_restarted')}>
        {t('live.terminal.live_terminal_tab.reconnect')}
      </button>
    </div>}
    {!ended && session.readingElsewhere && <div class="term-bar warn">
      <Icon name="monitor" size={14} />
      <span class="grow">{t('live.terminal.live_terminal_tab.this_terminal_is_open_in_another')}</span>
    </div>}
    {notice && <div class="term-bar error" role="status">{notice}</div>}
    {state.sessions.map(item => <TerminalView key={item.id} session={item} active={item === session} sizeChanged={redraw} fontFamily={fontFamily} fontSize={fontSize} />)}
    <div class="term-keys only-phone-keys" role="group" aria-label={t('live.terminal.live_terminal_tab.extra_keys')}>
      {keys.map(([label, key]) => <button type="button" aria-label={label} disabled={!!ended} aria-pressed={key === null ? !!session.ctrl : undefined} onPointerDown={e => e.preventDefault()} onClick={() => { if (key === null) { session.ctrl = !session.ctrl; redraw(); } else { write(key); session.terminal.focus(); } }}>
      {label}
    </button>)}
    </div>
    <div class="term-status">
      <span class="term-state"><i class={cx('dot', ended ? 'waiting' : 'working')} />{ended ? t('live.terminal.live_terminal_tab.ended') : t('live.terminal.live_terminal_tab.ready')}</span>
      <span class="term-cwd mono grow" title={session.worktree.folder}>{session.worktree.folder}</span>
      <span class="mono not-phone"><Icon name="git-branch" size={12} /> {session.worktree.branch}</span>
      <span class="mono num">{session.dim.cols}×{session.dim.rows}</span>
    </div>
  </div>;
}
