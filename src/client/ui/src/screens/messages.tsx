import { RunMode } from '@lgtm/api/harness_settings';
// The Messages tab and the Agents tab.
// Messages is the board the agents post on: team channels, the leads channel and direct
// messages. The owner reads all of it and can post. Agents is the roster, sorted by situation.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import {
  Icon, cx, ago, clock, dayLabel, useNow, store, go, swap, href, MIN, persist, remember, useQuery,
} from '../lib';
import {
  agentOf, teamOf, teamName, workerArchive, agentsOfProject, agentStatus, byId, routeForAgent, routeForRequest,
  requestLabel, taskByLabel, HARNESSES, permissionModesOf, machineOf, agentLabel, KIND_LABEL, taskPath, CONTEXT_WARN_PERCENT, } from '../data';
import * as act from '../actions';
import * as work from '../server/work-records';
import { agentChoicesPending, agentLevelPending, setAgentChoicesOnServer } from '../server/agent-actions';
import { agentChoiceMenus, placeOf, retainedAgent, workerStateWord } from '../server/agent-records';
import { permissionMode } from '../server/requests';
import { captureSession } from '../server/sync';
import { agentFailure } from './chat';
import { Avatar, OwnerAvatar, Rich, Menu, Empty, ListResizer, type MenuItem } from '../ui';
import type { ComponentChildren, VNode } from 'preact';
import type { Agent, Channel, Id, Post as BoardPost, Project, Request, Route, State } from '../types';
import { t as tx } from '../texts';
import { LABEL_IN_TEXT } from '../labels';
import { AssignmentLabel, heldTask, WorkLabel } from '../work-label';

// ---- vocabulary -------------------------------------------------------------------
const POST_KINDS: Record<string, { label: string; icon: string }> = {
  question: { label: tx('messages.post_kinds.question'), icon: 'circle-help' },
  blocked: { label: tx('messages.post_kinds.blocked'), icon: 'circle-alert' },
  handoff: { label: tx('messages.post_kinds.handoff'), icon: 'forward' },
  done: { label: tx('messages.post_kinds.done'), icon: 'circle-check' },
  decision: { label: tx('messages.post_kinds.decision'), icon: 'milestone' },
  note: { label: tx('messages.post_kinds.note'), icon: 'message-square' },
};
// The server's Message board has two more kinds: a request, and an answer to another post.
POST_KINDS.request = { label: tx('board.messages.kind_request'), icon: 'clipboard-list' };
POST_KINDS.answer = { label: tx('board.messages.kind_answer'), icon: 'corner-down-right' };
const SERVER_KIND_ORDER = ['question', 'request', 'blocked', 'handoff', 'done', 'decision', 'answer', 'note'];
/** Whether the Message board shows the server's records. */
const WORK_STATES: Record<string, string> = { ready: tx('messages.work_state.ready'), reviewing: tx('messages.work_state.reviewing'), off: tx('messages.work_state.off'), assigned: tx('messages.work_state.assigned'), working: tx('messages.work_state.working'), waiting: tx('messages.work_state.waiting'), done: tx('messages.work_state.done') };
// ---- reads --------------------------------------------------------------------------
const repliesOf = (s: State, p: BoardPost): BoardPost[] => s.posts.filter((x) => x.replyTo === p.id).sort((a, b) => a.ts - b.ts);
interface ReplyState { answered: boolean; outcome?: string | undefined; stalled?: boolean }
function replyState(s: State, p: BoardPost, now: number): ReplyState | null {
  if (p.action !== 'needs-reply') return null;
  // The server says whether a post waits: an addressee answered it, or the owner closed it.
  return { answered: !!p.outcome, outcome: p.outcome };
}
const who = (s: State, id: Id): Agent | null => (id === 'owner' ? null : agentOf(s, id));
const whoName = (s: State, id: Id, wide: boolean): string => (id === 'owner' ? tx('messages.who_name.you') : id.startsWith('service:') ? id.slice(8) : agentOf(s, id) ? agentLabel(s, agentOf(s, id), { withTeam: wide }) : id);
function channelLabel(s: State, ch: Channel): string {
  if (ch.kind === 'dm') return ch.members.map((m) => whoName(s, m, true)).join(' and ');
  return ch.name!;
}
// The short form for the channel list: same-team pairs drop the team, leads are named by area.
function channelShort(s: State, ch: Channel): string | null {
  if (ch.kind !== 'dm') return ch.name;
  const ms = ch.members.map((m) => agentOf(s, m));
  if (ms.some((m) => !m)) return ch.members.map((id) => whoName(s, id, true)).join(', ');
  const t = teamOf(s, ms[0]?.team) as ReturnType<typeof teamOf> | undefined;
  const same = t && ms.every((m) => m.team === t.id);
  if (same) {
    const names = ms.map((m) => m.name).join(', ');
    return t.area ? tx('messages.channel_context.names_and_area', { names, area: t.area }) : names;
  }
  return ms.map((m) => { const mt = m.team ? teamOf(s, m.team) : undefined; return m.role === 'team-lead' && mt && mt.area ? tx('messages.channel_context.area_lead', { area: mt.area }) : m.name; }).join(', ');
}
function channelAbout(s: State, ch: Channel): string {
  const lead = ch.kind === 'team' ? agentOf(s, work.wireChannel(ch.id)?.leadAgentId) : undefined;
  return ch.kind === 'leads' ? tx('messages.channel_about.the_project_lead_and_every_team')
    : ch.kind === 'team' ? (lead ? tx('board.messages.team_of', { lead: lead.name }) : ch.name || '')
    : privateOnServer(s, ch) ? tx('messages.channel_about.need_to_know_readable_by_these_two_and_you') : tx('messages.post.direct_message');
  
}
// A team's need-to-know on a server, from the teams watch (stage 2, part 9, sprint I). A team channel belongs to the team
// that its lead leads. A direct message is private when its agents are of one need-to-know team. The owner reads it all.
const serverChannelTeam = (ch: Channel) => {
  const lead = work.wireChannel(ch.id)?.leadAgentId;
  return lead ? work.teamsOfProject(ch.project).find((t) => !t.deleted && t.leadAgentId === lead) : undefined;
};
function privateOnServer(s: State, ch: Channel): boolean {
  if (ch.kind !== 'dm' || ch.members.length < 2) return false;
  const teams = ch.members.map((m) => byId(s.agents, m)?.team);
  const t = teams[0];
  return !!t && teams.every((x) => x === t) && !!work.wireTeam(ch.project, t)?.needToKnow;
}
const isPrivate = (s: State, ch: Channel): boolean => { return privateOnServer(s, ch); };
const unreadOf = (s: State, ch: Channel): number => work.wireChannel(ch.id)?.ownerUnread ?? 0;
const waitingIn = (s: State, ch: Channel, now: number): BoardPost[] => s.posts.filter((p) => p.channel === ch.id && replyState(s, p, now)?.answered === false);
// Task and sprint labels in a post become links.
function linkify(s: State, pid: Id, text: string): string {
  return text.replace(LABEL_IN_TEXT, (m) => {
    const t = taskByLabel(s, pid, m); if (t) return `[[task:${t.id}|${m}]]`;
    const sp = s.sprints.find((x) => x.project === pid && x.label === m);
    return sp ? `[[sprint:${sp.id}|${m}]]` : m;
  });
}

// ---- writes -------------------------------------------------------------------------
const setClosed = (id: Id, closed: boolean) => work.setPostAnswered(id, closed);
const closeBusy = (id: Id): boolean => work.workBusy('close-post:' + id);

