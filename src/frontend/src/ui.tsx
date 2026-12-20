import { WorkLabel } from './work-label';
import { tableCells, tableHeader } from './markdown-table';
import * as chatLive from './live/chat';
import { copyText as writeClipboard } from './secure-context';
import { live as liveMode, refuse } from './lib';
// Shared parts: avatars, menus, dialogs, the request block, the thread and the composer.
// These are built by hand, because the mock has no build step and so no component library.
import { isValidElement, type ComponentChildren, type ComponentType, type HTMLAttributes, type VNode } from 'preact';
import { useState, useEffect, useId, useLayoutEffect, useMemo, useRef } from 'preact/hooks';
import {
  Icon, cx, ago, clock, useNow, useStore, store, update, go, href, useKey, HOUR, clamp, isMac, uid, cameFrom,
} from './lib';
import {
  usableSubscription, agentOf, projectOf, teamOf, teamName, agentStatus, roleIcon, roleLabel, KIND_LABEL, HARNESSES, subOf, subLabel, machineOf,
  openRequests, routeForAgent, agentLabel, questionRoute, questionsView, taskPathById, CONTEXT_WARN_PERCENT,
} from './data';
import * as act from './actions';
import { actionOptions, requestKey, bindRealLeadActions, type LeadActions, type MessageReference } from './server/agent-actions';
import { MESSAGE_FILES, attachmentsOffered, uploadAttachments, type AttachmentUpload } from './server/attachments';
import type { LeadThread } from './server/agent-thread';
import { agentChoiceMenus, placeOf } from './server/agent-records';
import { failure as filesFailure, filesOffered } from './server/checkouts';
import { SIGN_IN_HARNESSES, SignInMachineState, ofHarness, registryIssue, signInsOffered, stateOn, usableOn, useSignIns } from './server/signins';
import { captureSession, expireSession, type SessionScope } from './server/sync';
import * as work from './server/work-records';
import type { ServerRequest } from './server/requests';
import { questionFeedback } from './answer-feedback';
import { answerRequestOnServer } from './server/agent-actions';
import { LeadGrantKind, type Request as RequestRecord } from '@lgtm/api/requests';
import type { Agent, Attachment, DialogState, Id, Request, RequestOption, State, Status, ThreadItem, ToolDetail as ToolDetailRecord } from './types';
import { t as tx } from './texts';

// Shared help for settings. A tap pins the explanation until dismissal.
export interface SettingHelpProps { label: string; children?: ComponentChildren }
export function SettingHelp({ label, children }: SettingHelpProps) {
  const [id] = useState(() => uid('setting-help'));
  const [pinned, setPinned] = useState(false), [hovered, setHovered] = useState(false), [focused, setFocused] = useState(false);
  const root = useRef<HTMLSpanElement>(null), button = useRef<HTMLButtonElement>(null);
  const [dismissed, setDismissed] = useState(false);
  const open = !dismissed && (pinned || hovered || focused);
  const dismiss = () => { setPinned(false); setDismissed(true); };
  const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') { event.stopPropagation(); button.current?.focus(); dismiss(); } };
  useEffect(() => {
    if (!open) return;
    const outside = (event: PointerEvent) => { if (!root.current?.contains(event.target as Node)) dismiss(); };
    document.addEventListener('pointerdown', outside);
    return () => { document.removeEventListener('pointerdown', outside); };
  }, [open]);
  return <span class="setting-help" ref={root} onKeyDown={escape} onFocusCapture={() => { setFocused(true); setDismissed(false); }} onBlurCapture={(event) => { if (!root.current?.contains(event.relatedTarget as Node)) setFocused(false); }} onMouseEnter={() => { setHovered(true); setDismissed(false); }} onMouseLeave={() => setHovered(false)}>
    <button ref={button} type="button" class="setting-help-button" aria-label={tx('ui.setting_help.about_label', { label })} aria-describedby={id} aria-expanded={open} onClick={() => { if (pinned) dismiss(); else { setPinned(true); setDismissed(false); } }}>
      ?
    </button>
    <span class="setting-help-panel" hidden={!open}>
      <span id={id} role="tooltip" class="setting-help-text" hidden={!open}>{children}</span>
      <button type="button" class="setting-help-close" aria-label={tx('ui.setting_help.dismiss_help_for_label', { label })} onClick={() => { button.current?.focus(); dismiss(); }}>
        ×
      </button>
    </span>
  </span>;
}

// ---- identity ---------------------------------------------------------------
export interface AvatarProps { agent: Agent | null | undefined; s?: State; size?: string; status?: boolean }
export function Avatar({ agent, s, size, status = true }: AvatarProps) {
  if (!agent) return <span class={cx('avatar', size)}><Icon name="bot" size={12} /></span>;
  const st = status && s ? agentStatus(s, agent) : null;
  const lead = agent.role === 'project-lead';
  return <span class={cx('avatar', size, lead && 'lead')} title={roleLabel(agent)}>
    <Icon name={roleIcon(agent)} size={size === 'lg' ? 15 : size === 'sm' ? 12 : 13} />
    {st && <i class={cx('dot', st.dot!.replace(' pulse', ''))} />}
  </span>;
}
// The owner has no name on the website: one person uses it. The owner's mark is a plain figure.
export function OwnerAvatar({ size }: { s?: State; size?: string }) { return <span class={cx('avatar owner', size)} role="img" aria-label={tx('ui.owner_avatar.you')}><Icon name="user" size={size === 'sm' ? 11 : 13} /></span>; }
// "Builder 2 · Build team · Shell": the role first, then where it works.
export interface AgentLineProps { s: State; agent: Agent; link?: boolean }
export function AgentLine({ s, agent, link = true }: AgentLineProps) {
  const t = agent.team && teamOf(s, agent.team);
  const name = <b style="font-weight:var(--weight-medium)">{agent.name}</b>;
  return <span class="row" style="gap:6px">
    <Avatar agent={agent} s={s} size="sm" />
    {link ? <a class="truncate" href={href(routeForAgent(s, agent))}>{name}</a> : name}
    {t && <span class="muted truncate">{teamName(t)}</span>}
  </span>;
}

