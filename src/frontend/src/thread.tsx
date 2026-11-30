// One component draws every agent conversation on the website: the lead's column of a sample
// project and of a real one, the Chat screen and the side panel. The callers map their items into
// rows, and the component draws the rows in one of two approved layouts. The layout `column` is the
// lead's column, and the layout `page` is the Chat screen and the side panel.
import { Fragment, type ComponentChildren, type VNode } from 'preact';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { agentLabel, agentOf, byId, openRequests, threadOf, threadRouteForRequest } from './data';
import { Icon, clock, cx, dayLabel, live as liveMode } from './lib';
import * as chatLive from './live/chat';
import { Attachments, Avatar, LargeItem, RequestBlock, Rich, ToolBody, type RichProps } from './ui';
import type { Agent, Attachment, Id, Ms, Request, State, ThreadItem, ToolDetail, ToolLine } from './types';
import { t as tx } from './texts';

/** One line of a sample run that already has its own summary. */
export interface ThreadActivityLine { verb: string; arg: string; failed?: boolean | undefined }

/** One row of a thread. Each kind holds the fields that its layouts draw. */
export type ThreadRow = { key: string } & (
  | { kind: 'day'; label: string }
  | {
    kind: 'mine'; text?: RichProps | undefined; files?: Attachment[] | undefined; context?: string[] | undefined; ts?: Ms | undefined;
    /** The statement the message is about, and the jump to it. */
    about?: { label: string; jump: () => void } | undefined;
  }
  | {
    kind: 'agent'; speaker: string; agent: Agent | null | undefined; name: string; text: RichProps; ts?: Ms | undefined;
    /** The requests under the message, as the caller draws them. */
    requests?: ComponentChildren;
    /** A real lead shows the clock under a message without a speaker head too; a sample column does not. */
    everyClock?: boolean | undefined;
  }
  | {
    kind: 'peer'; speaker: string; agent: Agent | null | undefined; name: string; label: string; text: RichProps; ts?: Ms | undefined;
    everyClock?: boolean | undefined;
  }
  | {
    kind: 'tool'; order: number; title: string; status?: string | undefined; errored: boolean;
    raw?: string | undefined; details?: ToolDetail[] | undefined; verb?: string | undefined; arg?: string | undefined;
  }
  | { kind: 'activity'; text: string; secs: unknown; lines: ThreadActivityLine[] }
  | { kind: 'note'; text: string; icon?: string | undefined; tone?: string | undefined; subject?: string | undefined; ts?: Ms | undefined }
  | { kind: 'request'; body: ComponentChildren }
  | { kind: 'question'; body: ComponentChildren }
  | { kind: 'large'; item: ThreadItem }
  | { kind: 'working'; text: string; typing: boolean; agent: Agent | null | undefined; name: string }
  | { kind: 'older'; text: string }
);
type RowOf<K extends ThreadRow['kind']> = Extract<ThreadRow, { kind: K }>;
type Layout = 'column' | 'page';

export interface ThreadViewProps {
  rows: ThreadRow[];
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
}

// The reader follows new rows while within this distance of the end.
const FOLLOW = 60;
const toEnd = (box: HTMLElement, behavior: ScrollBehavior = 'instant') => box.scrollTo({ top: box.scrollHeight, behavior });