function confirmPurgePost(postId: Id): void {
  act.confirm({
    title: tx('messages.post.purge_title'),
    body: tx('messages.post.purge_body'),
    action: tx('messages.post.purge'),
    pendingLabel: tx('messages.post.purging'),
    waitForReply: true,
    onConfirm: () => work.purgePost(postId),
  });
}

// ---- Messages: small parts ------------------------------------------------------------
function KindTag({ kind }: { kind: string }) {
  const k = POST_KINDS[kind] || POST_KINDS.note!;
  return <span class={cx('pk', kind)}><Icon name={k.icon} size={12} />{k.label}</span>;
}
function Face({ s, id, size }: { s: State; id: Id; size?: string }) { return id === 'owner' ? <OwnerAvatar s={s} size={size} /> : <Avatar agent={who(s, id)} s={s} size={size} />; }
function ReplyWord({ s, p, now }: { s: State; p: BoardPost; now: number }) {
  const st = replyState(s, p, now);
  if (p.kind === 'answer') return null;
  if (p.action === 'action') return <span class="delivery waiting">{tx('messages.reply_word.action')}</span>;
  if (!st) return <span class="delivery fyi" data-tip={tx('messages.reply_word.for_reading_it_wakes_nobody')} data-tip-side="top">{tx('messages.reply_word.fyi')}</span>;
  if (st.answered) return <span class="delivery answered">
    <Icon name="check" size={12} />
    {(({ withdrawn: tx('messages.reply_word.withdrawn'), unanswerable: tx('messages.reply_word.unanswerable'), answered: tx('messages.reply_word.answered') } as Record<string, string>)[p.outcome!] || tx('messages.reply_word.closed'))}
  </span>;
  return <span class={cx('delivery waiting', st.stalled && 'stalled')}>
    <Icon name={st.stalled ? 'triangle-alert' : 'reply'} size={12} />
    {st.stalled ? (tx('messages.reply_word.no_reply_for') + " ") : (tx('messages.reply_word.needs_reply') + " ")}
    {p.ts == null ? '' : ago(p.ts, now)}
  </span>;
}

interface PostProps { s: State; p: BoardPost; ch: Channel; pid: Id; now: number; grouped?: boolean | null; selected?: boolean | null | undefined; onThread?: (p: BoardPost) => void; showChannel?: boolean; unread?: boolean }
function Post({ s, p, ch, pid, now, grouped, selected, onThread, showChannel, unread }: PostProps) {
  const wide = ch.kind !== 'team'; const a = who(s, p.from);
  const taskId = typeof p.task === 'string' ? p.task : undefined;
  const task = taskId ? byId(s.tasks, taskId) : undefined;
  const replies = onThread ? repliesOf(s, p) : []; const last = replies[replies.length - 1];
  const st = replyState(s, p, now); const req = p.request ? byId(s.requests, p.request) : undefined;
  const reqOpen = req && req.status === 'open';
  const plain = (p.kind === 'note' || false) && !p.to.length && !taskId; // a plain note needs no tag line
  return <article class={cx('post', grouped && 'grouped', selected && 'selected', st && !st.answered && 'open', st?.stalled && 'stalled')} id={'post-' + p.id}>
    <div class="post-face">{grouped ? <time class="post-time">{p.ts == null ? '' : clock(p.ts)}</time> : <Face s={s} id={p.from} />}</div>
    <div class="post-main">
      {!grouped && <header class="post-meta">
        {a ? <a class="who" href={href(routeForAgent(s, a))}>{a.name}</a> : <span class="who">{whoName(s, p.from, false)}</span>}
        <time title={p.ts == null ? '' : new Date(p.ts).toLocaleString()}>{p.ts == null ? '' : clock(p.ts)}</time>
        {showChannel && <a class="in-ch" href={href(`/p/${pid}/message-board/${ch.id}`)}>{ch.kind === 'dm' ? tx('messages.post.direct_message') : '#' + ch.name}</a>}
        <ReplyWord s={s} p={p} now={now} />
        {unread && <span class="badge">{tx('board.messages.new')}</span>}
      </header>}
      {plain ? null : <div class="post-tags">
        {!plain && <KindTag kind={p.kind} />}
        {p.to.length > 0 && <span class="to truncate"><Icon name="arrow-right" size={11} />{p.to.map((id) => whoName(s, id, wide)).join(', ')}</span>}
        {taskId && <a class="link mono" href={href(task ? taskPath(task) : `/p/${pid}/task/${taskId}`)} title={task?.title}>
          <Icon name="list-checks" size={11} />{task?.label || tx('board.messages.task')}
        </a>}
        {p.wakeRefused && <span class="delivery waiting stalled" role="status">{tx('messages.reply_word.refused')}</span>}
        {grouped && <ReplyWord s={s} p={p} now={now} />}
      </div>}
      <div class="row">
        <div class="post-text grow"><Rich mode="active" text={linkify(s, pid, p.text)} pid={pid} /></div>
        {!work.wirePost(p.id)?.purged && <button type="button" class="icon-btn sm" aria-label={tx('messages.post.purge')} data-tip={tx('messages.post.purge')} data-tip-side="top" onClick={() => confirmPurgePost(p.id)}>
          <Icon name="trash-2" size={14} />
        </button>}
      </div>
      {(p.blocks || req) && p.kind !== 'done' && <div class={cx('post-block', reqOpen && 'needs-you')}>
        <Icon name={reqOpen ? 'bell-ring' : 'lock'} size={13} />
        {p.blocks && <span>{(tx('messages.post.blocks') + " ")}<Rich mode="active" text={linkify(s, pid, p.blocks)} pid={pid} /></span>}
        {req && <a class="link" href={href(routeForRequest(s, req))}>
          {reqOpen ? tx('messages.post.kind_label_waits_for_you_title', { kind_label: KIND_LABEL[req.kind], title: req.title }) : `${KIND_LABEL[req.kind]} ${String(req.answer || 'answered').toLowerCase()}: ${req.title}`}
        </a>}
        {!req && st && !st.answered && <span class="muted">{tx('messages.post.unclaimed')}</span>}
      </div>}
      {p.kind === 'done' && reqOpen && <div class="post-block needs-you">
        <Icon name="bell-ring" size={13} />
        <a class="link" href={href(routeForRequest(s, req!))}>{(tx('messages.post.kind_label_waits_for_you', { kind_label: KIND_LABEL[req!.kind] }) + " ")}{req!.title}</a>
      </div>}
      {replies.length > 0 && <button type="button" class="post-replies" onClick={() => onThread?.(p)}>
        <span class="avatar-stack">
          {[...new Set(replies.map((r) => r.from))].slice(0, 3).map((id) => <Face key={id} s={s} id={id} size="sm" />)}
        </span>
        <b>{tx('messages.post.count_replies', { count: replies.length })}</b>
        <span class="snip truncate">{whoName(s, last!.from, wide)}: {last!.text}</span>
        <span class="when">{ago(last!.ts, now)}</span>
        <Icon name="chevron-right" size={13} />
      </button>}
    </div>
    {onThread && <div class="post-acts">
      <button type="button" class="icon-btn sm" aria-label={tx('messages.post.reply_in_thread')} data-tip={tx('messages.post.reply_in_thread')} data-tip-side="top" onClick={() => onThread?.(p)}>
        <Icon name="reply" size={14} />
      </button>
      {st && <button type="button" class="icon-btn sm" aria-label={st.answered ? tx('messages.post.reopen') : tx('messages.post.mark_as_answered')} data-tip={st.answered ? tx('messages.post.reopen') : tx('messages.post.mark_as_answered')} data-tip-side="top" onClick={() => setClosed(p.id, !p.closed)} aria-busy={closeBusy(p.id)} disabled={(closeBusy(p.id)) || (st.answered && !p.closed)}>
        <Icon name={p.closed ? 'rotate-ccw' : 'check'} size={14} />
      </button>}
      {a && <a class="icon-btn sm" aria-label={tx('messages.post.open_chat_with_name', { name: a.name })} data-tip={tx('messages.post.open_chat')} data-tip-side="left" href={href(routeForAgent(s, a))}>
        <Icon name="message-square" size={14} />
      </a>}
    </div>}
  </article>;
}

