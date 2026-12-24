// The Terminal tab: shell sessions in a project's worktrees. The shell is a small
// pretend one, with a file tree, a few commands that print believable output, a command
// that streams, and a modal editor that takes over the whole grid.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { useSuperChatView, type ViewTool } from './super-chat-view';
import { superChatSelection } from './super-chat-selection';
import { copyText } from '../secure-context';
import { clampTerminalSize, maxTerminalSize, minTerminalSize, terminalFontStack } from '../font-preferences';
import { Icon, cx, update, notify, href, ago, store, useNow, persist, remember, useMedia } from '../lib';
import { mainOf, byId, MAIN } from '../data';
import * as act from '../actions';
import { Menu, Dialog, registerDialog } from '../ui';
import { TerminalLaunch } from '../terminal-launch';
import type { Id, Project, State } from '../types';
import { t } from '../texts';
import { measureXterm, newXterm } from '../live/terminal';
import type { Terminal as XTerminal } from '@xterm/xterm';
import * as srv from '../server/terminals';
import { captureSession } from '../server/sync';
import { filesOffered, ordered, placeView, refKey } from '../server/checkouts';
import { serviceSettings, settingsOffered } from '../server/settings';
import { useAgentSessions } from './agent-session';


// ---- lines ---------------------------------------------------------------------

// ---- the pretend file tree --------------------------------------------------------

// ---- commands that stream ----------------------------------------------------------

// ---- the shell ---------------------------------------------------------------------

// ---- the editor that takes over the grid ----------------------------------------------


// ---- sessions --------------------------------------------------------------------
// ---- where a terminal opens --------------------------------------------------------
// The owner decided on 2026-11-24 that a terminal opens where the agent of the open place works.
// A project's terminal opens in the project's worktree. A repository's terminal opens in its main
// checkout, on the machine that holds it. Outside both, the owner chooses the place. The server only
// passes the session on, so a machine that runs nothing but the server is never a place.
const MACHINE = 'machine:';
/** The place a terminal outside a project opens in: a repository's main checkout, or a machine's workspace. */
export function termPlace(s: State, id: string | null | undefined): Project | null {
  if (!id) return null;
  if (id.startsWith(MAIN)) { const r = byId(s.repos, id.slice(MAIN.length)); return r && Object.keys(r.folders).length ? mainOf(s, r) : null; }
  const m = id.startsWith(MACHINE) ? byId(s.machines, id.slice(MACHINE.length)) : undefined;
  return m ? { id, repo: '', name: m.name, prefix: '', goal: '', stage: t('terminal.place.machine'), phase: '', branch: '', folder: m.workspace, machine: m.id, lead: '', createdAt: 0 } : null;
}

// ---- the tab ---------------------------------------------------------------------


function copyOutput(s: State, text: string): void {
  const scope = captureSession();
  const current = () => store.state === s && (!scope || scope.isCurrent());
  copyText(text).then(
    () => { if (current()) act.toast(t('terminal.terminal_tab.copied_the_session_output')); },
    () => { if (current()) act.toast(t('terminal.terminal_tab.copying_is_blocked_in_this_browser'), 'error'); },
  );
}


// ---- the terminals of the Go server (stage 2, part 9, sprint C) ---------------------------------------------
// The shell is the machine's real shell, drawn by xterm.js. The server lists the terminals, and the panel shows those of
// one place: a project, a repository or a machine. The page attaches to every open terminal of the place while the panel
// is shown, and keeps each terminal's screen in memory, so a switch or a reopened panel goes on from the output it has.

/** The place of the panel on a server: the place of an address, or the place the owner chose on another page. */
export function serverTermPlace(s: State, id: string | null | undefined): srv.Place | null {
  if (!id) return null;
  if (id.startsWith('repository:')) {
    const r = byId(s.repos, id.slice('repository:'.length));
    return r?.folderRecords?.length ? { repositoryId: r.id } : null;
  }
  if (id.startsWith('machine:')) { const m = byId(s.machines, id.slice('machine:'.length)); return m ? { runnerId: m.id } : null; }
  return null;
}

