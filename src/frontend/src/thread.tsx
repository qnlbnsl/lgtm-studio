// One component draws every agent conversation on the website: the lead's column of a sample
// project and of a real one, the Chat screen and the side panel. The callers map their items into
// rows, and the component draws the rows in one of two approved layouts. The layout `column` is the
// lead's column, and the layout `page` is the Chat screen and the side panel.
import { Fragment, type ComponentChildren, type RefObject, type VNode } from 'preact';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { agentLabel, agentOf, byId, isMain, openRequests, placePath, projectOf, taskPath, threadOf, threadRouteForRequest } from './data';
import { HOUR, Icon, ago, clock, cx, dayLabel, go, href, live as liveMode, update, useNow, useRoute, useStore } from './lib';
import { AnswerDelivery, type OwnerReply, questionFeedback } from './answer-feedback';
import * as act from './actions';
import * as chatLive from './live/chat';
import { Attachments, Avatar, QuestionForm, CodeBox, LargeItem, Menu, RequestBlock, Rich, ToolBody, briefOfServer, type RichProps } from './ui';
import { ThreadItemKind, ToolKind, MessageDelivery, type ThreadTool } from '@lgtm/api/agents';
import type { RuleMatch } from '@lgtm/api/requests';
import { answeredBy, type ServerRequest } from './server/requests';
import type { LeadThread, MessageReferenceView } from './server/agent-thread';
import { resolvesMessageFile } from './server/agent-thread';
import { filePath, filesOffered } from './server/checkouts';
import { projectStage, useBoard, workOffered } from './server/work-records';
import { ToolOutput, hasWholeToolOutput, toolEditPath, toolKindLabel } from './tool-output';
import { pasteCommand, pasteServerCommand } from './screens/terminal';
import { terminalsOffered } from './server/terminals';
import { VoiceDecisionCard, useVoiceDecisions, type VoiceDecision } from './screens/lead-voice';
import type { Agent, Attachment, Id, Ms, Request, State, ThreadItem, ToolDetail, ToolLine } from './types';
import { t as tx } from './texts';

// ---- "Paste in terminal" on a server ---------------------------------------------------------------------
// The text of a real agent is drawn inert. On a server that answers terminals, each shell block of an agent's message
// still gets the button, which puts the command at the prompt of the project's terminal without running it.
const SHELL_WORDS = ['sh', 'bash', 'zsh', 'shell', 'console'];
/** The text cut at its shell blocks. A block keeps its fence lines, and `command` holds its lines. */
export function shellParts(text: string): { text: string; command?: string }[] {
  const lines = text.replace(/\r\n?/g, '\n').split('\n');
  const parts: { text: string; command?: string }[] = [];
  let plain: string[] = [];
  const flush = () => { if (plain.join('').trim()) parts.push({ text: plain.join('\n') }); plain = []; };
  for (let i = 0; i < lines.length; i++) {
    const open = /^(`{3,}|~{3,})\s*([\w.+#-]*)\s*$/.exec(lines[i]!);
    if (!open) { plain.push(lines[i]!); continue; }
    const marker = open[1]!;
    const closes = (line: string) => { const m = /^(`{3,}|~{3,})\s*$/.exec(line); return !!m && m[1]![0] === marker[0] && m[1]!.length >= marker.length; };
    let end = i + 1;
    while (end < lines.length && !closes(lines[end]!)) end++;
    const block = lines.slice(i, Math.min(end + 1, lines.length));
    if (SHELL_WORDS.includes(open[2]!.toLowerCase())) {
      flush();
      parts.push({ text: block.join('\n'), command: lines.slice(i + 1, end).join('\n') });
    } else plain.push(...block);
    i = end;
  }
  flush();
  return parts;
}
function AgentText({ row }: { row: RowOf<'agent'> }) {
  const projectId = row.agent?.project;
  const project = useStore().projects.find((p) => p.id === projectId);
  if (row.text.mode !== 'inert' || !project || isMain(project) || !terminalsOffered()) return <Rich {...row.text} />;
  const parts = shellParts(row.text.text ?? '');
  if (!parts.some((x) => x.command !== undefined)) return <Rich {...row.text} />;
  return <>{parts.map((x, i) => x.command === undefined ? <Rich key={i} mode="inert" text={x.text} /> : <div key={i} class="cmd">
    <Rich mode="inert" text={x.text} />
    <button type="button" class="btn sm" onClick={() => pasteServerCommand(project.id, x.command!)}>
      <Icon name="square-terminal" size={13} />
      {tx('ui.rich.paste_in_terminal')}
    </button>
  </div>)}</>;
}

/** One line of a sample run that already has its own summary. */
export interface ThreadActivityLine { verb: string; arg: string; failed?: boolean | undefined }

/** The tasks and statements that a message of a server's thread names, with the project they belong to. */
export interface MessageRefs { project: Id; items: MessageReferenceView[] }

/** One row of a thread. Each kind holds the fields that its layouts draw. */
export type ThreadRow = { key: string } & (
  | { kind: 'day'; label: string }
  | {
    answer?: OwnerReply;
    kind: 'mine'; text?: RichProps | undefined; files?: Attachment[] | undefined; context?: string[] | undefined; ts?: Ms | undefined;
    /** The steps of a phase that a lead heard after the goal of this message, folded under one line (issue 1967). */
    steps?: { phase: string; text: string } | undefined;
    /** The statement the message is about, and the jump to it. */
    about?: { label: string; jump: () => void } | undefined;
    refs?: MessageRefs | undefined;
  }
  | {
    kind: 'agent'; speaker: string; agent: Agent | null | undefined; name: string; text: RichProps; ts?: Ms | undefined;
    /** The requests under the message, as the caller draws them. */
    requests?: ComponentChildren;
    /** A real lead shows the clock under a message without a speaker head too; a sample column does not. */
    everyClock?: boolean | undefined;
    refs?: MessageRefs | undefined;
  }
  | {
    kind: 'peer'; speaker: string; agent: Agent | null | undefined; name: string; label: string; text: RichProps; ts?: Ms | undefined;
    everyClock?: boolean | undefined;
    refs?: MessageRefs | undefined;
  }
  | {
    kind: 'tool'; order: number; title: string; status?: string | undefined; errored: boolean;
    raw?: string | undefined; details?: ToolDetail[] | undefined; verb?: string | undefined; arg?: string | undefined;
    tool?: { item: bigint; details: ThreadTool } | undefined;
  }
  | { kind: 'activity'; text: string; secs: unknown; lines: ThreadActivityLine[] }
  | { kind: 'note'; text: string; icon?: string | undefined; tone?: string | undefined; subject?: string | undefined; ts?: Ms | undefined }
  | { kind: 'post'; label: string; project: Id; post: Id; ts?: Ms | undefined }
  | { kind: 'request'; body: ComponentChildren }
  | { kind: 'question'; body: ComponentChildren }
  | { kind: 'large'; item: ThreadItem }
  | { kind: 'working'; text: string; typing: boolean; agent: Agent | null | undefined; name: string }
  | { kind: 'older'; text: string }
);
type RowOf<K extends ThreadRow['kind']> = Extract<ThreadRow, { kind: K }>;
type Layout = 'column' | 'page';
type OpenToolOutput = (call: RowOf<'tool'>) => void;