// The owner's composer on the board: a kind, who it is for, and whether it needs a reply.
// On the server's Message board a post may also name a task of the project.
function PostComposer({ s, ch, parent, placeholder }: { s: State; ch: Channel; parent?: BoardPost; placeholder?: string }) {
  const replyTo = parent?.id;
  const author = parent && parent.from !== 'owner' && ch.members.includes(parent.from) ? parent.from : undefined;
  const canAnswer = !!(author && parent?.to.includes('owner') && replyState(s, parent, Date.now())?.answered === false);
  const archived = ch.archived === true;
  const key = 'board:' + (replyTo || ch.id); const subject = 'post:' + (replyTo || ch.id);
  const [text, setText] = useState(s.drafts[key] || '');
  const [kind, setKind] = useState('note');
  const [action, setAction] = useState('fyi');
  const initialTo = author ? [author] : ch.members.length === 1 ? ch.members : [];
  const [to, setTo] = useState<Id[]>(initialTo);
  const single = action !== 'fyi';
  const invalidTarget = single && (to.length !== 1 || !ch.members.includes(to[0]!));
  const staleAnswer = kind === 'answer' && !canAnswer;
  const selectKind = (value: string) => {
    setKind(value);
    if (value === 'answer' && author) setTo([author]);
    setAction(value === 'question' || value === 'request' ? 'needs-reply' :
      value === 'handoff' || value === 'blocked' ? 'action' : 'fyi');
  };
  const [taskId, setTask] = useState<Id | null>(null);
  const ta = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => { const el = ta.current; if (!el) return; el.style.height = 'auto'; el.style.height = Math.min(160, el.scrollHeight) + 'px'; }, [text]);
  const set = (v: string) => { setText(v); act.setDraft(key, v); };
  const sending = work.workBusy(subject);
  const off = s.conn.status !== 'live' || sending || archived;
  const send = async () => {
    if (off || !text.trim() || invalidTarget || staleAnswer) return;
    const reply = await work.createPost(subject, {
        projectId: ch.project, channelId: ch.id, toAgentIds: to, kind, text: text.trim(), needsReply: action === 'needs-reply',
        actionRequired: action === 'action', replyToPostId: replyTo, taskId: taskId ?? undefined,
      });
    if (reply) {
      set(''); setTask(null); setKind('note'); setAction('fyi'); setTo(initialTo);
    }
  };
  const members = ch.members.map((m) => agentOf(s, m)).filter((m): m is Agent => !!m);
  const everyone = ch.kind === 'dm' ? tx('messages.post_composer.both') : tx('messages.post_composer.everyone_here');
  const toLabel = to.length ? to.map((id) => whoName(s, id, ch.kind !== 'team')).join(', ') : invalidTarget ? tx('messages.post_composer.choose_one') : ch.members.length === 1 ? whoName(s, ch.members[0]!, true) : everyone;
  const kinds = SERVER_KIND_ORDER.filter((value) => value !== 'answer' || canAnswer);
  const toggle = () => setAction(action !== 'needs-reply' ? 'needs-reply' : 'action');
  const tasks = s.tasks.filter((t) => t.project === ch.project && t.state !== 'dropped');
  const chosen = taskId ? byId(s.tasks, taskId) : undefined;
  return <div class="composer board-composer">
    <label class="sr" for={'pc-' + key}>{tx('messages.post_composer.post_to_channel_label_enter_sends', { channel_label: channelLabel(s, ch) })}</label>
    <textarea ref={ta} id={'pc-' + key} rows={1} placeholder={archived ? tx('messages.post_composer.archived_channel_its_history_is_kept') : placeholder || (ch.kind === 'dm' ? tx('messages.post_composer.post_into_this_direct_message') : tx('messages.post_composer.post_to_name', { name: String(ch.name) }))} value={text} disabled={off} onInput={(e) => set(e.currentTarget.value)} onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); } }} />
    <div class="tools-row">
      <Menu class="pick" side="top" label={tx('messages.post_composer.kind_of_post')} trigger={<>
        <Icon name={POST_KINDS[kind]!.icon} size={13} />
        <span>{POST_KINDS[kind]!.label}</span>
        <Icon name="chevron-down" size={12} />
      </>} items={[{ heading: tx('messages.post_composer.kind_of_post') }, ...kinds.map((k) => ({ label: POST_KINDS[k]!.label, icon: POST_KINDS[k]!.icon, checked: k === kind, onSelect: () => selectKind(k) }))]} />
      {kind === 'answer' ? <span class="truncate">{toLabel}</span> :
        <Menu class="pick" side="top" label={tx('messages.post_composer.recipients')} trigger={<><Icon name="at-sign" size={13} /><span>{toLabel}</span><Icon name="chevron-down" size={12} /></>} items={[
          { heading: tx('messages.post_composer.addressed_to') },
          ...(!single && !parent && ch.members.length > 1 ? [{ label: everyone, checked: !to.length, onSelect: () => setTo([]) }, { sep: true as const }] : []),
          ...members.map((m) => ({ label: agentLabel(s, m, { withTeam: ch.kind !== 'team' }), sub: agentStatus(s, m).word,
            checked: to.includes(m.id), onSelect: () => setTo(single || parent || ch.members.length === 1 ? [m.id] : to.includes(m.id) ? to.filter((x) => x !== m.id) : [...to, m.id]) })),
        ]} />}
      <Menu class="pick" side="top" label={tx('board.messages.task_of_the_post')} trigger={<>
        <Icon name="list-checks" size={13} />
        <span class="truncate">{chosen ? chosen.label : tx('board.messages.no_task')}</span>
        <Icon name="chevron-down" size={12} />
      </>} items={[{ heading: tx('board.messages.task_of_the_post') }, { label: tx('board.messages.no_task'), checked: !taskId, onSelect: () => setTask(null) }, { sep: true },
          ...tasks.map((t) => ({ label: <WorkLabel number={t.label} title={t.title} />, checked: t.id === taskId, onSelect: () => setTask(t.id) }))]} />
      {staleAnswer ? <span role="status">{tx('messages.post_composer.already_closed')}</span> :
        invalidTarget ? <span role="status">{tx('messages.post_composer.choose_one')}</span> :
        (['request', 'handoff', 'blocked'].includes(kind)) ?
          <button type="button" class="pick" aria-pressed={action === 'needs-reply'} onClick={toggle}
            data-tip={action === 'needs-reply' ? tx('messages.post_composer.stays_open_until_someone_answers') : tx('messages.post_composer.act_without_reply')} data-tip-side="top">
            <Icon name={action === 'needs-reply' ? 'reply' : 'forward'} size={13} />
            <span>{action === 'needs-reply' ? tx('messages.post_composer.needs_reply') : tx('messages.reply_word.action')}</span>
          </button> :
        kind === 'question' ? <span>{tx('messages.post_composer.needs_reply')}</span> :
        kind === 'answer' ? null : <span data-tip={tx('messages.post_composer.for_reading_only')}>{tx('messages.board.fyi')}</span>}
      <button type="button" class="send" aria-label={tx('messages.post_composer.post')} aria-busy={sending} disabled={!text.trim() || off || invalidTarget || staleAnswer} onClick={send}>
        <Icon name={sending ? 'loader-circle' : 'arrow-up'} size={15} />
      </button>
    </div>
  </div>;
}