// ---- text ---------------------------------------------------------------------
// Direction controls and other control characters are drawn as visible marks, so stored text cannot reorder or
// hide what the page shows. A control character of C0 becomes its control picture; a direction control its name.
// A control character of C1 has no control picture, so it shows its code point.
const DIRECTION: Record<string, string> = {
  '\u061C': 'ALM', '\u200E': 'LRM', '\u200F': 'RLM', '\u202A': 'LRE', '\u202B': 'RLE', '\u202C': 'PDF', '\u202D': 'LRO',
  '\u202E': 'RLO', '\u2066': 'LRI', '\u2067': 'RLI', '\u2068': 'FSI', '\u2069': 'PDI',
};
const CONTROL = /[\u0000-\u0008\u000B-\u001F\u007F-\u009F\u061C\u200E\u200F\u202A-\u202E\u2066-\u2069]/g;
function marks(text: string): string | (string | VNode)[] {
  if (!text.match(CONTROL)) return text;
  const out: (string | VNode)[] = []; let at = 0;
  for (const m of text.matchAll(CONTROL)) {
    if (m.index > at) out.push(text.slice(at, m.index));
    const code = m[0].codePointAt(0)!;
    const point = 'U+' + code.toString(16).toUpperCase().padStart(4, '0');
    const name = DIRECTION[m[0]] ?? (code >= 0x80 && code <= 0x9F ? point : undefined);
    out.push(name ? <span class="ctl" title={point}>{name}</span>
      : String.fromCodePoint(code === 0x7F ? 0x2421 : 0x2400 + code));
    at = m.index + m[0].length;
  }
  if (at < text.length) out.push(text.slice(at));
  return out;
}
// A link target with no scheme, or with `file:`, names a file on a machine. It opens nothing in the browser.
// A path with a line number, such as `keeper.go:228`, is local, so only a scheme with `//` or a known scheme is not.
// A target with neither a slash nor a dot, as in `f[0](x)`, is not a path, and the text stays as written.
const localTarget = (target: string) => /^file:/i.test(target)
  || (/[./]/.test(target) && !/^([a-z][a-z0-9+.-]*:\/\/|\/\/|#|(mailto|tel|data|javascript|vbscript|about|blob):)/i.test(target));
// A link to a local file shows its label, and the file's name when the label does not hold it. The full target is its title.
function FileRef({ label, target }: { label: string; target: string }) {
  const name = target.replace(/^file:\/*/i, '/').replace(/\/+$/, '').split('/').pop() || target;
  return <span class="file-ref" title={target}>{marks(label)}{!label.includes(name) && <span class="faint"> ({marks(name)})</span>}</span>;
}
// Render Markdown as Preact nodes. Agent replies never supply HTML.
// In the inert mode a reference keeps its source text exactly as written, so text that a model wrote opens nothing.
// A link of the web keeps its source text in both modes.
function inline(text: string, pid: Id | undefined, inert: boolean) {
  const out: (string | VNode)[] = []; let rest = text; let k = 0;
  const push = (value: string) => { const shown = marks(value); if (typeof shown === 'string') out.push(shown); else out.push(...shown); };
  const re = /(\*\*([^*]+)\*\*)|(`([^`]+)`)|(\[\[(\w+):([\w-]+)\|([^\]]+)\]\])|(\[([^[\]\n]+)\]\(([^()\s]+)\))|(?<![\w*])\*(?!\s)([^*\n]+)(?<!\s)\*(?![\w*])|(?<![\w_])_(?!\s)([^_\n]+)(?<!\s)_(?![\w_])|~~([^~\n]+)~~/;
  while (rest) {
    const m = re.exec(rest);
    if (!m) { push(rest); break; }
    if (m.index) push(rest.slice(0, m.index));
    if (m[9] && !localTarget(m[11]!)) {
      // The bracket stays text, and the label and target are read again as plain text.
      push('['); rest = rest.slice(m.index + 1); continue;
    }
    if (m[1]) out.push(<b key={k++} style="font-weight:var(--weight-strong)">{marks(m[2]!)}</b>);
    else if (m[3]) out.push(<code key={k++}>{marks(m[4]!)}</code>);
    else if (m[9]) out.push(<FileRef key={k++} label={m[10]!} target={m[11]!} />);
    else if (m[12] || m[13]) out.push(<em key={k++}>{marks((m[12] || m[13])!)}</em>);
    else if (m[14]) out.push(<del key={k++}>{marks(m[14])}</del>);
    else if (inert) push(m[0]);
    else {
      const to = m[6] === 'task' ? taskPathById(pid!, m[7]!) : m[6] === 'sprint' ? `/p/${pid}/sprint/${m[7]}` : m[6] === 'tab' ? `/p/${pid}/${m[7]}`
        : m[6] === 'agent' ? `/p/${pid}/conversation/${m[7]}` : m[6] === 'post' ? `/p/${pid}/message-board/post/${m[7]}` : `/p/${pid}/board`;
      out.push(<a key={k++} class="ref" href={href(to)}>{marks(m[8]!)}</a>);
    }
    rest = rest.slice(m.index + m[0].length);
  }
  return out;
}
// `onCommand` takes the text of a fenced shell block. With it, the block gets a button that pastes the command.
const SHELLS = ['sh', 'bash', 'zsh', 'shell', 'console'];
// The caller always chooses the mode. The active mode makes references links and can offer the terminal action.
// The inert mode formats the same text with no link and no action, and it accepts neither `pid` nor `onCommand`.
export type RichProps =
  | { mode: 'active'; text: string | null | undefined; pid?: Id | undefined; onCommand?: ((command: string) => void) | undefined }
  | { mode: 'inert'; text: string | null | undefined; pid?: never; onCommand?: never };
export function Rich(props: RichProps) {
  const { text } = props;
  const inert = props.mode === 'inert';
  const pid = props.mode === 'active' ? props.pid : undefined;
  const onCommand = props.mode === 'active' ? props.onCommand : undefined;
  // The parse is kept between renders: a growing answer re-renders every row of the thread, and only its own text changes.
  // The terminal action is read at the click, so a new function of the caller does not parse the text again.
  const command = useRef(onCommand); command.current = onCommand;
  return useMemo(() => richBlocks(text, inert, pid, onCommand ? (code: string) => command.current?.(code) : undefined),
    [text, inert, pid, !!onCommand]);
}
function richBlocks(text: string | null | undefined, inert: boolean, pid: Id | undefined, onCommand: ((command: string) => void) | undefined): VNode[] {
  const lines = String(text ?? '').replace(/\r\n?/g, '\n').split('\n');
  const blocks: VNode[] = []; let i = 0;
  const list = (line: string) => /^(\s*)([-+*]|\d+[.)])\s+(.*)$/.exec(line);
  const fence = (line: string) => /^\s*(`{3,}|~{3,})(.*)$/.exec(line);
  const phrasing = (value: string) => value.split('\n').map((line, n) => [n > 0 && <br />, inline(line, pid, inert)]);
  // A fence is read before anything else, also under a list item. Under an item its body loses the
  // indentation of the opening marker and keeps its relative indentation. An unfinished fence runs to the end
  // of the text, or under an item to the first nonblank line that leaves the item, which the list reads again.
  // A line that leaves the item is never this fence's closing marker, so a fence of an enclosing item stays its own.
  // Only a single word after the opening marker is the label of the block. Any other rest of the line is shown above it.
  // A closing marker followed by more than a word ends the block, and its rest is read again as the next line of text.
  // A marker with a single word inside an open block stays code, so a block that shows a fence keeps its lines.
  const word = (info: string) => /^[\w.+#-]*$/.test(info.trim());
  const readFence = (opening: RegExpExecArray, item?: number): VNode => {
    const nested = item !== undefined;
    const margin = nested ? /^\s*/.exec(lines[i]!)![0].length : 0; const code: string[] = []; i++;
    const info = opening[2]!.trim();
    const closes = (line: string) => {
      const marker = fence(line);
      return !!marker && marker[1]![0] === opening[1]![0] && marker[1]!.length >= opening[1]!.length && (!marker[2]!.trim() || !word(marker[2]!));
    };
    const leaves = (line: string) => nested && !!line.trim() && /^\s*/.exec(line)![0].length <= item;
    while (i < lines.length && !leaves(lines[i]!) && !closes(lines[i]!)) {
      const line = lines[i++]!;
      code.push(line.slice(Math.min(margin, /^\s*/.exec(line)![0].length)));
    }
    if (i < lines.length && !leaves(lines[i]!) && closes(lines[i]!)) {
      const after = fence(lines[i]!)![2]!.trim();
      if (after) lines[i] = /^\s*/.exec(lines[i]!)![0] + after; else i++;
    }
    const pre = <pre class="code md-code" data-language={word(info) && info ? info : undefined} tabindex={0}><code>{marks(code.join('\n'))}</code></pre>;
    if (!word(info)) return <><p>{phrasing(info)}</p>{pre}</>;
    return onCommand && SHELLS.includes(info.toLowerCase())
      ? <div class="cmd">
        {pre}
        <button type="button" class="btn sm" onClick={() => onCommand(code.join('\n'))}>
          <Icon name="square-terminal" size={13} />
          {tx('ui.rich.paste_in_terminal')}
        </button>
      </div> : pre;
  };
  const readList = (indent: number): VNode => {
    const ordered = /^\d/.test(list(lines[i]!)![2]!); const entries: VNode[] = [];
    const start = ordered ? Number.parseInt(list(lines[i]!)![2]!, 10) : null;
    while (i < lines.length) {
      const match = list(lines[i]!);
      if (!match || match[1]!.length !== indent || /^\d/.test(match[2]) !== ordered) break;
      i++; const parts: (string | VNode)[] = [match[3]!];
      // A line belongs to the item only when it is indented beyond the item's bullet. Any other line,
      // a fence marker too, returns to the enclosing list or to the text around the list.
      while (i < lines.length && lines[i]!.trim() && /^\s*/.exec(lines[i]!)![0].length > indent) {
        const opening = fence(lines[i]!);
        const next = list(lines[i]!);
        if (opening) parts.push(readFence(opening, indent));
        else if (next) parts.push(readList(next[1]!.length));
        else {
          const last = parts.length - 1; const line = lines[i++]!.trim();
          if (typeof parts[last] === 'string') parts[last] += '\n' + line; else parts.push(line);
        }
      }
      entries.push(<li>{parts.map((part) => typeof part === 'string' ? phrasing(part) : part)}</li>);
    }
    return ordered ? <ol class="bul" start={start ?? undefined}>{entries}</ol> : <ul class="bul">{entries}</ul>;
  };
  const heading = (line: string) => /^ {0,3}(#{1,6})[ \t]+(.+)$/.exec(line);
  const quote = (line: string) => /^ {0,3}>[ \t]?(.*)$/.exec(line);
  const rule = (line: string) => /^ {0,3}(?:-{3,}|\*{3,}|_{3,})\s*$/.test(line);
  const startsBlock = (line: string) => fence(line) || list(line) || heading(line) || quote(line) || rule(line);
  while (i < lines.length) {
    const line = lines[i]!;
    if (!line.trim()) { i++; continue; }
    const opening = fence(line);
    if (opening) { blocks.push(readFence(opening)); continue; }
    const match = list(line);
    if (match) { blocks.push(readList(match[1]!.length)); continue; }
    const title = heading(line);
    if (title) {
      const Tag = ('h' + title[1]!.length) as 'h1' | 'h2' | 'h3' | 'h4' | 'h5' | 'h6';
      blocks.push(<Tag class="md-heading">{inline(title[2]!.replace(/\s+#+\s*$/, ''), pid, inert)}</Tag>);
      i++;
      continue;
    }
    if (rule(line)) { blocks.push(<hr class="md-rule" />); i++; continue; }
    const firstQuote = quote(line);
    if (firstQuote) {
      const quoted = [firstQuote[1]!];
      i++;
      while (i < lines.length) {
        const next = quote(lines[i]!);
        if (!next) break;
        quoted.push(next[1]!);
        i++;
      }
      blocks.push(<blockquote class="md-quote">{phrasing(quoted.join('\n'))}</blockquote>);
      continue;
    }
    const table = tableHeader(line, lines[i + 1]);
    if (table) {
      i += 2;
      const rows: VNode[] = [];
      while (i < lines.length && !startsBlock(lines[i]!)) {
        const cells = tableCells(lines[i]!);
        // Leave mismatched extra cells in the text instead of silently losing data.
        if (!cells || cells.length > table.labels.length) break;
        rows.push(<tr>{cells.map((cell, col) =>
          <td style={{ textAlign: table.align[col] }}>{inline(cell, pid, inert)}</td>)}</tr>);
        i++;
      }
      blocks.push(<div class="md-table" tabindex={0}><table>
        <thead><tr>{table.labels.map((label, col) =>
          <th scope="col" style={{ textAlign: table.align[col] }}>{inline(label, pid, inert)}</th>)}</tr></thead>
        <tbody>{rows}</tbody>
      </table></div>);
      continue;
    }
    const paragraph = [lines[i++]!];
    while (i < lines.length && lines[i]!.trim() && !startsBlock(lines[i]!) && !tableHeader(lines[i]!, lines[i + 1])) {
      paragraph.push(lines[i++]!);
    }
    blocks.push(<p>{phrasing(paragraph.join('\n'))}</p>);
  }
  return blocks;
}

// ---- menus --------------------------------------------------------------------
// items: { id, label, icon, onSelect, checked, danger, disabled, why, sub, hint } | { sep: true } | { heading }
export interface MenuItem {
  id?: string;
  label?: ComponentChildren; icon?: string | undefined; onSelect?: (() => unknown) | undefined; checked?: boolean | null | undefined; danger?: boolean | undefined;
  disabled?: boolean | undefined; why?: ComponentChildren; sub?: ComponentChildren; hint?: ComponentChildren; sep?: boolean; heading?: ComponentChildren;
}
export interface MenuProps {
  trigger: ComponentChildren; items: MenuItem[] | (() => MenuItem[]); align?: string; side?: string; class?: string | undefined; label?: string | undefined;
  width?: number | undefined; header?: ComponentChildren; disabled?: boolean | undefined;
  /** A tooltip on the button while the menu is closed. */
  tip?: string | undefined;
}

function hasTriggerText(child: ComponentChildren): boolean {
  if (Array.isArray(child)) return child.some(hasTriggerText);
  if (typeof child === 'string') return child.trim().length > 0;
  if (typeof child === 'number' || typeof child === 'bigint') return true;
  if (!isValidElement(child) || child.type === 'svg') return false;
  const { children, hidden, 'aria-hidden': ariaHidden }: HTMLAttributes<HTMLElement> = child.props;
  return !hidden && ariaHidden !== true && ariaHidden !== 'true' && hasTriggerText(children);
}

export function Menu({ trigger, items, align = 'start', side = 'bottom', class: cls, label, width, header, disabled = false, tip }: MenuProps) {
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<{ left: number; top: number } | null>(null);
  const [active, setActive] = useState<string | number | null>(null);
  const keyboardSelection = useRef(false);
  const btn = useRef<HTMLButtonElement>(null); const menu = useRef<HTMLDivElement>(null);
  const id = useId();
  // A value picker is named by the shown value followed by the name of the setting.
  const namedByValue = !!label && cls?.split(/\s+/).includes('pick') && hasTriggerText(trigger);
  const list = typeof items === 'function' ? (open ? items() : []) : items;
  const activeIndex = list.findIndex((it, i) => (it.id ?? i) === active);
  const place = () => {
    const r = btn.current!.getBoundingClientRect(); const m = menu.current!.getBoundingClientRect();
    // A menu of a rail of tools opens beside its button, on the side away from the rail.
    const beside = side === 'right' && r.right + 4 + m.width <= innerWidth - 8;
    let left = beside ? r.right + 6 : align === 'end' ? r.right - m.width : r.left;
    left = clamp(left, 8, innerWidth - m.width - 8);
    let top = beside ? r.top : side === 'top' ? r.top - m.height - 4 : r.bottom + 4;
    if (top + m.height > innerHeight - 8) top = Math.max(8, r.top - m.height - 4);
    if (top < 8) top = 8;
    setPos({ left, top });
  };
  const now = useRef({ list, activeIndex }); now.current = { list, activeIndex };
  useLayoutEffect(() => { if (open) place(); else { setPos(null); setActive(null); } }, [open]);
  // The active item holds the focus, so a screen reader says it as the arrow keys move.
  useEffect(() => {
    if (!open) return;
    const container = menu.current;
    if (activeIndex >= 0) {
      const row = container?.querySelector<HTMLElement>('[data-active="true"]');
      if (!container || !row) return;
      row.focus({ preventScroll: true });
      if (!keyboardSelection.current) return;

      const top = row.offsetTop;
      const bottom = top + row.offsetHeight;
      if (top < container.scrollTop) container.scrollTop = top;
      else if (bottom > container.scrollTop + container.clientHeight) container.scrollTop = bottom - container.clientHeight;
    } else if (typeof active === 'string') {
      setActive(null);
      container?.focus({ preventScroll: true });
    }
  }, [open, active, activeIndex]);
  // The key listener is attached once for as long as the menu is open, so a fast second press is not lost.
  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => { if (!menu.current?.contains(e.target as Node) && !btn.current?.contains(e.target as Node)) setOpen(false); };
    const key = (e: KeyboardEvent) => {
      const { list, activeIndex } = now.current;
      const idx = list.map((it, i) => (it.sep || it.heading || it.disabled ? -1 : i)).filter((i) => i >= 0);
      const select = (i: number) => setActive(list[i]!.id ?? i);
      const move = (step: 1 | -1) => setActive((previous) => {
        const at = idx.findIndex((i) => (list[i]!.id ?? i) === previous);
        const next = at < 0 ? (step === 1 ? 0 : idx.length - 1) : (at + step + idx.length) % idx.length;
        const i = idx[next]!;
        return list[i]!.id ?? i;
      });
      if (e.key === 'Escape') { e.stopPropagation(); setOpen(false); btn.current?.focus(); }
      else if (e.key === 'Tab') { btn.current?.focus(); setOpen(false); }
      else if (!idx.length) return;
      else if (e.key === 'ArrowDown') { e.preventDefault(); keyboardSelection.current = true; move(1); }
      else if (e.key === 'ArrowUp') { e.preventDefault(); keyboardSelection.current = true; move(-1); }
      else if (e.key === 'Home') { e.preventDefault(); keyboardSelection.current = true; select(idx[0]!); }
      else if (e.key === 'End') { e.preventDefault(); keyboardSelection.current = true; select(idx[idx.length - 1]!); }
      else if (e.key === 'Enter' && activeIndex >= 0) { e.preventDefault(); const it = list[activeIndex]!; setOpen(false); btn.current?.focus(); it.onSelect?.(); }
    };
    addEventListener('pointerdown', away, true); addEventListener('keydown', key, true); addEventListener('resize', place);
    return () => { removeEventListener('pointerdown', away, true); removeEventListener('keydown', key, true); removeEventListener('resize', place); };
  }, [open]);
  return <>
    <button ref={btn} type="button" class={cls} aria-haspopup="menu" aria-expanded={open} id={namedByValue ? id : undefined} aria-label={namedByValue ? undefined : label}
      aria-labelledby={namedByValue ? id + ' ' + id + '-label' : undefined} data-label={namedByValue ? label : undefined} data-tip={!open && tip ? tip : undefined} disabled={disabled} onClick={(e) => { e.stopPropagation(); setOpen(!open); }}>
      {trigger}
    </button>
    {namedByValue && <span id={id + '-label'} hidden>({label})</span>}
    {open && <div ref={menu} class="menu" role="menu" tabIndex={-1} style={{ left: (pos?.left ?? -9999) + 'px', top: (pos?.top ?? -9999) + 'px', width: width ? width + 'px' : null }} onClick={(e) => e.stopPropagation()}>
      {header}
      {list.map((it, i) => it.sep ? <div class="menu-sep" key={it.id ?? i} />
        : it.heading ? <div class="menu-label" key={it.id ?? i}>{it.heading}</div>
        : <button key={it.id ?? i} type="button" role={it.checked != null ? 'menuitemradio' : 'menuitem'} aria-checked={it.checked ?? undefined} disabled={it.disabled} class={cx('menu-item', it.danger && 'danger', !!(it.hint || it.why) && 'two')} data-active={activeIndex === i} onMouseEnter={() => { keyboardSelection.current = false; setActive(it.id ?? i); }} onClick={() => { setOpen(false); it.onSelect?.(); }}>
          {it.hint || it.why ? <>
              <span class="row">{it.icon && <Icon name={it.icon} size={14} />}<span>{it.label}</span></span>
              <small>{it.why || it.hint}</small>
            </>
              : <>
                {it.icon && <Icon name={it.icon} size={14} />}
                <span class="grow truncate">{it.label}</span>
                {it.sub && <span class="sub">{it.sub}</span>}
                {it.checked && <Icon name="check" size={14} />}
              </>}
        </button>)}
    </div>}
  </>;
}

// ---- dialogs ------------------------------------------------------------------
export interface DialogProps {
  title: string; onClose: () => void; children?: ComponentChildren; foot?: ComponentChildren; size?: string | undefined; context?: string;
  onSubmit?: ((e: Event) => unknown) | undefined;
  /** A dialog that belongs to the page it opened on closes when the address changes. */
  closeOnNavigation?: boolean;
  initialFocus?: string;
}
export function Dialog({ title, onClose, children, foot, size, context, onSubmit, closeOnNavigation, initialFocus }: DialogProps) {
  const ref = useRef<HTMLDivElement>(null);
  const closing = useRef(onClose);
  closing.current = onClose;
  useEffect(() => {
    if (!closeOnNavigation) return;
    const close = () => closing.current();
    addEventListener('hashchange', close);
    return () => removeEventListener('hashchange', close);
  }, [closeOnNavigation]);
  // Move focus before paint so Escape reaches a replacement dialog as soon as it appears.
  useLayoutEffect(() => {
    const prev = document.activeElement as HTMLElement | null;
    // The page behind a dialog is inert, so the keyboard and a screen reader stay inside the dialog.
    const held: HTMLElement[] = [];
    for (let n = ref.current!.parentElement; n?.parentElement && n !== document.body; n = n.parentElement)
      for (const sib of n.parentElement.children as HTMLCollectionOf<HTMLElement>) if (sib !== n && !sib.inert && sib.getAttribute('aria-live') == null) { sib.inert = true; held.push(sib); }
    const el = (initialFocus ? ref.current!.querySelector<HTMLElement>(initialFocus) : null) ?? ref.current!.querySelector<HTMLElement>('[autofocus], input:not([type=hidden]), textarea, select, .dialog-foot .btn.primary, button');
    el?.focus();
    return () => { for (const h of held) h.inert = false; prev?.focus?.(); };
  }, []);
  const key = (e: KeyboardEvent) => {
    if (e.key === 'Escape') { e.stopPropagation(); onClose(); }
    if (e.key === 'Tab') {
      const f = [...ref.current!.querySelectorAll<HTMLElement>('button:not([disabled]), input, textarea, select, a[href], [tabindex="0"]')];
      if (!f.length) return;
      const first = f[0]!, last = f[f.length - 1]!;
      if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
      else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
    }
  };
  // A form or a div. Both take the same attributes here, so the type names one of them.
  const Tag = (onSubmit ? 'form' : 'div') as 'div';
  return <div class="scrim" onPointerDown={(e) => { if (e.target === e.currentTarget) onClose(); }}>
    <Tag ref={ref} class={cx('dialog', size)} role="dialog" aria-modal="true" aria-label={title} onKeyDown={key} onSubmit={onSubmit && ((e) => { e.preventDefault(); onSubmit(e); })}>
      <div class="dialog-head">
        {context ? <div><div class="dialog-context">{context}</div><h2>{title}</h2></div> : <h2>{title}</h2>}
        <button type="button" class="icon-btn" aria-label={tx('ui.dialog.close')} onClick={onClose}><Icon name="x" /></button>
      </div>
      <div class="dialog-body">{children}</div>
      {foot && <div class="dialog-foot">{foot}</div>}
    </Tag>
  </div>;
}
/** A dialog drawn by DialogHost for the open dialog of its type. */
export type DialogComponent = ComponentType<{ d: DialogState; s: State }>;
const dialogTypes: Record<string, DialogComponent> = {};
export function registerDialog(type: string, component: DialogComponent): void { dialogTypes[type] = component; }
function ConfirmDialog({ d, s }: { d: DialogState; s: State }) {
  const [pending, setPending] = useState(false);
  const body = typeof d.body === 'function' ? d.body(s) : d.body;
  const close = () => { if (!pending) act.closeDialog(); };
  const confirm = async () => {
    if (pending) return;
    if (!d.waitForReply) { act.closeDialog(); d.onConfirm?.(); return; }
    setPending(true);
    try { if (await d.onConfirm?.() && store.state.dialog === d) act.closeDialog(); } finally { setPending(false); }
  };
  return <Dialog title={d.title} size="narrow" onClose={close} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{tx('ui.confirm_dialog.cancel')}</button>
      {d.second && <button type="button" class="btn danger" disabled={pending} onClick={() => { act.closeDialog(); d.second.onConfirm(); }}>{d.second.action}</button>}
      <button type="button" class={cx('btn', d.danger ? 'danger' : 'primary')} aria-busy={pending} disabled={pending} onClick={confirm}>
        {pending ? d.pendingLabel || tx('ui.confirm_dialog.working') : d.action}
      </button>
    </>}>
    {body && <p style="line-height:1.55">{body}</p>}
    {d.lost?.length > 0 && <ul class="col" style="gap:4px">
      {d.lost.map((l: string) => <li class="row"><Icon name="triangle-alert" size={14} class="warn-text" /><span>{l}</span></li>)}
    </ul>}
  </Dialog>;
}
function RenameDialog({ d }: { d: DialogState }) {
  const [v, setV] = useState<string>(d.value); const taken = d.taken?.includes(v.trim()) && v.trim() !== d.value;
  const bad = !v.trim() ? tx('ui.rename_dialog.a_name_is_needed') : taken ? tx('ui.rename_dialog.that_name_is_already_in_use') : null;
  const [pending, setPending] = useState(false);
  const close = () => { if (!pending) act.closeDialog(); };
  const rename = async () => {
    if (bad || pending) return;
    if (!d.waitForReply) { act.closeDialog(); d.onRename(v.trim()); return; }
    setPending(true);
    try { if (await d.onRename(v.trim()) && store.state.dialog === d) act.closeDialog(); } finally { setPending(false); }
  };
  return <Dialog title={d.title || tx('ui.rename_dialog.rename')} size="narrow" onClose={close} onSubmit={rename} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{tx('ui.rename_dialog.cancel')}</button>
      <button type="submit" class="btn primary" disabled={!!bad || pending} aria-busy={pending}>{pending ? tx('ui.rename_dialog.renaming') : tx('ui.rename_dialog.rename')}</button>
    </>}>
    <div class="field">
      <label for="rename-field">{tx('ui.rename_dialog.name')}</label>
      <input id="rename-field" class="input" disabled={pending} value={v} onInput={(e) => setV((e.target as HTMLInputElement).value)} autofocus />
      {bad && v !== d.value && <span class="error">{bad}</span>}
    </div>
    {d.note && <p class="muted" style="font-size:var(--text-sm)">{d.note}</p>}
  </Dialog>;
}
registerDialog('confirm', ConfirmDialog);
registerDialog('rename', RenameDialog);
export function DialogHost({ s }: { s: State }) {
  if (!s.dialog) return null;
  const C = dialogTypes[s.dialog.type];
  return C ? <C d={s.dialog} s={s} /> : null;
}
export function Toasts({ s }: { s: State }) {
  return <div class="toasts" role="status" aria-live="polite">
    {s.toasts.map((t) => <div key={t.id} class={cx('toast', t.tone === 'error' && 'error')}>
    <Icon name={t.tone === 'error' ? 'circle-alert' : 'circle-check'} size={15} />
    <span>{t.text}</span>
  </div>)}
  </div>;
}

// ---- resizing -----------------------------------------------------------------
// With `onTap`, a press that does not move is a click: the sidebar's edge folds on a click and resizes on a drag.
// With `onUnder`, a drag to half the narrowest width hands back the width the drag started from.
// With `tip` false, the handle keeps its name and carries no tooltip.
export type ResizerProps<R extends number | null> = Omit<HTMLAttributes<HTMLDivElement>, 'onChange' | 'label' | 'value' | 'min' | 'max' | 'class'> & {
  side: string; value: number; min: number; max: number; onChange: (v: number | R) => void; reset: R; label: string;
  onTap?: (() => void) | undefined; onUnder?: ((v: number) => void) | undefined; tip?: boolean | undefined; class?: string | undefined; children?: ComponentChildren;
};
export function Resizer<R extends number | null>({ side, value, min, max, onChange, reset, label, onTap, onUnder, tip = true, class: cls, children, ...rest }: ResizerProps<R>) {
  const [drag, setDrag] = useState(false);
  const start = (e: PointerEvent) => {
    e.preventDefault();
    const x0 = e.clientX, v0 = value; let moved = !onTap;
    if (moved) setDrag(true);
    const move = (ev: PointerEvent) => {
      if (!moved && Math.abs(ev.clientX - x0) < 4) return;
      if (!moved) { moved = true; setDrag(true); }
      const raw = v0 + (side === 'right' ? ev.clientX - x0 : x0 - ev.clientX);
      if (onUnder && raw < min / 2) { end(); onUnder(v0); return; }
      onChange(clamp(raw, min, max));
    };
    const end = () => { setDrag(false); removeEventListener('pointermove', move); removeEventListener('pointerup', up); };
    const up = () => { end(); if (!moved) onTap!(); };
    addEventListener('pointermove', move); addEventListener('pointerup', up);
  };
  const key = (e: KeyboardEvent) => {
    const step = side === 'right' ? 16 : -16;
    if (e.key === 'ArrowRight') onChange(clamp(value + step, min, max));
    else if (e.key === 'ArrowLeft') onChange(clamp(value - step, min, max));
    else if (e.key === 'Home') onChange(reset);
    else if (e.key === 'Enter' && onTap) onTap();
  };
  return <div {...rest} class={cx('resizer', side, cls, drag && 'dragging')} role="separator" aria-orientation="vertical" aria-label={label} aria-valuenow={value} tabindex={0} onPointerDown={start} onKeyDown={key} onDblClick={onTap ? undefined : () => onChange(reset)} title={!tip ? undefined : onTap ? '' : tx('ui.resizer.drag_to_resize_double_click_to')}>
    {children}
  </div>;
}

// The drag handle of a view's own list, which sits on the far right of a project view in the mock.
// One width serves the list of Git and the tree of Files, and the project's shell hands it down as
// `--list-w`. `fallback` is the width before any drag.
export function ListResizer({ s, fallback }: { s: State; fallback: number }) {
  if (liveMode.on) return null;
  return <Resizer side="left" class="at-list" label={tx('ui.list_resizer.resize_the_list')} value={s.prefs.listWidth ?? fallback} min={200} max={520} reset={null} onChange={(v) => act.setPref('listWidth', v)} />;
}

// ---- the request block ----------------------------------------------------------
// One block for questions, approvals, merges and failed starts. It has two shapes:
// "card" in a thread, with its own heading, and "detail" inside an expanded Home row,
// where the row already shows the title, the agent and the wait.
// `openThread` is an address or a function. It is left out when the block already sits
// in the asking agent's own thread.
// A question or an approval in a thread starts as a brief: what is asked and how long it
// has waited, one line of description, and the answer it needs. Details adds a short report
// under the brief without replacing it: who asked, the full question, what it is about, why
// it matters, the other answers, and the references.
export function Cited({ text }: { text: string }) {
  return text.split(/(\[\d+\]|`[^`]+`)/).map((t, i) => /^\[\d+\]$/.test(t) ? <sup class="qc-cite" key={i}>{t}</sup>
    : /^`/.test(t) ? <code key={i}>{t.slice(1, -1)}</code> : t.replace(/ $/, ' '));
}
export function Paras({ list }: { list: string | string[] | null | undefined }) { return (Array.isArray(list) ? list : [list]).filter(Boolean).map((t, i) => <p key={i}><Cited text={t!} /></p>); }
// A command or a folder in a code box. A long one scrolls inside the box, and the button in
// its corner copies the whole text.
export interface CodeBoxProps { text?: string | null | undefined; label?: string; copyText?: string | null | undefined; children?: ComponentChildren; copyLabel?: string | undefined }
export function CodeBox({ text, label, copyText = text, children, copyLabel }: CodeBoxProps) {
  const [copied, setCopied] = useState(false);
  const copy = () => { writeClipboard(copyText || '').catch(() => {}); setCopied(true); setTimeout(() => setCopied(false), 1500); };
  return <div class="qc-code">
    <pre class="code" tabindex={0}>{children ?? text}</pre>
    <button type="button" class="qc-copy" aria-label={copyLabel ? (copied ? (tx('ui.copy_button.copied') + ' ') : (tx('ui.copy_button.copy') + ' ')) + copyLabel : (copied ? (tx('ui.code_box.copied_the') + " ") : (tx('ui.code_box.copy_the') + " ")) + label} title={copied ? tx('ui.code_box.copied') : tx('ui.code_box.copy')} onClick={copy}>
      <Icon name={copied ? 'check' : 'copy'} size={14} />
    </button>
  </div>;
}
// What an answered card says about its answer: a short label, and the owner's words when the
// answer was typed.
export interface RequestOutcome { label: string; text: string; icon: string; tone: string; typed?: boolean }
export function requestOutcome(r: Request, rec: RequestOption | null | undefined, shown: string | null | undefined): RequestOutcome {
  const a = (r.answer || '').trim();
  if (r.status === 'cancelled') return { label: tx('ui.request_outcome.cancelled'), text: a && a !== 'Cancelled' ? a : '', icon: 'x', tone: 'off' };
  if (r.kind !== 'question') {
    const byKind = ({ allow_once: tx('ui.request_outcome.by_kind.allow_once'), allow_always: tx('ui.request_outcome.by_kind.allow_always'), reject_once: tx('ui.request_outcome.by_kind.reject_once'), reject_always: tx('ui.request_outcome.by_kind.reject_always') } as Record<string, string>)[r.answerKind!];
    const label = byKind || a || tx('ui.request_outcome.answered'); const no = /^(denied|sent back)/i.test(label);
    return { label, text: '', icon: no ? 'x' : 'check', tone: no ? 'no' : 'yes' };
  }
  // The accepted answer is named when the card does not already show the same words.
  if (rec && a === rec.label) return { label: tx('ui.request_outcome.accepted'), text: a === (shown || '').trim() ? '' : a, icon: 'check', tone: 'yes' };
  return { label: tx('ui.request_outcome.answer'), text: a, typed: true, icon: 'check', tone: 'yes' };
}
// Where the shell has a Questions view, a card has no report of its own. Its Details opens the
// question or the approval in that view. Deny on a question opens it there too.
/** Where "Open thread" leads: an address, or a function that opens the thread in place. */
export type OpenThread = string | (() => void) | null | undefined;
interface CardProps { s: State; r: Request; openThread?: OpenThread; who?: boolean }
/**
 * What a question of ask_owner from the server carries beside its text (stage 2, part 9, sprint I): the recommendation
 * that "Accept" answers with, its rationale and references, the task and sprint that it blocks, the statement of the end
 * result that it is about, and the grant that a lead asks for. Undefined for a request of the sample or the old engine.
 */
interface AskedBrief {
  recommendation?: string; rationale?: string; references: string[]; taskId?: string; sprintId?: string; statement?: number;
  grant: LeadGrantKind; accepted: boolean;
}
function askedBrief(r: Request): AskedBrief | undefined {
  const record = (r as Request & { record?: RequestRecord }).record;
  if (!record || record.body.case !== 'question') return undefined;
  return {
    recommendation: record.recommendation, rationale: record.rationale, references: record.references, taskId: record.taskId,
    sprintId: record.sprintId, statement: record.statement, grant: record.grant, accepted: record.answer?.answer.case === 'accepted',
  };
}
/** True when a request from the server has a recommendation, evidence, blocked work or a grant, so BriefCard draws it. */
export function briefOfServer(r: Request): boolean {
  const b = askedBrief(r);
  return !!b && (b.recommendation !== undefined || b.rationale !== undefined || b.references.length > 0 || b.taskId !== undefined
    || b.statement !== undefined || b.grant !== LeadGrantKind.UNSPECIFIED);
}
/** The answer that "Accept" gives: the option that the recommendation names, or the recommendation or the grant itself. */
function askedRecommendation(b: AskedBrief, options: RequestOption[]): RequestOption | null {
  const grant = b.grant === LeadGrantKind.PLAN ? tx('ui.brief_card.grant_plan') : b.grant === LeadGrantKind.START_WORK ? tx('ui.brief_card.grant_start') : undefined;
  const label = grant ?? b.recommendation;
  if (label === undefined) return null;
  return options.find((o) => o.label === label) ?? { id: 'accept', label, primary: true };
}
/** Show every answer at once. A recommendation is an explicit choice, never a default.
 * For a grant the label must name the privilege, regardless of the agent's recommendation.
 * Wire option indices always refer to the original list. */
export function QuestionForm({ r, compact = false }: { r: ServerRequest; compact?: boolean }) {
  const questions = r.record.body.case === 'question' ? r.record.body.value.questions : [];
  const brief = askedBrief(r);
  const recommended = brief && questions.length === 1 ? askedRecommendation(brief, r.options ?? []) : null;
  const grant = brief && brief.grant !== LeadGrantKind.UNSPECIFIED;
  const importKind = brief && r.record.body.case === 'question' ? r.record.body.value.importChoice : '';
  const [fig, setFig] = useState<File>();
  const [sendingFig, setSendingFig] = useState(false);
  const [uploadError, setUploadError] = useState('');
  const upload = useRef<{ file: File; ids: (string | undefined)[]; key: string; sent: boolean } | undefined>(undefined);
  const [picks, setPicks] = useState<number[][]>(() => {
    const form = r.record.body.case === 'question' ? r.record.body.value : null;
    return questions.map((q, i) => i === 0 && form?.importChoice && brief
      ? q.options.flatMap((_, index) => form.suggestedOptions.includes(index) ? [index] : []) : []);
  });
  const [texts, setTexts] = useState<string[]>(() => questions.map(() => ''));
  const { locked, feedback, pending } = questionFeedback(r, briefOfServer(r));
  const ready = questions.length > 0 && questions.every((_, i) => (picks[i]?.length ?? 0) > 0 || !!texts[i]?.trim());
  const accept = !!recommended && picks[0]?.length === 1 && !texts[0]?.trim() &&
    (picks[0][0] === -1 || recommended.id === 'option:' + picks[0][0]);
  const pick = (i: number, option: number, multiple: boolean) => {
    if ((importKind === 'coverage' && option === 3) || (importKind === 'design_source' && option !== 0)) setFig(undefined);
    setPicks(picks.map((list, k) => k !== i ? list
      : multiple && option !== -1 ? (list.includes(option) ? list.filter(x => x !== option) : [...list.filter(x => x !== -1), option])
      : [option]));
    if (!multiple || option === -1) setTexts(texts.map((old, k) => i === k ? '' : old));
  };
  const type = (i: number, text: string, multiple: boolean) => {
    setTexts(texts.map((old, k) => i === k ? text : old));
    if (text) setPicks(picks.map((list, k) => k !== i ? list : multiple ? list.filter(x => x !== -1) : []));
  };
  const send = async (e: Event) => {
    e.preventDefault();
    if (!ready || locked || sendingFig) return;
    if (fig && (importKind === 'coverage' || importKind === 'design_source')) {
      const scope = captureSession();
      if (!scope || !scope.isCurrent()) return;
      if (upload.current?.file !== fig) upload.current = { file: fig, ids: [], key: requestKey(), sent: false };
      const attempt = upload.current;
      setSendingFig(true);
      setUploadError('');
      try {
        if (!attempt.sent) {
          const ids = await uploadAttachments(scope, r.record.agentId, [{ name: fig.name, blob: fig, declaredType: fig.type }], attempt.ids);
          if (!ids || !scope.isCurrent()) throw new Error();
          await scope.clients.agents.sendMessage({ agentId: r.record.agentId, attachmentIds: ids,
            text: 'Use the attached Figma export as the original design. Keep it unchanged on the import branch and compare its frames with the app. Follow the scope I select in the import question.' },
          actionOptions(scope, attempt.key, scope.signal));
          attempt.sent = true;
        }
        if (!scope.isCurrent()) return;
      } catch {
        setUploadError('Unable to confirm the Figma attachment. Retry or remove the file.');
        return;
      } finally { setSendingFig(false); }
    }
    if (accept) {
      const scope = captureSession();
      if (scope) void answerRequestOnServer(scope, r.id, { answer: { case: 'accept', value: true } });
    } else {
      void act.answerQuestions(r.id, questions.map((_, i) => ({ options: picks[i] ?? [], ...(texts[i]?.trim() && { text: texts[i]!.trim() }) })));
    }
  };
  return <form class="srq-form col" onSubmit={send} aria-busy={pending || undefined}>
    {questions.map((q, i) => {
      const own = q.ownText || !q.options.length;
      const named = compact && questions.length === 1;
      const option = (label: string, j: number, note?: string) => {
        const suggested = j === -1 || recommended?.id === 'option:' + j;
        return <label key={j} class="srq-option">
          <input type={q.multiple ? 'checkbox' : 'radio'} name={`srq-${r.id}-${i}`} checked={picks[i]?.includes(j) ?? false}
            onChange={() => pick(i, j, q.multiple)} />
          <span><b>{label}</b>{suggested && !grant && <span class="qc-tag">{tx('mission.ask.recommended')}</span>}
            {note && <span class="muted"> · {importKind === 'testing' ? note.split('\n')[0] : note}</span>}</span>
        </label>;
      };
      return <fieldset disabled={locked || sendingFig} key={i} class="srq-question col" aria-label={named ? q.header || q.text : undefined}>
        {!named && <legend>{q.header || q.text}</legend>}
        {!named && q.header && q.text && <p class="flat">{q.text}</p>}
        {recommended?.id === 'accept' && option(recommended.label, -1)}
        {q.options.map((o, j) => option(o.label, j, o.description))}
        {importKind === 'testing' && q.options[1]?.description?.includes('\n') &&
          <details><summary>Review test settings and setup commands</summary>
            <pre style="white-space:pre-wrap;overflow-wrap:anywhere;max-height:16rem;overflow:auto">{q.options[1].description.split('\n').slice(1).join('\n')}</pre>
          </details>}
        {(importKind === 'coverage' || importKind === 'design_source') && attachmentsOffered() &&
          <div class="col">
            <label>Import Figma file
              <input type="file" accept=".fig" disabled={sendingFig} onChange={e => {
                const f = e.currentTarget.files?.[0];
                e.currentTarget.value = '';
                if (!f) return;
                if (!/\.fig$/i.test(f.name) || !f.size || f.size > 100 * 1024 * 1024) {
                  setUploadError('Choose a nonempty .fig export up to 100 MB.'); return;
                }
                setUploadError(''); setFig(f);
                if (importKind === 'design_source' || picks[0]?.includes(3)) pick(0, 0, false);
              }}/>
            </label>
            {fig && <span>{fig.name} · {fileSize(fig.size)} <button type="button" class="btn sm" onClick={() => { setFig(undefined); setUploadError(''); }}>Remove</button></span>}
            {uploadError && <span role="alert">{uploadError}</span>}
            {sendingFig && <span role="status">Uploading Figma file…</span>}
          </div>}
        {own && <input class="input" value={texts[i] ?? ''} aria-label={tx('permissions.question.own_for', { question: q.header || q.text })}
          placeholder={tx('permissions.question.own')} onInput={(e) => type(i, e.currentTarget.value, q.multiple)} />}
      </fieldset>;
    })}
    <div><button type="submit" class="btn" disabled={!ready || locked || sendingFig}><Icon name="send" size={13} />{tx('permissions.question.send')}</button></div>
    {feedback}
  </form>;
}

function BriefCard({ s, r: shown, openThread, who }: CardProps) {
  const asked = askedBrief(shown);
  // The board of the project names the task and the sprint that a question blocks.
  work.useBoard(s, asked?.taskId !== undefined || asked?.sprintId !== undefined ? { projectId: shown.project } : null);
  const askedRec = asked ? askedRecommendation(asked, shown.options || []) : null;
  // An accepted question reads as answered with the recommendation.
  const r = asked?.accepted && askedRec ? { ...shown, answer: askedRec.label } : shown;
  const feedback = asked && r.status !== 'open' ? questionFeedback(r, true).feedback : null;
  const now = useNow(); const a = agentOf(s, r.agent); const isQ = r.kind === 'question';
  const toView = (isQ || r.kind === 'approval') && questionsView.on && !liveMode.on;
  const [open, setOpen] = useState(() => !toView && s.ui.panelReq === r.id);
  const [declined, setDeclined] = useState(false);
  const [text, setText] = useState(''); const own = useRef<HTMLInputElement>(null);
  const live = r.status === 'open' && (!r.heldBy || liveMode.on && r.kind === 'approval' && r.canAnswer); const waited = now - r.createdAt;
  const approvalEffect = r.projectApprovalEffect;
  const approvalOutcome = r.projectApprovalOutcome || (r.answer === 'Accepted' ? tx('ui.brief_card.approval_recorded') : tx('ui.brief_card.approval_not_recorded_ask_again_if'));
  const opts = r.options || [];
  const rec = isQ ? (asked ? askedRec : opts.find((o) => o.primary) || null) : null;
  const heading = r.brief || r.title;
  const brief = isQ && r.body && (heading === r.body || r.body.startsWith(heading + '\n')) ? tx('ui.request_actions.question') : heading;
  const summary = r.summary && r.summary !== r.body ? r.summary : null;
  const recShort = isQ ? (asked ? rec?.label : r.recShort || r.recommendation) : null; const id = 'qc-' + r.id;
  const accept = () => act.answerRequest(r.id, rec!.id);
  const askedTask = asked?.taskId !== undefined ? s.tasks.find((t) => t.id === asked.taskId) ?? work.wireTask(asked.taskId) : undefined;
  const askedSprint = asked?.sprintId !== undefined ? work.wireSprint(asked.sprintId) : undefined;
  const blocks = asked ? askedTask && <a class="link" href={href(taskPathById(r.project, askedTask.id))}>{askedTask.label} {askedTask.title}</a> : r.blocks;
  // Two cards on one page have buttons of the same name. Each button is described by its card's question.
  const about = 'qq-' + r.id;
  // The answers on the brief, and the rest in the report.
  const others = isQ ? opts.filter((o) => o !== rec) : [];
  // An approval answers with Allow and Deny. Each has a menu that makes the answer standing.
  const answer = (o: string) => act.answerRequest(r.id, o);
  // The default icon is a check for Allow and a cross for Deny. The sparkles icon replaces it
  // only on an action the agent recommends.
  const split = (label: string, icon: string, always: string, o: string) => <span class="split">
    <button type="button" class="btn" aria-describedby={about} onClick={() => answer(o)}><Icon name={icon} size={14} />{label}</button>
    <Menu class="btn split-more" label={tx('ui.brief_card.more_ways_to_label', { label: label.toLowerCase() })} trigger={<Icon name="chevron-down" size={14} />} items={[{ label: always, onSelect: () => answer(o === 'deny' ? 'never' : 'always') }]} />
  </span>;
  const deny = () => { if (toView) { act.openQuestion(r, true); return; } setDeclined(true); setOpen(true); requestAnimationFrame(() => own.current?.focus()); };
  // The live website answers with the options the harness sent. The one-time answer is the
  // button. A standing answer sits in its menu, with the harness's own wording as the note.
  const liveSplit = (label: string, icon: string, always: string, onceKind: string, alwaysKind: string) => {
    const once = opts.find((o) => o.kind === onceKind); if (!once) return null;
    const standing = opts.filter((o) => o.kind === alwaysKind); const busy = chatLive.requestBusy(r);
    return <span class="split">
      <button type="button" class="btn" disabled={busy} title={once.label} aria-describedby={about} onClick={() => answer(once.id)}>
        <Icon name={icon} size={14} />
        {label}
      </button>
      {standing.length > 0 && <Menu class="btn split-more" label={tx('ui.brief_card.more_ways_to_label', { label: label.toLowerCase() })} trigger={<Icon name="chevron-down" size={14} />} items={standing.map((o) => ({ label: always, why: o.label, disabled: busy, onSelect: () => answer(o.id) }))} width={320} />}
    </span>;
  };
  if (liveMode.on && r.status === 'open' && r.heldBy && !live) return <section class="req qc" id={'req-' + r.id} tabindex={-1} aria-label={tx('ui.brief_card.held_brief', { brief })}>
    <b>{brief}</b>
    <Rich mode="active" text={r.body} pid={r.project} />
    {!asked && recShort && <p class="qc-rec"><Rich mode="active" text={recShort} pid={r.project} /></p>}
    <p class="muted">{tx('ui.brief_card.waiting_on_name', { name: agentOf(s, r.heldBy).name })}</p>
  </section>;
  // An answered card keeps everything it showed. The answer buttons leave, and one line says
  // what the answer was.
  const done = r.status !== 'open';
  if (!live && !done) return <section class="req qc done" id={'req-' + r.id} tabindex={-1} aria-label={tx('ui.brief_card.held_brief', { brief })}>
    <div class="qc-top"><b class="qc-q">{brief}</b></div>
  </section>;
  // Read only when the request is done.
  const outcome = (done ? requestOutcome(r, rec, null) : null)!;
  const thread = openThread && !toView && (typeof openThread === 'string'
    ? <a class="btn ghost qc-thread" href={href(openThread)} aria-label={tx('ui.brief_card.open_thread')} title={tx('ui.brief_card.open_thread')} aria-describedby={about}>
      <Icon name="message-square" size={14} />
      <span class="qc-thread-word">{tx('ui.brief_card.open_thread')}</span>
    </a>
    : <button type="button" class="btn ghost qc-thread" aria-label={tx('ui.brief_card.open_thread')} title={tx('ui.brief_card.open_thread')} aria-describedby={about} onClick={openThread}>
      <Icon name="message-square" size={14} />
      <span class="qc-thread-word">{tx('ui.brief_card.open_thread')}</span>
    </button>);
  const report = <div class="qc-report" id={id}>
    <p class="qc-meta">
      {who && <><Avatar agent={a} s={s} size="sm" status={false} /><span>{tx('ui.brief_card.asked_by_agent_label', { agent_label: agentLabel(s, a, { withTeam: true }) })}</span></>}
      {blocks && <span>{tx('ui.brief_card.blocks', { blocks })}</span>}
      {askedSprint && <a class="link" href={href(`/p/${r.project}/sprint/${askedSprint.id}`)}>{tx('ui.brief_card.sprint', { label: askedSprint.label, name: askedSprint.name })}</a>}
      {asked?.statement !== undefined && <a class="link" href={href(`/p/${r.project}/end-result`)}>{tx('ui.brief_card.statement', { n: asked.statement })}</a>}
      {!isQ && r.tool && <span>{tx('ui.brief_card.tool', { tool: r.tool })}</span>}
    </p>
    {isQ && summary && r.body && <section class="qc-part q"><h5>{tx('ui.brief_card.question')}</h5><Rich mode="active" text={r.body} pid={r.project} /></section>}
    {!isQ && <section class="qc-part">
        <h5>{tx('ui.brief_card.command')}</h5>
        {r.command ? <CodeBox text={r.command} label={tx('ui.brief_card.command_2')} /> : <p class="flat">{tx('ui.brief_card.hidden_by_the_harness_you_cannot')}</p>}
        <h5 class="qc-sub">{tx('ui.brief_card.folder')}</h5>
        <CodeBox text={r.folder} label={tx('ui.brief_card.folder_2')} />
      </section>}
    {r.what && <section class="qc-part"><h5>{tx('ui.brief_card.background')}</h5><Paras list={r.what} /></section>}
    {(r.whyText || r.why) && <section class="qc-part why"><h5>{tx('ui.brief_card.impact')}</h5><Paras list={r.whyText || r.why} /></section>}
    {(asked ? asked.rationale : r.recWhy) && <section class="qc-part reco"><h5><Icon name="sparkles" size={13} />{tx('ui.brief_card.rationale')}</h5><Paras list={asked ? asked.rationale : r.recWhy} /></section>}
    {!asked && (others.length > 0 || (isQ && !done)) && <section class="qc-part">
        <h5>{tx('ui.brief_card.other_answers')}</h5>
        <ul class="qc-opts">
          {others.map((o) => <li key={o.id}>
            <div><b>{o.label}</b>{o.note && <p>{o.note}</p>}</div>
            {!done && <button disabled={liveMode.on && chatLive.requestBusy(r)} type="button" class="btn sm" onClick={() => act.answerRequest(r.id, o.id)}>
              {tx('ui.brief_card.choose')}
            </button>}
          </li>)}
          {isQ && !done && <li class="own">
            {r.projectApproval && text.trim() && text.trim() !== 'Accepted' && <p role="status">{tx('ui.brief_card.this_answer_does_not_approve_use')}</p>}
            <form onSubmit={(e) => { e.preventDefault(); if (text.trim()) act.answerRequest(r.id, null, text.trim()); }}>
              <input ref={own} class="input" placeholder={tx('ui.brief_card.your_own_answer')} aria-label={tx('ui.brief_card.your_own_answer')} value={text} onInput={(e) => setText((e.target as HTMLInputElement).value)} />
              <button type="submit" class="btn sm" disabled={!text.trim() || (liveMode.on && chatLive.requestBusy(r))}>{tx('ui.brief_card.send')}</button>
            </form>
          </li>}
        </ul>
      </section>}
    {(asked ? asked.references : r.refs)?.length! > 0 && <section class="qc-part refs">
        <h5>{tx('ui.brief_card.references')}</h5>
        <ol>{(asked ? asked.references : r.refs)!.map((f, i) => <li key={f}><span class="qc-cite">[{i + 1}]</span><span class="mono">{f}</span></li>)}</ol>
      </section>}
  </div>;
  return <section aria-busy={liveMode.on && chatLive.requestBusy(r)} class={cx('req qc', r.kind, open && 'open', done && 'done')} id={'req-' + r.id} tabindex={-1} aria-label={(done ? (tx('ui.request_block.answered_prefix') + ' ') : isQ ? (tx('ui.request_block.question_prefix') + ' ') : (tx('ui.request_block.approval_prefix') + ' ')) + brief}>
    {liveMode.on && r.kind === 'approval' && r.status === 'open' && r.heldBy && <p class="muted">{tx('ui.brief_card.waiting_on_name', { name: agentOf(s, r.heldBy).name })}</p>}
    {approvalEffect && <p class="qc-sum">{approvalEffect}</p>}
    <div class="qc-top">
      <b class="qc-q" id={about}>{brief}</b>
      {done ? <span class="qc-age">{clock(isQ ? r.createdAt : r.answeredAt!)}</span> : <span class={cx('qc-age', waited >= HOUR && 'long')}>{ago(r.createdAt, now)}</span>}
    </div>
    {summary && <div class="qc-sum"><Rich mode="active" text={summary} pid={r.project} /></div>}
    {isQ && r.body && !summary && r.body !== brief && <div class="qc-sum"><Rich mode="active" text={r.body} pid={r.project} /></div>}
    {!asked && recShort && <p class={cx('qc-rec', declined && 'declined')}>
      <Icon name="sparkles" size={14} class="qc-star" />
      <span>{recShort}</span>
      {declined && <span class="qc-tag">{tx('ui.brief_card.declined')}</span>}
    </p>}
    {asked && !done && <QuestionForm key={shown.id} r={shown as ServerRequest} compact />}
    {open && report}
    {feedback}
    {done && isQ && r.answeredAt != null && <p class="qc-meta"><span>{tx('ui.brief_card.answered_at_clock', { clock: <time>{clock(r.answeredAt)}</time> })}</span></p>}
    {done && r.projectApproval && <p role="status">{approvalOutcome}</p>}
    <div class="req-actions qc-actions">
      {asked && done && <span class="qc-outcome"><b>{outcome.label}</b>{outcome.text && <span>{outcome.text}</span>}</span>}
      {!asked && done && <>
        {(!isQ || rec) && <button type="button" disabled class={cx('btn', outcome.tone === 'yes' && !outcome.typed && 'chosen yes')}>
        <Icon name={isQ ? 'sparkles' : 'check'} size={14} />
        {outcome.tone === 'yes' && !outcome.typed ? outcome.label : isQ ? tx('ui.brief_card.accept') : tx('ui.brief_card.allow')}
      </button>}
        {(!isQ || rec) && <button type="button" disabled class={cx('btn', outcome.tone === 'no' && 'chosen no')}>
        <Icon name="x" size={14} />
        {outcome.tone === 'no' ? outcome.label : tx('ui.brief_card.deny')}
      </button>}
        {(outcome.text || outcome.tone === 'off' || (isQ && !rec)) && <span class={cx('qc-outcome', outcome.tone)}>
        {(outcome.typed || outcome.tone === 'off' || !rec) && <b>{outcome.label}</b>}
        {outcome.text && <span>{outcome.text}</span>}
      </span>}
      </>}
      {!asked && !done && <>
        {!isQ && liveMode.on && liveSplit(tx('ui.request_actions.allow'), 'check', 'Always allow', 'allow_once', 'allow_always')}
        {!isQ && liveMode.on && liveSplit(tx('ui.request_actions.deny'), 'x', 'Always deny', 'reject_once', 'reject_always')}
        {!isQ && liveMode.on && opts.filter((o) => !['allow_once', 'allow_always', 'reject_once', 'reject_always'].includes(o.kind!)
        || (o.kind === 'allow_always' && !opts.some((x) => x.kind === 'allow_once')) || (o.kind === 'reject_always' && !opts.some((x) => x.kind === 'reject_once')))
        .map((o) => <button key={o.id} disabled={chatLive.requestBusy(r)} type="button" class="btn" onClick={() => answer(o.id)}>{o.label}</button>)}
        {rec && !declined && <button disabled={liveMode.on && chatLive.requestBusy(r)} type="button" class="btn" aria-describedby={about} onClick={accept}>
        <Icon name="sparkles" size={14} class="qc-star" />
        {tx('ui.brief_card.accept')}
      </button>}
        {rec && !declined && <button type="button" class="btn" aria-describedby={about} onClick={deny}><Icon name="x" size={14} />{tx('ui.brief_card.deny')}</button>}
        {!isQ && !liveMode.on && split(tx('ui.request_actions.allow'), 'check', 'Always allow', 'allow')}
        {!isQ && !liveMode.on && split(tx('ui.request_actions.deny'), 'x', 'Always deny', 'deny')}
      </>}
      {toView && <a class="btn" href={href(questionRoute(r))} aria-describedby={about}>{tx('ui.brief_card.details')}<Icon name="chevron-right" size={14} /></a>}
      {!toView && <button type="button" class="btn" aria-expanded={open} aria-controls={id} aria-describedby={about} onClick={() => setOpen(!open)}>
        {open ? tx('ui.brief_card.hide_details') : tx('ui.brief_card.details')}
        <Icon name={open ? 'chevron-up' : 'chevron-down'} size={14} />
      </button>}
      {thread}
    </div>
  </section>;
}

// ---- merge brief --------------------------------------------------------------------
// A merge reads as a brief, the reason it needs the owner, one row of evidence, and the
// buttons. The same row of evidence sits in the merge review dialog.
export function MergeFacts({ s, r }: { s: State; r: Pick<Request, 'evidence' | 'source' | 'target'> }) {
  const ev = r.evidence!; const rv = ev.review.agent && agentOf(s, ev.review.agent);
  const cell = (k: string, tone: string | null, value: ComponentChildren, sub: ComponentChildren) => <div key={k} class={cx(tone === 'warn' && 'warn')}>
    <dt>{k}</dt>
    <dd>{tone && <Icon name={tone === 'ok' ? 'circle-check' : 'triangle-alert'} size={13} />}<span>{value}</span></dd>
    {sub && <dd class="sub">{sub}</dd>}
  </div>;
  const cf = ev.conflicts;
  return <dl class="mg-facts">
    {cell(tx('ui.request_actions.tests'), ev.tests.ok ? 'ok' : 'warn', ev.tests.value || (ev.tests.ok ? tx('ui.request_actions.passed') : tx('ui.merge_facts.not_run')), ev.tests.sub)}
    {cell(tx('ui.request_actions.review'), ev.review.ok ? 'ok' : 'warn', ev.review.value || (ev.review.ok ? tx('ui.request_actions.clean') : tx('ui.merge_facts.not_finished')), rv ? rv.name : ev.review.sub)}
    {cell(tx('ui.request_actions.changes'), null, ev.commits === 1 ? tx('ui.merge_evidence.commit_and_files', { commits: ev.commits, count: ev.files }) : tx('ui.merge_evidence.commits_and_files', { commits: ev.commits, count: ev.files }), ev.add != null && <><span class="success-text">+{ev.add}</span> <span class="error-text">−{ev.del}</span></>)}
    {cell(tx('ui.merge_facts.into_target', { target: String(r.target) }), cf == null ? null : cf ? 'warn' : 'ok', cf == null ? tx('ui.merge_facts.not_checked') : cf ? tx('ui.merge_facts.count_conflicts', { count: cf }) : tx('ui.merge_facts.no_conflicts'), <span class="mono">{r.source}</span>)}
  </dl>;
}
function MergeBrief({ s, r, openThread }: CardProps) {
  const [back, setBack] = useState(false); const [why, setWhy] = useState(''); const box = useRef<HTMLInputElement>(null);
  const live = r.status === 'open' && !r.heldBy;
  const thread = openThread && (typeof openThread === 'string'
    ? <a class="btn ghost qc-thread" href={href(openThread)} aria-label={tx('ui.merge_brief.open_thread')} title={tx('ui.merge_brief.open_thread')}>
      <Icon name="message-square" size={14} />
      <span class="qc-thread-word">{tx('ui.merge_brief.open_thread')}</span>
    </a>
    : <button type="button" class="btn ghost qc-thread" aria-label={tx('ui.merge_brief.open_thread')} title={tx('ui.merge_brief.open_thread')} onClick={openThread}>
      <Icon name="message-square" size={14} />
      <span class="qc-thread-word">{tx('ui.merge_brief.open_thread')}</span>
    </button>);
  const send = (e: Event) => { e.preventDefault(); if (why.trim()) act.answerRequest(r.id, 'decline', why.trim()); };
  return <section aria-busy={liveMode.on && chatLive.requestBusy(r)} class={cx('req mg', !live && 'closed')} id={'req-' + r.id} tabindex={-1} aria-label={tx('ui.merge_brief.merge_title', { title: r.title })}>
    <p class="mg-brief">{r.brief || r.body}</p>
    {r.notice && <p class="mg-notice">{<>{tx('ui.merge_brief.users_will_notice', { b: (children) => <b>{children}</b> })}{" "}</>}{r.notice}</p>}
    <MergeFacts s={s} r={r} />
    {live && !back && <div class="req-actions qc-actions">
      <button type="button" class="btn primary" onClick={() => act.openDialog({ type: 'merge-review', requestId: r.id })}>
        <Icon name="git-merge" size={14} />
        {tx('ui.merge_brief.review_and_merge')}
      </button>
      <button type="button" class="btn" onClick={() => { setBack(true); requestAnimationFrame(() => box.current?.focus()); }}>
        <Icon name="undo-2" size={14} />
        {tx('ui.merge_brief.send_back')}
      </button>
      {thread}
    </div>}
    {live && back && <form class="mg-back" onSubmit={send}>
      <label for={'why-' + r.id}>{tx('ui.merge_brief.requested_change')}</label>
      <div class="row">
        <input id={'why-' + r.id} ref={box} class="input" value={why} onInput={(e) => setWhy((e.target as HTMLInputElement).value)} placeholder={tx('ui.merge_brief.the_redirects_should_keep_the_old')} />
        <button type="submit" class="btn" disabled={!why.trim()}><Icon name="undo-2" size={14} />{tx('ui.merge_brief.send_back')}</button>
        <button type="button" class="btn ghost" onClick={() => { setBack(false); setWhy(''); }}>{tx('ui.merge_brief.cancel')}</button>
      </div>
    </form>}
    {!live && <div class="answer">
      <Icon name="check" size={14} />
      <span>{r.reason ? tx('ui.merge_brief.answer_at_clock_reason', { answer: r.answer, clock: clock(r.answeredAt!), reason: r.reason }) : tx('ui.merge_brief.answer_at_clock', { answer: r.answer, clock: clock(r.answeredAt!) })}</span>
    </div>}
  </section>;
}

export interface RequestBlockProps { s: State; request: Request; variant?: string; openThread?: OpenThread; primary?: boolean; who?: boolean }
export function RequestBlock({ s, request: r, variant = 'card', openThread = null, primary = false, who = true }: RequestBlockProps) {
  if (variant === 'card' && (r.kind === 'question' || r.kind === 'approval')) return <BriefCard s={s} r={r} openThread={openThread} who={who} />;
  if (variant === 'detail' && r.kind === 'merge') return <MergeBrief s={s} r={r} openThread={openThread} />;
  const now = useNow();
  const a = agentOf(s, r.agent); const p = projectOf(s, r.project);
  const [text, setText] = useState('');
  const open = r.status === 'open' && (!r.heldBy || liveMode.on && r.kind === 'approval' && r.canAnswer);
  const waited = now - r.createdAt;
  const fill = (yes: boolean | undefined) => cx('btn', yes && primary && 'primary');
  const thread = openThread && (typeof openThread === 'string'
    ? <a class="btn ghost" href={href(openThread)}><Icon name="message-square" size={14} />{tx('ui.request_block.open_thread')}</a>
    : <button type="button" class="btn ghost" onClick={openThread}><Icon name="message-square" size={14} />{tx('ui.request_block.open_thread')}</button>);
  const approvalEffect = r.projectApprovalEffect;
  const approvalOutcome = r.projectApprovalOutcome || (r.answer === 'Accepted' ? tx('ui.request_block.approval_recorded') : tx('ui.request_block.approval_not_recorded_ask_again_if'));
  const opts = r.options || [];
  const rec = r.kind === 'question' && (r.recommendation || liveMode.on) ? opts.find((o) => o.primary) : null;
  const sub = a.failure && subOf(s, a.failure.subscription);
  const fixed = r.kind === 'failed' && usableSubscription(sub);
  return <section aria-busy={liveMode.on && chatLive.requestBusy(r)} class={cx('req', variant, r.kind === 'failed' && 'failed', !open && 'closed')} id={'req-' + r.id} tabindex={-1} aria-label={KIND_LABEL[r.kind] + ': ' + r.title}>
    {liveMode.on && r.kind === 'approval' && r.status === 'open' && r.heldBy && <p class="muted">{tx('ui.request_block.waiting_on_name', { name: agentOf(s, r.heldBy).name })}</p>}
    {approvalEffect && <p class="qc-sum">{approvalEffect}</p>}
    {variant === 'card' && <>
      <div class="req-head">
        <span class={cx('kind', open ? r.kind : 'closed')}>{KIND_LABEL[r.kind]}</span>
        {who && <span class="req-who"><Avatar agent={a} s={s} size="sm" status={false} />{agentLabel(s, a, { withTeam: true })}</span>}
        <span class={cx('age', open && waited >= HOUR && 'long')}>
          {open ? ago(r.createdAt, now) : r.answer + ' · ' + clock(r.answeredAt!)}
        </span>
      </div>
      <h4>{r.title}</h4>
    </>}
    {r.body && <div class="req-body">{variant === 'detail' && <span class="req-label">{tx('ui.request_block.description')}</span>}<p>{r.body}</p></div>}
    {r.recommendation && <p class="rec"><Icon name="sparkles" size={14} /><span>{<>{tx('ui.request_block.recommended', { b: (children) => <b>{children}</b> })}{" "}</>}{r.recommendation}</span></p>}
    {r.kind === 'approval' && <dl class="kv">
      <dt>{tx('ui.request_block.command')}</dt>
      <dd>{r.command || <span class="muted" style="font-family:var(--font-body)">{tx('ui.request_block.hidden_by_the_harness')}</span>}</dd>
      <dt>{tx('ui.request_block.folder')}</dt>
      <dd>{r.folder}</dd>
    </dl>}
    {r.kind === 'merge' && <div class="evidence">
      <div class={cx('ev', !r.evidence!.tests.ok && 'missing')}>
        <Icon name={r.evidence!.tests.ok ? 'circle-check' : 'triangle-alert'} size={14} />
        <span>{r.evidence!.tests.text}</span>
      </div>
      <div class={cx('ev', !r.evidence!.review.ok && 'missing')}>
        <Icon name={r.evidence!.review.ok ? 'circle-check' : 'triangle-alert'} size={14} />
        <span>{r.evidence!.review.text}</span>
      </div>
      <div class="ev">
        <Icon name="git-commit-horizontal" size={14} class="muted" />
        <span class="mono">{r.source}</span>
        <Icon name="arrow-right" size={12} class="muted" />
        <span class="mono">{r.target}</span>
        <span class="muted">{tx('ui.request_block.commits_files', { commits: r.evidence!.commits, files: r.evidence!.files })}</span>
      </div>
    </div>}
    {open && r.kind === 'question' && <div class="req-actions">
      {rec && <button disabled={liveMode.on && chatLive.requestBusy(r)} type="button" class={fill(true)} onClick={() => act.answerRequest(r.id, rec.id)}>
        <Icon name="check" size={14} />
        {r.projectApproval ? tx('ui.request_block.accept') : tx('ui.request_block.accept_recommendation')}
      </button>}
      {opts.filter((o) => o !== rec).map((o) => <button disabled={liveMode.on && chatLive.requestBusy(r)} key={o.id} type="button" class="btn" onClick={() => act.answerRequest(r.id, o.id)}>
        {o.label}
      </button>)}
      {r.projectApproval && text.trim() && text.trim() !== 'Accepted' && <p role="status">{tx('ui.request_block.this_answer_does_not_approve_use')}</p>}
      <form aria-busy={liveMode.on && chatLive.requestBusy(r)} class="row grow" style="flex:1 1 200px" onSubmit={(e) => { e.preventDefault(); if (text.trim()) act.answerRequest(r.id, null, text.trim()); }}>
        <input class="input" placeholder={tx('ui.request_block.another_answer')} aria-label={tx('ui.request_block.another_answer')} value={text} onInput={(e) => setText((e.target as HTMLInputElement).value)} />
        {text.trim() && <button disabled={liveMode.on && chatLive.requestBusy(r)} class="btn" type="submit">{tx('ui.request_block.send')}</button>}
      </form>
      {thread}
    </div>}
    {open && r.kind === 'approval' && <div class="req-actions">
      {opts.map((o) => <button disabled={liveMode.on && chatLive.requestBusy(r)} key={o.id} type="button" class={cx(fill(o.primary && !r.blind), o.id === 'deny' && 'ghost')} onClick={() => act.answerRequest(r.id, o.id)}>
        {o.label}
      </button>)}
      {thread}
    </div>}
    {open && r.kind === 'merge' && <div class="req-actions">
      <button type="button" class={fill(true)} onClick={() => act.openDialog({ type: 'merge-review', requestId: r.id })}>
        {tx('ui.request_block.review_and_merge')}
      </button>
      <button disabled={liveMode.on && chatLive.requestBusy(r)} type="button" class="btn" onClick={() => act.answerRequest(r.id, 'decline')}>
        {tx('ui.request_block.send_back')}
      </button>
      {thread}
    </div>}
    {open && r.kind === 'failed' && <div class="req-actions">
      {liveMode.on || fixed
        ? <button disabled={liveMode.on && chatLive.requestBusy(r)} type="button" class={fill(true)} onClick={() => act.answerRequest(r.id, 'resume')}>
          <Icon name="play" size={13} />
          {tx('ui.request_block.resume')}
        </button>
        : <button type="button" class={fill(true)} onClick={() => act.openDialog({ type: 'signin', subscription: a.failure?.subscription || a.subscription, then: r.id })}>
          {tx('ui.request_block.sign_in_on_name', { name: machineOf(s, a.failure?.machine || p.machine).name })}
        </button>}
      {thread}
    </div>}
    {!open && r.projectApproval && <p role="status">{approvalOutcome}</p>}
    {!open && variant === 'detail' && <div class="answer"><Icon name="check" size={14} /><span>{tx('ui.request_block.answer_at_clock', { answer: r.answer, clock: clock(r.answeredAt!) })}</span></div>}
  </section>;
}

// ---- threads ------------------------------------------------------------------
function ToolDetail({ detail }: { detail: ToolDetailRecord }) {
  const [expanded, setExpanded] = useState(false);
  const text = detail.text || '';
  const lines = text.split('\n').filter((line) => detail.kind !== 'diff' || line !== '\\ No newline at end of file');
  const cut = lines.length > 24 || text.length > 2400;
  const shown = expanded ? lines.join('\n') : lines.slice(0, 24).join('\n').slice(0, 2400);
  let inHunk = false, before: number | null = null, after: number | null = null;
  const shownLines = shown.split('\n').map((line) => {
    const header = /^@@ -\d+(?:,(\d+))? \+\d+(?:,(\d+))? @@/.exec(line);
    if (header) { before = Number(header[1] ?? 1); after = Number(header[2] ?? 1); inHunk = true; }
    else if (/^@@(?:\s|$)/.test(line)) { before = after = null; inHunk = true; }
    else if (line.startsWith('diff --git ')) inHunk = false;
    const mark = inHunk && !line.startsWith('@@') ? line.startsWith('+') ? 'add' : line.startsWith('-') ? 'del' : '' : '';
    if (inHunk && before !== null && after !== null && !line.startsWith('@@')) {
      if (line.startsWith('-') || line.startsWith(' ')) before--;
      if (line.startsWith('+') || line.startsWith(' ')) after--;
      if (before <= 0 && after <= 0) inHunk = false;
    }
    return { text: line, mark };
  });
  return <section class="tool-box">
    <h5>{detail.label}</h5>
    {detail.note && <p class="muted">{detail.note}</p>}
    <div class={detail.kind === 'diff' ? 'tool-diff' : ''}>
      <CodeBox text={shown} copyText={text} label={detail.label.toLowerCase()} copyLabel={detail.copyLabel || (detail.kind === 'diff' ? 'diff' : detail.label.toLowerCase())}>
        {detail.kind === 'diff' ? shownLines.map((line, i) => <span class={cx('diff-line', line.mark)}>{line.text}{i < shownLines.length - 1 ? '\n' : ''}</span>) : shown}
      </CodeBox>
    </div>
    {cut && <button type="button" class="btn sm ghost" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
      {expanded ? tx('ui.tool_detail.show_less') : tx('ui.tool_detail.show_more')}
    </button>}
  </section>;
}
/** What one tool call opens to: its command and its details. The thread shows the call's title and status. */
export function ToolBody({ raw, details = [] }: { raw?: string | undefined; details?: ToolDetailRecord[] | undefined }) {
  return <>
    {raw && <div class="tool-line"><span class="grow mono">{raw}</span></div>}
    {details.map((detail, i) => <ToolDetail key={i} detail={detail} />)}
  </>;
}
export function LargeItem({ item }: { item: ThreadItem }) {
  const [state, setState] = useState('closed');
  if (liveMode.on) return <div class="tools">
    <span>{item.title} ({item.size})</span>
    <button type="button" class="btn sm" disabled={chatLive.busy('large:' + item.sequence)} onClick={() => chatLive.loadLarge(item)}>
      {tx('ui.large_item.load')}
    </button>
  </div>;
  const sample = ['round 2 · statement 11 · keyboard order at 390px', '  finding F-21 minor: focus leaves the drawer on Tab', '  finding F-22 major: Escape does not return focus to the menu button', 'round 2 · statement 12 · visible focus ring', '  no findings', 'round 2 · statement 13 · bottom key row', '  finding F-23 minor: Ctrl stays latched after Escape', 'round 2 · statement 14 · drawer order', '  finding F-24 minor: service pages come before agents', 'score: 6 points (1 major, 3 minor)', 'stuck statements: none', 'next: round 3 only if a major stays open'];
  return <div class="tools" style="grid-column:2">
    <div class="tool-line" style="border-top:0;min-height:var(--row)">
      <Icon name="file-text" size={14} class="muted" />
      <span class="grow"><b style="font-weight:var(--weight-medium)">{item.title}</b> <span class="muted">({item.size})</span></span>
      {state === 'closed' && <button type="button" class="btn sm" onClick={() => { setState('loading'); setTimeout(() => setState('open'), 600); }}>{tx('ui.large_item.load')}</button>}
      {state === 'loading' && <span class="muted">{tx('ui.large_item.loading')}</span>}
      {state === 'open' && <>
        <button type="button" class="btn sm ghost" onClick={() => { writeClipboard(sample.join('\n')).catch(() => {}); act.toast(tx('ui.request_actions.copied')); }}>
          <Icon name="copy" size={13} />
          {tx('ui.large_item.copy')}
        </button>
        <button type="button" class="btn sm ghost" onClick={() => act.openDialog({ type: 'large-item', title: item.title, lines: sample, total: item.lines })}>
          {tx('ui.large_item.open_in_full')}
        </button>
      </>}
    </div>
    {state === 'open' && <pre class="code" style="border-radius:0;max-height:240px">{sample.join('\n')}{tx('ui.large_item.more_lines', { count: (item.lines as number) - 12 })}</pre>}
  </div>;
}
registerDialog('large-item', ({ d }) => <Dialog title={d.title} size="wide" onClose={act.closeDialog} foot={<button type="button" class="btn" onClick={act.closeDialog}>{tx('ui.large_item.close')}</button>}>
  <pre class="code" style="max-height:60vh">{d.lines.join('\n')}{tx('ui.large_item.more_lines', { count: d.total - d.lines.length })}</pre>
</Dialog>);

// Only the project lead takes messages. Another agent's thread is read-only, and gains a
// reply box only while that agent has an open question for the owner.
export function canMessage(s: State, a: Agent): boolean {
  return liveMode.on || a.role === 'project-lead' || a.role === 'repository-agent' || a.role === 'team-lead' || openRequests(s, { agent: a.id }).some((r) => r.kind === 'question');
}
export interface ReadOnlyBarProps { s: State; agent: Agent; center?: boolean | undefined; onLead?: (() => void) | undefined }
export function ReadOnlyBar({ s, agent, center, onLead }: ReadOnlyBarProps) {
  const st = agentStatus(s, agent); const p = projectOf(s, agent.project);
  return <div class={cx('composer-wrap', center && 'center')}>
    <div class="readonly-bar">
      <Icon name="eye" size={15} class="muted" />
      <span class="grow truncate"><b>{tx('ui.read_only_bar.read_only')}</b><span class="muted"> · {agent.activity || st.word}</span></span>
      {onLead ? <button type="button" class="btn sm" onClick={onLead}><Icon name="crown" size={13} />{tx('ui.read_only_bar.project_lead')}</button>
      : <a class="btn sm" href={href(`/p/${p.id}/conversation`)}><Icon name="crown" size={13} />{tx('ui.read_only_bar.project_lead')}</a>}
    </div>
  </div>;
}

// ---- composer -----------------------------------------------------------------
/** A task or a file the owner can attach to a message. The live website adds the engine's reference. */
export type ContextItem = { k: string; label: string; icon: string; reference?: { _tag: string; [more: string]: unknown } };
type ContextChoice = string | ContextItem;
const isLeadRole = (a: Agent) => a.role === 'project-lead' || a.role === 'team-lead';
// A statement of the end result as a reference of a message. Its key is the statement's number.
const statementItem = (x: { number: number; text: string }): ContextItem => ({
  k: String(x.number), icon: 'hash',
  label: x.text ? tx('board.composer.statement_text', { number: x.number, text: x.text }) : tx('board.composer.statement', { number: x.number }),
  reference: { _tag: 'statement', number: x.number },
});
function ContextPicker({ s, agent, withFiles, onAdd, onClose }: { s: State; agent: Agent; withFiles: boolean; onAdd: (x: ContextChoice) => void; onClose: () => void }) {
  // A message to an agent of the server names tasks of the agent's project, and a message to a lead also
  // statements of the project's end result.
  const fromServer = !!s.server.agentMode;
  const withStatements = fromServer && isLeadRole(agent);
  const [q, setQ] = useState('');
  const [found, setFound] = useState<ContextItem[]>([]);
  const [fileSearch, setFileSearch] = useState<{ query: string; paths: string[]; error?: string }>();
  const query = q.trim();
  useEffect(() => {
    if (!withFiles || !query || new TextEncoder().encode(query).length > 256) return;
    const scope = captureSession();
    if (!scope) return;
    const controller = new AbortController();
    const signal = AbortSignal.any([scope.signal, controller.signal]);
    const timer = setTimeout(() => {
      void scope.clients.files.searchFiles({ checkout: { place: { case: 'agentId', value: agent.id } }, query, limit: 8 }, { signal })
        .then(({ paths }) => { if (!signal.aborted) setFileSearch({ query, paths }); }, (error) => {
          if (signal.aborted) return;
          expireSession(scope, error);
          setFileSearch({ query, paths: [], error: filesFailure(error) });
        });
    }, 180);
    return () => { clearTimeout(timer); controller.abort(); };
  }, [withFiles, agent.id, query]);

  useEffect(() => {
    if (!liveMode.on) return;
    let active = true;
    chatLive.searchContext(agent, q).then((items: ContextItem[]) => { if (active) setFound(items); }).catch((e) => { if (active) { setFound([]); act.toast(e, 'error'); } });
    return () => { active = false; };
  }, [agent.id, q]);
  const tasks: ContextItem[] = s.tasks.filter((t) => t.project === agent.project).map((t) => ({ k: t.label, label: `${t.label} ${t.title}`, icon: 'list-checks' }));
  const files: ContextItem[] = [...new Set(s.tasks.filter((t) => t.project === agent.project).flatMap((t) => t.files))].map((f) => ({ k: f, label: f, icon: 'file-code' }));
  const match = (x: ContextItem) => x.label.toLowerCase().includes(q.toLowerCase());
  const serverTasks: ContextItem[] = fromServer ? s.tasks.filter((t) => t.project === agent.project && t.state !== 'dropped')
    .map((t) => ({ k: t.id, label: `${t.label} ${t.title}`, icon: 'list-checks', reference: { _tag: 'task', id: t.id } })) : [];
  const serverStatements: ContextItem[] = withStatements ? (work.projectStage(agent.project)?.endResult?.statements ?? [])
    .filter((x) => !x.removed).map(statementItem) : [];
  const S = serverStatements.filter(match).slice(0, 8);
  const T = fromServer ? serverTasks.filter(match).slice(0, 8) : liveMode.on ? found.filter((x) => x.reference!._tag === 'task') : tasks.filter(match).slice(0, 6);
  const result = withFiles && query && fileSearch?.query === query ? fileSearch : undefined;
  const F: ContextItem[] = fromServer ? (result?.paths ?? []).map((path) => ({
    k: path, label: path, icon: 'file-code', reference: { _tag: 'file', checkoutAgentId: agent.id, path },
  })) : liveMode.on ? found.filter((x) => x.reference!._tag === 'file') : files.filter(match).slice(0, 6);
  const searching = withFiles && !!query && new TextEncoder().encode(query).length <= 256 && !result;
  useKey((e) => { if (e.key === 'Escape') { e.stopPropagation(); onClose(); } }, []);
  const search = withFiles && withStatements ? tx('board.composer.search_tasks_statements_and_files')
    : withStatements ? tx('board.composer.search_tasks_and_statements')
      : fromServer && !withFiles ? tx('board.composer.search_tasks') : tx('ui.context_picker.search_tasks_and_files');
  const row = (x: ContextItem) => <button type="button" key={x.k} class="menu-item" onClick={() => onAdd(liveMode.on || fromServer ? x : x.k)}>
    <Icon name={x.icon} size={14} />
    {x.icon === 'list-checks' ? <WorkLabel title={x.label} /> : <span class="truncate">{x.label}</span>}
  </button>;
  return <div class="menu" style="position:absolute;left:8px;bottom:calc(100% + 4px);width:min(380px,calc(100% - 16px))">
    <div class="search" style="padding:2px">
      <Icon name="search" size={14} />
      <input class="input" autofocus placeholder={search} aria-label={search} value={q} onInput={(e) => setQ((e.target as HTMLInputElement).value)} />
    </div>
    {S.length > 0 && <><div class="menu-label">{tx('board.composer.statements')}</div>{S.map(row)}</>}
    {T.length > 0 && <><div class="menu-label">{tx('ui.context_picker.tasks')}</div>{T.map(row)}</>}
    {F.length > 0 && <><div class="menu-label">{tx('ui.context_picker.files')}</div>{F.map(row)}</>}
    {searching && <div class="menu-label" role="status">{tx('ui.context_picker.searching_files')}</div>}
    {result?.error && <div class="menu-label" role="status">{result.error}</div>}
    {!searching && !result?.error && !S.length && !T.length && !F.length && <div class="menu-label">{tx('ui.context_picker.nothing_matches_q', { q })}</div>}
  </div>;
}
// Files and images go with a message. They come from the paperclip button, a drop on the
// message box, or a paste. A large photo is resized on this device before it is sent: the
// long edge becomes at most 2,048 pixels and the photo is saved as a JPEG. Redrawing it also
// drops the camera details, such as where the photo was taken. "Send original" keeps the
// file as it was. A photo the browser cannot read, such as a raw camera file, goes as a file.
const FILE_LIMIT = 100 * 1024 * 1024;
const EDGE = 2048; const SHRINK_OVER = 2 * 1024 * 1024;
const HEIC = /image\/hei[cf]|\.hei[cf]$/i;
export const fileSize = (n: number): string => n < 1024 ? tx('ui.file_size.bytes', { size: n }) : n < 1024 * 1024 ? tx('ui.file_size.kilobytes', { size: Math.round(n / 1024) }) : tx('ui.file_size.megabytes', { size: (n / 1024 / 1024).toFixed(1) });
async function shrink(file: File): Promise<Blob | null> {
  const bmp = await createImageBitmap(file);
  const k = Math.min(1, EDGE / Math.max(bmp.width, bmp.height));
  if (k === 1 && file.size <= SHRINK_OVER) { bmp.close(); return null; }
  const w = Math.round(bmp.width * k), h = Math.round(bmp.height * k);
  const c = document.createElement('canvas'); c.width = w; c.height = h; const g = c.getContext('2d')!;
  g.fillStyle = '#fff'; g.fillRect(0, 0, w, h); g.drawImage(bmp, 0, 0, w, h); bmp.close();
  const blob = await new Promise<Blob | null>((r) => c.toBlob(r, 'image/jpeg', 0.85));
  return blob && blob.size < file.size ? blob : null;
}
// What a staged attachment sends: the resized copy, unless the owner chose the original.
const sentForm = (f: Attachment): Attachment => (f.small && !f.useOriginal ? { ...f, size: f.small.size, url: f.small.url, name: f.small.name, from: f.size } : f);
/** A sent file on the server. A picture carries `read`, which reads it when its row comes into view. Stage 2, part 8. */
export interface SentAttachment extends Attachment { read?: (() => Promise<string>) | undefined }
// A sent picture. On the server it is read when it comes into view, and its link opens the picture's blob in a new tab.
function SentPicture({ f }: { f: SentAttachment }) {
  const [read, setRead] = useState<{ id: Id | undefined; url: string } | null>(null);
  const url = f.url ?? (read && read.id === f.id ? read.url : null);
  const box = useRef<HTMLAnchorElement>(null);
  const loader = useRef(f.read);
  loader.current = f.read;
  const canRead = !!f.read;
  useLayoutEffect(() => {
    const el = box.current;
    if (url || !canRead || !el) return;
    let mounted = true;
    let reading = false;
    let failures = 0;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const seen = new IntersectionObserver((entries) => {
      if (!entries.some((e) => e.isIntersecting) || reading || !mounted) return;
      const load = loader.current;
      if (!load) return;
      reading = true;
      void load().then((u) => {
        if (!mounted) return;
        seen.disconnect();
        setRead({ id: f.id, url: u });
      }, () => {
        if (!mounted) return;
        failures += 1;
        // After five timed retries the picture stays observed, so only its next visit reads it again.
        if (failures > 5) { reading = false; return; }
        // Observing again checks visibility even if the picture has stayed in view.
        // The waits are 1, 2, 4, 8 and 16 seconds.
        seen.unobserve(el);
        retry = setTimeout(() => {
          reading = false;
          seen.observe(el);
        }, 500 * 2 ** failures);
      });
    });
    seen.observe(el);
    return () => { mounted = false; clearTimeout(retry); seen.disconnect(); };
  }, [f.id, url, canRead]);
  return <a ref={box} class="att-pic" href={url ?? undefined} target="_blank" rel="noopener" title={f.name} style={url ? undefined : 'width:64px;height:64px'}>
    {url && <img src={url} alt={f.name} />}
  </a>;
}
export interface AttachmentsProps { files: SentAttachment[] | null | undefined; onRemove?: (id: Id) => void; onOriginal?: (id: Id) => void; sent?: boolean }
export function Attachments({ files, onRemove, onOriginal, sent }: AttachmentsProps) {
  if (!files?.length) return null;
  const x = (f: Attachment) => onRemove && <button type="button" class="att-x" aria-label={tx('ui.attachments.remove_name', { name: f.name })} onClick={() => onRemove(f.id!)}><Icon name="x" size={11} /></button>;
  if (sent) {
    const pics = files.filter((f) => f.image); const docs = files.filter((f) => !f.image);
    return <div class="att sent">
      {pics.length > 0 && <div class="att-pics">
        {pics.map((f) => <figure class="att-shot" key={f.id}>
        <SentPicture f={f} />
        <figcaption>{fileSize(f.size)}{f.from ? tx('ui.attachments.resized_from_file_size', { file_size: fileSize(f.from) }) : ''}</figcaption>
      </figure>)}
      </div>}
      {docs.map((f) => <span class="att-file" key={f.id}>
        <Icon name="file" size={14} class="faint" />
        <span class="truncate">{f.name}</span>
        <span class="faint">{fileSize(f.size)}{f.note ? ' · ' + f.note : ''}</span>
      </span>)}
    </div>;
  }
  return <div class="att">
    {files.map((f) => {
    if (!f.image) return <span class="att-img" key={f.id}>
      <span class="att-thumb file"><Icon name="file" size={16} /></span>
      <span class="att-txt">
        <span class="truncate">{f.name}</span>
        <span class="muted">{fileSize(f.size)}{f.note ? ' · ' + f.note : ''}</span>
      </span>
      {x(f)}
    </span>;
    const v = sentForm(f);
    const line = f.working ? tx('ui.attachments.resizing') : f.small ? (f.useOriginal ? tx('ui.attachments.original_file_size', { file_size: fileSize(f.size) }) : tx('ui.attachments.resized_from_file_size_to_file', { file_size: fileSize(f.size), file_size_2: fileSize(f.small.size) })) : fileSize(f.size);
    return <span class="att-img" key={f.id}>
      <span class="att-thumb">{v.url && <img src={v.url} alt="" />}</span>
      <span class="att-txt"><span class="truncate">{v.name}</span><span class="muted">{line}</span></span>
      {f.small && <button type="button" class="link att-orig" onClick={() => onOriginal!(f.id!)}>
        {f.useOriginal ? tx('ui.attachments.send_resized') : tx('ui.attachments.send_original')}
      </button>}
      {x(f)}
    </span>; })}
  </div>;
}
// `bare` leaves out the status line above the box. The send button then stops a working agent.
// `voice` is the voice button of a lead's message box. It sits just before the send buttons.
export interface ComposerProps { s: State; agentId: Id; center?: boolean | undefined; bare?: boolean; leadActions?: LeadActions; voice?: ComponentChildren }
export function Composer({ s, agentId, center, bare = false, leadActions, voice }: ComposerProps) {
  const a = agentOf(s, agentId); const key = 'thread:' + agentId;
  const [, bump] = useState(0); const [picking, setPicking] = useState(false); const [ctx, setCtx] = useState<ContextChoice[]>([]);
  const [files, setFiles] = useState<Attachment[]>([]); const [over, setOver] = useState(false); const fileIn = useRef<HTMLInputElement>(null);
  const ta = useRef<HTMLTextAreaElement>(null);
  // On the server, files are uploaded when the owner sends (stage 2, part 8). `smalls` holds the resized copies, and
  // `uploaded` the attachments already uploaded for a staged file and its form, so a second Send uploads only the rest.
  const globalChat = a.role === 'chat' && !a.project;
  const attach = !!leadActions && !globalChat && attachmentsOffered(); const canAttach = !leadActions || attach;
  const smalls = useRef(new Map<Id, Blob>()); const uploaded = useRef(new Map<string, string>()); const [uploading, setUploading] = useState(false);
  const draft = leadActions?.draft ?? (s.drafts[key] || '');
  const unavailable = () => act.toast(act.NOT_CONNECTED, 'error');
  const st = agentStatus(s, a); const pending = !!s.pending[agentId];
  const fit = () => { const el = ta.current; if (!el) return; el.style.height = 'auto'; el.style.height = Math.min(220, el.scrollHeight) + 'px'; };
  useLayoutEffect(fit, [draft, agentId]);
  useEffect(() => { setCtx([]); setPicking(false); setFiles([]); smalls.current.clear(); uploaded.current.clear(); }, [agentId]);
  // On the server, a message names tasks of the agent's project. The project's tasks load while the owner picks them.
  const taskRefs = !!leadActions && !!s.server.agentMode && !globalChat;
  const fileRefs = taskRefs && filesOffered() && !!placeOf(a).worktreePath;
  work.useBoard(s, taskRefs && (picking || ctx.length > 0) && s.projects.some((p) => p.id === a.project) ? { projectId: a.project } : null);
  // A message to a lead also names statements of the end result. A statement that the owner asked about from the end result arrives as a chip.
  const statementRefs = taskRefs && isLeadRole(a);
  const asked = statementRefs ? work.askedStatementsOf(agentId) : [];
  work.useStage(s, statementRefs && (picking || ctx.length > 0 || asked.length > 0) ? a.project : null);
  useEffect(() => {
    if (!asked.length) return;
    const shown = work.projectStage(a.project)?.endResult?.statements ?? [];
    const items = work.takeAskedStatements(agentId).map((n) => statementItem(shown.find((x) => x.number === n) ?? { number: n, text: '' }));
    setCtx((cur) => [...cur, ...items.filter((x) => !cur.some((c) => typeof c !== 'string' && c.reference?._tag === 'statement' && c.k === x.k))]);
  }, [agentId, asked.join(',')]);
  const messageReferences = (): MessageReference[] => ctx.flatMap((choice): MessageReference[] => {
    if (typeof choice === 'string') return [];
    const ref = choice.reference;
    switch (ref?._tag) {
      case 'task': return [{ target: { case: 'taskId', value: String(ref.id) } }];
      case 'statement': return [{ target: { case: 'statementNumber', value: Number(ref.number) } }];
      case 'file': return [{ target: { case: 'file', value: { checkoutAgentId: String(ref.checkoutAgentId), path: String(ref.path) } } }];
      default: return [];
    }
  });
  const patch = (id: Id, ch: Partial<Attachment>) => setFiles((cur) => cur.map((x) => (x.id === id ? { ...x, ...ch } : x)));
  const addFiles = (list: FileList | File[]) => {
    if (leadActions && !attach) { unavailable(); return; }
    if (!leadActions && liveMode.on) { refuse(); return; }
    let ok = [...list].filter((f) => { if (f.size <= FILE_LIMIT) return true; act.toast(tx('ui.attachment.too_large', { name: f.name }), 'error'); return false; });
    if (leadActions && files.length + ok.length > MESSAGE_FILES) {
      act.toast(tx('ui.composer.the_message_holds_too_many_files'), 'error');
      ok = ok.slice(0, Math.max(0, MESSAGE_FILES - files.length));
    }
    const items = ok.map((f) => { const pic = f.type.startsWith('image/') && !/gif|svg/.test(f.type);
      return { id: uid('f'), file: f, name: f.name || 'Pasted image.png', size: f.size, image: pic, working: pic, url: null as string | null }; });
    setFiles((cur) => [...cur, ...items]);
    for (const it of items.filter((x) => x.image)) {
      shrink(it.file).then((blob) => { if (blob) smalls.current.set(it.id, blob); patch(it.id, { working: false, url: URL.createObjectURL(it.file),
        small: blob && { size: blob.size, url: URL.createObjectURL(blob), name: it.name.replace(/\.[^.]+$/, '') + '.jpg' } }); })
        .catch(() => patch(it.id, { working: false, image: false, note: HEIC.test(it.file.type + ' ' + it.name) ? tx('ui.composer.converted_by_the_service') : tx('ui.composer.sent_as_a_file') }));
    }
    ta.current?.focus();
  };
  const dropOn = { onDragOver: (e: DragEvent) => { if ([...(e.dataTransfer?.types || [])].includes('Files')) { e.preventDefault(); if (canAttach) setOver(true); } },
    onDragLeave: (e: DragEvent) => { if (!(e.currentTarget as Element).contains(e.relatedTarget as Node)) setOver(false); },
    onDrop: (e: DragEvent) => { e.preventDefault(); setOver(false); if (e.dataTransfer?.files?.length) addFiles(e.dataTransfer.files); } };
  const onPaste = (e: ClipboardEvent) => { const fl = e.clipboardData?.files; if (fl?.length) { if (!e.clipboardData!.getData('text/plain')) e.preventDefault(); addFiles(fl); } };
  const live = s.conn.status === 'live';
  const ready = (draft.trim() || files.length) && !chatLive.busy('agent:' + agentId) && live && !files.some((f) => f.working);
  // The form of a staged file that the owner chose: the resized copy, unless the owner chose the original.
  const uploadOf = (f: Attachment): { key: string; upload: AttachmentUpload } => {
    const small = f.small && !f.useOriginal ? smalls.current.get(f.id!) : undefined;
    return small
      ? { key: f.id + ':small', upload: { blob: small, name: f.small!.name, declaredType: 'image/jpeg', resizedFrom: f.size } }
      : { key: f.id + ':original', upload: { blob: f.file!, name: f.name, declaredType: f.file?.type ?? '' } };
  };
  const filesReady = (sendNow = false) => !!leadActions && files.length > 0 && !uploading && !files.some((f) => f.working) &&
    (leadActions.canSendFiles || (sendNow ? leadActions.canSubmitSendNow : leadActions.canSubmitDraft));
  const sendFiles = async (actions: LeadActions, sendNow: boolean) => {
    const scope = captureSession();
    if (!filesReady(sendNow) || !scope) return;
    const chosen = files.map(uploadOf);
    const done = chosen.map((c) => uploaded.current.get(c.key));
    setUploading(true);
    let ids: string[] | undefined;
    try { ids = await uploadAttachments(scope, agentId, chosen.map((c) => c.upload), done); } finally { setUploading(false); }
    chosen.forEach((c, i) => { if (done[i]) uploaded.current.set(c.key, done[i]!); });
    if (!ids) return;
    if (await actions.send(ids, messageReferences(), sendNow)) { setFiles([]); setCtx([]); setPicking(false); smalls.current.clear(); uploaded.current.clear(); }
  };
  const send = async (sendNow = false) => {
    if (account) return;
    if (leadActions && files.length) { await sendFiles(leadActions, sendNow); return; }
    if (leadActions) {
      if (!(sendNow ? leadActions.canSubmitSendNow : canSubmitDraft)) return;
      if (await leadActions.send([], messageReferences(), sendNow)) { setCtx([]); setPicking(false); }
      return;
    }
    if (!ready) return;
    if (sendNow && !liveMode.on) act.stopReply(agentId);
    const sent = await act.sendMessage(agentId, draft, ctx, files.map(sentForm).map(({ file, small, working, useOriginal, ...f }) => f));
    if (liveMode.on && !sent) return; setCtx([]); setFiles([]); bump((n) => n + 1);
  };
  const onInput = (e: Event) => {
    const v = (e.target as HTMLTextAreaElement).value;
    if (leadActions) { leadActions.setDraft(v); return; }
    act.setDraft(key, v); bump((n) => n + 1);
    const pos = (e.target as HTMLTextAreaElement).selectionStart; if (v[pos - 1] === '@' && (pos === 1 || /\s/.test(v[pos - 2]))) setPicking(true);
  };
  const onKey = (e: KeyboardEvent) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); } };
  const contextKey = (choice: ContextChoice) => typeof choice === 'string' ? choice : (choice.reference?._tag ?? '') + ':' + choice.k;
  const addCtx = (k: ContextChoice) => { setCtx((c) => (c.some((x) => contextKey(x) === contextKey(k)) ? c : [...c, k])); setPicking(false); if (!leadActions) act.setDraft(key, draft.replace(/@$/, '')); bump((n) => n + 1); ta.current?.focus(); };
  const pickLabel = fileRefs ? tx('ui.composer.add_a_task_or_a_file') : statementRefs ? tx('board.composer.add_a_task_or_a_statement') : taskRefs ? tx('board.composer.add_a_task') : tx('ui.composer.add_a_task_or_a_file');
  const h = HARNESSES[a.harness]!;
  const subs = s.subscriptions.filter((x) => x.harness === a.harness);
  const busyLine = liveMode.on && a.configuration?.status === 'pending' ? tx('ui.composer.model_and_effort_apply_from_the') : liveMode.on && ['refused', 'unsupported', 'unavailable'].includes(a.configuration?.status as string) ? tx('ui.agent_configuration.status_with_reason', { status: a.configuration!.status, reason: a.configuration!.reason || '' }) : pending ? tx('ui.composer.working_on_your_message') : (a.state === 'working' || a.state === 'waiting') && a.activity ? a.activity : null;
  const canStop = a.state === 'working' || a.state === 'waiting';
  const cancelTurn = leadActions?.cancelTurn;
  const canSubmitDraft = leadActions?.canSubmitDraft ?? leadActions?.canSend;
  const showSendNow = leadActions ? leadActions.showSendNow : !liveMode.on && (canStop || pending);
  const canSendNow = leadActions
    ? (files.length ? filesReady(true) : leadActions.canSubmitSendNow)
    : !!ready;
  const bareStop = bare && a.state === 'working' && !ready;
  const machineId = leadActions ? placeOf(a).clientId || a.failure?.machine || projectOf(s, a.project)?.machine : undefined;
  const machineName = machineId ? machineOf(s, machineId)?.name : undefined;
  // On the server, the menus list the models and efforts of the agent's machine. A change waits for the next turn,
  // and until the machine confirms it the menus show the requested choice with the mock's note as their tip.
  const choiceScope = leadActions ? captureSession() : null;
  const signIns = useSignIns(SIGN_IN_HARNESSES.includes(a.harness) ? choiceScope : null);
  // SetAgentChoices requires a model. When the new account lacks the
  // current model, wait for the owner to pick one before changing either.
  const [nextAccount, setNextAccount] = useState<string>();
  useEffect(() => setNextAccount(undefined), [agentId, leadActions?.signInId]);
  const account = signIns.rows.find((x) => x.id === nextAccount && x.enabled && x.harness === a.harness &&
    machineId && usableOn(x, machineId));
  const menus = choiceScope ? agentChoiceMenus(choiceScope, agentId, account?.id) : leadActions?.choices;
  const choiceTip = menus?.pending ? tx('ui.composer.model_and_effort_apply_from_the') : undefined;
  const signInMenu = leadActions && choiceScope && menus && machineId && signInsOffered() && SIGN_IN_HARNESSES.includes(a.harness) && (() => {
    const current = account ?? signIns.rows.find((x) => x.id === leadActions.signInId);
    const why = (x: (typeof signIns.rows)[number]) => {
      if (!x.enabled) return tx('service.sub_state.turned_off');
      switch (registryIssue(x, machineId)) {
        case 'auth': return tx('signins.state.auth_required');
        case 'preparing': return tx('signins.state.preparing_profile');
        case 'profile': return tx('signins.state.missing_chat_profile');
        case 'check': return tx('signins.state.check_failed');
      }
      const state = stateOn(x, machineId);
      return state === SignInMachineState.SIGNED_OUT ? tx('harnesses.state.signed_out')
        : state === SignInMachineState.NO_SESSION ? tx('signins.state.no_session') : null;
    };
    return <Menu class="pick" side="top" label={tx('ui.composer.subscription')} disabled={menus.readOnly || leadActions.choicesBusy || !signIns.ready}
      trigger={<><span class="truncate">{!signIns.ready ? '—' : current?.name ?? tx('signins.no_account')}</span><Icon name="chevron-down" size={12} /></>}
      items={[{ heading: tx('ui.composer.subscription') }, ...ofHarness(signIns.rows, a.harness).map((x) => ({
        label: `${h.name} · ${x.name}`, sub: machineName, checked: x.id === current?.id, why: why(x),
        disabled: x.id !== leadActions.signInId && (!x.enabled || !usableOn(x, machineId) || !agentChoiceMenus(choiceScope, agentId, x.id)?.models.length),
        onSelect: () => {
          setNextAccount(undefined);
          if (x.id === leadActions.signInId) return;
          const target = agentChoiceMenus(choiceScope, agentId, x.id);
          if (target?.readOnly || !target?.models.length) return;
          if (target.model) leadActions.setChoices(target.model.id, target.effort?.id, x.id);
          else setNextAccount(x.id);
        },
      }))]} />;
  })();
  const choiceMenus = leadActions && menus && <>
    {signInMenu}
    {account && <button type="button" class="pick" onClick={() => setNextAccount(undefined)}>{tx('service.add_subscription.cancel')}</button>}
    <Menu class={cx('pick', menus.pending && 'muted')} side="top" label={tx('ui.composer.model')} tip={choiceTip} disabled={menus.readOnly || leadActions.choicesBusy || !menus.models.length}
      trigger={<><span class="truncate">{menus.model?.label ?? (account ? tx('ui.composer.model') : '—')}</span><Icon name="chevron-down" size={12} /></>}
      items={[{ heading: tx('ui.composer.model_from_the_next_turn') }, ...menus.models.map((m) => ({ label: m.label, checked: m.id === menus.model?.id,
        onSelect: () => {
          if (m.id === menus.model?.id && !account) return;
          leadActions.setChoices(m.id, m.efforts.some((e) => e.id === menus.effort?.id) ? menus.effort?.id : undefined, account?.id);
          setNextAccount(undefined);
        } }))]} />
    {menus.efforts.length > 0 && <Menu class={cx('pick', menus.pending && 'muted')} side="top" label={tx('ui.composer.effort')} tip={choiceTip} disabled={menus.readOnly || leadActions.choicesBusy || !menus.model || !!account}
      trigger={<><span>{menus.effort?.label ?? '—'}</span><Icon name="chevron-down" size={12} /></>}
      items={[{ heading: tx('ui.composer.effort_from_the_next_turn') }, ...menus.efforts.map((e) => ({ label: e.label, checked: e.id === menus.effort?.id,
        onSelect: () => { if (menus.model && e.id !== menus.effort?.id) leadActions.setChoices(menus.model.id, e.id); } }))]} />}
  </>;

  // A stopped or failed real lead keeps its message box: Resume sends the box's text, or no message when it is blank.
  if (leadActions && (a.state === 'failed' || a.state === 'stopped')) {
    const failed = a.state === 'failed';
    const refusedSignIn = leadActions.refusedSignIn;
    const resumeSentence = leadActions.resumeOpensNewSession ? tx('ui.composer.resume_opens_a_new_session')
      : leadActions.resumeContinuesSession ? tx('ui.composer.resume_continues_from_its_last_turn') : '';
    // Each sentence keeps its own element, so the reason can be read and found by itself.
    const why = [leadActions.repairCheckout ? tx('ui.composer.check_registration') : a.failure?.reason, resumeSentence].filter(Boolean)
      .flatMap((sentence, index) => index ? [' ', <span key={index}>{sentence}</span>] : [<span key={index}>{sentence}</span>]);
    const onResumeKey = (e: KeyboardEvent) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); if (!account) leadActions.resume(); } };
    return <div class={cx('composer-wrap', center && 'center')}>
      <div class="composer-state">
        <Icon name={failed ? 'circle-alert' : 'circle-stop'} class={failed ? 'error-text' : 'muted'} />
        <div class="txt">
          <b>{failed ? tx('ui.composer.name_failed_to_start', { name: a.name }) : tx('ui.composer.name_is_stopped', { name: a.name })}</b>
          {why.length > 0 && <small>{why}</small>}
        </div>
        {failed && machineName && leadActions.signedOut && <button type="button" class="btn"
          onClick={refusedSignIn && signInsOffered() ? () => act.openDialog({ type: 'sign-in-machine', signIn: refusedSignIn, machine: machineId }) : unavailable}>
          {tx('ui.composer.sign_in_on_machine_name', { machine_name: machineName })}
        </button>}
        <button type="button" class="btn primary" disabled={!!account || !leadActions.canResume} onClick={() => leadActions.resume()}>
          <Icon name="play" size={13} />
          {leadActions.repairCheckout ? tx('ui.composer.repair_and_resume') : tx('ui.composer.resume')}
        </button>
      </div>
      <div class="composer">
        <label class="sr" for={'composer-' + agentId}>{tx('ui.composer.message')}</label>
        <textarea ref={ta} id={'composer-' + agentId} rows={1} placeholder={tx('ui.composer.message')} value={draft} onInput={onInput} onKeyDown={onResumeKey} />
        {choiceMenus && <div class="tools-row">{choiceMenus}</div>}
      </div>
    </div>;
  }
  if (a.state === 'failed') {
    return <div class={cx('composer-wrap', center && 'center')}>
      <div class="composer-state">
        <Icon name="circle-alert" class="error-text" />
        <div class="txt"><b>{tx('ui.composer.name_failed_to_start', { name: a.name })}</b><small>{`${a.failure?.reason}.`} {draft ? tx('ui.composer.your_draft_is_kept') : ''}</small></div>
        <button type="button" class="btn primary" onClick={() => act.openDialog({ type: 'signin', subscription: a.failure?.subscription || a.subscription, then: openRequests(s, { agent: a.id })[0]?.id })}>
          {tx('ui.composer.sign_in_on_name', { name: machineOf(s, a.failure?.machine || (liveMode.on ? projectOf(s, a.project).machine : 'studio')).name })}
        </button>
        <button type="button" class="btn" onClick={() => { const r = openRequests(s, { agent: a.id })[0]; r ? act.answerRequest(r.id, 'resume') : act.resumeAgent(a.id); }}>
          {tx('ui.composer.resume')}
        </button>
      </div>
    </div>;
  }
  if (a.state === 'stopped') {
    return <div class={cx('composer-wrap', center && 'center')}>
      <div class="composer-state">
        <Icon name="circle-stop" class="muted" />
        <div class="txt">
          <b>{a.crashed ? a.name + ': ' + a.activity : tx('ui.composer.name_is_stopped', { name: a.name })}</b>
          <small>{draft ? (tx('ui.composer.your_draft_is_kept_2') + " ") : ''}{tx('ui.composer.resume_continues_from_its_last_turn')}</small>
        </div>
        <button type="button" disabled={liveMode.on && chatLive.busy('agent:' + a.id)} class="btn primary" onClick={() => act.resumeAgent(a.id)}>
          <Icon name="play" size={13} />
          {tx('ui.composer.resume')}
        </button>
      </div>
    </div>;
  }
  return <div class={cx('composer-wrap', center && 'center')}>
    {!leadActions && !bare && (busyLine || canStop) && <div class="statusline">
      {busyLine && <><i class={cx('dot', st.dot)} /><span class="truncate">{busyLine}</span></>}
      {canStop && <button type="button" disabled={liveMode.on && chatLive.busy('agent:' + a.id)} class="btn sm" onClick={() => act.stopAgent(a.id)}>
        <Icon name="square" size={11} />
        {tx('ui.composer.stop_agent')}
      </button>}
    </div>}
    <div class={cx('composer', canAttach && over && 'drop')} style="position:relative" {...dropOn}>
      {canAttach && over && <div class="drop-note" aria-hidden="true"><Icon name="upload" size={16} />{tx('ui.composer.drop_to_attach')}</div>}
      {(!leadActions || taskRefs) && picking && <ContextPicker s={s} agent={a} withFiles={fileRefs} onAdd={addCtx} onClose={() => setPicking(false)} />}
      {(!leadActions || taskRefs) && ctx.length > 0 && <div class="ctx">
        {ctx.map((c) => <span class="chip" key={contextKey(c)}>
        <span class="mono">{(c as ContextItem).label || c}</span>
        <button type="button" aria-label={tx('ui.composer.remove_c', { c: String((c as ContextItem).label || c) })} onClick={() => setCtx(ctx.filter((x) => x !== c))}>
          <Icon name="x" size={11} />
        </button>
      </span>)}
      </div>}
      {canAttach && <Attachments files={files} onRemove={(id) => setFiles(files.filter((f) => f.id !== id))} onOriginal={(id) => patch(id, { useOriginal: !files.find((f) => f.id === id)!.useOriginal })} />}
      {canAttach && <input ref={fileIn} type="file" multiple hidden onChange={(e) => { addFiles((e.target as HTMLInputElement).files!); (e.target as HTMLInputElement).value = ''; }} />}
      <label class="sr" for={'composer-' + agentId}>{leadActions ? tx('ui.composer.message') : tx('ui.composer.message_name_enter_sends_shift_and', { name: a.name })}</label>
      <textarea ref={ta} id={'composer-' + agentId} rows={1} placeholder={leadActions ? tx('ui.composer.message') : tx('ui.composer.message_the_name', { name: a.name.toLowerCase() })} value={draft} onInput={onInput} onKeyDown={onKey} onPaste={onPaste} disabled={!leadActions && !live} />
      <div class="tools-row">
        {(!leadActions || taskRefs) && <button type="button" class="pick" aria-expanded={picking} onClick={() => setPicking(!picking)} aria-label={pickLabel} data-tip={pickLabel} data-tip-side="top">
          <Icon name="at-sign" size={14} />
          <span class="not-narrow">{tx('ui.composer.context')}</span>
        </button>}
        {!globalChat && <button type="button" class="pick" aria-label={tx('ui.composer.attach_files_or_images')} data-tip={tx('ui.composer.attach_files_or_images')} data-tip-side="top" disabled={!leadActions && !live} onClick={leadActions && !attach ? unavailable : () => fileIn.current?.click()}>
          <Icon name="paperclip" size={14} />
        </button>}
        {leadActions ? <>
          {choiceMenus}
          {voice}
          {cancelTurn !== undefined && <button type="button" class="send stop" disabled={!leadActions.canCancel} aria-label={tx('ui.composer.stop_this_reply')} data-tip={tx('ui.composer.stop_this_reply')} data-tip-side="left" onClick={() => leadActions.cancel(cancelTurn)}>
            <Icon name="square" size={12} />
          </button>}
          <button type="button" class="send" aria-label={tx('ui.composer.send')} aria-busy={uploading}
            disabled={!!account || (files.length ? !filesReady() : !canSubmitDraft)} onClick={() => send()}>
            <Icon name="arrow-up" size={15} />
          </button>
        </> : <>
        <Menu class="pick" side="top" label={tx('ui.composer.subscription')} trigger={<><span class="truncate">{subLabel(s, a.subscription)}</span><Icon name="chevron-down" size={12} /></>} items={[{ heading: tx('ui.composer.subscription') }, ...subs.map((x) => ({ label: `${h.name} · ${x.name}`, sub: machineOf(s, x.machine).name, checked: x.id === a.subscription, disabled: !usableSubscription(x), why: x.signInKnown === false ? 'Not reported' : x.signedIn ? null : 'Signed out', onSelect: () => act.setAgentConfig(a.id, { subscription: x.id }) }))]} />
        <Menu class="pick" side="top" label={tx('ui.composer.model')} trigger={<><span>{a.model}</span><Icon name="chevron-down" size={12} /></>} items={[{ heading: tx('ui.composer.model_from_the_next_turn') }, ...(liveMode.on ? a.models || [] : h.models).map((m: any) => ({ label: m.label || m.id || m, checked: (m.id || m) === a.model, disabled: chatLive.busy('agent:' + a.id), onSelect: () => act.setAgentConfig(a.id, { model: m.id || m }) }))]} />
        <Menu class="pick" side="top" label={tx('ui.composer.effort')} trigger={<><span>{a.effort}</span><Icon name="chevron-down" size={12} /></>} items={[{ heading: tx('ui.composer.effort_from_the_next_turn') }, ...(liveMode.on ? a.efforts || [] : h.efforts).map((m: any) => ({ label: m.label || m.id || m, checked: (m.id || m) === a.effort, disabled: chatLive.busy('agent:' + a.id), onSelect: () => act.setAgentConfig(a.id, { effort: m.id || m }) }))]} />
        <ContextMeter key={a.id} a={a} />
        {voice}
        {pending
          ? <button type="button" class="send stop" disabled={chatLive.busy('agent:' + agentId)} aria-label={tx('ui.composer.stop_this_reply')} data-tip={tx('ui.composer.stop_this_reply')} data-tip-side="left" onClick={() => act.stopReply(agentId)}>
            <Icon name="square" size={12} />
          </button>
          : bareStop && <button type="button" class="send stop" aria-label={tx('ui.composer.stop_agent')} data-tip={tx('ui.composer.stop_agent')} data-tip-side="left" onClick={() => act.stopAgent(a.id)}>
              <Icon name="square" size={12} />
            </button>}
        {(showSendNow || (!pending && !bareStop)) && <button type="button" class="send" aria-label={tx('ui.composer.send')} disabled={!ready} onClick={() => send()}>
          <Icon name="arrow-up" size={15} />
        </button>}
        </>}
        {showSendNow && <button type="button" class="send" style="width:auto; margin-left:0; padding:0 6px; white-space:nowrap"
          disabled={!!account || !canSendNow} onClick={() => send(true)}>{tx('ui.composer.send_now')}</button>}
      </div>
    </div>
  </div>;
}