/** The screen of one terminal: its xterm.js renderer, the output that arrived before it loaded, and where it reached. */
interface Screen { xterm?: XTerminal; pending: (string | Uint8Array)[]; offset: bigint; ctrl: boolean; size: { cols: number; rows: number } }
const screens = new Map<string, Screen>();
const screenOf = (id: string): Screen => {
  let screen = screens.get(id);
  if (!screen) { screen = { pending: [], offset: 0n, ctrl: false, size: { cols: 80, rows: 24 } }; screens.set(id, screen); }
  return screen;
};
const draw = (screen: Screen, data: string | Uint8Array) => { if (screen.xterm) screen.xterm.write(data); else screen.pending.push(data); };
/** The terminal the owner chose last in each place. */
const chosen = new Map<string, string>();
/** Ended terminals that the owner closed on this page. The server keeps an ended terminal in its list for 10 minutes. */
const dismissed = new Set<string>();
const PHONE_KEYS: [label: string, text: string | null, name?: string][] = [
  [t('terminal.keyboard.esc'), '\x1b'], [t('terminal.keyboard.tab'), '\t'], [t('terminal.keyboard.ctrl'), null], [t('terminal.keyboard.left_arrow'), '\x1b[D', t('terminal.keyboard.left')], [t('terminal.keyboard.down_arrow'), '\x1b[B', t('terminal.keyboard.down')], [t('terminal.keyboard.up_arrow'), '\x1b[A', t('terminal.keyboard.up')], [t('terminal.keyboard.right_arrow'), '\x1b[C', t('terminal.keyboard.right')],
  [t('terminal.keyboard.pipe_symbol'), '|', t('terminal.keyboard.pipe')], [t('terminal.keyboard.slash_symbol'), '/', t('terminal.keyboard.slash')], [t('terminal.keyboard.dash_symbol'), '-', t('terminal.keyboard.dash')], [t('terminal.keyboard.tilde_symbol'), '~', t('terminal.keyboard.tilde')], [t('terminal.keyboard.colon_symbol'), ':', t('terminal.keyboard.colon')],
];
/** Control and a letter, as a terminal sends it. */
const withCtrl = (text: string): string => (text.length === 1 && /[@-_a-z]/i.test(text) ? String.fromCharCode(text.toUpperCase().charCodeAt(0) & 31) : text);
function screenText(xterm: XTerminal): string {
  const buffer = xterm.buffer.active; const lines: string[] = [];
  for (let row = 0; row < buffer.length; row++) lines.push(buffer.getLine(row)?.translateToString(true) ?? '');
  return lines.join('\n').replace(/\n+$/, '');
}

/** "Paste in terminal" on a server: the panel of the project opens and writes the command at the prompt, without Enter. */
export function pasteServerCommand(projectId: Id, command: string): void {
  srv.queuePaste(projectId, command);
  act.setPref('termOpen', true);
}

let wantedAgentTerminal: { scope: ReturnType<typeof captureSession>; key: string; agentId: string } | undefined;

/** Opens the panel and selects the agent's terminal when its record arrives. */
export function openServerAgentTerminal(place: srv.Place, agentId: string): void {
  wantedAgentTerminal = { scope: captureSession(), key: srv.placeKey(place), agentId };
  act.setPref('termOpen', true);
}

/** Where a new terminal of a place can open, as the control "New session" lists it. */
interface ServerOption { value: string; label: string; folder: string; reason: string | null; place: srv.Place }
function serverOptions(s: State, place: srv.Place): ServerOption[] {
  const offline = (runnerId: string) => { const m = byId(s.machines, runnerId); return !m || m.status === 'online' ? null : t('terminal.terminal_tab.name_is_offline', { name: m.name }); };
  if ('runnerId' in place) {
    const m = byId(s.machines, place.runnerId);
    return [{ value: 'machine', label: m?.name ?? place.runnerId, folder: m?.workspace ?? '', reason: offline(place.runnerId), place }];
  }
  if ('repositoryId' in place) {
    const r = byId(s.repos, place.repositoryId);
    return (r?.folderRecords ?? []).map((f) => ({
      value: 'f:' + f.id, label: `${r!.name} · ${byId(s.machines, f.runnerId)?.name ?? f.runnerId}`, folder: f.resolvedPath, reason: offline(f.runnerId),
      place: { repositoryId: place.repositoryId, checkout: { place: { case: 'folderId', value: f.id } } } as srv.Place,
    }));
  }
  const project = byId(s.projects, place.projectId);
  const view = filesOffered() ? placeView({ projectId: place.projectId }) : undefined;
  if (view?.checkouts.length) {
    return ordered(view.checkouts).filter((c) => c.ref).map((c) => ({
      value: refKey(c.ref), label: `${c.label} · ${c.runnerName}`, folder: c.branch ?? c.label, reason: c.online ? null : t('terminal.terminal_tab.name_is_offline', { name: c.runnerName }),
      place: { projectId: place.projectId, checkout: c.ref } as srv.Place,
    }));
  }
  // Without the list of checkouts, a terminal opens in the lead's worktree, which the server chooses.
  const m = project && byId(s.machines, project.machine);
  return [{ value: 'lead', label: `${project?.name ?? place.projectId}${m ? ' · ' + m.name : ''}`, folder: project?.branch ?? '', reason: project ? offline(project.machine) : null, place: { projectId: place.projectId } }];
}