export interface ThreadViewProps {
  rows: ThreadRow[];
  viewport?: RefObject<HTMLDivElement | null>;
  activity?: ComponentChildren;
  layout: Layout;
  /** The Chat screen centres its column. */
  center?: boolean | undefined;
  label: string;
  /** The text of an empty thread. */
  empty: string;
  busy?: boolean | undefined;
  /** The element id of a row to scroll to and focus on opening. */
  focusId?: string | null | undefined;
  /** The count of open requests below, for the button "Latest". */
  below?: number | undefined;
  /** The agent: a new one opens the thread again at its end. */
  resetKey: string;
  /** The text of a real agent keeps its own line breaks and indentation. */
  real?: boolean | undefined;
  /** The open watch and reads for a stored thread. */
  history?: LeadThread | undefined;
}

interface ScrollAnchor {
  signal: AbortSignal;
  row: Element | undefined;
  top: number;
  height: number;
  scroll: number;
}

// The reader follows new rows while within this distance of the end.
// Only tolerate subpixel rounding. A small trackpad step is intentional.
const FOLLOW = 1;
const toEnd = (box: HTMLElement, behavior: ScrollBehavior = 'instant') => box.scrollTo({ top: box.scrollHeight, behavior });

export function ThreadView({ rows, layout, center, label, empty, busy, focusId, below = 0, resetKey, real, history, viewport, activity }: ThreadViewProps) {
  const localBox = useRef<HTMLDivElement>(null);
  const dockBox = useRef<HTMLDivElement>(null);
  const box = viewport ?? localBox; const atEnd = useRef(true); const [away, setAway] = useState(false);
  const olderRow = useRef<HTMLDivElement>(null);
  const anchor = useRef<ScrollAnchor | undefined>(undefined);
  const [output, setOutput] = useState<{ signal: AbortSignal; item: bigint; tool: ThreadTool }>();
  const column = layout === 'column';
  const thread = history?.read();
  const s = useStore(); const route = useRoute();
  // A thread from the server places the card of each request at its item. The address names a request to reach.
  const asked = real && history ? route.query.get('req') : null;
  const wanted = focusId ?? (asked ? 'req-' + asked : null);
  const own = real && history ? openRequests(s, { agent: resetKey }).filter(isServerRequest) : [];
  const questions = own.filter(r => r.kind === 'question');
  const pinned = new Set(questions.map(r => r.id));
  const shownRows = real && thread?.attempt ? withRequestRows(s, rows, resetKey, thread.items, pinned, wanted) : rows;
  const before = thread?.hasOlderItems ? thread.items[0]?.number : undefined;
  const olderFailed = thread?.olderFailed;
  const openOutput = history ? (call: RowOf<'tool'>) => {
    if (call.tool) setOutput({ signal: history.historySignal, item: call.tool.item, tool: call.tool.details });
  } : undefined;
  // The row in the address that the thread has not reached yet. Rows can arrive after the thread opens.
  const pending = useRef<string | null>(null);
  const measure = (el: HTMLElement) => {
    atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight <= FOLLOW;
    setAway(!atEnd.current);
  };

  function loadOlder(): void {
    if (!history) return;
    void history.loadOlder(() => {
      const el = box.current;
      if (!el) return;
      const bounds = el.getBoundingClientRect();
      const content = column ? el.firstElementChild : el;
      const row = Array.from(content?.children ?? []).find((child) => {
        if (child.matches('.day, [data-older]')) return false;
        const { top, bottom } = child.getBoundingClientRect();
        return top < bounds.bottom && bottom > bounds.top;
      });
      anchor.current = {
        signal: history.historySignal, row, top: row?.getBoundingClientRect().top ?? 0,
        height: el.scrollHeight, scroll: el.scrollTop,
      };
    });
  }

  // A thread opens at its end. The row in the address is reached once per opening or address change,
  // when it is there or as soon as it arrives; until then the thread follows its end.
  useLayoutEffect(() => {
    const el = box.current; if (!el) return;
    pending.current = wanted || null; atEnd.current = true;
    anchor.current = undefined;
    toEnd(el); measure(el);
  }, [resetKey, wanted]);
  // It follows new rows while the reader is at the end, and stays where the reader is otherwise.
  useLayoutEffect(() => {
    const el = box.current; if (!el) return;
    const selector = pending.current ? '#' + CSS.escape(pending.current) : '';
    const target = selector ? el.querySelector<HTMLElement>(selector) ?? dockBox.current?.querySelector<HTMLElement>(selector) : null;
    const previous = anchor.current;
    anchor.current = undefined;
    if (target) {
      pending.current = null;
      target.scrollIntoView({ block: 'center', behavior: 'instant' });
      target.focus({ preventScroll: true });
      measure(el);
    } else if (previous && previous.signal === history?.historySignal && !previous.signal.aborted) {
      const { row, top, height, scroll } = previous;
      // A page can fold into the first tool run and replace its row.
      const nextTop = row && el.contains(row)
        ? el.scrollTop + row.getBoundingClientRect().top - top
        : scroll + el.scrollHeight - height;
      el.scrollTo({ top: nextTop, behavior: 'instant' });
      measure(el);
    } else if (atEnd.current && el.scrollHeight - el.clientHeight - el.scrollTop > FOLLOW) {
      toEnd(el);
    }
  });
  // A change of the box's height, such as the decisions above the message box, keeps the end in view.
  useEffect(() => {
    const el = box.current; if (!el) return undefined;
    const observer = new ResizeObserver(() => { if (atEnd.current) toEnd(el); });
    observer.observe(el);
    return () => observer.disconnect();
  }, [resetKey]);
  useEffect(() => {
    const root = box.current;
    const marker = olderRow.current;
    if (!history || !root || !marker || before === undefined || olderFailed) return;
    // A replacement snapshot cancels the previous page read. Observe the marker
    // again even when its cursor and visibility have not changed.
    const observer = new IntersectionObserver(([entry]) => { if (entry?.isIntersecting) loadOlder(); }, { root });
    observer.observe(marker);
    return () => observer.disconnect();
  }, [history, thread?.attempt, before, olderFailed, column]);

  const selected = output && thread?.items.find(item => item.number === output.item)?.content;
  const shown = shownRows.some((row) => row.kind !== 'working' && row.kind !== 'older');
  const drawn = draw(shownRows, layout);
  // A question belongs to its chat, even when its turn has finished or its history is still loading.
  // The lead column also collects the rest of its project's decisions, as on the Command Center.
  const lead = column && real && history && byId(s.agents, resetKey);
  const project = lead && lead.role === 'project-lead' ? lead.project : null;
  const voiceAsks = useVoiceDecisions(resetKey);
  const list = project ? [...questions, ...openRequests(s, { project }).filter(isServerRequest).filter(r => !pinned.has(r.id))] : questions;
  const dock = (list.length > 0 || voiceAsks.length > 0) && <WaitingDock key={resetKey} s={s} agentId={resetKey} list={list} voice={voiceAsks}
    dockBox={dockBox} viewport={box} requested={wanted} />;
  return <><div style="position:relative;display:flex;flex-direction:column;flex:1;min-height:0">
    <div ref={box} class={column ? cx('mc-thread', real && 'mc-lead-thread') : cx('thread', center && 'center')} data-thread-layout={layout}
      onWheel={(e) => {
        // A live update may render between the wheel event and the scroll event.
        if (e.deltaY < 0 && e.currentTarget.scrollTop > 0) atEnd.current = false;
      }} onScroll={(e) => measure(e.currentTarget)} tabindex={0} aria-busy={busy || undefined} aria-label={label}>
      {column ? <div class="mc-col">{drawn(shown)}</div> : drawn(shown)}
    </div>
    {away && <button type="button" class="btn sm" style="position:absolute;right:16px;bottom:8px;box-shadow:var(--shadow-1)" onClick={() => { const el = box.current; if (el) toEnd(el, 'smooth'); }}>
      <Icon name="arrow-down" size={13} />
      {below ? tx('thread.thread_view.latest_count_requests_below', { count: below }) : tx('thread.thread_view.latest')}
    </button>}
    {history && output && output.signal === history.historySignal && !output.signal.aborted &&
      <ToolOutput thread={history} item={output.item} tool={selected?.case === 'tool' ? selected.value : output.tool} agentId={resetKey} onClose={() => setOutput(undefined)} />}
  </div>{activity}{dock}</>;

  function draw(rows: ThreadRow[], layout: Layout) {
    return (shown: boolean): ComponentChildren => {
      const out: ComponentChildren[] = [];
      let speaker: string | null = null;
      // The empty text of a thread with no shown row follows the line of older items.
      let placed = shown;
      const place = () => { if (!placed) out.push(<div class="empty" data-empty key="empty"><strong>{empty}</strong></div>); placed = true; };
      for (let i = 0; i < rows.length; i++) {
        const row = rows[i]!;
        if (row.kind === 'older') {
          out.push(<div class="mc-note" data-older key={row.key} ref={olderRow}>
            {olderFailed
              ? <button type="button" class="link" aria-label={tx('thread.thread_view.retry_loading_earlier_messages')} onClick={loadOlder}>{row.text}</button>
              : row.text}
          </div>);
          continue;
        }
        place();
        if (row.kind === 'tool') {
          const run = [row];
          while (rows[i + 1]?.kind === 'tool') run.push(rows[++i] as RowOf<'tool'>);
          out.push(toolRun(run, layout, openOutput));
          continue;
        }
        if (row.kind === 'post') {
          speaker = null;
          out.push(<div key={row.key} class="mc-note thread-post" data-message-item={row.key} tabindex={-1}>
            <a href={href(`/p/${row.project}/message-board/post/${row.post}`)}>
              <Icon name="message-square" size={14} /><span>{row.label}</span><Icon name="chevron-right" size={13} />
            </a>
            {row.ts != null && <time>{clock(row.ts)}</time>}
          </div>);
          continue;
        }
        if (row.kind === 'mine' || row.kind === 'question') speaker = 'you';
        let head = false;
        if (row.kind === 'agent' || row.kind === 'peer') { head = speaker !== row.speaker; speaker = row.speaker; }
        out.push(layout === 'column' ? columnRow(row, head) : pageRow(row));
      }
      place();
      return out;
    };
  }
}