export function ThreadView({ rows, layout, center, label, empty, busy, focusId, below = 0, resetKey, real }: ThreadViewProps) {
  const box = useRef<HTMLDivElement>(null); const atEnd = useRef(true); const [away, setAway] = useState(false);
  // The row in the address that the thread has not reached yet. Rows can arrive after the thread opens.
  const pending = useRef<string | null>(null);
  const measure = (el: HTMLElement) => {
    atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < FOLLOW;
    setAway(!atEnd.current);
  };
  // A thread opens at its end. The row in the address is reached once per opening or address change,
  // when it is there or as soon as it arrives; until then the thread follows its end.
  useLayoutEffect(() => {
    const el = box.current; if (!el) return;
    pending.current = focusId || null; atEnd.current = true;
    toEnd(el); measure(el);
  }, [resetKey, focusId]);
  // It follows new rows while the reader is at the end, and stays where the reader is otherwise.
  useLayoutEffect(() => {
    const el = box.current; if (!el) return;
    const target = pending.current ? el.querySelector<HTMLElement>('#' + CSS.escape(pending.current)) : null;
    if (target) {
      pending.current = null;
      target.scrollIntoView({ block: 'center', behavior: 'instant' });
      target.focus({ preventScroll: true });
      measure(el);
    } else if (atEnd.current) toEnd(el);
  });
  // A change of the box's height, such as the decisions above the message box, keeps the end in view.
  useEffect(() => {
    const el = box.current; if (!el) return undefined;
    const observer = new ResizeObserver(() => { if (atEnd.current) toEnd(el); });
    observer.observe(el);
    return () => observer.disconnect();
  }, [resetKey]);
  const column = layout === 'column';
  const shown = rows.some((row) => row.kind !== 'working' && row.kind !== 'older');
  const drawn = draw(rows, layout);
  return <div style="position:relative;display:flex;flex-direction:column;flex:1;min-height:0">
    <div ref={box} class={column ? cx('mc-thread', real && 'mc-lead-thread') : cx('thread', center && 'center')} data-thread-layout={layout}
      onScroll={(e) => measure(e.currentTarget)} tabindex={0} aria-busy={busy || undefined} aria-label={label}>
      {column ? <div class="mc-col">{drawn(shown)}</div> : drawn(shown)}
    </div>
    {away && <button type="button" class="btn sm" style="position:absolute;right:16px;bottom:8px;box-shadow:var(--shadow-1)" onClick={() => { const el = box.current; if (el) toEnd(el, 'smooth'); }}>
      <Icon name="arrow-down" size={13} />
      {below ? tx('thread.thread_view.latest_count_requests_below', { count: below }) : tx('thread.thread_view.latest')}
    </button>}
  </div>;

  function draw(rows: ThreadRow[], layout: Layout) {
    return (shown: boolean): ComponentChildren => {
      const out: ComponentChildren[] = [];
      let speaker: string | null = null;
      // The empty text of a thread with no shown row follows the line of older items.
      let placed = shown;
      const place = () => { if (!placed) out.push(<div class="empty" data-empty key="empty"><strong>{empty}</strong></div>); placed = true; };
      for (let i = 0; i < rows.length; i++) {
        const row = rows[i]!;
        if (row.kind !== 'older') place();
        if (row.kind === 'tool') {
          const run = [row];
          while (rows[i + 1]?.kind === 'tool') run.push(rows[++i] as RowOf<'tool'>);
          out.push(toolRun(run, layout));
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

// ---- the layout `column` ------------------------------------------------------------------
function columnRow(row: ThreadRow, head: boolean): VNode | null {
  switch (row.kind) {
    case 'day': return <div class="day" key={row.key}>{row.label}</div>;
    case 'older': return <div class="mc-note" data-older key={row.key}>{row.text}</div>;
    case 'mine': return <div class="mc-msg mine" key={row.key}>
      {row.about && <button type="button" class="mc-ref" onClick={row.about.jump}>{row.about.label}</button>}
      <div class="mc-prose">
        {row.text && <Rich {...row.text} />}
        <Attachments files={row.files} sent={true} />
        {!!row.context?.length && <div class="row" style="flex-wrap:wrap;gap:4px">{row.context.map((c) => <span class="tag">{c}</span>)}</div>}
      </div>
      {row.ts != null && <time>{clock(row.ts)}</time>}
    </div>;
    case 'agent': case 'peer': return <div class="mc-msg" key={row.key}>
      {head && <div class="mc-who">
        <Avatar agent={row.agent} size="sm" status={false} />
        <b>{row.name}</b>
        {row.ts != null && <time>{clock(row.ts)}</time>}
      </div>}
      <div class="mc-prose"><Rich {...row.text} /></div>
      {row.kind === 'agent' && row.requests && <div class="mc-asks">{row.requests}</div>}
      {!head && row.everyClock && row.ts != null && <time>{clock(row.ts)}</time>}
    </div>;
    case 'activity': return activity(row, 'column');
    case 'note': return <div class={cx('mc-note', row.tone)} key={row.key}>
      {row.icon && <Icon name={row.icon} size={13} />}
      {row.subject ? <span><span>{row.text}</span><span class="mc-lead-subject">{row.subject}</span></span> : <span>{row.text}</span>}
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
    case 'older': return <div class="mc-note" data-older key={row.key}>{row.text}</div>;
    case 'mine': return <div class="msg mine" key={row.key}>
      <div class="meta">{row.ts != null && <time>{clock(row.ts)}</time>}</div>
      <div class="body">
        {row.about && <button type="button" class="mc-ref" onClick={row.about.jump}>{row.about.label}</button>}
        {row.text && <Rich {...row.text} />}
        <Attachments files={row.files} sent={true} />
        {!!row.context?.length && <div class="row" style="flex-wrap:wrap;gap:4px">{row.context.map((c) => <span class="tag">{c}</span>)}</div>}
      </div>
    </div>;
    case 'agent': return <div class="msg" key={row.key}>
      <Avatar agent={row.agent} status={false} />
      <div class="meta"><span class="who">{row.name}</span>{row.ts != null && <time>{clock(row.ts)}</time>}</div>
      <div class="body"><Rich {...row.text} /></div>
      {row.requests && <div class="req-stack">{row.requests}</div>}
    </div>;
    case 'peer': return <div class="msg peer" key={row.key}>
      <Avatar agent={row.agent} status={false} />
      <div class="meta"><span class="who">{row.label}</span>{row.ts != null && <time>{clock(row.ts)}</time>}</div>
      <div class="body"><Rich {...row.text} /></div>
    </div>;
    case 'activity': return activity(row, 'page');
    case 'note': return <div class="day" key={row.key} style="text-transform:none;letter-spacing:0">{row.text}{row.ts != null && <> · {clock(row.ts)}</>}</div>;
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

// ---- tool calls ---------------------------------------------------------------------------
// Consecutive calls fold into one run, keyed by its first call, so a new call does not remount it.
// A run of one shows its call's title and status word. A run that becomes two starts closed.
// The latest call is the one with the highest item number. A title is a value of the text and is never parsed.
function toolRun(run: RowOf<'tool'>[], layout: Layout): VNode {
  const first = run[0]!;
  if (run.length === 1) return layout === 'column' ? columnSingle(first) : pageSingle(first);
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
      <ol>{run.map((call) => columnCall(call))}</ol>
    </details>
    : <div class="msg" key={'run-' + first.key}>
      <span />
      <details class="tools">
        <summary><Icon name="wrench" size={13} /><span>{line}</span><Icon name="chevron-right" size={14} class="chev" /></summary>
        {run.map((call) => pageCall(call))}
      </details>
    </div>;
}

const hasBody = (call: RowOf<'tool'>) => !!call.raw || !!call.details?.length;

// One call in the open list of the column: the verb of a sample call, the title or the argument, and the status word.
function columnCall(call: RowOf<'tool'>): VNode {
  const what = call.arg ?? call.title;
  return <li key={call.key} class={cx(call.errored && 'failed')}>
    <b>{call.verb}</b>
    {hasBody(call)
      ? <details class="mc-call">
        <summary><Icon name="chevron-right" size={12} class="chev" /><span>{what}</span></summary>
        <div class="mc-act-old"><ToolBody raw={call.raw} details={call.details} /></div>
      </details>
      : <span>{what}</span>}
    <i>{call.status}</i>
  </li>;
}

function columnSingle(call: RowOf<'tool'>): VNode {
  if (!hasBody(call)) {
    return <div class="mc-act mc-lead-tool" key={'one-' + call.key}>
      <Icon name="wrench" size={13} />
      <span>{call.title}</span>
      <span class={call.errored ? 'error-text' : 'faint'}>{call.status}</span>
    </div>;
  }
  return <details class="mc-act" key={'one-' + call.key}>
    <summary>
      <Icon name="chevron-right" size={13} class="chev" />
      <span class="truncate">{call.title}</span>
      <span class={call.errored ? 'error-text' : 'faint'}>{call.status}</span>
    </summary>
    <div class="mc-act-old"><ToolBody raw={call.raw} details={call.details} /></div>
  </details>;
}

// One call in the list of the page: a line with the title and the status, which opens when the call has a body.
// The page draws the title only; the verb has its own column in the layout `column`.
function pageCall(call: RowOf<'tool'>, icon = false): VNode {
  const line = <>
    {icon && <Icon name="wrench" size={13} />}
    <span class="grow truncate">{call.title}</span>
    <span class={cx('res', call.errored && 'del')}>{call.status}</span>
  </>;
  return hasBody(call)
    ? <details class="tool-call" key={call.key}>
      <summary class="tool-line">{line}<Icon name="chevron-right" size={14} class="chev" /></summary>
      <ToolBody raw={call.raw} details={call.details} />
    </details>
    : <div class="tool-line" key={call.key}>{line}</div>;
}

function pageSingle(call: RowOf<'tool'>): VNode {
  return <div class="msg" key={'one-' + call.key}><span /><div class="tools">{pageCall(call, true)}</div></div>;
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
  const rows = sampleRows(s, agentId, {
    now,
    requests: (ids) => ids.map((id) => { const r = byId(s.requests, id); return r ? <RequestBlock key={id} s={s} request={r} openThread={opener(r)} /> : null; }),
    request: (r) => <RequestBlock s={s} request={r} openThread={opener(r)} who={r.agent !== agentId} />,
  });
  return {
    rows, layout: 'page' as const, resetKey: agentId, busy: loading, below: openRequests(s, { agent: agentId }).length,
    label: tx('thread.sample_page_thread.thread_with_name', { name: a.name }),
    empty: loading ? tx('thread.sample_page_thread.loading_thread') : tx('thread.sample_page_thread.no_messages'),
  };
}