function ownerContext(terminal: srv.Terminal, attachment: srv.Attachment | undefined) {
  if (terminal.agentId) return undefined;
  return attachment?.state === 'attached' ? attachment.ownerShellContext : attachment?.ownerShellContext ?? terminal.ownerShellContext;
}

/** One terminal's renderer. It fills its host, follows the host's size, and sends the keys of a page that holds the input. */
function ServerScreen({ terminal, attachment, active, onSize, fontFamily, fontSize, onSelection }: {
  onSelection?: (term?: XTerminal) => void;
  terminal: srv.Terminal; attachment: srv.Attachment | undefined; active: boolean; onSize: () => void; fontFamily: string; fontSize: number;
}) {
  const host = useRef<HTMLDivElement>(null);
  const screen = screenOf(terminal.id);
  const [ready, setReady] = useState(!!screen.xterm);
  const att = useRef(attachment); att.current = attachment;
  const acceptsInput = !!attachment?.acceptsInput();
  useEffect(() => {
    if (screen.xterm) return;
    let gone = false;
    void newXterm({ cols: screen.size.cols, rows: screen.size.rows, fontFamily, fontSize, macOptionClickForcesSelection: !!onSelection, scrollback: 5000 }).then((xterm) => {
      if (gone || screen.xterm) { xterm.dispose(); return; }
      // Control and the backtick key belong to the page, and so do pasting and copying a selection.
      xterm.attachCustomKeyEventHandler((e) => !(e.ctrlKey && (e.code === 'Backquote' || (e.key.toLowerCase() === 'v' && !e.altKey) || (e.key.toLowerCase() === 'c' && (e.shiftKey || xterm.hasSelection())))));
      const send = (text: string) => {
        if (screen.ctrl) { text = withCtrl(text); screen.ctrl = false; notify(); }
        srv.attachmentOf(terminal.id)?.write(text);
      };
      xterm.onData(send);
      xterm.onBinary((text) => srv.attachmentOf(terminal.id)?.write(Uint8Array.from(text, (c) => c.charCodeAt(0) & 255)));
      screen.xterm = xterm;
      for (const data of screen.pending.splice(0)) xterm.write(data);
      setReady(true);
    });
    return () => { gone = true; };
  }, [terminal.id]);
  useLayoutEffect(() => {
    const el = host.current; const xterm = screen.xterm;
    if (!el || !xterm || !active) return undefined;
    xterm.options.fontFamily = fontFamily;
    xterm.options.fontSize = fontSize;
    if (!xterm.element) xterm.open(el); else if (xterm.element.parentElement !== el) el.appendChild(xterm.element);
    const fit = () => {
      const measured = measureXterm(el, xterm, fontSize);
      if (!measured) return;
      const size = srv.fitSize(measured.cols, measured.rows);
      if (xterm.cols !== size.cols || xterm.rows !== size.rows) { xterm.resize(size.cols, size.rows); screen.size = size; onSize(); }
      att.current?.resize(size.cols, size.rows);
    };
    fit();
    const observer = new ResizeObserver(fit); observer.observe(el);
    let current = true;
    void document.fonts?.ready.then(() => { if (current) fit(); });
    return () => { current = false; observer.disconnect(); };
  }, [terminal.id, active, ready, fontFamily, fontSize, attachment, acceptsInput]);
  useLayoutEffect(() => {
    if (active && ready && !matchMedia('(max-width: 860px)').matches) screen.xterm?.focus();
  }, [terminal.id, active, ready, attachment, acceptsInput]);
  useLayoutEffect(() => {
    if (active && ready && onSelection && screen.xterm?.element) return superChatSelection(screen.xterm, onSelection);
  }, [active, ready, terminal.id, onSelection]);
  // Disable keys while the attachment cannot write.
  useEffect(() => { if (screen.xterm) screen.xterm.options.disableStdin = !acceptsInput; });
  return <div ref={host} class="term-host" hidden={!active} aria-label={t('terminal.terminal_tab.terminal_input_for_session_label', { session_label: terminal.name })} />;
}