// ---- misc ---------------------------------------------------------------------
// `short` marks a tab that shows only its icon in a narrow window. Its name stays for a screen reader.
// The views are links and their row also holds buttons, so the row is a navigation and the open view is the current page.
export interface TabItem { id: string; label: ComponentChildren; icon?: string | undefined; count?: number | undefined; tone?: string | null | undefined; short?: boolean }
export function Tabs({ tabs, current, base }: { tabs: TabItem[]; current: string | null | undefined; base: string }) {
  return tabs.map((t) => <a key={t.id} class={cx('tab', t.short && 'short')} aria-current={current === t.id ? 'page' : undefined} href={href(base + t.id)}
    data-tip={t.short && typeof t.label === 'string' ? t.label : undefined}>
    {t.icon && <Icon name={t.icon} size={14} />}
    <span>{t.label}</span>
    {t.count! > 0 && <span class={cx('count', t.tone)}>{t.count}</span>}
  </a>);
}
/**
 * A row of views scrolls sideways, and a box that scrolls cuts off whatever leaves it, also downwards. A tooltip of an
 * element in such a row is therefore drawn in one layer above the page, under the element and inside the window.
 */
const ROW_TIP = '.tabrow [data-tip]';
export function installRowTips(): void {
  if (typeof document === 'undefined' || document.querySelector('.row-tip')) return;
  const tip = document.createElement('div');
  tip.className = 'row-tip'; tip.setAttribute('aria-hidden', 'true'); tip.hidden = true;
  document.body.append(tip);
  let shown: Element | null = null; let timer: ReturnType<typeof setTimeout> | undefined;
  const hide = () => { clearTimeout(timer); shown = null; tip.hidden = true; };
  const show = (el: Element) => {
    if (el === shown) return;
    // A short tab needs its tooltip only while its name is hidden and its icon stands alone.
    if (el.matches('.tab.short') && (el.querySelector(':scope > span')?.getBoundingClientRect().width ?? 0) > 1) { hide(); return; }
    const subject = el.querySelector('.work-label > .truncate');
    if (subject && subject.scrollWidth <= subject.clientWidth) { hide(); return; }
    hide(); shown = el;
    // The same short wait as the drawn tooltips, so passing over a row shows nothing.
    timer = setTimeout(() => {
      if (shown !== el || !el.isConnected) return;
      tip.classList.toggle('work-tip', !!subject);
      tip.textContent = subject?.textContent ?? el.getAttribute('data-tip'); tip.hidden = false;
      const at = el.getBoundingClientRect(); const box = tip.getBoundingClientRect();
      const left = Math.min(Math.max(4, at.left + at.width / 2 - box.width / 2), window.innerWidth - box.width - 4);
      // It opens under the row, so it hides none of the row's views.
      const floor = el.closest('.tabrow')?.getBoundingClientRect().bottom ?? at.bottom;
      const below = Math.max(at.bottom + 6, floor + 4);
      const top = below + box.height < window.innerHeight ? below : Math.max(4, at.top - box.height - 6);
      tip.style.left = left + 'px'; tip.style.top = top + 'px';
    }, 350);
  };
  const hover = matchMedia('(hover: hover)');
  document.addEventListener('pointerover', (e) => {
    const el = (e.target as Element | null)?.closest?.(ROW_TIP);
    if (el && hover.matches) show(el); else if (shown && !shown.contains(e.target as Node)) hide();
  });
  document.addEventListener('focusin', (e) => {
    const target = e.target as Element | null;
    const el = target?.closest?.(ROW_TIP) ?? (target?.matches('a,button,.work-label') && target.querySelector('.work-label > .truncate') ? target : null);
    if (el && (e.target as Element).matches(':focus-visible')) show(el); else hide();
  });
  document.addEventListener('pointerout', (e) => { if (!e.relatedTarget) hide(); });
  document.addEventListener('focusout', hide);
  document.addEventListener('scroll', () => {
    // Keyboard focus itself can scroll a table into view before the tooltip appears.
    if (!tip.hidden || shown !== document.activeElement) hide();
  }, true);
  document.addEventListener('pointerdown', hide, true);
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape') hide(); });
}
export function Kbd({ k }: { k: string }) { return <kbd>{isMac ? <Icon name="command" size={10} /> : tx('ui.board_tip.ctrl')} {k}</kbd>; }
export interface EmptyProps { title: ComponentChildren; children?: ComponentChildren; icon?: string | undefined }
// ---- Back ---------------------------------------------------------------
const VIEW_NAMES: Record<string, string> = { board: tx('ui.board_tip.board'), sprint: tx('ui.board_tip.sprint'), task: tx('ui.board_tip.task'), questions: tx('ui.board_tip.questions'), status: tx('ui.board_tip.status'), 'end-result': tx('ui.view_names.end_result'), actions: tx('ui.view_names.actions'),
  design: tx('ui.view_names.design'), files: tx('ui.view_names.files'), git: tx('ui.view_names.git'), settings: tx('ui.view_names.settings'), conversation: tx('ui.view_names.conversation'), team: tx('ui.view_names.team'), 'message-board': tx('ui.view_names.message_board') };