// ---- Messages: the three columns ------------------------------------------------------
function ChannelList({ s, project, channels, current, now }: { s: State; project: Project; channels: Channel[]; current: Id | undefined; now: number }) {
  const base = `/p/${project.id}/message-board/`;
  const waitingAll = channels.reduce((n, c) => n + waitingIn(s, c, now).length, 0);
  const row = (c: Channel) => {
    const unread = c.id === current ? 0 : unreadOf(s, c); const wait = waitingIn(s, c, now);
    return <a key={c.id} class={cx('ch-row', unread > 0 && 'unread')} aria-current={c.id === current ? 'page' : undefined} href={href(base + c.id)} title={c.kind === 'dm' ? `${channelLabel(s, c)}. ${channelAbout(s, c)}` : channelAbout(s, c)}>
      {c.kind === 'dm' ? <span class="dm-pair" aria-hidden="true">
        {c.members.slice(0, 2).map((m, i) => <>{i > 0 && <i class="dm-dash" />}<Avatar key={m} agent={agentOf(s, m)} size="sm" status={false} /></>)}
      </span> : <Icon name={c.kind === 'leads' ? 'megaphone' : 'hash'} size={14} class="ch-icon" />}
      <span class="label truncate">{channelShort(s, c)}</span>
      {c.archived && <span class="badge">{tx('messages.channel_list.archived')}</span>}
      {isPrivate(s, c) && <Icon name="lock" size={11} class="faint" />}
      {wait.length > 0 && <span class={cx('ch-wait', false)} title={tx('messages.channel_list.count_posts_waiting_for_a_reply', { count: wait.length })}>
        <Icon name="reply" size={12} />
        {wait.length}
      </span>}
      {unread > 0 && <span class="count info">{unread}</span>}
    </a>;
  };
  const chans = channels.filter((c) => c.kind !== 'dm'); const dms = channels.filter((c) => c.kind === 'dm');
  return <nav class="mb-list" aria-label={tx('messages.channel_list.channels')}>
    <a class="ch-row all" aria-current={current === 'waiting' ? 'page' : undefined} href={href(base + 'waiting')}>
      <Icon name="inbox" size={14} class="ch-icon" />
      <span class="label truncate">{tx('messages.channel_list.waiting_for_a_reply')}</span>
      {waitingAll > 0 && <span class="count warn">{waitingAll}</span>}
    </a>
    <h3>{tx('messages.channel_list.channels')}</h3>
    {chans.map(row)}
    {dms.length > 0 && <><h3>{tx('messages.channel_list.direct_messages')}</h3>{dms.map(row)}</>}
  </nav>;
}

function ThreadPane({ s, root, ch, pid, now, onClose, onThread }: { onThread: (p: BoardPost) => void; s: State; root: BoardPost; ch: Channel; pid: Id; now: number; onClose: () => void }) {
  const parent = root.replyTo && byId(s.posts, root.replyTo);
  const replies = repliesOf(s, root); const st = replyState(s, root, now); const end = useRef<HTMLDivElement>(null);
  useEffect(() => { end.current?.scrollIntoView({ block: 'end' }); }, [replies.length, root.id]);
  return <aside class="mb-thread" aria-label={tx('messages.thread_pane.thread')}>
    <header class="mb-head">
      <button type="button" class="icon-btn sm back-btn" aria-label={tx('messages.thread_pane.back_to_the_channel')} onClick={onClose}>
        <Icon name="arrow-left" size={15} />
      </button>
      <h2>{tx('messages.thread_pane.thread')}</h2>
      <span class="muted truncate">{ch.kind === 'dm' ? tx('messages.thread_pane.direct_message') : '#' + ch.name}</span>
      <span class="grow" />
      {st && <button type="button" class="btn sm" onClick={() => setClosed(root.id, !root.closed)} aria-busy={closeBusy(root.id)} disabled={(closeBusy(root.id)) || (st.answered && !root.closed)}>
        <Icon name={root.closed ? 'rotate-ccw' : 'check'} size={13} />
        {root.closed ? tx('messages.thread_pane.reopen') : st.answered ? tx('messages.thread_pane.answered') : tx('messages.thread_pane.mark_answered')}
      </button>}
      <button type="button" class="icon-btn sm close-btn" aria-label={tx('messages.thread_pane.close_thread')} onClick={onClose}><Icon name="x" size={15} /></button>
    </header>
    <div class="mb-scroll">
      {parent && <button type="button" class="link" onClick={() => onThread(parent)}>{tx('messages.thread_pane.parent')}</button>}
      <Post s={s} p={root} ch={ch} pid={pid} now={now} />
      <div class="thread-sep"><span>{replies.length ? tx('messages.thread_pane.count_replies', { count: replies.length }) : tx('messages.thread_pane.no_replies')}</span></div>
      {replies.map((r) => <Post key={r.id} s={s} p={r} ch={ch} pid={pid} now={now} onThread={onThread} />)}
      {st && !st.answered && <p class={cx('thread-wait', st.stalled && 'stalled')}>
        <Icon name={st.stalled ? 'triangle-alert' : 'clock'} size={13} />
        {root.to.length ? tx('messages.thread_pane.waiting_ago_for_and', { ago: ago(root.ts, now), and: root.to.map((id) => whoName(s, id, ch.kind !== 'team')).join(' and ') }) : tx('messages.thread_pane.waiting_ago_for_a_reply', { ago: ago(root.ts, now) })}
      </p>}
      <div ref={end} />
    </div>
    <div class="mb-compose"><PostComposer key={root.id} s={s} ch={ch} parent={root} placeholder={tx('messages.thread_pane.reply_in_this_thread')} /></div>
  </aside>;
}