/** The terminals of one place on a server. */
function ServerTerminals({ s, place }: { s: State; place: srv.Place }) {
  const termFont = s.prefs.termFont;
  const fontFamily = terminalFontStack(s.prefs.terminalFontName);
  const key = srv.placeKey(place);
  const all = srv.terminalsOf(place);
  // Repository agents use their project's terminal record even on the repository page.
  const repoProjectId = 'repositoryId' in place ? byId(s.agents, byId(s.repos, place.repositoryId)?.agent)?.project : undefined;
  const repositoryAgentTerminals = repoProjectId ? srv.terminalsOf({ projectId: repoProjectId })?.filter((x) => x.agentId) : undefined;
  const list = all && [...all, ...(repositoryAgentTerminals ?? [])].filter((x) => !dismissed.has(x.id) && !isOwnerChat(x));
  const now = useNow(15_000);
  const phone = useMedia('(max-width: 860px)');
  const [opening, setOpening] = useState(false);
  const [, redraw] = useState(0);
  const settingsRecord = settingsOffered() ? serviceSettings() : undefined;
  const off = !!settingsRecord && !settingsRecord.settings.terminalsEnabled;
  const remembered = chosen.get(key) ?? persist<string | null>('termActive:' + key, null);
  const wanted = wantedAgentTerminal?.scope === captureSession() && wantedAgentTerminal?.key === key
    ? list?.find((x) => x.agentId === wantedAgentTerminal?.agentId && x.state === srv.TerminalState.OPEN) : undefined;
  const sess = wanted ?? list?.find((x) => x.id === remembered) ?? list?.find((x) => x.state === srv.TerminalState.OPEN) ?? list?.[0];
  const select = (id: string) => { chosen.set(key, id); remember('termActive:' + key, id); redraw((n) => n + 1); };
  useLayoutEffect(() => {
    if (!wanted) return;
    wantedAgentTerminal = undefined;
    select(wanted.id);
  }, [wanted?.id]);
  const interactive = useAgentSessions(s, place, list, select);
  const openIds = (list ?? []).filter((x) => x.state === srv.TerminalState.OPEN).map((x) => x.id);

  // The page attaches to every open terminal of the place while the panel is shown, and leaves them when it closes.
  const attached = useRef(new Set<string>());
  useEffect(() => {
    for (const id of openIds) {
      if (attached.current.has(id) && srv.attachmentOf(id)) continue;
      const screen = screenOf(id);
      attached.current.add(id);
      srv.attach(id, screen.offset, {
        output: (data) => { screen.offset += BigInt(data.length); draw(screen, data); },
        lost: () => draw(screen, `\r\n\x1b[2m${t('terminals.output_lost')}\x1b[0m\r\n`),
      });
    }
    for (const id of [...attached.current]) {
      if (openIds.includes(id)) continue;
      attached.current.delete(id);
      const left = srv.attachmentOf(id);
      if (left && left.state !== 'ended') { screenOf(id).offset = left.offset; left.stop(); }
    }
  }, [openIds.join(',')]);
  useEffect(() => () => {
    for (const id of attached.current) { const left = srv.attachmentOf(id); if (left) { screenOf(id).offset = left.offset; left.stop(); } }
    attached.current.clear();
  }, [key]);

  const open = async (target: srv.Place): Promise<srv.Terminal | undefined> => {
    if (opening) return undefined;
    setOpening(true);
    try {
      const size = screens.get(sess?.id ?? '')?.size ?? { cols: 80, rows: 24 };
      const made = await srv.openTerminal(target, srv.nextName(all ?? []), size.cols, size.rows);
      if (made) select(made.id);
      return made;
    } catch (error) {
      act.toast(srv.failure(error), 'error');
      return undefined;
    } finally { setOpening(false); }
  };

  // A command from a message waits at the prompt of a terminal of the project that holds the input, or of a new one.
  const pasteOpening = useRef(false);
  useEffect(() => {
    if (!('projectId' in place) || !srv.pasteWaiting(place) || !list || off) return;
    const ready = (x: srv.Terminal) => { const a = srv.attachmentOf(x.id); return !x.agentId && a?.acceptsInput() ? a : undefined; };
    const open = list.filter((x) => !x.agentId && x.state === srv.TerminalState.OPEN);
    const target = (sess && ready(sess) ? sess : open.find((x) => ready(x)));
    if (target) {
      const text = srv.takePaste(place);
      if (text) { ready(target)!.write(text); select(target.id); screens.get(target.id)?.xterm?.focus(); }
      pasteOpening.current = false;
      return;
    }
    // Wait while an attachment is being made; then open a terminal of the project's own.
    if (open.some((x) => { const a = srv.attachmentOf(x.id); return !a || a.state === 'attaching'; }) || pasteOpening.current || opening) return;
    pasteOpening.current = true;
    void open_(place);
  });
  const open_ = (target: srv.Place) => open(target).then((made) => { if (!made) { srv.takePaste(target); pasteOpening.current = false; } });

  if (off) {
    return <div class="term">
      <div class="term-none">
        <Icon name="square-terminal" size={22} class="faint" />
        <strong>{t('terminals.turned_off')}</strong>
        <a class="btn" href={href('/settings?section=remote')}>{t('live.terminal.live_terminal_tab.open_service_settings')}</a>
      </div>
    </div>;
  }
  if (!list) return <div class="term" aria-busy="true" />;
  const options = serverOptions(s, place);
  const launch = (className: string, iconOnly: boolean) => <TerminalLaunch options={options} disabled={opening} className={className} iconOnly={iconOnly}
    onOpen={(value) => { const option = options.find((o) => o.value === value); if (option) void open(option.place); }} />;
  if (!sess) {
    return <div class="term">
      {interactive.menu && <div class="term-tabs">{interactive.menu}</div>}
      {interactive.orphaned}
      <div class="term-none">
        <Icon name="square-terminal" size={22} class="faint" />
        <strong>{t('terminal.terminal_tab.no_open_sessions')}</strong>
        {launch('btn primary', false)}
      </div>
    </div>;
  }

  const att = srv.attachmentOf(sess.id);
  const screen = screenOf(sess.id);
  const m = byId(s.machines, sess.runnerId);
  const shell = ownerContext(sess, att);
  const directory = shell?.directory;
  const ref = shell?.gitRef;
  const gitLabel = ref?.case === 'branch' ? ref.value
    : ref?.case === 'detachedHead' ? t('terminals.detached_head', { head: ref.value.slice(0, 12) }) : '';
  const ended = sess.state === srv.TerminalState.ENDED || att?.state === 'ended';
  const exit = att?.exitCode ?? sess.exitCode;
  const offline = !ended && !!m && m.status !== 'online';
  const reconnecting = !ended && !offline && att?.state === 'reconnecting';
  const live = !ended && !!att?.acceptsInput();
  const watching = !sess.agentId && !ended && att?.state === 'attached' && !live;
  const agentStatus = !ended && interactive.statusOf(sess);
  const running = !ended && !offline && att?.state === 'attached' && shell?.command;
  const dotOf = (x: srv.Terminal) => {
    const a = srv.attachmentOf(x.id);
    return x.state === srv.TerminalState.ENDED || a?.state === 'ended' ? 'failed' : a?.state === 'attached' ? 'working' : 'waiting';
  };
  const stateWord = ended ? t('live.terminal.live_terminal_tab.ended') : offline ? t('terminal.terminal_tab.machine_offline') : reconnecting || att?.state === 'attaching' ? t('terminal.terminal_tab.reconnecting')
    : running ? t('terminal.terminal_tab.running_label', { label: running })
      : watching ? t('terminal.terminal_tab.watching') : t('terminal.terminal_tab.ready');
  const setFont = (n: number) => act.setPref('termFont', clampTerminalSize(n));
  const close = async (x: srv.Terminal) => {
    const left = list.filter((y) => y.id !== x.id);
    const after = left[Math.max(0, list.indexOf(x) - 1)];
    if (x.state !== srv.TerminalState.ENDED) {
      try { await srv.closeTerminal(x.id); } catch (error) { act.toast(srv.failure(error), 'error'); return; }
    }
    // A closed terminal leaves the panel, though the server lists it for 10 minutes more.
    dismissed.add(x.id);
    srv.attachmentOf(x.id)?.stop();
    screens.get(x.id)?.xterm?.dispose(); screens.delete(x.id);
    if (after) select(after.id); else redraw((k) => k + 1);
  };
  const rename = (x: srv.Terminal) => {
    const scope = captureSession();
    const current = () => store.state === s && !!scope?.isCurrent() && s.dialog === dialog;
    const dialog = {
      type: 'rename', title: t('terminal.terminal_tab.rename_session'), value: x.name, waitForReply: true,
      taken: list.filter((y) => y !== x).map((y) => y.name),
      onRename: async (name: string) => {
        if (!current()) return false;
        try {
          await srv.renameTerminal(x.id, name);
          return current();
        } catch (error) {
          if (current()) act.toast(srv.failure(error), 'error');
          return false;
        }
      },
    };
    act.openDialog(dialog);
  };
  const copyAll = () => {
    const text = screen.xterm ? screenText(screen.xterm) : '';
    copyOutput(s, text);
  };
  // The keyboard goes to the terminal once the input is this page's.
  const takeOver = () => {
    void att?.takeOver().then(() => screen.xterm?.focus());
  };
  const tapKey = (text: string | null) => {
    if (text === null) { screen.ctrl = !screen.ctrl; redraw((k) => k + 1); return; }
    const sent = screen.ctrl ? withCtrl(text) : text;
    if (screen.ctrl) { screen.ctrl = false; redraw((k) => k + 1); }
    att?.write(sent);
    screen.xterm?.focus();
  };

  return <div class="term">
    <div class="term-tabs">
      <div class="term-tablist" role="tablist" aria-label={t('terminal.terminal_tab.terminal_sessions')}>
        {list.map((x) => <div key={x.id} class={cx('term-tab', x.id === sess.id && 'on')}>
          <button type="button" role="tab" aria-selected={x.id === sess.id} class="term-tab-main" onClick={() => select(x.id)} onDblClick={x.agentId ? undefined : () => rename(x)} title={ownerContext(x, srv.attachmentOf(x.id))?.directory}>
            <i class={cx('dot', dotOf(x))} />
            <span class="truncate">{x.name}</span>
          </button>
          {!x.agentId && <button type="button" class="icon-btn sm term-tab-x" aria-label={t('terminal.terminal_tab.close_session_label_2', { session_label: x.name })} onClick={() => void close(x)}>
            <Icon name="x" size={12} />
          </button>}
        </div>)}
      </div>
      {launch('icon-btn', true)}
      {interactive.menu}
      <span class="grow" />
      <div class="term-tools">
        <div class="term-font not-phone" role="group" aria-label={t('terminal.terminal_tab.text_size')}>
          <button type="button" class="icon-btn" aria-label={t('terminal.terminal_tab.smaller_text')} data-tip={t('terminal.terminal_tab.smaller_text')} disabled={termFont <= minTerminalSize} onClick={() => setFont(termFont - 1)}>
            <Icon name="minus" size={14} />
          </button>
          <span class="num">{termFont}</span>
          <button type="button" class="icon-btn" aria-label={t('terminal.terminal_tab.larger_text')} data-tip={t('terminal.terminal_tab.larger_text')} disabled={termFont >= maxTerminalSize} onClick={() => setFont(termFont + 1)}>
            <Icon name="plus" size={14} />
          </button>
        </div>
        <Menu class="icon-btn" label={t('terminal.terminal_tab.session_actions')} align="end" width={230} trigger={<Icon name="ellipsis" size={16} />} items={[
          ...(!sess.agentId ? [{ label: t('terminal.terminal_tab.rename_session'), icon: 'pencil', disabled: ended, onSelect: () => rename(sess) }] : []),
          { label: t('terminal.terminal_tab.copy_all_output'), icon: 'copy', onSelect: copyAll },
          { label: t('terminal.terminal_tab.clear_scrollback'), icon: 'rotate-ccw', disabled: !screen.xterm || screen.xterm.buffer.active.type === 'alternate', onSelect: () => screen.xterm?.clear() },
          ...(phone ? [{ sep: true }, { label: t('terminal.terminal_tab.larger_text'), icon: 'plus', disabled: termFont >= maxTerminalSize, onSelect: () => setFont(termFont + 1) }, { label: t('terminal.terminal_tab.smaller_text'), icon: 'minus', disabled: termFont <= minTerminalSize, onSelect: () => setFont(termFont - 1) }] : []),
          ...(!sess.agentId ? [{ sep: true }, { label: t('terminal.terminal_tab.close_session'), icon: 'x', danger: true, onSelect: () => void close(sess) }] : []),
        ]} />
      </div>
    </div>
    {interactive.orphaned}
    {agentStatus}
    {watching && <div class="term-bar watch" role="status">
      <Icon name="monitor" size={14} />
      <span class="grow">{t('terminals.another_page')}</span>
      <button type="button" class="btn sm" onClick={takeOver}>{t('terminal.terminal_tab.take_over')}</button>
    </div>}
    {reconnecting && m && <div class="term-bar" role="status"><Icon name="loader-circle" size={14} class="term-spin" /><span class="grow">{t('terminal.terminal_tab.reconnecting_to_name', { name: m.name })}</span></div>}
    {offline && m && <div class="term-bar error" role="status">
      <Icon name="server" size={14} />
      <span class="grow">
        <b>{t('terminal.terminal_tab.name_is_offline', { name: m.name })}</b>
        {m.lastSeen ? (" " + t('terminal.terminal_tab.it_was_last_seen_ago_this', { ago: ago(m.lastSeen, now) })) : ''}
      </span>
      <a class="btn sm" href={href('/machines')}>{t('terminal.terminal_tab.open_machines')}</a>
    </div>}
    {ended && <div class="term-bar warn" role="status">
      <Icon name="square-terminal" size={14} />
      <span class="grow">{att?.error || (exit !== undefined ? t('terminals.ended_with', { code: exit }) : t('terminals.ended'))}</span>
    </div>}
    {!ended && att?.error && <div class="term-bar error" role="status">{att.error}</div>}
    {list.map((x) => <ServerScreen key={x.id} terminal={x} attachment={srv.attachmentOf(x.id)} active={x.id === sess.id} onSize={() => redraw((k) => k + 1)} fontFamily={fontFamily} fontSize={termFont} />)}
    <div class="term-keys only-phone-keys" role="group" aria-label={t('terminal.terminal_tab.extra_keys')}>
      {PHONE_KEYS.map(([label, text, name]) => <button type="button" key={label} aria-label={name || label} aria-pressed={text === null ? screen.ctrl : undefined} disabled={!live}
        onPointerDown={(e) => e.preventDefault()} onClick={() => tapKey(text)}>{label}</button>)}
    </div>
    <div class="term-status">
      <span class={cx('term-state', (ended || offline) && 'error-text', (reconnecting || watching) && 'warn-text')}>
        <i class={cx('dot', dotOf(sess))} />
        {stateWord}
      </span>
      <span class="term-cwd mono grow" title={directory}>
        {directory && (shell?.startingDirectory ? t('terminals.starting_directory', { directory }) : directory)}
      </span>
      {gitLabel && <span class="mono" title={ref?.value}>
        <Icon name="git-branch" size={12} />
        <span class="term-cwd">{gitLabel}</span>
      </span>}
      {m && <span class="not-phone">{m.name}</span>}
      <span class="mono num">{screen.size.cols}×{screen.size.rows}</span>
    </div>
  </div>;
}