export const PAGE_NAMES: Record<string, string> = { home: tx('ui.page_names.home'), machines: tx('ui.page_names.machines'), harnesses: tx('ui.page_names.harnesses'), usage: tx('ui.page_names.usage'), notifications: tx('ui.page_names.notifications'), workflows: tx('ui.page_names.workflows'), settings: tx('ui.page_names.settings'), r: tx('ui.page_names.r') };
/**
 * The Back button of a view's own header. It shows only when the owner followed a link from
 * another view to get here, and it names that view. It returns to the address they came from.
 */
// Status, the message board and the end result are pages of one view: its sub-tabs move between them.
const FAMILY: Record<string, string> = { 'message-board': 'status', 'end-result': 'status' };
/** `or` is what the header shows in Back's place when Back does not show, such as an arrow to a parent. */
export function Back({ path, class: cls, or = null }: { path: string; class?: string; or?: ComponentChildren }) {
  const from = cameFrom(); if (!from) return <>{or}</>;
  const parts = (p: string) => p.split('?')[0]!.split('/').filter(Boolean);
  const a = parts(from), b = parts(path); const view = (x: string[]) => (x[0] === 'p' ? FAMILY[x[2] || ''] || x[2] : x[1]);
  // A move inside one view is not a way back out of it.
  if (a[0] === b[0] && a[1] === b[1] && view(a) === view(b)) return <>{or}</>;
  const name = a[0] !== 'p' ? PAGE_NAMES[a[0] || ''] : a[2] === 'sprint' && a[4] === 'tasks' && a[5] ? tx('ui.board_tip.task') : a[2] === 'questions' && a[3] ? tx('ui.board_tip.question') : VIEW_NAMES[a[2] || ''];
  return <button type="button" class={cx('btn sm ghost back-btn', cls)} aria-label={name ? tx('ui.back.back_to_name', { name }) : tx('ui.back.back')} onClick={() => history.back()}>
    <Icon name="arrow-left" size={14} />
    <span>{name || tx('ui.back.back')}</span>
  </button>;
}