export function MessagesTab({ s, project, route }: { s: State; project: Project; route: Route }) {
  const now = useNow(20_000); const pid = project.id;
  // The server's Message board, and the project's tasks that its posts name.
  work.useMessages(s, pid);
  work.useBoard(s, { projectId: pid });
  work.useTeams(s, pid);
  const channels = s.channels.filter((c) => c.project === pid);
  // The search and the filters are in the address, so Back returns to them. Another channel starts without them.
  const [qv, setQ] = useQuery('q'); const [kind, setKind] = useQuery('kind'); const [from, setFrom] = useQuery('from'); const [oq, setOq] = useQuery('open');
  const q = qv || ''; const onlyOpen = oq === '1'; const setOnlyOpen = (v: boolean) => setOq(v ? '1' : null);
  // A direct link to a post opens the post's thread in its channel.
  const linked = route.parts[3] === 'post' ? byId(s.posts, route.parts[4]) : undefined;
  useEffect(() => { if (linked) swap(`/p/${pid}/message-board/${linked.channel}?t=${linked.id}`); }, [linked?.id]);
  const curId = route.parts[3] || (channels[0] && channels[0].id);
  const virtual = curId === 'waiting'; const ch = virtual ? null : byId(channels, curId);
  const threadId = route.query.get('t'); const root = threadId ? byId(s.posts, threadId) : undefined;
  const rootCh = root && byId(channels, root.channel);
  const scroller = useRef<HTMLDivElement>(null);
  const count = ch ? s.posts.filter((p) => p.channel === ch.id).length : 0;
  useEffect(() => { return; }, [pid, curId, threadId, s.boardRevision]);
  useEffect(() => { }, [count]);
  // Reading a channel on the server's board moves the owner's read mark to its newest post.
  const unreadHere = ch ? unreadOf(s, ch) : 0;
  useEffect(() => { if (ch && unreadHere) work.markChannelRead(ch.id); }, [ch?.id, count, unreadHere]);
  useLayoutEffect(() => { const el = scroller.current; if (el) el.scrollTop = el.scrollHeight; }, [curId, count]);

  // The server's channels and posts arrive after the page opens. Until then the page waits quietly.
  if (!work.messagesLoaded(pid)) return <div class="page" aria-busy="true" />;
  if (route.parts[3] === 'post') {
    return linked ? <div class="page" aria-busy="true" /> : <div class="page"><Empty title={tx('board.messages.no_such_post')} icon="message-square" /></div>;
  }
  if (!channels.length) {
    return <div class="page">
      <Empty title={tx('messages.messages_tab.no_channels')} icon="messages-square">
        <a class="link" href={href(`/p/${pid}/conversation`)}>{tx('messages.messages_tab.message_the_project_lead')}</a>
      </Empty>
    </div>;
  }
  const base = `/p/${pid}/message-board/${curId}`;
  const openThread = (p: BoardPost) => go(`${base}?t=${p.id}`);
  const closeThread = () => go(base);

  const filtered = !!(kind || from || onlyOpen || q.trim());
  // A reply can be in the watch window while its parent is on an older page.
  const visible = new Set(s.posts.map((p) => p.id));
  let posts = virtual
    ? s.posts.filter((p) => channels.some((c) => c.id === p.channel) && replyState(s, p, now)?.answered === false)
    : ch ? s.posts.filter((p) => p.channel === ch.id && (filtered || !p.replyTo || !visible.has(p.replyTo))) : [];
  const total = posts.length;
  const authors = [...new Set((ch ? s.posts.filter((p) => p.channel === ch.id) : posts).map((p) => p.from))];
  if (kind) posts = posts.filter((p) => p.kind === kind);
  if (from) posts = posts.filter((p) => p.from === from);
  if (onlyOpen) posts = posts.filter((p) => replyState(s, p, now)?.answered === false);
  if (q.trim()) { const n = q.trim().toLowerCase(); posts = posts.filter((p) => `${p.text} ${whoName(s, p.from, true)} ${p.blocks || ''}`.toLowerCase().includes(n)); }
  posts = posts.slice().sort((a, b) => a.ts - b.ts || a.sequence! - b.sequence!);
  const clear = () => { setQ(''); setKind(null); setFrom(null); setOnlyOpen(false); };
  const memberIds = ch?.members || [];
  const team = ch && ch.team ? teamOf(s, ch.team) : undefined;
  const needToKnow = !!(ch && serverChannelTeam(ch)?.needToKnow);
  const waiting = ch ? waitingIn(s, ch, now).length : total;

  // The posts that the owner has not read, by channel.
  const unreadSets = new Map<Id, Set<Id>>();
  const isUnread = (p: BoardPost): boolean => {
    let set = unreadSets.get(p.channel);
    if (!set) unreadSets.set(p.channel, set = work.unreadPosts(p.channel));
    return set.has(p.id);
  };
  const rows: VNode[] = []; let prev: BoardPost | null = null;
  for (const p of posts) {
    const day = p.ts == null ? '' : dayLabel(p.ts, now);
    if (!prev || dayLabel(prev.ts, now) !== day) { rows.push(<div class="day" key={'d' + p.id}>{day}</div>); prev = null; }
    const grouped = !virtual && prev && prev.from === p.from && p.ts - prev.ts < 12 * MIN && !repliesOf(s, prev).length;
    const pch = (virtual ? byId(s.channels, p.channel) : ch)!;
    rows.push(<Post key={p.id} s={s} p={p} ch={pch} pid={pid} now={now} grouped={grouped} selected={root && root.id === p.id} onThread={openThread} showChannel={virtual} unread={isUnread(p)} />);
    prev = p;
  }

  return <div class="mb-wrap">
    <div class={cx('mb', root && 'has-thread')}>
      <ListResizer s={s} fallback={232} />
      <ChannelList s={s} project={project} channels={channels} current={curId} now={now} />
      <section class="mb-stream" aria-label={virtual ? tx('messages.messages_tab.waiting_for_a_reply') : ch ? channelLabel(s, ch) : tx('messages.messages_tab.channel')}>
        <header class="mb-head">
          <Menu class="pick ch-pick" label={tx('messages.messages_tab.choose_a_channel')} trigger={<Icon name="chevrons-up-down" size={13} />} items={[{ label: tx('messages.messages_tab.waiting_for_a_reply'), icon: 'inbox', checked: virtual, onSelect: () => go(`/p/${pid}/message-board/waiting`) }, { heading: tx('messages.messages_tab.channels') },
            ...channels.filter((c) => c.kind !== 'dm').map((c) => ({ label: '#' + c.name, checked: c.id === curId, sub: unreadOf(s, c) || null, onSelect: () => go(`/p/${pid}/message-board/${c.id}`) })),
            { heading: tx('messages.messages_tab.direct_messages') }, ...channels.filter((c) => c.kind === 'dm').map((c) => ({ label: channelLabel(s, c), checked: c.id === curId, sub: unreadOf(s, c) || null, onSelect: () => go(`/p/${pid}/message-board/${c.id}`) }))]} />
          {virtual ? <>
          <h2><Icon name="inbox" size={15} />{tx('messages.messages_tab.waiting_for_a_reply')}</h2>
          <span class="about truncate">{tx('messages.messages_tab.every_open_post_across_this_project')}</span>
        </>
          : ch ? <>
            <h2>
              {ch.kind === 'dm' ? <Icon name="messages-square" size={15} /> : <Icon name={ch.kind === 'leads' ? 'megaphone' : 'hash'} size={15} />}
              <span class="truncate">{channelLabel(s, ch)}</span>
            </h2>
            <span class="about truncate">
              {ch.kind === 'team' && team ? <a href={href(`/p/${pid}/team/${team.id}`)}>{teamName(team)}</a> : channelAbout(s, ch)}
            </span>
            {needToKnow && <span class="badge outline" data-tip={tx('messages.messages_tab.workers_post_only_to_their_lead')}>
              <Icon name="lock" size={11} />
              {tx('messages.messages_tab.need_to_know')}
            </span>}
          </>
          : <h2>{tx('messages.messages_tab.channel_not_found')}</h2>}
          <span class="grow" />
          {ch && <Menu class="members" align="end" label={tx('messages.messages_tab.members')} trigger={<>
          <span class="avatar-stack">
            {memberIds.slice(0, 4).map((id) => <Face key={id} id={id} s={s} size="sm" />)}
          </span>
          <span>{memberIds.length}</span>
        </>} items={[{ heading: tx('messages.messages_tab.in_this_channel') }, ...memberIds.map((id) => { const m = agentOf(s, id); return { label: whoName(s, id, ch.kind !== 'team'), sub: m ? agentStatus(s, m).word : null, disabled: !m, onSelect: () => m && go(routeForAgent(s, m)) }; }), { sep: true }, { label: tx('messages.messages_tab.owner_read_and_post'), disabled: true }]} />}
        </header>
        {(ch || virtual) && <div class="mb-filters">
        <div class="search">
          <Icon name="search" size={14} />
          <input class="input" type="search" placeholder={tx('messages.messages_tab.search')} aria-label={tx('messages.messages_tab.search_posts')} value={q} onInput={(e) => setQ(e.currentTarget.value)} />
        </div>
        <Menu class={cx('btn sm', kind && 'on')} label={tx('messages.messages_tab.filter_by_kind')} trigger={<><Icon name="filter" size={13} /><span>{kind && POST_KINDS[kind] ? POST_KINDS[kind]!.label : tx('messages.messages_tab.kind')}</span></>} items={[{ label: tx('messages.messages_tab.all_kinds'), checked: !kind, onSelect: () => setKind(null) }, { sep: true }, ...(SERVER_KIND_ORDER).map((k) => ({ label: POST_KINDS[k]!.label, icon: POST_KINDS[k]!.icon, checked: kind === k, onSelect: () => setKind(k) }))]} />
        <Menu class={cx('btn sm', from && 'on')} label={tx('messages.messages_tab.filter_by_agent')} trigger={<><Icon name="user" size={13} /><span class="truncate">{from ? whoName(s, from, true) : tx('messages.messages_tab.from')}</span></>} items={[{ label: tx('messages.messages_tab.anyone'), checked: !from, onSelect: () => setFrom(null) }, { sep: true }, ...authors.map((id) => ({ label: whoName(s, id, true), checked: from === id, onSelect: () => setFrom(id) }))]} />
        {!virtual && <button type="button" class="btn sm" aria-pressed={onlyOpen} onClick={() => setOnlyOpen(!onlyOpen)}>
          <Icon name="reply" size={13} />
          <span>{tx('messages.messages_tab.needs_reply')}</span>
          {waiting > 0 && <span class="count warn">{waiting}</span>}
        </button>}
      </div>}
        <div class="mb-scroll" ref={scroller} data-main>
          {ch && work.hasOlderPosts(pid, ch.id) && <div class="day">
            <button type="button" class="btn sm" aria-busy={work.workBusy('older:' + ch.id)} disabled={work.workBusy('older:' + ch.id)} onClick={() => void work.loadOlderPosts(pid, ch.id)}>
              {tx('board.messages.older_posts')}
            </button>
          </div>}
          {!ch && !virtual ? <Empty title={tx('messages.messages_tab.this_channel_does_not_exist')} icon="hash" />
          : posts.length ? rows
          : filtered ? <Empty title={tx('messages.messages_tab.no_posts_match')} icon="search">
            <button type="button" class="link" onClick={clear}>{tx('messages.messages_tab.clear_the_filters')}</button>
          </Empty>
          : virtual ? <Empty title={tx('messages.messages_tab.no_open_posts')} icon="circle-check" />
          : <Empty title={tx('messages.messages_tab.no_posts')} icon="message-square" />}
        </div>
        {ch && <div class="mb-compose"><PostComposer key={ch.id} s={s} ch={ch} /></div>}
      </section>
      {root && rootCh && <ThreadPane s={s} root={root} ch={rootCh} pid={pid} now={now} onClose={closeThread} onThread={openThread} />}
    </div>
  </div>;
}