/** The terminal panel under a view on a server, with the button that closes it. */
export function ServerTerminalPanel({ s, place, onClose }: { s: State; place: srv.Place; onClose?: () => void }) {
  return <section class="wt-term" aria-label={t('terminal.terminal_panel.terminal')}>
    <button type="button" class="icon-btn wt-close" aria-label={t('terminal.terminal_panel.close_the_terminal')} title={t('terminal.terminal_panel.close_the_terminal')} onClick={() => { act.setPref('termOpen', false); onClose?.(); }}><Icon name="x" size={14} /></button>
    <ServerTerminals key={srv.placeKey(place)} s={s} place={place} />
  </section>;
}

// Outside a project and a repository, the owner chooses a repository's main checkout or a machine.
function ServerTerminalWhere({ s }: { s: State }) {
  const open = (id: string) => { update((st) => { st.ui.termPlace = id; }); act.setPref('termOpen', true); act.closeDialog(); };
  const repos = s.repos.filter((r) => r.folderRecords?.length);
  return <Dialog title={t('terminal.terminal_where.open_a_terminal_in')} onClose={act.closeDialog} foot={<button type="button" class="btn" onClick={act.closeDialog}>{t('terminal.terminal_where.cancel')}</button>}>
    <div class="tw" role="group" aria-label={t('terminal.terminal_where.repositories')}>
      <h3>{t('terminal.terminal_where.repositories')}</h3>
      {repos.length === 0 && <p class="muted" data-empty>{t('terminal.terminal_where.no_repositories')}</p>}
      {repos.map((r) => { const f = r.folderRecords![0]!; const m = byId(s.machines, f.runnerId); const off = m?.status !== 'online';
        return <button type="button" key={r.id} class="menu-item" disabled={off} onClick={() => open('repository:' + r.id)}>
          <Icon name="folder-git-2" size={15} class="faint" />
          <span class="mono">{r.name}</span>
          <span class="muted truncate grow">{m?.name}{' · '}<span class="mono">{f.resolvedPath}</span></span>
          {off && <span class="faint">{t('terminal.terminal_where.offline')}</span>}
        </button>; })}
    </div>
    <div class="tw" role="group" aria-label={t('terminal.terminal_where.machines')}>
      <h3>{t('terminal.terminal_where.machines')}</h3>
      {s.machines.map((m) => <button type="button" key={m.id} class="menu-item" disabled={m.status !== 'online'} onClick={() => open('machine:' + m.id)}>
        <Icon name="server" size={15} class="faint" />
        <span>{m.name}</span>
        <span class="muted mono truncate grow">{m.workspace}</span>
        {m.status !== 'online' && <span class="faint">{t('terminal.terminal_where.offline')}</span>}
      </button>)}
    </div>
  </Dialog>;
}
registerDialog('server-terminal-where', ServerTerminalWhere);