export function Empty({ title, children, icon }: EmptyProps) {
  return <div class="empty" data-empty>{icon && <Icon name={icon} size={18} />}<strong>{title}</strong>{children != null && children !== false && <span>{children}</span>}</div>;
}
export function NotConnected({ what }: { what: string }) {
  return <div class="page"><Empty title={tx('ui.not_connected.what_is_not_connected_yet', { what })}>{tx('ui.not_connected.the_service_does_not_send_this')}</Empty></div>;
}
export function StateWord({ status }: { status: Status }) { return <span class={cx(status.tone === 'warn' && 'warn-text', status.tone === 'error' && 'error-text', !status.tone && 'muted')} style={status.tone ? 'font-weight:var(--weight-medium)' : ''}>
  {status.word}
</span>; }
export { go };

// ---- the real project lead ------------------------------------------------------
export function useRealLeadActions(scope: SessionScope, agentId: string, thread: LeadThread): LeadActions {
  const binding = useMemo(() => {
    const lifetime = { visible: true };
    // The binding reads the thread itself, so a latch is released from the view that the watch has just changed.
    const read = bindRealLeadActions(scope, agentId, () => thread.read(), () => lifetime.visible);
    return { lifetime, read };
  }, [scope, agentId, thread]);
  useLayoutEffect(() => () => { binding.lifetime.visible = false; }, [binding]);
  return binding.read();
}