// ====================================================================================
// Agents: the roster by situation
// ====================================================================================
const LANES: { id: string; name: string; tone: string | null; none: string }[] = [
  { id: 'needs', name: tx('messages.agent_lanes.waiting_for_input'), tone: 'warn', none: tx('messages.lanes.no_waiting_agents') },
  { id: 'blocked', name: tx('messages.agent_lanes.blocked'), tone: 'error', none: tx('messages.lanes.no_blocked_agents') },
  { id: 'working', name: tx('messages.agent_lanes.working'), tone: 'ok', none: tx('messages.lanes.no_working_agents') },
  { id: 'done', name: tx('messages.agent_lanes.done'), tone: null, none: tx('messages.lanes.no_finished_agents') },
  { id: 'idle', name: tx('messages.agent_lanes.idle'), tone: null, none: tx('messages.lanes.no_idle_agents') },
];
export interface Situation { lane: string; why: string; tone?: string; req?: Request; stalled?: boolean; quiet?: number }
const unavailable = '—';

// The Done lane can explain a past outcome. It cannot supply the current assignment.
function rosterTask(s: State, a: Agent) {
  return heldTask(s, a) ?? s.tasks.find((task) => task.project === a.project && task.state === 'done' &&
      work.wireTask(task.id)?.history.findLast((event) =>
        event.kind === work.TaskEventKind.FINISHED && event.outcome === work.TaskOutcome.COMPLETE)?.agentId === a.id);
}

export function situation(s: State, a: Agent, now: number): Situation {
  const req = s.requests.find((r) => r.agent === a.id && r.project === a.project && r.status === 'open');
  const task = rosterTask(s, a);
  if (a.state === 'failed') {
    const scope = captureSession();
    const record = scope && retainedAgent(scope, a.id)?.agent;
    return { lane: 'blocked', why: record ? agentFailure(record) : a.failure?.reason || workerStateWord(a), tone: 'error' };
  }
  if (req) return { lane: 'needs', why: requestLabel(req), tone: 'warn', req };
  if (a.dialog !== undefined) return { lane: 'needs', why: a.dialog, tone: 'warn' };
  if (a.state === 'stopped') return { lane: 'idle', why: workerStateWord(a) };
  if (task?.state === 'blocked') return { lane: 'blocked', why: task.title, tone: 'error' };
  if (a.state === 'working') return { lane: 'working', why: a.activity || workerStateWord(a) };
  if (task?.state === 'done') return { lane: 'done', why: task.title };
  return { lane: 'idle', why: a.activity || workerStateWord(a) };
}
const workState = (a: Agent): string => (a.state === 'stopped' || a.state === 'failed' ? 'off' : a.state === 'working' ? 'working' : a.workState || 'off');
const rosterStateWords: Record<string, string> = { needs: tx('messages.roster_state_words.needs'), blocked: tx('messages.roster_state_words.blocked'), working: tx('messages.roster_state_words.working'), done: tx('messages.roster_state_words.done'), idle: tx('messages.roster_state_words.idle') };

function serverAgentMenu(s: State, a: Agent, send: () => void): MenuItem[] {
  const scope = captureSession();
  const choices = scope ? agentChoiceMenus(scope, a.id) : undefined;
  const record = scope ? retainedAgent(scope, a.id)?.agent : undefined;
  const levelBusy = !!scope && (agentLevelPending(scope, a.id) || record?.requestedLevel !== undefined);
  const choicesBusy = !!scope && (agentChoicesPending(scope, a.id) || !!choices?.pending);
  const choose = (modelId: string, effortId?: string) => {
    if (scope) void setAgentChoicesOnServer(scope, a.id, { modelId, effortId });
  };
  const actions: MenuItem[] = [
    { label: tx('messages.agent_menu.open_chat'), icon: 'message-square', onSelect: () => go(routeForAgent(s, a)) },
    { label: tx('messages.agent_menu.nudge'), icon: 'bell-ring', disabled: !work.canNudge(s, a), onSelect: send },
  ];
  if (record?.runMode === RunMode.INTERACTIVE) return actions;
  return [
    ...actions,
    { sep: true }, { heading: tx('messages.agent_menu.permission') },
    ...permissionModesOf(choices?.levels).map((permission) => ({
      label: permission, checked: permission === a.permission, disabled: !record || levelBusy,
      onSelect: () => { if (permission !== a.permission) void act.setAgentLevel(a.id, permission); },
    })),
    { sep: true }, { heading: tx('messages.agent_menu.model_from_the_next_turn') },
    ...(choices?.models.length ? choices.models.map((model) => ({
      label: model.label, checked: model.id === a.model, disabled: choicesBusy,
      onSelect: () => { if (model.id !== a.model) choose(model.id, model.efforts.some((e) => e.id === a.effort) ? a.effort ?? undefined : undefined); },
    })) : [{ label: a.model || unavailable, disabled: true }]),
    ...(choices?.efforts.length ? [{ sep: true }, { heading: tx('service.project_settings.effort') }, ...choices.efforts.map((effort) => ({
      label: effort.label, checked: effort.id === a.effort, disabled: choicesBusy,
      onSelect: () => { if (a.model && effort.id !== a.effort) choose(a.model, effort.id); },
    }))] : []),
  ];
}