// Only one panel can mount the same xterm. Keep named host sessions in Super chat.
export const ownerChatPrefix = 'Super chat · ';
export function isOwnerChat(x: srv.Terminal) {
  return !x.agentId && x.place?.place.case === 'runnerId' && x.place.place.value === x.runnerId &&
    x.name.startsWith(ownerChatPrefix) && /^(Codex|Claude) · [0-9a-f]{1,8}$/.test(x.name.slice(ownerChatPrefix.length));
}

export async function endOwnerChat(id: string) {
  await srv.closeTerminal(id);
  srv.attachmentOf(id)?.stop();
  screens.get(id)?.xterm?.dispose();
  screens.delete(id);
}

// An owner session uses the same input lease, output replay and terminal
// renderer as the Terminal panel. Detaching never stops the owner's process.
export function OwnerChatTerminal({ terminal, s, visible, share, takeCommand, onSelection, onGap }: {
  onGap: (id: string) => void;
  onSelection: (term?: XTerminal) => void;
  visible: boolean;
  terminal: srv.Terminal; s: State; share: boolean; takeCommand: (tool: ViewTool) => string | undefined;
}) {
  const id = terminal.id;
  const [uploads, setUploads] = useState(0);
  const [attachment, setAttachment] = useState<srv.Attachment>();
  const [, redraw] = useState(0);
  useEffect(() => {
    if (srv.attachmentOf(id)) return;
    const screen = screenOf(id);
    const mine = srv.attach(id, screen.offset, {
      output: (bytes) => { screen.offset += BigInt(bytes.length); draw(screen, bytes); },
      // Only terminal bytes belong in the emulator. Inserting a notice at the
      // current cursor overwrites the running program's prompt and colors.
      lost: (offset) => { screen.offset = offset; onGap(id); },
    });
    setAttachment(mine);
    return () => { mine.stop(); };
  }, [id]);
  const live = !!attachment?.acceptsInput();
  useSuperChatView(s, attachment, share, takeCommand);
  if (!attachment || srv.attachmentOf(id) !== attachment) return <p role="status" class="studio-setup">{t('super.attached')}</p>;
  function paste(e: ClipboardEvent) {
    const images = Array.from(e.clipboardData?.files ?? []).filter((f) => f.type.startsWith('image/'));
    if (!images.length) return;
    e.stopPropagation();
    e.preventDefault();
    if (!visible || !attachment?.acceptsInput()) return;
    for (const image of images) {
      setUploads((n) => n + 1);
      void attachment.pasteImage(image).finally(() => setUploads((n) => n - 1));
    }
  }
  return <div class="term" onPasteCapture={paste}>
    {uploads > 0 && <span role="status" class="term-bar">{t('super.image_uploading')}</span>}
    {attachment.error && <span role="alert" class="term-bar error">{attachment.error}</span>}
    {!live && <div class="term-bar" role="status">{attachment.state === 'attached'
      ? <button class="btn sm" onClick={() => void attachment.takeOver()}>{t('terminal.terminal_tab.take_over')}</button>
      : t('terminal.terminal_tab.reconnecting')}</div>}
    <ServerScreen terminal={terminal} attachment={attachment} active={visible} onSelection={onSelection} onSize={() => redraw((n) => n + 1)}
      fontFamily={terminalFontStack(s.prefs.terminalFontName)} fontSize={s.prefs.termFont} />
    <div class="term-keys only-phone-keys">
      {PHONE_KEYS.map(([label, text]) => <button key={label} disabled={!live} onClick={() => {
        const screen = screenOf(id);
        if (text === null) { screen.ctrl = !screen.ctrl; redraw((n) => n+1); return; }
        attachment.write(screen.ctrl ? withCtrl(text) : text); screen.ctrl = false;
      }}>{label}</button>)}
    </div>
  </div>;
}