export function ContextMeter({ a, actions }: { a: Agent; actions?: LeadActions | undefined }) {
  const [open, setOpen] = useState(false);
  const reading = a.contextReading;
  const target = a.contextTarget;
  const supported = a.harness === 'claude' || a.harness === 'codex';
  const limit = reading && Math.min(reading.window, target?.tokens || reading.window);
  const percent = a.context;
  const usingTarget = !!target?.tokens && !!reading && target.tokens < reading.window;
  const usage = reading && limit && limit > 0 ? tx(usingTarget ? 'chat.context.target' : 'chat.context.total', {
    used: reading.used.toLocaleString(), limit: limit.toLocaleString(), percent: String(percent),
  }) : null;
  const description = usage ?? (percent == null ? tx('chat.context.pending') : percent + '%');
  const origin = ({ service: 'Global settings', repository: 'Repository', project: 'Project',
    default: 'Studio default', document: 'Harness settings' } as Record<string, string>)[target?.source ?? ''];
  const short = (n: number) => n < 1000 ? String(n) : Number((n / 1000).toFixed(1)) + 'K';
  return <>
    <button type="button" class="context-meter" aria-label={tx('chat.context.name')} aria-description={description}
      title={description} aria-haspopup="dialog" onClick={() => setOpen(true)}>
      <span class="context-ring" aria-hidden="true" style={{ '--used': (percent ?? 0) + '%' }} />
      <span class="context-caption">{tx('chat.aside.context')}</span>
      {reading && !!limit && <span class="context-values">{short(reading.used)} / {short(limit)} · </span>}
      <span class={cx('ctxuse', percent >= CONTEXT_WARN_PERCENT && 'warn-text')}>{percent == null ? '—' : percent + '%'}</span>
    </button>
    {open && <Dialog title={tx('chat.context.name')} context={a.name} closeOnNavigation onClose={() => setOpen(false)} foot={<>
      {supported && actions && <button type="button" class="btn" disabled={!actions.canCompact}
        onClick={() => { setOpen(false); actions.compact(); }}>Compact now</button>}
      <button type="button" class="btn primary" onClick={() => setOpen(false)}>Close</button>
    </>}>
      {reading && !!limit ? <>
        <p><strong>{usage}</strong></p>
        <progress aria-label="Context used" max={limit} value={Math.min(limit, reading.used)} />
        <p>{tx(usingTarget ? 'chat.context.until_target' : 'chat.context.until_window', { remaining: Math.max(0, limit - reading.used).toLocaleString() })}</p>
        <p>{tx('chat.context.window', { window: reading.window.toLocaleString(),
          percent: Math.min(100, Math.round(100 * reading.used / reading.window)) })}</p>
      </> : <p>{tx('chat.context.pending')}</p>}
      {target?.tokens ? <>
        <p>Compaction target · {target.tokens.toLocaleString()} tokens</p>
        <p>{origin}{target.modelOverride && ' · Model override'} · Applied at start</p>
        {reading && target.tokens > reading.window && <p>The model’s smaller window applies.</p>}
        {target.modelId && target.modelId !== a.model && <p>This session started on {target.modelId}. Restart the agent to apply a different model override.</p>}
        <p>The harness may compact earlier to leave room for its response.</p>
      </> : <p>{target && origin && <>{origin} · </>}The harness manages automatic compaction.</p>}
      {supported && actions && !actions.canCompact && <p>Manual compaction needs an idle, connected agent.</p>}
    </Dialog>}
  </>;
}