type Nudge = (agent: Agent) => void;
function RowActions({ s, a, send }: { s: State; a: Agent; send: Nudge }) {
  
  return <span class="ag-acts" onClick={(e) => e.stopPropagation()}>
    <a class="icon-btn sm" href={href(routeForAgent(s, a))} aria-label={tx('messages.row_actions.open_chat_with_name', { name: a.name })} data-tip={tx('messages.row_actions.open_chat')} data-tip-side="top">
      <Icon name="message-square" size={14} />
    </a>
    <Menu class="icon-btn sm" align="end" label={tx('messages.row_actions.more_for_name', { name: a.name })} items={() => serverAgentMenu(s, a, () => send(a))} trigger={<Icon name="ellipsis" size={15} />} />
  </span>;
}
function Context({ a }: { a: Agent }) {
  if (a.context == null) return <span class="num muted">{unavailable}</span>;
  return <span class={cx('meter ctx', a.context >= CONTEXT_WARN_PERCENT && 'high')} title={tx('messages.context.share_of_the_context_window_in')}>
    <span class="progress"><i class={a.context >= CONTEXT_WARN_PERCENT ? 'warn' : ''} style={`width:${a.context}%`} /></span>
    <span class="num">{a.context + '%'}</span>
  </span>;
}
function RosterTeam({ s, a }: { s: State; a: Agent }) {
  const team = a.team ? byId(s.teams, a.team) : undefined;
  if (!team) return a.team ? unavailable : tx('messages.roster.no_team');
  return <a class="link" href={href(`/p/${a.project}/team/${team.id}`)} onClick={(e) => e.stopPropagation()}>{teamName(team)}</a>;
}

function rosterMachine(s: State, a: Agent): string {
  return machineOf(s, placeOf(a).runnerId)?.name || unavailable;
}

function RosterPending({ a }: { a: Agent }) {
  const scope = captureSession();
  if (!scope) return null;
  const level = retainedAgent(scope, a.id)?.agent?.requestedLevel;
  const choices = agentChoiceMenus(scope, a.id);
  const sending = agentLevelPending(scope, a.id) || agentChoicesPending(scope, a.id) || work.nudgePending(a);
  return <>{sending && <span role="status">{tx('messages.roster.sending')}</span>}
    {level !== undefined && <span role="status">{tx('messages.roster.permission_pending', { level: permissionMode(level) })}</span>}
    {choices?.pending && <span role="status">{tx('ui.composer.model_and_effort_apply_from_the')}</span>}</>;
}

function LaneRow({ s, a, sit, now, send }: { s: State; a: Agent; sit: Situation; now: number; send: Nudge }) {
  const ws = sit.lane;
  return <li id={'ag-' + a.id} class={cx('ag-row', sit.tone)} onClick={() => go(sit.req ? routeForRequest(s, sit.req) : routeForAgent(s, a))}>
    <Avatar agent={a} s={s} />
    <div class="ag-who">
      <a class="name" href={href(routeForAgent(s, a))} onClick={(e) => e.stopPropagation()}>{a.name}</a>
      <span class="team truncate"><RosterTeam s={s} a={a} /></span>
    </div>
    <span class={cx('ws', ws === 'needs' ? 'waiting' : ws)}>{rosterStateWords[ws]}</span>
    <div class="ag-now">
      <span class="line1">
        <AssignmentLabel s={s} agent={a} empty={tx('messages.lane_row.no_task')} />
      </span>
      <RosterPending a={a} />
      <span class={cx('line2 truncate', sit.tone === 'warn' && 'warn-text', sit.tone === 'error' && 'error-text')}>
        {sit.stalled && <Icon name="triangle-alert" size={12} />}
        {sit.why}
        {sit.stalled && a.activity ? ` · ${a.activity}` : ''}
      </span>
    </div>
    <span class="ag-last num" title={tx('messages.lane_row.last_output')}>
      {!a.lastOutputAt ? unavailable : ago(a.lastOutputAt!, now)}
      {!a.lastOutputAt || ago(a.lastOutputAt!, now) === 'now' ? '' : (" " + tx('messages.lane_row.ago'))}
    </span>
    <Context a={a} />
    <span class="ag-use num">{tx('messages.lane_row.b_turns', { b: <b>{unavailable}</b> })}<br />{tx('messages.lane_row.b_tokens', { b: <b>{unavailable}</b> })}</span>
    <span class="ag-run">
      <span class="truncate">{HARNESSES[a.harness]?.name || a.harness || unavailable} · {a.model || unavailable}</span>
      <span class="truncate faint">{rosterMachine(s, a)} · {a.effort || unavailable}</span>
      <span class="truncate faint">{a.permission || unavailable}</span>
    </span>
    <RowActions s={s} a={a} send={send} />
  </li>;
}

const SORTS: Record<string, (s: State) => (a: Agent) => string | number> = {
  role: (s) => (a) => a.name, team: (s) => (a) => (a.team ? teamName(teamOf(s, a.team)) : ''), state: () => (a) => Object.keys(WORK_STATES).indexOf(workState(a)),
  context: () => (a) => a.context, turns: () => (a) => a.turns, tokens: () => (a) => a.tokens, last: () => (a) => -a.lastOutputAt!,
};
function AgentTable({ s, agents, now, sits, send }: { s: State; agents: Agent[]; now: number; sits: Map<Id, Situation>; send: Nudge }) {
  
  const [sort, setSort] = useState({ key: 'state', dir: 1 });
  const get = sort.key === 'state' ? (a: Agent) => LANES.findIndex((lane) => lane.id === sits.get(a.id)?.lane) : SORTS[sort.key]!(s);
  const rows = agents.slice().sort((a, b) => { const x = get(a), y = get(b); return (x < y ? -1 : x > y ? 1 : 0) * sort.dir; });
  const Th = ({ k, children, num }: { k: string; children: ComponentChildren; num?: boolean }) => <th class={cx(num && 'num')} aria-sort={sort.key === k ? (sort.dir > 0 ? 'ascending' : 'descending') : undefined}>
    <button type="button" class={cx('th-sort', sort.key === k && 'on')} onClick={() => setSort({ key: k, dir: sort.key === k ? -sort.dir : 1 })}>
      {children}
      <Icon name={sort.key === k ? (sort.dir > 0 ? 'arrow-up' : 'arrow-down') : 'arrow-up-down'} size={11} />
    </button>
  </th>;
  return <div class="table-wrap ag-table" data-main>
    <table class="table">
      <thead>
        <tr>
          <Th k="role">{tx('messages.agent_table.role')}</Th>
          <Th k="team">{tx('messages.agent_table.team')}</Th>
          <Th k="state">{tx('messages.agent_table.work_state')}</Th>
          <th>{tx('messages.agent_table.task')}</th>
          <th>{tx('messages.agent_table.activity')}</th>
          <Th k="last" num={true}>{tx('messages.agent_table.last_output')}</Th>
          <Th k="context" num={true}>{tx('messages.agent_table.context')}</Th>
          <Th k="turns" num={true}>{tx('messages.agent_table.turns')}</Th>
          <Th k="tokens" num={true}>{tx('messages.agent_table.tokens')}</Th>
          <th>{tx('messages.agent_table.harness_and_model')}</th>
          <th>{tx('messages.agent_table.machine')}</th>
          <th>{tx('messages.agent_table.permission')}</th>
          <th />
        </tr>
      </thead>
      <tbody>
        {rows.map((a) => { const sit = sits.get(a.id)!; const ws = sit.lane;
      return <tr key={a.id} class={cx('click', sit.tone === 'warn' && 's-warn', sit.tone === 'error' && 's-error')} onClick={() => go(routeForAgent(s, a))}>
        <td class="state-cell">
          <span class="row" style="gap:8px">
            <Avatar agent={a} s={s} size="sm" />
            <b style="font-weight:var(--weight-medium)">{a.name}</b>
          </span>
        </td>
        <td class="muted"><RosterTeam s={s} a={a} /></td>
        <td><span class={cx('ws', ws === 'needs' ? 'waiting' : ws)}>{rosterStateWords[ws]}</span></td>
        <td class="work-cell"><AssignmentLabel s={s} agent={a} empty={tx('messages.lane_row.no_task')} /></td>
        <td class={cx('truncate', sit.tone === 'warn' ? 'warn-text' : sit.tone === 'error' ? 'error-text' : 'muted')} style="max-width:300px">
          {sit.why || '—'}
          <div><RosterPending a={a} /></div>
        </td>
        <td class="num muted">{!a.lastOutputAt ? unavailable : ago(a.lastOutputAt!, now)}</td>
        <td class="num"><Context a={a} /></td>
        <td class="num">{unavailable}</td>
        <td class="num">{unavailable}</td>
        <td class="muted">{HARNESSES[a.harness]?.name || a.harness || unavailable} · {a.model || unavailable} · {a.effort || unavailable}</td>
        <td class="muted">{rosterMachine(s, a)}</td>
        <td class="muted">{a.permission || unavailable}</td>
        <td><RowActions s={s} a={a} send={send} /></td>
      </tr>; })}
      </tbody>
    </table>
  </div>;
}