// The steps of a phase under the goal of a lead's opening message: one line that names the phase and opens them, as a
// long output opens (issue 1967).
function PhaseSteps({ steps }: { steps: { phase: string; text: string } }) {
  const [open, setOpen] = useState(false);
  return <>
    <button type="button" class="btn sm ghost" aria-expanded={open} onClick={() => setOpen(!open)}>
      {tx('thread.phase_steps.steps_of_phase', { phase: steps.phase })}
    </button>
    {open && <Rich mode="inert" text={steps.text} />}
  </>;
}

function OwnerText({ row }: { row: RowOf<'mine'> }) {
  if (!row.answer) return row.text ? <Rich {...row.text} /> : null;
  return <ReplyBubble answer={row.answer} raw={row.text?.text ?? ''} />;
}

function ReplyBubble({ answer, raw }: { answer: OwnerReply; raw: string }) {
  const { prompt, delivery } = answer;
  const text = prompt?.reply ?? raw;
  const body = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [clipped, setClipped] = useState(false);
  useLayoutEffect(() => {
    const el = body.current;
    if (!el || open) return;
    const measure = () => setClipped(el.scrollHeight > el.clientHeight + 1);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [open, text]);
  return <div class="thread-answer">
    {prompt && <details>
      <summary>
        <Icon name="reply" size={14} />
        <span class="truncate">{prompt.title}</span>
        <Icon name="chevron-right" size={14} class="chev" />
      </summary>
      <div class="thread-answer-question"><Rich mode="inert" text={prompt.text} /></div>
    </details>}
    {prompt?.accepted && <strong>{tx('thread.answer.accepted')}</strong>}
    <div class={cx('thread-answer-text', !open && 'folded')} ref={body}>
      <Rich mode="inert" text={text} />
    </div>
    <div class="thread-answer-delivery">
      {(clipped || open) && <button type="button" class="link" aria-expanded={open} onClick={() => setOpen(!open)}>
        {open ? tx('ui.tool_detail.show_less') : tx('ui.tool_detail.show_more')}
      </button>}
      <AnswerDelivery delivery={delivery} />
    </div>
  </div>;
}

function noteText(row: RowOf<'note'>) {
  return row.subject
    ? <span style="overflow-wrap:anywhere"><span>{row.text}</span><span class="mc-lead-subject">{row.subject}</span></span>
    : <span>{row.text}</span>;
}

// ---- the layout `column` ------------------------------------------------------------------
function columnRow(row: ThreadRow, head: boolean): VNode | null {
  switch (row.kind) {
    case 'day': return <div class="day" key={row.key}>{row.label}</div>;
    case 'mine': return <div class="mc-msg mine" key={row.key} data-message-item={row.key} tabindex={-1}>
      {row.about && <button type="button" class="mc-ref" onClick={row.about.jump}>{row.about.label}</button>}
      <div class="mc-prose">
        <OwnerText row={row} />
        {row.steps && <PhaseSteps steps={row.steps} />}
        <Attachments files={row.files} sent={true} />
        {!!row.context?.length && <div class="row" style="flex-wrap:wrap;gap:4px">{row.context.map((c) => <span class="tag">{c}</span>)}</div>}
        {row.refs && <ReferenceTags refs={row.refs} />}
      </div>
      {row.ts != null && <time>{clock(row.ts)}</time>}
    </div>;
    case 'agent': case 'peer': return <div class="mc-msg" key={row.key} data-message-item={row.key} tabindex={-1}>
      {head && <div class="mc-who">
        <Avatar agent={row.agent} size="sm" status={false} />
        <b>{row.name}</b>
        {row.ts != null && <time>{clock(row.ts)}</time>}
      </div>}
      <div class="mc-prose">{row.kind === 'agent' ? <AgentText row={row} /> : <Rich {...row.text} />}{row.refs && <ReferenceTags refs={row.refs} />}</div>
      {row.kind === 'agent' && row.requests && <div class="mc-asks">{row.requests}</div>}
      {!head && row.everyClock && row.ts != null && <time>{clock(row.ts)}</time>}
    </div>;
    case 'activity': return activity(row, 'column');
    case 'note': return <div class={cx('mc-note', row.tone)} key={row.key}>
      {row.icon && <Icon name={row.icon} size={13} />}
      {noteText(row)}
      {row.ts != null && <time>{clock(row.ts)}</time>}
    </div>;
    case 'request': case 'question': return <Fragment key={row.key}>{row.body}</Fragment>;
    case 'large': return <LargeItem key={row.key} item={row.item} />;
    case 'working': return <div class="mc-working" role="status" key={row.key}><i class="dot working pulse" /><span>{row.text}</span></div>;
    default: return null;
  }
}

// ---- the layout `page` ------------------------------------------------------------------
function pageRow(row: ThreadRow): VNode | null {
  switch (row.kind) {
    case 'day': return <div class="day" key={row.key}>{row.label}</div>;
    case 'mine': return <div class="msg mine" key={row.key} data-message-item={row.key} tabindex={-1}>
      <div class="meta">{row.ts != null && <time>{clock(row.ts)}</time>}</div>
      <div class="body">
        {row.about && <button type="button" class="mc-ref" onClick={row.about.jump}>{row.about.label}</button>}
        <OwnerText row={row} />
        {row.steps && <PhaseSteps steps={row.steps} />}
        <Attachments files={row.files} sent={true} />
        {!!row.context?.length && <div class="row" style="flex-wrap:wrap;gap:4px">{row.context.map((c) => <span class="tag">{c}</span>)}</div>}
        {row.refs && <ReferenceTags refs={row.refs} />}
      </div>
    </div>;
    case 'agent': return <div class="msg" key={row.key} data-message-item={row.key} tabindex={-1}>
      <Avatar agent={row.agent} status={false} />
      <div class="meta"><span class="who">{row.name}</span>{row.ts != null && <time>{clock(row.ts)}</time>}</div>
      <div class="body"><AgentText row={row} />{row.refs && <ReferenceTags refs={row.refs} />}</div>
      {row.requests && <div class="req-stack">{row.requests}</div>}
    </div>;
    case 'peer': return <div class="msg peer" key={row.key} data-message-item={row.key} tabindex={-1}>
      <Avatar agent={row.agent} status={false} />
      <div class="meta"><span class="who">{row.label}</span>{row.ts != null && <time>{clock(row.ts)}</time>}</div>
      <div class="body"><Rich {...row.text} />{row.refs && <ReferenceTags refs={row.refs} />}</div>
    </div>;
    case 'activity': return activity(row, 'page');
    case 'note': return <div class="day" key={row.key} style="text-transform:none;letter-spacing:0">{noteText(row)}{row.ts != null && <> · {clock(row.ts)}</>}</div>;
    case 'request': case 'question': return <div class="msg" key={row.key}><span /><div class="req-stack">{row.body}</div></div>;
    case 'large': return <div class="msg" key={row.key}><span /><LargeItem item={row.item} /></div>;
    case 'working': return row.typing ? <div class="msg" key={row.key}>
      <Avatar agent={row.agent} status={false} />
      <div class="meta"><span class="who">{row.name}</span></div>
      <div class="body"><span class="typing" aria-label={tx('thread.thread_view.writing_a_reply')}><i /><i /><i /></span></div>
    </div> : null;
    default: return null;
  }
}

// ---- the tasks and statements that a message names ----------------------------------------
/** The references of a message of a server's thread, or nothing when it names none. */
export const messageRefs = (project: Id, items: MessageReferenceView[]): MessageRefs | undefined =>
  items.length ? { project, items } : undefined;

/**
 * Shows a statement of a project's end result: the End result opens where it is not on screen, and the
 * statement scrolls into sight and flashes once it is drawn.
 */
export function openStatement(project: Id, n: number): void {
  const id = `mc-st-${project}-${n}`;
  update((s) => { s.ui.mcPane = 'doc'; });
  if (!document.getElementById(id)) go(`/p/${project}/end-result`);
  let tries = 0;
  const look = () => {
    const el = document.getElementById(id);
    if (!el) { if (++tries < 60) setTimeout(look, 50); return; }
    el.scrollIntoView({ block: 'center', behavior: 'smooth' });
    el.classList.remove('mc-flash'); void el.offsetWidth; el.classList.add('mc-flash');
  };
  setTimeout(look, 30);
}

function FileReferenceTag({ project, agentId, path }: { project: Id; agentId: Id; path: string }) {
  const s = useStore();
  const place = projectOf(s, project);
  const link = place && filesOffered() ? href(filePath(placePath(place), 'a:' + agentId, path)) : undefined;
  const [resolved, setResolved] = useState<string>();
  useEffect(() => {
    if (!link) return;
    const controller = new AbortController();
    void resolvesMessageFile(agentId, path, controller.signal).then((found) => {
      if (!controller.signal.aborted) setResolved(found ? link : undefined);
    });
    return () => controller.abort();
  }, [link, agentId, path]);
  return link && resolved === link ? <a class="tag mono" href={link}>{path}</a> : <span class="tag mono">{path}</span>;
}

/** Renders the message's saved references in order. */
function ReferenceTags({ refs }: { refs: MessageRefs }) {
  const s = useStore();
  const names = refs.items.some((r) => r.kind === 'task');
  useBoard(s, names && workOffered() ? { projectId: refs.project } : null);
  const statements = projectStage(refs.project)?.endResult?.statements;
  return <div class="row" style="flex-wrap:wrap;gap:4px">
    {refs.items.map((r, i) => {
      if (r.kind === 'file') return <FileReferenceTag key={i} project={refs.project} agentId={r.checkoutAgentId} path={r.path} />;
      if (r.kind === 'statement') {
        const text = statements?.find((x) => x.number === r.number)?.text;
        return <a key={i} class="tag" href={href(`/p/${refs.project}/end-result`)} title={text}
          onClick={(e) => { e.preventDefault(); openStatement(refs.project, r.number); }}>
          {tx('board.composer.statement', { number: r.number })}
        </a>;
      }
      const task = s.tasks.find((x) => x.id === r.taskId && x.project === refs.project);
      return <a key={i} class="tag mono" href={href(task ? taskPath(task) : `/p/${refs.project}/task/${r.taskId}`)} title={task?.title}>
        {task?.label || tx('board.messages.task')}
      </a>;
    })}
  </div>;
}

// ---- tool calls ---------------------------------------------------------------------------
// Consecutive calls fold into one run, keyed by its first call, so a new call does not remount it.
// A run of one shows its call's title and status word. A run that becomes two starts closed.
// The latest call is the one with the highest item number. A title is a value of the text and is never parsed.
function toolRun(run: RowOf<'tool'>[], layout: Layout, openOutput?: OpenToolOutput): VNode {
  const first = run[0]!;
  if (run.length === 1) return layout === 'column' ? columnSingle(first, openOutput) : pageSingle(first, openOutput);
  const latest = run.reduce((a, b) => (b.order > a.order ? b : a));
  const errored = run.filter((call) => call.errored).length;
  const line = errored
    ? tx('thread.tool_run.count_tool_calls_title_errored', { count: run.length, title: latest.title, errored })
    : tx('thread.tool_run.count_tool_calls_title', { count: run.length, title: latest.title });
  return layout === 'column'
    ? <details class="mc-act" key={'run-' + first.key}>
      <summary>
        <Icon name="chevron-right" size={13} class="chev" />
        <span class="truncate">{line}</span>
      </summary>
      <ol>{run.map((call) => columnCall(call, openOutput))}</ol>
    </details>
    : <div class="msg" key={'run-' + first.key}>
      <span />
      <details class="tools">
        <summary><Icon name="wrench" size={13} /><span>{line}</span><Icon name="chevron-right" size={14} class="chev" /></summary>
        {run.map((call) => pageCall(call, false, openOutput))}
      </details>
    </div>;
}

const hasBody = (call: RowOf<'tool'>) => !!call.raw || !!call.details?.length ||
  !!(call.tool && (call.tool.details.kind === ToolKind.EXECUTE || call.tool.details.preview || hasWholeToolOutput(call.tool.details)));

function callBody(call: RowOf<'tool'>, openOutput?: OpenToolOutput): ComponentChildren {
  if (!call.tool) return <ToolBody raw={call.raw} details={call.details} />;
  const { preview, outputCut } = call.tool.details;
  const whole = hasWholeToolOutput(call.tool.details);
  const edit = toolEditPath(call.tool.details);
  return <>
    {call.tool.details.kind === ToolKind.EXECUTE && <CodeBox text={call.title} label={tx('ui.brief_card.command_2')} />}
    {preview && <pre class="code" style="margin:0;white-space:pre-wrap;overflow-wrap:anywhere">{preview}</pre>}
    {outputCut && <div class="muted">{tx('thread.tool_output.cut')}</div>}
    {openOutput && (whole || edit) &&
      <div><button type="button" class="btn sm" onClick={() => openOutput(call)}>{tx(whole ? 'thread.tool_output.open' : 'thread.tool_output.edit')}</button></div>}
  </>;
}

// An open run shows each call's kind, title or argument, and status.
function columnCall(call: RowOf<'tool'>, openOutput?: OpenToolOutput): VNode {
  const what = call.arg ?? call.title;
  return <li key={call.key} data-tool-item={call.tool?.item.toString()} tabindex={-1} class={cx(call.errored && 'failed')}>
    <b>{call.tool ? toolKindLabel(call.tool.details.kind) : call.verb}</b>
    {hasBody(call)
      ? <details class="mc-call">
        <summary><Icon name="chevron-right" size={12} class="chev" /><span class="truncate">{what}</span></summary>
        <div class="mc-act-old">{callBody(call, openOutput)}</div>
      </details>
      : <span class="truncate">{what}</span>}
    <i>{call.status}</i>
  </li>;
}

function columnSingle(call: RowOf<'tool'>, openOutput?: OpenToolOutput): VNode {
  const kind = call.tool && toolKindLabel(call.tool.details.kind);
  if (!hasBody(call)) {
    return <div class="mc-act mc-lead-tool" data-tool-item={call.tool?.item.toString()} tabindex={-1} key={'one-' + call.key}>
      <Icon name="wrench" size={13} />
      {kind && <span class="muted">{kind}</span>}
      <span class="truncate">{call.title}</span>
      <span class={call.errored ? 'error-text' : 'faint'}>{call.status}</span>
    </div>;
  }
  return <details class="mc-act" data-tool-item={call.tool?.item.toString()} tabindex={-1} key={'one-' + call.key}>
    <summary>
      <Icon name="chevron-right" size={13} class="chev" />
      {kind && <span class="muted">{kind}</span>}
      <span class="truncate">{call.title}</span>
      <span class={call.errored ? 'error-text' : 'faint'}>{call.status}</span>
    </summary>
    <div class="mc-act-old">{callBody(call, openOutput)}</div>
  </details>;
}

// One call in the list of the page: a line with the title and the status, which opens when the call has a body.
function pageCall(call: RowOf<'tool'>, icon = false, openOutput?: OpenToolOutput): VNode {
  const kind = call.tool && toolKindLabel(call.tool.details.kind);
  const line = <>
    {icon && <Icon name="wrench" size={13} />}
    {kind && <span class="muted">{kind}</span>}
    <span class="grow truncate">{call.title}</span>
    <span class={cx('res', call.errored && 'del')}>{call.status}</span>
  </>;
  return hasBody(call)
    ? <details class="tool-call" data-tool-item={call.tool?.item.toString()} tabindex={-1} key={call.key}>
      <summary class="tool-line">{line}<Icon name="chevron-right" size={14} class="chev" /></summary>
      {callBody(call, openOutput)}
    </details>
    : <div class="tool-line" data-tool-item={call.tool?.item.toString()} tabindex={-1} key={call.key}>{line}</div>;
}

function pageSingle(call: RowOf<'tool'>, openOutput?: OpenToolOutput): VNode {
  return <div class="msg" key={'one-' + call.key}><span /><div class="tools">{pageCall(call, true, openOutput)}</div></div>;
}

// A sample run that has its own summary keeps it and its seconds, and uses the same caret and list.
function activity(item: RowOf<'activity'>, layout: Layout): VNode {
  const errored = item.lines.filter((l) => l.failed).length;
  const secs = errored ? tx('thread.activity.secs_s_errored', { secs: String(item.secs), errored }) : tx('thread.activity.secs_s', { secs: String(item.secs) });
  const calls: RowOf<'tool'>[] = item.lines.map((l, i) => ({
    kind: 'tool', key: item.key + '-' + i, order: i, title: l.verb + ' ' + l.arg, verb: l.verb, arg: l.arg,
    status: l.failed ? tx('thread.activity.errored') : undefined, errored: !!l.failed,
  }));
  return layout === 'column'
    ? <details class="mc-act" key={item.key}>
      <summary>
        <Icon name="chevron-right" size={13} class="chev" />
        <span class="truncate">{item.text}</span>
        <span class="faint num">{secs}</span>
      </summary>
      <ol>{calls.map((call) => columnCall(call))}</ol>
    </details>
    : <div class="msg" key={item.key}>
      <span />
      <details class="tools">
        <summary><Icon name="wrench" size={13} /><span>{item.text} {secs}</span><Icon name="chevron-right" size={14} class="chev" /></summary>
        {calls.map((call) => pageCall(call))}
      </details>
    </div>;
}

// ---- sample rows --------------------------------------------------------------------------
/** What differs between the sample call sites. */
export interface SampleRowOptions {
  now: number;
  /** The label and the jump of a message about a statement. */
  statement?: ((about: number) => { label: string; jump: () => void }) | undefined;
  /** A question of Define; null draws nothing. Without it, a question reads as a note. */
  question?: ((item: ThreadItem) => ComponentChildren | null) | undefined;
  /** The action of a fenced shell block in an agent's message. */
  onCommand?: ((command: string) => void) | undefined;
  /** The requests under a message, or null for none. */
  requests: (ids: Id[]) => ComponentChildren | null;
  /** The request of a request item, or null for none. */
  request: (request: Request) => ComponentChildren | null;
}

/** Maps the sample thread of an agent into rows. */
export function sampleRows(s: State, agentId: Id, options: SampleRowOptions): ThreadRow[] {
  const agent = agentOf(s, agentId); const pid = agent?.project;
  const rows: ThreadRow[] = []; let lastDay: string | null = null;
  const items = threadOf(s, agentId);
  items.forEach((it, order) => {
    const row = sampleRow(s, agent, pid, it, order, options);
    if (!row) return;
    const day = it.ts == null ? null : dayLabel(it.ts, options.now);
    if (day && day !== lastDay) rows.push({ kind: 'day', key: 'd' + it.id, label: day });
    if (day) lastDay = day;
    rows.push(row);
  });
  if (agent && (s.pending[agentId] || agent.state === 'working')) {
    rows.push({ kind: 'working', key: 'working', typing: !!s.pending[agentId], text: agent.activity || tx('thread.sample_rows.working'), agent, name: agent.name });
  }
  return rows;
}

function sampleRow(s: State, agent: Agent, pid: Id | undefined, it: ThreadItem, order: number, options: SampleRowOptions): ThreadRow | null {
  const key = it.id;
  if (it.type === 'user' && !it.from) {
    return {
      kind: 'mine', key, ts: it.ts, files: it.files, context: it.context as string[] | undefined,
      text: it.text ? { mode: 'active', text: it.text, pid } : undefined,
      about: typeof it.about === 'number' && options.statement ? options.statement(it.about) : undefined,
    };
  }
  if (it.type === 'user') {
    const from = agentOf(s, it.from);
    return { kind: 'peer', key, speaker: it.from!, agent: from, name: from?.name ?? '', label: agentLabel(s, from, { withTeam: true }), text: { mode: 'active', text: it.text, pid }, ts: it.ts };
  }
  if (it.type === 'agent') {
    return {
      kind: 'agent', key, speaker: agent.id, agent, name: agent.name, ts: it.ts,
      text: { mode: 'active', text: it.text, pid, onCommand: options.onCommand },
      requests: it.requests?.length ? options.requests(it.requests) : null,
    };
  }
  if (it.type === 'tools') {
    // A source marks an errored call with the status `failed`; the screen names it with the engineering term.
    const errored = it.status === 'failed';
    return {
      kind: 'tool', key, order, title: it.summary ?? '', status: errored ? tx('thread.sample_row.errored') : it.status, errored,
      raw: it.raw, details: it.details, verb: it.verb, arg: it.arg,
    };
  }
  if (it.type === 'activity') {
    return { kind: 'activity', key, text: it.text ?? '', secs: it.secs, lines: (it.lines ?? []) as (ToolLine & ThreadActivityLine)[] };
  }
  if (it.type === 'large') return { kind: 'large', key, item: it };
  if (it.type === 'request') {
    const r = byId(s.requests, it.requestId); const body = r ? options.request(r) : null;
    return body ? { kind: 'request', key, body } : null;
  }
  if (it.type === 'question' && options.question) {
    const body = options.question(it);
    return body ? { kind: 'question', key, body } : null;
  }
  if (it.type === 'note') return { kind: 'note', key, text: it.text ?? '', icon: it.icon || 'dot', tone: it.tone as string | undefined, ts: it.ts };
  return it.text ? { kind: 'note', key, text: it.text, ts: it.ts } : null;
}

/** The properties of the thread of an agent on the Chat screen and in the side panel. */
export function samplePageThread(s: State, agentId: Id, now: number, onOpenThread?: (agent: Id, request: Id) => void) {
  const a = agentOf(s, agentId);
  const opener = (r: Request) => (r.agent === agentId ? null : onOpenThread ? () => onOpenThread(r.agent, r.id) : threadRouteForRequest(s, r));
  const loading = liveMode.on && chatLive.busy('thread:' + agentId);
  // A shell block of any agent's message pastes into the project's terminal, as the lead's does (issue 1556).
  const project = liveMode.on ? undefined : projectOf(s, a.project);
  const rows = sampleRows(s, agentId, {
    now,
    onCommand: project && ((cmd) => { pasteCommand(s, project, cmd); act.setPref('termOpen', true); }),
    requests: (ids) => ids.map((id) => { const r = byId(s.requests, id); return r ? <RequestBlock key={id} s={s} request={r} openThread={opener(r)} /> : null; }),
    request: (r) => <RequestBlock s={s} request={r} openThread={opener(r)} who={r.agent !== agentId} />,
  });
  return {
    rows, layout: 'page' as const, resetKey: agentId, busy: loading, below: openRequests(s, { agent: agentId }).length,
    label: tx('thread.sample_page_thread.thread_with_name', { name: a.name }),
    empty: loading ? tx('thread.sample_page_thread.loading_thread') : tx('thread.sample_page_thread.no_messages'),
  };
}

// Notices and requirements use the same inert prose as the conversation.
export function NoticeAnswer({ text }: { text: string }) {
  return <div class="mc-prose"><Rich mode="inert" text={text} /></div>;
}

// ---- requests of the server ---------------------------------------------------------------
// A request that an agent waits on, from the server's request watch (stage 1, part 2). The card in a
// thread, the Waiting dock, Home and the Questions view draw it from the same parts below.

/** True when a request of the screens came from the server's request watch. */
export const isServerRequest = (r: Request): r is ServerRequest => 'record' in r && !!(r as ServerRequest).record;

/** The words of a standing rule, such as "Commands that start with go test". */
export function ruleText(match: RuleMatch | undefined): string {
  const m = match?.match;
  switch (m?.case) {
    case 'command': return tx('permissions.rule.command');
    case 'commandPrefix': return tx('permissions.rule.command_prefix', { prefix: m.value });
    case 'folder': return m.value ? tx('permissions.rule.folder', { folder: m.value }) : tx('permissions.rule.whole_folder');
    case 'host': return tx('permissions.rule.host', { host: m.value });
    case 'tool': return m.value.server
      ? tx('permissions.rule.tool_of_server', { name: m.value.name, server: m.value.server })
      : tx('permissions.rule.tool', { name: m.value.name });
    default: return '';
  }
}

const ACTION_WORDS: Record<string, string> = {
  read: tx('permissions.action.read'), edit: tx('permissions.action.edit'), execute: tx('permissions.action.execute'),
  fetch: tx('permissions.action.fetch'), tool: tx('permissions.action.tool'), mode: tx('permissions.action.mode'),
  sandbox: tx('permissions.action.sandbox'), personal_file: tx('permissions.action.personal_file'),
};
/** What a permission request asks to do, in a few words. Empty for a question. */
export const requestActionWord = (r: ServerRequest): string => (r.action && ACTION_WORDS[r.action]) || '';

/** The sentence that says how a closed request ended. Empty while it is open. */
export function requestOutcomeText(r: ServerRequest): string {
  if (r.record.answer?.inTerminal) {
    if (r.outcome === 'allowed') return tx('permissions.outcome.allowed_in_terminal');
    if (r.outcome === 'denied') return tx('permissions.outcome.denied_in_terminal');
  }
  const by = answeredBy(r.record);
  switch (r.outcome) {
    case 'allowed': return by === 'lead' ? tx('permissions.outcome.allowed_by_lead') : tx('permissions.outcome.allowed');
    case 'denied': return by === 'lead' ? tx('permissions.outcome.denied_by_lead') : tx('permissions.outcome.denied');
    case 'allowed-by-rule': return by === 'owner' ? tx('permissions.outcome.allowed_by_owner_rule') : tx('permissions.outcome.allowed_by_rule');
    case 'denied-by-rule': return by === 'owner' ? tx('permissions.outcome.denied_by_owner_rule') : tx('permissions.outcome.denied_by_rule');
    case 'refused-by-level': return tx('permissions.outcome.refused_by_level');
    case 'chosen': return tx('permissions.outcome.chosen', { choice: r.answer || '' });
    case 'answered': return tx('permissions.outcome.answered', { answer: r.answer || '' });
    case 'withdrawn': return tx('permissions.outcome.withdrawn');
    case 'turn-ended': return tx('permissions.outcome.turn_ended');
    case 'agent-ended': return tx('permissions.outcome.agent_ended');
    case 'runner-restarted': return tx('permissions.outcome.runner_restarted');
    case 'not-delivered': return tx('permissions.outcome.not_delivered');
    case 'no-active-turn': return tx('permissions.outcome.no_active_turn');
    default: return '';
  }
}

// A group of choices inside a card draws no frame of its own.
const FIELDSET = { border: 0, padding: 0, margin: 0, minWidth: 0 };

/** Runs an answer and keeps its control busy until the server replied. */
function useAnswer(): [boolean, (sent: unknown) => void] {
  const [busy, setBusy] = useState(false);
  return [busy, (sent) => {
    if (!(sent instanceof Promise)) return;
    setBusy(true);
    void sent.finally(() => setBusy(false));
  }];
}

/** What the request is about: the command and its folder, the files, the host or the tool, and the tool's input. */
export function RequestSubject({ r }: { r: ServerRequest }) {
  const part = (label: string, body: ComponentChildren) => <section class="qc-part" key={label}><h5>{label}</h5>{body}</section>;
  const command = r.action === 'execute' || r.command;
  return <>
    {command && part(tx('permissions.subject.command'), r.command
      ? <CodeBox text={r.command} label={tx('permissions.subject.command').toLowerCase()} />
      : <p class="flat">{tx('permissions.subject.no_command')}</p>)}
    {r.folder && part(tx('permissions.subject.folder'), <CodeBox text={r.folder} label={tx('permissions.subject.folder').toLowerCase()} />)}
    {(r.files?.length || r.unresolved) && part(tx('permissions.subject.files'), <>
      {!!r.files?.length && <ul class="srq-files" style="margin:0;padding-left:18px">{r.files.map((f) => <li key={f} class="mono">{f}</li>)}</ul>}
      {r.unresolved && <p class="flat muted">{tx('permissions.subject.unresolved')}</p>}
    </>)}
    {r.host && part(tx('permissions.subject.host'), <p class="flat mono">{r.host}</p>)}
    {r.tool && part(tx('permissions.subject.tool'), <p class="flat mono">
      {r.toolServer ? tx('permissions.subject.tool_of_server', { name: r.tool, server: r.toolServer }) : r.tool}
    </p>)}
    {r.preview && part(tx('permissions.subject.input'), <pre class="code" style="margin:0;white-space:pre-wrap;overflow-wrap:anywhere">{r.preview}</pre>)}
    {r.cut && <p class="flat muted">{tx('permissions.subject.cut')}</p>}
  </>;
}

/** The rule that "always" makes: one choice among the request's rule options. The first is chosen at first. */
export function RuleChoice({ r, value, onChange }: { r: ServerRequest; value: number | undefined; onChange: (id: number) => void }) {
  // No standing rule answers a request for a personal file (stage 2, part 9, sprint J).
  const options = r.action === 'personal_file' ? [] : r.record.ruleOptions;
  if (!options.length) return null;
  if (options.length === 1) return <p class="qc-meta srq-rule"><span>{tx('permissions.rule.label')}</span><b>{ruleText(options[0]!.match)}</b></p>;
  return <fieldset class="srq-rule qc-meta" style={FIELDSET}>
    <legend class="muted" style="padding:0;margin-bottom:4px">{tx('permissions.rule.label')}</legend>
    {options.map((o) => <label key={o.id} class="row" style="gap:6px">
      <input type="radio" name={'srq-rule-' + r.id} checked={(value ?? options[0]!.id) === o.id} onChange={() => onChange(o.id)} />
      <span>{ruleText(o.match)}</span>
    </label>)}
  </fieldset>;
}

/**
 * The answers of an open permission request: Allow and Deny once, each with a menu that answers always for the project
 * with the chosen rule, or the choices of a Mode request.
 */
export function PermissionAnswers({ r, rule, busy, onAnswer, describedBy }: {
  r: ServerRequest; rule: number | undefined; busy: boolean; onAnswer: (option: string) => void; describedBy?: string;
}) {
  if (r.action === 'mode') {
    return <>{(r.options || []).map((o) => <button key={o.id} type="button" class="btn" disabled={busy} aria-describedby={describedBy} onClick={() => onAnswer(o.id)}>
      <Icon name={o.kind === 'allow' ? 'check' : 'x'} size={14} />{o.label}
    </button>)}</>;
  }
  const options = r.record.ruleOptions;
  const chosen = r.action === 'personal_file' ? undefined : rule ?? options[0]?.id;
  const split = (label: string, icon: string, once: string, always: string, alwaysLabel: string, more: string) => <span class="split">
    <button type="button" class="btn" disabled={busy} aria-describedby={describedBy} onClick={() => onAnswer(once)}><Icon name={icon} size={14} />{label}</button>
    {chosen !== undefined && <Menu class="btn split-more" label={more} disabled={busy} trigger={<Icon name="chevron-down" size={14} />}
      items={[{ label: alwaysLabel, onSelect: () => onAnswer(always + ':' + chosen) }]} />}
  </span>;
  return <>
    {split(tx('permissions.answer.allow'), 'check', 'allow', 'always', tx('permissions.answer.always_allow'), tx('permissions.answer.more_allow'))}
    {split(tx('permissions.answer.deny'), 'x', 'deny', 'never', tx('permissions.answer.always_deny'), tx('permissions.answer.more_deny'))}
  </>;
}

export { QuestionForm } from './ui';

/** One request of the server as a card: in a thread, in the Waiting dock and on Home. */
export function ServerRequestCard({ s, r, who = true, openThread }: { s: State; r: ServerRequest; who?: boolean; openThread?: string | null | undefined }) {
  // A question with evidence or a recommendation keeps the same card throughout its lifetime.
  if (briefOfServer(r)) return <RequestBlock s={s} request={r} openThread={openThread} who={who} />;
  const now = useNow();
  const [rule, setRule] = useState<number>();
  const [busy, run] = useAnswer();
  const open = r.status === 'open';
  const isQ = r.kind === 'question';
  const a = agentOf(s, r.agent);
  const about = 'srq-' + r.id;
  const action = requestActionWord(r);
  const outcome = open ? '' : requestOutcomeText(r);
  const made = !open && r.record.rule ? ruleText(r.record.rule.match) : '';
  const label = tx('thread.request.accessible_title', { kind: open ? (isQ ? tx('permissions.card.question') : tx('permissions.card.approval')) : tx('permissions.card.answered'), title: r.title });
  return <section class={cx('req qc srq', r.kind, !open && 'done')} id={'req-' + r.id} tabindex={-1} aria-label={label} aria-busy={busy || undefined}>
    <div class="qc-top">
      <b class="qc-q" id={about}>{r.title || action}</b>
      {open ? <span class={cx('qc-age', now - r.createdAt >= HOUR && 'long')}>{ago(r.createdAt, now)}</span>
        : r.answeredAt != null && <span class="qc-age">{clock(r.answeredAt)}</span>}
    </div>
    {(who || action) && <p class="qc-meta">
      {who && <><Avatar agent={a} s={s} size="sm" status={false} /><span>{agentLabel(s, a, { withTeam: true })}</span></>}
      {action && <span>{action}</span>}
    </p>}
    {isQ && r.body && r.body !== r.title && <div class="qc-sum"><Rich mode="inert" text={r.body} /></div>}
    {!isQ && <RequestSubject r={r} />}
    {open && !isQ && r.action !== 'mode' && <RuleChoice r={r} value={rule} onChange={setRule} />}
    {open && isQ && <QuestionForm key={r.id} r={r} compact />}
    {!open && <p class={cx('qc-outcome', r.status === 'cancelled' ? 'off' : r.answerKind?.startsWith('reject') ? 'no' : 'yes')} role="status">
      <b>{outcome || r.answer}</b>
      {made && <span>{tx('permissions.rule.made', { rule: made })}</span>}
    </p>}
    {!open && isQ && questionFeedback(r).feedback}
    {(open && !isQ || openThread) && <div class="req-actions qc-actions">
      {open && !isQ && <PermissionAnswers r={r} rule={rule} busy={busy} describedBy={about} onAnswer={(o) => run(act.answerRequest(r.id, o))} />}
      {openThread && <a class="btn ghost qc-thread" href={href(openThread)} aria-label={tx('ui.brief_card.open_thread')} aria-describedby={about}>
        <Icon name="message-square" size={14} /><span class="qc-thread-word">{tx('ui.brief_card.open_thread')}</span>
      </a>}
    </div>}
  </section>;
}

/** The request items of a thread from the server, each at its place among the rows. */
function withRequestRows(s: State, rows: ThreadRow[], agentId: string, items: readonly { number: bigint; requestId?: string | undefined; kind: number }[], pinned: Set<string>, wanted: string | null): ThreadRow[] {
  // Only fold a duplicate card when the delivered reply is in this window.
  // A direct link to a request must still land on its full card.
  const delivered = new Set<string>();
  for (const row of rows) {
    if (row.kind !== 'mine' || !row.answer) continue;
    const { id, delivery } = row.answer;
    if (row.answer.prompt && (delivery === MessageDelivery.BEGAN_TURN || delivery === MessageDelivery.STEERED)) delivered.add(id);
    else delivered.delete(id);
  }
  // The request feed includes open cards from outside the loaded window.
  // Key by request so the form survives when its item loads later.
  const cards = new Map<string, { n: bigint; row: ThreadRow }>();
  const add = (r: Request, n: bigint) => {
    if (r.agent !== agentId || pinned.has(r.id) || !isServerRequest(r)) return;
    const card = <ServerRequestCard s={s} r={r} who={false} />;
    const fold = r.status === 'answered' && delivered.has(r.id) && wanted !== 'req-' + r.id;
    const body = fold ? <details class="thread-answered">
      <summary>
        <Icon name="check" size={14} />
        {tx('permissions.card.answered')}
        <span class="truncate">{r.title}</span>
        <Icon name="chevron-right" size={14} class="chev" />
      </summary>
      {card}
    </details> : card;
    cards.set(r.id, { n, row: { kind: 'request', key: 'request-' + r.id, body } });
  };
  for (const r of openRequests(s, { agent: agentId })) if (isServerRequest(r)) add(r, r.record.threadItem);
  for (const item of items) {
    const r = item.kind === ThreadItemKind.REQUEST && item.requestId ? byId(s.requests, item.requestId) : undefined;
    if (r) add(r, item.number);
  }
  if (!cards.size) return rows;
  const numberOf = (row: ThreadRow): bigint | undefined => {
    const digits = /^d?(\d+)$/.exec(row.key)?.[1];
    return digits === undefined ? undefined : BigInt(digits);
  };
  const out = [...rows];
  for (const card of [...cards.values()].sort((a, b) => Number(a.n - b.n))) {
    let at = out.findIndex((row) => row.kind === 'working' || ((n) => n !== undefined && n > card.n)(numberOf(row)));
    if (at === -1) at = out.length;
    out.splice(at, 0, card.row);
  }
  return out;
}

/** Keep one answer form per request. An answered question returns to its original position. */
function WaitingDock({ s, agentId, list, voice, dockBox, viewport, requested }: {
  s: State; agentId: Id; list: ServerRequest[]; voice: VoiceDecision[]; dockBox: RefObject<HTMLDivElement | null>;
  viewport: RefObject<HTMLDivElement | null>; requested: string | null;
}) {
  const [toggle, setToggle] = useState<{ key: string; shown: boolean }>();
  const own = list.filter(r => r.agent === agentId && r.kind === 'question');
  const key = JSON.stringify([requested, ...own.map(r => r.id), ...voice.map(d => d.id)]);
  const shown = toggle?.key === key ? toggle.shown : own.length + voice.length > 0;
  const approvals = list.filter(x => x.kind === 'approval').length + voice.length;
  const questions = list.length + voice.length - approvals;
  const kinds = [questions && tx('mission.dock.count_questions', { count: questions }), approvals && tx('mission.dock.count_approvals', { count: approvals })].filter(Boolean).join(' · ');
  const jump = (r: ServerRequest) => {
    const card = viewport.current?.querySelector<HTMLElement>('#' + CSS.escape('req-' + r.id));
    card?.scrollIntoView({ block: 'center' });
    card?.focus({ preventScroll: true });
  };
  return <div ref={dockBox} class={cx('mc-dock', shown && 'open')} data-waiting-dock>
    <button type="button" class="mc-dock-head" aria-expanded={shown} onClick={() => setToggle({ key, shown: !shown })}>
      <b>{tx('mission.dock.waiting_on_count_answers', { count: list.length + voice.length })}</b>
      <span class="faint">{kinds}</span>
      <span class="grow" />
      <Icon name="chevron-down" size={13} class="chev" />
    </button>
    <div hidden={!shown}>
      {voice.map(d => <VoiceDecisionCard key={d.id} d={d} />)}
      {list.map(r => r.agent === agentId && r.kind === 'approval'
        ? <button type="button" key={r.id} class="btn ghost" onClick={() => jump(r)}>{tx('mission.lead_rows.show_approval')} · {r.title}</button>
        : <ServerRequestCard key={r.id} s={s} r={r} who={r.agent !== agentId}
            openThread={r.agent === agentId ? null : threadRouteForRequest(s, r)} />)}
    </div>
  </div>;
}