export function AgentsTab({ s, project }: { s: State; project: Project }) {
  
  work.useBoard(s, { projectId: project.id });
  work.useTeams(s, project.id);
  work.useMessages(s, project.id);
  const now = useNow(15_000);
  const [history, setHistory] = useState(false);
  const [view, setView] = useState(() => persist('agentsView', 'lanes')); const [team, setTeam] = useState<Id | null>(null);
  const [receipt, setReceipt] = useState<{ id: Id; name: string; refused: boolean }>();
  const send: Nudge = async (agent) => {
    const post = await work.nudgeAgent(store.state, agent);
    if (post) setReceipt({ id: post.id, name: agent.name, refused: post.wakeOutcomes.some((outcome) => outcome.refusal !== 0) });
  };
  const pick = (v: string) => { setView(v); remember('agentsView', v); };
  const all = agentsOfProject(s, project.id); const teams = s.teams.filter((t) => t.project === project.id);
  const filter = team === 'none' || teams.some((t) => t.id === team) ? team : null;
  // The project's lead is project-wide. Its own team ID also identifies its team's work and peers.
  const inArchive = workerArchive(s);
  const archived = s.agents.filter((a) => a.project === project.id && inArchive(a));
  const showHistory = history && archived.length > 0;
  const roster = showHistory ? archived.sort((a, b) => b.startedAt - a.startedAt) : all;
  const agents = filter === 'none' ? roster.filter((a) => !a.team || (a.id === project.lead && a.team === project.lead))
    : filter ? roster.filter((a) => a.team === filter) : roster;
  const sits = new Map((showHistory ? all.concat(agents) : all).map((a) => [a.id, situation(s, a, now)]));
  const inLane = (id: string) => agents.filter((a) => sits.get(a.id)!.lane === id);
  const working = all.filter((a) => sits.get(a.id)?.lane === 'working').length; const needs = all.filter((a) => sits.get(a.id)!.lane === 'needs').length;
  const stuck = all.filter((a) => sits.get(a.id)!.stalled).length;

  const noTeam = tx('messages.roster.no_team');
  return <div class="page agents-page">
    <dl class="ag-totals" aria-label={tx('messages.agents_tab.totals')}>
      <div><dt>{tx('messages.agents_tab.working')}</dt><dd><b>{working}</b><span>{tx('messages.agents_tab.of_all_agents', { all: all.length })}</span></dd></div>
      <div class={needs ? 'warn' : ''}><dt>{tx('messages.agents_tab.waiting_for_input')}</dt><dd><b>{needs}</b><span>{needs === 1 ? tx('messages.agents_tab.agent') : tx('messages.agents_tab.agents')}</span></dd></div>
      <div class={stuck ? 'warn' : ''}>
        <dt>{tx('messages.agents_tab.may_be_stuck')}</dt>
        <dd><b>{unavailable}</b><span>{''}</span></dd>
      </div>
      <div>
        <dt>{tx('messages.agents_tab.tokens_used')}</dt>
        <dd><b>{unavailable}</b><span>{''}</span></dd>
      </div>
      <div class="subs">
        <dt>{tx('messages.agents_tab.accounts_in_use')}</dt>
        <dd>
          {unavailable}
        </dd>
      </div>
    </dl>
    <div class="ag-bar">
      {archived.length > 0 && <button type="button" class={cx('btn sm', showHistory && 'on')} aria-pressed={showHistory}
        onClick={() => setHistory(!showHistory)}>{tx('messages.agents_tab.archived', { count: archived.length })}</button>}
      {!showHistory && <div class="seg" role="group" aria-label={tx('messages.agents_tab.layout')}>
        <button type="button" aria-pressed={view === 'lanes'} onClick={() => pick('lanes')}><Icon name="rows-2" size={13} />{tx('messages.agents_tab.lanes')}</button>
        <button type="button" aria-pressed={view === 'table'} onClick={() => pick('table')}><Icon name="table-2" size={13} />{tx('messages.agents_tab.table')}</button>
      </div>}
      <Menu class={cx('btn sm', filter && 'on')} label={tx('messages.agents_tab.filter_by_team')} trigger={<>
        <Icon name="users" size={13} />
        <span>{filter === 'none' ? noTeam : filter ? teamName(teamOf(s, filter)) : tx('messages.agents_tab.all_teams')}</span>
        <Icon name="chevron-down" size={12} />
      </>} items={[{ label: tx('messages.agents_tab.all_teams'), checked: !filter, onSelect: () => setTeam(null) }, { sep: true }, { label: noTeam, checked: filter === 'none', onSelect: () => setTeam('none') }, ...teams.map((t) => ({ label: teamName(t), checked: filter === t.id, onSelect: () => setTeam(t.id) }))]} />
      <span class="grow" />
      {receipt && <span role="status"><a class="link" href={href(`/p/${project.id}/message-board/post/${receipt.id}`)}>
        {receipt.refused ? tx('messages.reply_word.refused') : tx('messages.roster.question_queued', { name: receipt.name })}
      </a></span>}
    </div>
    {!agents.length ? <Empty title={filter ? tx('messages.agents_tab.no_agents_in_this_team') : tx('messages.agents_tab.no_agents')} icon="users" />
      : showHistory || view === 'table' ? <AgentTable s={s} agents={agents} now={now} sits={sits} send={send} />
      : <div class="lanes" data-main>
        {LANES.map((l) => { const list = inLane(l.id);
        return <section key={l.id} class={cx('lane', l.tone, !list.length && 'none')} aria-label={l.name}>
          <header>
            <i class="lane-mark" />
            <h2>{l.name}</h2>
            <span class="count">{list.length}</span>
            {!list.length && <span class="faint lane-none">{l.none}</span>}
          </header>
          {list.length > 0 && <ul>{list.map((a) => <LaneRow key={a.id} s={s} a={a} sit={sits.get(a.id)!} now={now} send={send} />)}</ul>}
        </section>; })}
      </div>}
  </div>;
}
