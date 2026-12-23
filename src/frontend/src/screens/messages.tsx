import { RunMode } from '@lgtm/api/harness_settings';
import * as chatLive from '../live/chat';
// The Messages tab and the Agents tab.
// Messages is the board the agents post on: team channels, the leads channel and direct
// messages. The owner reads all of it and can post. Agents is the roster, sorted by situation.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import {
  Icon, cx, ago, clock, dayLabel, useNow, update, store, go, swap, href, MIN, HOUR, uid, persist, remember, live, refuse,
  useQuery,
} from '../lib';
import {
  agentOf, teamOf, teamName, workerArchive, agentsOfProject, agentStatus, openRequests, byId, routeForAgent, routeForRequest,
  requestLabel, taskByLabel, HARNESSES, permissionModesOf, machineOf, agentLabel, KIND_LABEL, subLabel,
  taskPath, CONTEXT_WARN_PERCENT, USAGE_WARN_PERCENT,
} from '../data';
import * as act from '../actions';
import * as board from '../live/board';
import * as work from '../server/work-records';
import { agentChoicesPending, agentLevelPending, setAgentChoicesOnServer } from '../server/agent-actions';
import { agentChoiceMenus, placeOf, retainedAgent, workerStateWord } from '../server/agent-records';
import { permissionMode } from '../server/requests';
import { captureSession } from '../server/sync';
import { agentFailure } from './chat';
import { Avatar, OwnerAvatar, Rich, Menu, Empty, StateWord, ListResizer, type MenuItem } from '../ui';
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
const KIND_ORDER = ['question', 'blocked', 'handoff', 'done', 'decision', 'note'];
// The server's Message board has two more kinds: a request, and an answer to another post.
POST_KINDS.request = { label: tx('board.messages.kind_request'), icon: 'clipboard-list' };
POST_KINDS.answer = { label: tx('board.messages.kind_answer'), icon: 'corner-down-right' };
const SERVER_KIND_ORDER = ['question', 'request', 'blocked', 'handoff', 'done', 'decision', 'answer', 'note'];
/** Whether the Message board shows the server's records. */
const fromServer = (s: State): boolean => !!s.server.agentMode;
const WORK_STATES: Record<string, string> = { ready: tx('messages.work_state.ready'), reviewing: tx('messages.work_state.reviewing'), off: tx('messages.work_state.off'), assigned: tx('messages.work_state.assigned'), working: tx('messages.work_state.working'), waiting: tx('messages.work_state.waiting'), done: tx('messages.work_state.done') };
const STALL_AFTER = 10 * MIN;
// ---- seed ---------------------------------------------------------------------------
export function seedBoard(state: State): void {
  const at = (msAgo: number) => state.T - msAgo;
  const post = (id: Id, channel: Id, from: Id, kind: string, action: string, text: string, msAgo: number, o: Partial<BoardPost> = {}): BoardPost => ({ id, channel, from, kind, action, text, ts: at(msAgo), to: [], replyTo: null, closed: false, ...o });
  state.channels.push(
    { id: 'dm-shell-builders', project: 'console', kind: 'dm', name: null, members: ['shell-b1', 'shell-b2'] },
    { id: 'dm-threads-pair', project: 'console', kind: 'dm', name: null, members: ['threads-b1', 'threads-tw'] },
    { id: 'dm-lead-review', project: 'console', kind: 'dm', name: null, members: ['console-lead', 'review-lead'] },
  );
  state.posts.push(
    post('p60', 'ch-console-leads', 'console-lead', 'decision', 'fyi', 'Two build teams work side by side after LS-A01-1: Shell and Threads. Review stays at one reviewer.', 26 * HOUR),
    post('p61', 'ch-console-leads', 'shell-lead', 'done', 'fyi', 'LS-A01-1 is merged into the project branch. The full run passed with 7,796 tests.', 25 * HOUR),
    post('p62', 'ch-console-leads', 'review-lead', 'question', 'needs-reply', 'Does LS-A01-4 review the phone layout against the mocks or against the end-result page?', 24 * HOUR + 20 * MIN, { to: ['console-lead'] }),
    post('p63', 'ch-console-leads', 'console-lead', 'answer', 'fyi', 'Against the end-result page, statements 11 to 14. The mocks are a picture of it, not the contract.', 24 * HOUR + 14 * MIN, { replyTo: 'p62', to: ['review-lead'] }),
    post('p64', 'ch-console-shell', 'shell-lead', 'note', 'fyi', 'LS-A01-3 is split into four subitems, one high and three medium. The plan is on the sprint page.', 3 * HOUR),
    post('p65', 'ch-console-shell', 'shell-test', 'done', 'fyi', 'Tests for LS-A01-14 are written. 6 fail on their assertion, as they should.', 49 * MIN, { replyTo: 'p5' }),
    post('p66', 'ch-console-shell', 'shell-b1', 'note', 'fyi', 'The fold animation reads the existing motion token, so nothing new is added to the stylesheet.', 29 * MIN),
    post('p67', 'dm-shell-builders', 'shell-b2', 'question', 'needs-reply', 'Does the rail show the attention count as a number or as a dot? LS-A01-15 needs to know which element to count.', 27 * MIN, { to: ['shell-b1'] }),
    post('p68', 'dm-shell-builders', 'shell-b1', 'answer', 'fyi', 'A dot on the rail and a number in the full sidebar. Both read `openRequests`.', 25 * MIN, { replyTo: 'p67', to: ['shell-b2'] }),
    post('p69', 'dm-threads-pair', 'threads-tw', 'handoff', 'needs-reply', 'The scroll tests expect a `data-latest` attribute on the Latest button. Can LS-A01-18 add it?', 38 * MIN, { to: ['threads-b1'] }),
    post('p70', 'ch-console-threads', 'threads-lead', 'note', 'fyi', 'Builder 1 is merged into the team branch up to commit 79cd51d.', 22 * MIN),
    post('p71', 'ch-console-review', 'review-lead', 'note', 'fyi', 'Round 2 has 4 findings so far: 0 blockers, 1 major and 3 minors, for 6 points.', 16 * MIN),
  );
  // What a blocked post holds up, and the request that would clear it.
  const patch: Record<Id, Partial<BoardPost>> = { p4: { blocks: 'LS-A01-4', request: 'q-trace' }, p14: { blocks: 'LS-A01-16', request: 'q-trace' }, p12: { blocks: 'LS-A01-18' }, p30: { blocks: 'BA-A01-5', request: 'q-failed' }, p7: { request: 'q-tests' } };
  for (const p of state.posts) if (patch[p.id]) Object.assign(p, patch[p.id]);
  // When the owner last read each channel.
  state.boardRead = {
    'ch-console-leads': at(20 * MIN), 'ch-console-shell': at(10 * MIN), 'ch-console-threads': at(30 * MIN), 'ch-console-review': at(20 * MIN),
    'dm-shell-threads': at(5 * MIN), 'dm-shell-builders': at(26 * MIN), 'dm-threads-pair': at(60 * MIN),
    'ch-rules-plan': at(25 * MIN), 'ch-exports-build': at(20 * MIN), 'ch-phone-design': at(HOUR), 'ch-apiref-review': at(HOUR),
  };
  // When each agent last printed anything, for the stall watch.
  let n = 0;
  for (const a of state.agents) {
    n += 1;
    const req = state.requests.find((r) => r.agent === a.id && r.status === 'open');
    a.lastOutputAt = a.stalled ? at(14 * MIN) : a.state === 'working' ? at((n % 5) * 22_000 + 9_000)
      : req ? req.createdAt : a.state === 'waiting' ? at(17 * MIN) : a.state === 'failed' ? at(41 * MIN) : at((1 + (n % 4)) * HOUR + n * MIN);
  }
}

// ---- reads --------------------------------------------------------------------------
const repliesOf = (s: State, p: BoardPost): BoardPost[] => s.posts.filter((x) => x.replyTo === p.id).sort((a, b) => a.ts - b.ts);
interface ReplyState { answered: boolean; outcome?: string | undefined; stalled?: boolean }
function replyState(s: State, p: BoardPost, now: number): ReplyState | null {
  if (p.action !== 'needs-reply') return null;
  // The server says whether a post waits: an addressee answered it, or the owner closed it.
  if (fromServer(s)) return { answered: !!p.outcome, outcome: p.outcome };
  if (live.on) return { answered: p.closed, outcome: p.outcome, stalled: !!s.boardDetails?.posts?.includes(p.id) };
  if (p.closed) return { answered: true };
  const rs = repliesOf(s, p);
  if (rs.some((r) => r.kind === 'answer' && p.to.includes(r.from) && r.to.length === 1 && r.to[0] === p.from)) return { answered: true };
  return { answered: false, stalled: now - p.ts >= STALL_AFTER };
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
  if ((live.on || fromServer(s)) && ms.some((m) => !m)) return ch.members.map((id) => whoName(s, id, true)).join(', ');
  const t = teamOf(s, ms[0]?.team) as ReturnType<typeof teamOf> | undefined;
  const same = t && ms.every((m) => m.team === t.id);
  if (same) {
    const names = ms.map((m) => m.name).join(', ');
    return t.area ? tx('messages.channel_context.names_and_area', { names, area: t.area }) : names;
  }
  return ms.map((m) => { const mt = m.team ? teamOf(s, m.team) : undefined; return m.role === 'team-lead' && mt && mt.area ? tx('messages.channel_context.area_lead', { area: mt.area }) : m.name; }).join(', ');
}
function channelAbout(s: State, ch: Channel): string {
  if (live.on && ch.kind === 'plain') return ch.name!;
  if (fromServer(s)) {
    const lead = ch.kind === 'team' ? agentOf(s, work.wireChannel(ch.id)?.leadAgentId) : undefined;
    return ch.kind === 'leads' ? tx('messages.channel_about.the_project_lead_and_every_team')
      : ch.kind === 'team' ? (lead ? tx('board.messages.team_of', { lead: lead.name }) : ch.name || '')
      : privateOnServer(s, ch) ? tx('messages.channel_about.need_to_know_readable_by_these_two_and_you') : tx('messages.post.direct_message');
  }
  if (ch.kind === 'leads') return tx('messages.channel_about.the_project_lead_and_every_team');
  if (ch.kind === 'team') return teamName(teamOf(s, ch.team));
  const t = teamOf(s, (agentOf(s, ch.members[0]) || { team: null }).team) as ReturnType<typeof teamOf> | undefined; const same = ch.members.every((m) => (agentOf(s, m) || { team: undefined }).team === (t && t.id));
  if (same && t && t.needToKnow) return tx('messages.channel_about.need_to_know_readable_by_these');
  return same && t ? tx('messages.channel_about.direct_message_inside_team_name', { team_name: teamName(t) }) : tx('messages.channel_about.direct_message_between_two_leads');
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
const isPrivate = (s: State, ch: Channel): boolean => { if (fromServer(s)) return privateOnServer(s, ch); const t = ch.kind === 'dm' && (teamOf(s, (agentOf(s, ch.members[0]) || { team: null }).team) as ReturnType<typeof teamOf> | undefined); return !!(t && t.needToKnow && ch.members.every((m) => agentOf(s, m).team === t.id)); };
const unreadOf = (s: State, ch: Channel): number => fromServer(s) ? work.wireChannel(ch.id)?.ownerUnread ?? 0 : live.on ? s.boardUnread?.[ch.id] || 0 : s.posts.filter((p) => p.channel === ch.id && p.from !== 'owner' && p.ts > (s.boardRead[ch.id] || 0)).length;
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
interface NewPost { channel: Id; kind: string; action: string; to: Id[]; text: string; replyTo?: Id | null | undefined }
function sendPost({ channel, kind, action, to, text, replyTo }: NewPost): Promise<unknown> | undefined {
  if (live.on) return board.sendPost({ channel, action, to, text, replyTo });
  const id = uid('p');
  update((s) => {
    s.posts.push({ id, channel, from: 'owner', kind, action, text: text.trim(), ts: Date.now(), to, replyTo: replyTo || null, closed: false });
    s.boardRead[channel] = Date.now();
  });
  if (action !== 'needs-reply' || to.length !== 1) return;
  const responder = to[0]!;
  const a = agentOf(store.state, responder);
  if (!a || a.state === 'stopped' || a.state === 'failed') { act.toast(a ? tx('messages.send_post.name_is_not_running_so_the', { name: a.name }) : tx('messages.send_post.that_agent_is_not_running_so')); return; }
  act.sampleLater(() => update((s) => {
    const request = byId(s.posts, id);
    if (request && !replyState(s, request, Date.now())?.answered) {
      s.posts.push({ id: uid('p'), channel, from: responder, kind: 'answer', action: 'fyi',
        text: tx('messages.canned.short_answer_yes_i_put_the'), ts: Date.now(), to: ['owner'], replyTo: id, closed: false });
    }
  }), 1700);
}
const setClosed = (id: Id, closed: boolean) => live.on ? board.setClosed(id, closed) : fromServer(store.state) ? work.setPostAnswered(id, closed)
  : update((s) => { byId(s.posts, id)!.closed = closed; });
const closeBusy = (id: Id): boolean => live.on ? board.busy('close-post:' + id) : fromServer(store.state) && work.workBusy('close-post:' + id);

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
function nudge(agentId: Id): unknown {
  if (live.on) return chatLive.nudge(agentId);
  const s0 = store.state; const a = agentOf(s0, agentId);
  const ch = s0.channels.find((c) => c.team === a.team) || s0.channels.find((c) => c.project === a.project && c.kind === 'leads') || s0.channels.find((c) => c.project === a.project);
  const wasStalled = a.stalled; const id = uid('p');
  update((s) => {
    if (ch) s.posts.push({ id, channel: ch.id, from: 'owner', kind: 'question', action: 'needs-reply', text: work.nudgeQuestion, ts: Date.now(), to: [agentId], replyTo: null, closed: false });
  });
  act.toast(!ch ? tx('messages.nudge.no_channel', { agent: agentLabel(s0, a, { withTeam: true }) })
      : ch.kind === 'dm' ? tx('messages.nudge.direct', { agent: agentLabel(s0, a, { withTeam: true }) })
      : tx('messages.nudge.channel', { agent: agentLabel(s0, a, { withTeam: true }), channel: ch.name }));
  if (a.state === 'stopped' || a.state === 'failed') return;
  act.sampleLater(() => update((s) => {
    const ag = agentOf(s, agentId); ag.lastOutputAt = Date.now();
    if (wasStalled) { ag.stalled = false; ag.activity = tx('messages.nudge.running_pnpm_typecheck_again'); }
    if (ch) s.posts.push({ id: uid('p'), channel: ch.id, from: agentId, kind: 'answer', action: 'fyi', ts: Date.now(), to: ['owner'], replyTo: id, closed: false,
      text: wasStalled ? 'The typecheck hung on a stale language server. I restarted it, and output is flowing again.' : ag.activity ? `${ag.activity}. Nothing is in my way.` : 'Nothing is assigned to me right now.' });
  }), 1500);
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
    {live.on || fromServer(s) ? (({ withdrawn: tx('messages.reply_word.withdrawn'), unanswerable: tx('messages.reply_word.unanswerable'), answered: tx('messages.reply_word.answered') } as Record<string, string>)[p.outcome!] || tx('messages.reply_word.closed')) : tx('messages.reply_word.answered')}
  </span>;
  return <span class={cx('delivery waiting', st.stalled && 'stalled')}>
    <Icon name={st.stalled ? 'triangle-alert' : 'reply'} size={12} />
    {st.stalled ? (tx('messages.reply_word.no_reply_for') + " ") : (tx('messages.reply_word.needs_reply') + " ")}
    {p.ts == null ? '' : ago(p.ts, now)}
  </span>;
}

interface PostProps { s: State; p: BoardPost; ch: Channel; pid: Id; now: number; grouped?: boolean | null; selected?: boolean | null | undefined; onThread?: (p: BoardPost) => void; showChannel?: boolean; unread?: boolean }
function Post({ s, p, ch, pid, now, grouped, selected, onThread, showChannel, unread }: PostProps) {
  const wide = ch.kind !== 'team'; const a = who(s, p.from); const t = a && a.team ? teamOf(s, a.team) : undefined;
  const srv = fromServer(s); const taskId = srv && typeof p.task === 'string' ? p.task : undefined;
  const task = taskId ? byId(s.tasks, taskId) : undefined;
  const replies = onThread ? repliesOf(s, p) : []; const last = replies[replies.length - 1];
  const st = replyState(s, p, now); const req = p.request ? byId(s.requests, p.request) : undefined;
  const reqOpen = req && req.status === 'open';
  const plain = (p.kind === 'note' || (live.on && !p.kind)) && !p.to.length && !taskId; // a plain note needs no tag line
  return <article class={cx('post', grouped && 'grouped', selected && 'selected', st && !st.answered && 'open', st?.stalled && 'stalled')} id={'post-' + p.id}>
    <div class="post-face">{grouped ? <time class="post-time">{p.ts == null ? '' : clock(p.ts)}</time> : <Face s={s} id={p.from} />}</div>
    <div class="post-main">
      {!grouped && <header class="post-meta">
        {a ? <a class="who" href={href(routeForAgent(s, a))}>{a.name}</a> : <span class="who">{whoName(s, p.from, false)}</span>}
        {a && wide && !srv && <span class="team">{t ? teamName(t) : tx('messages.post.project')}</span>}
        <time title={p.ts == null ? '' : new Date(p.ts).toLocaleString()}>{p.ts == null ? '' : clock(p.ts)}</time>
        {showChannel && <a class="in-ch" href={href(`/p/${pid}/message-board/${ch.id}`)}>{ch.kind === 'dm' ? tx('messages.post.direct_message') : '#' + ch.name}</a>}
        <ReplyWord s={s} p={p} now={now} />
        {unread && <span class="badge">{tx('board.messages.new')}</span>}
      </header>}
      {plain ? null : <div class="post-tags">
        {!plain && (!live.on || p.kind) && <KindTag kind={p.kind} />}
        {p.to.length > 0 && <span class="to truncate"><Icon name="arrow-right" size={11} />{p.to.map((id) => whoName(s, id, wide)).join(', ')}</span>}
        {taskId && <a class="link mono" href={href(task ? taskPath(task) : `/p/${pid}/task/${taskId}`)} title={task?.title}>
          <Icon name="list-checks" size={11} />{task?.label || tx('board.messages.task')}
        </a>}
        {p.wakeRefused && <span class="delivery waiting stalled" role="status">{tx('messages.reply_word.refused')}</span>}
        {grouped && <ReplyWord s={s} p={p} now={now} />}
      </div>}
      <div class="row">
        <div class="post-text grow"><Rich mode="active" text={linkify(s, pid, p.text)} pid={pid} /></div>
        {srv && !work.wirePost(p.id)?.purged && <button type="button" class="icon-btn sm" aria-label={tx('messages.post.purge')} data-tip={tx('messages.post.purge')} data-tip-side="top" onClick={() => confirmPurgePost(p.id)}>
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
  const srv = fromServer(s);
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
    if (live.on) { refuse(); return; }
    setKind(value);
    if (value === 'answer' && author) setTo([author]);
    setAction(value === 'question' || value === 'request' ? 'needs-reply' :
      value === 'handoff' || value === 'blocked' ? 'action' : 'fyi');
  };
  const [taskId, setTask] = useState<Id | null>(null);
  const ta = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => { const el = ta.current; if (!el) return; el.style.height = 'auto'; el.style.height = Math.min(160, el.scrollHeight) + 'px'; }, [text]);
  const set = (v: string) => { setText(v); act.setDraft(key, v); };
  const sending = live.on ? board.busy(subject) : srv && work.workBusy(subject);
  const off = s.conn.status !== 'live' || sending || archived;
  const send = async () => {
    if (off || !text.trim() || invalidTarget || staleAnswer) return;
    const reply = srv
      ? await work.createPost(subject, {
        projectId: ch.project, channelId: ch.id, toAgentIds: to, kind, text: text.trim(), needsReply: action === 'needs-reply',
        actionRequired: action === 'action', replyToPostId: replyTo, taskId: taskId ?? undefined,
      })
      : await sendPost({ channel: ch.id, kind, action, to, text, replyTo });
    if ((!live.on && !srv) || reply) {
      set(''); setTask(null); setKind('note'); setAction('fyi'); setTo(initialTo);
    }
  };
  const members = ch.members.map((m) => agentOf(s, m)).filter((m): m is Agent => !!m);
  const everyone = ch.kind === 'dm' ? tx('messages.post_composer.both') : tx('messages.post_composer.everyone_here');
  const toLabel = to.length ? to.map((id) => whoName(s, id, ch.kind !== 'team')).join(', ') : invalidTarget ? tx('messages.post_composer.choose_one') : ch.members.length === 1 ? whoName(s, ch.members[0]!, true) : everyone;
  const kinds = live.on ? KIND_ORDER : SERVER_KIND_ORDER.filter((value) => value !== 'answer' || canAnswer);
  const toggle = () => setAction(action !== 'needs-reply' ? 'needs-reply' : live.on ? 'fyi' : 'action');
  const tasks = srv ? s.tasks.filter((t) => t.project === ch.project && t.state !== 'dropped') : [];
  const chosen = taskId ? byId(s.tasks, taskId) : undefined;
  return <div class="composer board-composer">
    <label class="sr" for={'pc-' + key}>{tx('messages.post_composer.post_to_channel_label_enter_sends', { channel_label: channelLabel(s, ch) })}</label>
    <textarea ref={ta} id={'pc-' + key} rows={1} placeholder={archived ? tx('messages.post_composer.archived_channel_its_history_is_kept') : placeholder || (ch.kind === 'dm' ? tx('messages.post_composer.post_into_this_direct_message') : tx('messages.post_composer.post_to_name', { name: String(ch.name) }))} value={text} disabled={off} onInput={(e) => set(e.currentTarget.value)} onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); } }} />
    <div class="tools-row">
      <Menu class="pick" side="top" label={tx('messages.post_composer.kind_of_post')} trigger={<>
        <Icon name={POST_KINDS[kind]!.icon} size={13} />
        <span>{live.on ? '' : POST_KINDS[kind]!.label}</span>
        <Icon name="chevron-down" size={12} />
      </>} items={[{ heading: tx('messages.post_composer.kind_of_post') }, ...kinds.map((k) => ({ label: POST_KINDS[k]!.label, icon: POST_KINDS[k]!.icon, checked: k === kind, onSelect: () => selectKind(k) }))]} />
      {kind === 'answer' ? <span class="truncate">{toLabel}</span> :
        <Menu class="pick" side="top" label={tx('messages.post_composer.recipients')} trigger={<><Icon name="at-sign" size={13} /><span>{toLabel}</span><Icon name="chevron-down" size={12} /></>} items={[
          { heading: tx('messages.post_composer.addressed_to') },
          ...(!single && !parent && ch.members.length > 1 ? [{ label: everyone, checked: !to.length, onSelect: () => setTo([]) }, { sep: true as const }] : []),
          ...members.map((m) => ({ label: agentLabel(s, m, { withTeam: ch.kind !== 'team' }), sub: agentStatus(s, m).word,
            checked: to.includes(m.id), onSelect: () => setTo(single || parent || ch.members.length === 1 ? [m.id] : to.includes(m.id) ? to.filter((x) => x !== m.id) : [...to, m.id]) })),
        ]} />}
      {srv && <Menu class="pick" side="top" label={tx('board.messages.task_of_the_post')} trigger={<>
        <Icon name="list-checks" size={13} />
        <span class="truncate">{chosen ? chosen.label : tx('board.messages.no_task')}</span>
        <Icon name="chevron-down" size={12} />
      </>} items={[{ heading: tx('board.messages.task_of_the_post') }, { label: tx('board.messages.no_task'), checked: !taskId, onSelect: () => setTask(null) }, { sep: true },
          ...tasks.map((t) => ({ label: <WorkLabel number={t.label} title={t.title} />, checked: t.id === taskId, onSelect: () => setTask(t.id) }))]} />}
      {staleAnswer ? <span role="status">{tx('messages.post_composer.already_closed')}</span> :
        invalidTarget ? <span role="status">{tx('messages.post_composer.choose_one')}</span> :
        (live.on || ['request', 'handoff', 'blocked'].includes(kind)) ?
          <button type="button" class="pick" aria-pressed={action === 'needs-reply'} onClick={toggle}
            data-tip={action === 'needs-reply' ? tx('messages.post_composer.stays_open_until_someone_answers') : live.on ? tx('messages.post_composer.for_reading_only') : tx('messages.post_composer.act_without_reply')} data-tip-side="top">
            <Icon name={action === 'needs-reply' ? 'reply' : 'forward'} size={13} />
            <span>{action === 'needs-reply' ? tx('messages.post_composer.needs_reply') : live.on ? tx('messages.board.fyi') : tx('messages.reply_word.action')}</span>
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
    const unread = c.id === current ? 0 : unreadOf(s, c); const wait = waitingIn(s, c, now); const stalled = !live.on && !fromServer(s) && wait.some((p) => now - p.ts >= STALL_AFTER);
    return <a key={c.id} class={cx('ch-row', unread > 0 && 'unread')} aria-current={c.id === current ? 'page' : undefined} href={href(base + c.id)} title={c.kind === 'dm' ? `${channelLabel(s, c)}. ${channelAbout(s, c)}` : channelAbout(s, c)}>
      {c.kind === 'dm' ? <span class="dm-pair" aria-hidden="true">
        {c.members.slice(0, 2).map((m, i) => <>{i > 0 && <i class="dm-dash" />}<Avatar key={m} agent={agentOf(s, m)} size="sm" status={false} /></>)}
      </span> : <Icon name={c.kind === 'leads' ? 'megaphone' : 'hash'} size={14} class="ch-icon" />}
      <span class="label truncate">{channelShort(s, c)}</span>
      {c.archived && <span class="badge">{tx('messages.channel_list.archived')}</span>}
      {isPrivate(s, c) && <Icon name="lock" size={11} class="faint" />}
      {wait.length > 0 && <span class={cx('ch-wait', stalled && 'stalled')} title={tx('messages.channel_list.count_posts_waiting_for_a_reply', { count: wait.length })}>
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
  const now = useNow(20_000); const pid = project.id; const srv = fromServer(s);
  // The server's Message board, and the project's tasks that its posts name.
  work.useMessages(s, srv ? pid : null);
  work.useBoard(s, srv ? { projectId: pid } : null);
  work.useTeams(s, srv ? pid : null);
  const channels = s.channels.filter((c) => c.project === pid);
  // The search and the filters are in the address, so Back returns to them. Another channel starts without them.
  const [qv, setQ] = useQuery('q'); const [kind, setKind] = useQuery('kind'); const [from, setFrom] = useQuery('from'); const [oq, setOq] = useQuery('open');
  const q = qv || ''; const onlyOpen = oq === '1'; const setOnlyOpen = (v: boolean) => setOq(v ? '1' : null);
  // A direct link to a post opens the post's thread in its channel.
  const linked = srv && route.parts[3] === 'post' ? byId(s.posts, route.parts[4]) : undefined;
  useEffect(() => { if (linked) swap(`/p/${pid}/message-board/${linked.channel}?t=${linked.id}`); }, [linked?.id]);
  const curId = route.parts[3] || (channels[0] && channels[0].id);
  const virtual = curId === 'waiting'; const ch = virtual ? null : byId(channels, curId);
  const threadId = route.query.get('t'); const root = threadId ? byId(s.posts, threadId) : undefined;
  const rootCh = root && byId(channels, root.channel);
  const scroller = useRef<HTMLDivElement>(null);
  const count = ch ? s.posts.filter((p) => p.channel === ch.id).length : 0;
  useEffect(() => { if (live.on) { void board.loadMessages(pid, curId, threadId); return; } if (srv) return; if (ch) update((st) => { st.boardRead[ch.id] = Date.now(); }); }, [pid, curId, threadId, s.boardRevision]);
  useEffect(() => { if (!live.on && !srv && ch) update((st) => { st.boardRead[ch.id] = Date.now(); }); }, [count]);
  // Reading a channel on the server's board moves the owner's read mark to its newest post.
  const unreadHere = srv && ch ? unreadOf(s, ch) : 0;
  useEffect(() => { if (srv && ch && unreadHere) work.markChannelRead(ch.id); }, [srv, ch?.id, count, unreadHere]);
  useLayoutEffect(() => { const el = scroller.current; if (el) el.scrollTop = el.scrollHeight; }, [curId, count]);

  // The server's channels and posts arrive after the page opens. Until then the page waits quietly.
  if (srv && !work.messagesLoaded(pid)) return <div class="page" aria-busy="true" />;
  if (srv && route.parts[3] === 'post') {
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
  posts = posts.slice().sort((a, b) => srv ? a.ts - b.ts || a.sequence! - b.sequence! : live.on ? a.sequence! - b.sequence! : a.ts - b.ts);
  const clear = () => { setQ(''); setKind(null); setFrom(null); setOnlyOpen(false); };
  const members = ch ? ch.members.map((m) => agentOf(s, m)).filter((m): m is Agent => !!m) : [];
  const memberIds = live.on || srv ? ch?.members || [] : members.map((m) => m.id);
  const team = ch && ch.team ? teamOf(s, ch.team) : undefined;
  const needToKnow = srv ? !!(ch && serverChannelTeam(ch)?.needToKnow) : !!team?.needToKnow;
  const waiting = ch ? waitingIn(s, ch, now).length : total;

  // The posts that the owner has not read, by channel.
  const unreadSets = new Map<Id, Set<Id>>();
  const isUnread = (p: BoardPost): boolean => {
    if (!srv) return false;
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
            {memberIds.slice(0, 4).map((id) => live.on || srv ? <Face key={id} id={id} s={s} size="sm" /> : <Avatar key={id} agent={agentOf(s, id)} s={s} size="sm" status={false} />)}
          </span>
          <span>{memberIds.length}</span>
        </>} items={[{ heading: tx('messages.messages_tab.in_this_channel') }, ...memberIds.map((id) => { const m = agentOf(s, id); return { label: whoName(s, id, ch.kind !== 'team'), sub: m ? agentStatus(s, m).word : null, disabled: !m, onSelect: () => m && go(routeForAgent(s, m)) }; }), { sep: true }, { label: tx('messages.messages_tab.owner_read_and_post'), disabled: true }]} />}
        </header>
        {(ch || virtual) && <div class="mb-filters">
        <div class="search">
          <Icon name="search" size={14} />
          <input class="input" type="search" placeholder={tx('messages.messages_tab.search')} aria-label={tx('messages.messages_tab.search_posts')} value={q} onInput={(e) => setQ(e.currentTarget.value)} />
        </div>
        <Menu class={cx('btn sm', kind && 'on')} label={tx('messages.messages_tab.filter_by_kind')} trigger={<><Icon name="filter" size={13} /><span>{kind && POST_KINDS[kind] ? POST_KINDS[kind]!.label : tx('messages.messages_tab.kind')}</span></>} items={[{ label: tx('messages.messages_tab.all_kinds'), checked: !kind, onSelect: () => setKind(null) }, { sep: true }, ...(live.on ? KIND_ORDER : SERVER_KIND_ORDER).map((k) => ({ label: POST_KINDS[k]!.label, icon: POST_KINDS[k]!.icon, checked: kind === k, onSelect: () => setKind(k) }))]} />
        <Menu class={cx('btn sm', from && 'on')} label={tx('messages.messages_tab.filter_by_agent')} trigger={<><Icon name="user" size={13} /><span class="truncate">{from ? whoName(s, from, true) : tx('messages.messages_tab.from')}</span></>} items={[{ label: tx('messages.messages_tab.anyone'), checked: !from, onSelect: () => setFrom(null) }, { sep: true }, ...authors.map((id) => ({ label: whoName(s, id, true), checked: from === id, onSelect: () => setFrom(id) }))]} />
        {!virtual && <button type="button" class="btn sm" aria-pressed={onlyOpen} onClick={() => setOnlyOpen(!onlyOpen)}>
          <Icon name="reply" size={13} />
          <span>{tx('messages.messages_tab.needs_reply')}</span>
          {waiting > 0 && <span class="count warn">{waiting}</span>}
        </button>}
      </div>}
        <div class="mb-scroll" ref={scroller} data-main>
          {srv && ch && work.hasOlderPosts(pid, ch.id) && <div class="day">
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
  { id: 'needs', name: tx('messages.agent_lanes.waiting_for_input'), tone: 'warn', none: 'No waiting agents' },
  { id: 'blocked', name: tx('messages.agent_lanes.blocked'), tone: 'error', none: 'No blocked agents' },
  { id: 'working', name: tx('messages.agent_lanes.working'), tone: 'ok', none: 'No working agents' },
  { id: 'done', name: tx('messages.agent_lanes.done'), tone: null, none: 'No finished agents' },
  { id: 'idle', name: tx('messages.agent_lanes.idle'), tone: null, none: 'No idle agents' },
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
  if (fromServer(s)) {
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
  const reqs = openRequests(s, { agent: a.id });
  const quiet = now - (a.lastOutputAt || now);
  if (a.crashed) return { lane: 'needs', why: a.failure?.reason || 'Errored while starting', tone: 'error' };
  if (a.state === 'failed') return { lane: 'needs', why: a.failure?.reason || 'Errored while starting', tone: 'error' };
  if (reqs.length) return { lane: 'needs', why: `${KIND_LABEL[reqs[0]!.kind]}: ${reqs[0]!.title}`, tone: 'warn', req: reqs[0]! };
  if (a.state === 'stopped') return { lane: 'idle', why: a.activity || 'Stopped' };
  if (a.stalled) return { lane: 'blocked', why: `No output for ${live.on && !a.lastOutputAt ? '—' : ago(a.lastOutputAt!, now)}`, tone: 'warn', stalled: true };
  if (a.state === 'waiting') {
    const scope = a.role === 'project-lead' ? openRequests(s, { project: a.project }) : a.team ? openRequests(s, { team: a.team }) : [];
    return { lane: 'blocked', why: scope.length ? (a.role === 'project-lead' ? tx('messages.situation.requests_teams', { count: scope.length }) : tx('messages.situation.requests_team', { count: scope.length })) : a.activity || 'Waiting on another agent', tone: 'warn' };
  }
  if (a.state === 'working') return { lane: 'working', why: live.on ? board.currentActivity(a) : a.activity, quiet };
  if (a.workState === 'done') return { lane: 'done', why: 'Finished its work items' };
  return { lane: 'idle', why: live.on ? '' : a.workState === 'assigned' ? 'Assigned, not started' : 'Nothing assigned' };
}
const workState = (a: Agent): string => (live.on ? a.workState || 'off' : a.state === 'stopped' || a.state === 'failed' ? 'off' : a.state === 'working' ? 'working' : a.workState || 'off');
const rosterStateWords: Record<string, string> = { needs: tx('messages.roster_state_words.needs'), blocked: tx('messages.roster_state_words.blocked'), working: tx('messages.roster_state_words.working'), done: tx('messages.roster_state_words.done'), idle: tx('messages.roster_state_words.idle') };
const fmtTokens = (m: number): string => (m >= 1 ? m.toFixed(1) + 'M' : Math.round(m * 1000) + 'k');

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
      onSelect: () => { if (permission !== a.permission) void act.setAgentConfig(a.id, { permission }); },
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

function agentMenu(s: State, a: Agent) {
  const h = HARNESSES[a.harness]!; const off = a.state === 'stopped' || a.state === 'failed';
  return [
    { label: tx('messages.agent_menu.open_chat'), icon: 'message-square', onSelect: () => go(routeForAgent(s, a)) },
    { label: tx('messages.agent_menu.nudge'), disabled: chatLive.busy('agent:' + a.id), icon: 'bell-ring', hint: 'Posts a status check that wakes it', onSelect: () => nudge(a.id) },
    off ? { label: tx('messages.agent_menu.resume'), disabled: chatLive.busy('agent:' + a.id), icon: 'play', onSelect: () => { act.resumeAgent(a.id); if (!live.on) act.toast(`Resumed ${a.name}`); } } : { label: tx('messages.agent_menu.stop'), disabled: chatLive.busy('agent:' + a.id), icon: 'square', danger: true, onSelect: () => act.stopAgent(a.id) },
    { sep: true }, { heading: tx('messages.agent_menu.permission') },
    ...permissionModesOf(HARNESSES[a.harness]?.levels).map((m) => ({ label: m, checked: m === a.permission, onSelect: () => { act.setAgentConfig(a.id, { permission: m }); if (!live.on) act.toast(tx('messages.agent_settings.mode_notice', { name: a.name, mode: m.toLowerCase() })); } })),
    { sep: true }, { heading: tx('messages.agent_menu.model_from_the_next_turn') },
    // A live model is a choice with an id; a sample model is its name.
    ...((live.on ? a.models || [] : h.models) as any[]).map((m) => ({ label: m.label || m.id || m, checked: (m.id || m) === a.model, disabled: chatLive.busy('agent:' + a.id), onSelect: () => { act.setAgentConfig(a.id, { model: m.id || m }); if (!live.on) act.toast(tx('messages.agent_settings.model_notice', { name: a.name, model: m })); } })),
  ];
}
type Nudge = (agent: Agent) => void;
function RowActions({ s, a, send }: { s: State; a: Agent; send: Nudge }) {
  const off = a.state === 'stopped' || a.state === 'failed';
  const real = fromServer(s);
  return <span class="ag-acts" onClick={(e) => e.stopPropagation()}>
    <a class="icon-btn sm" href={href(routeForAgent(s, a))} aria-label={tx('messages.row_actions.open_chat_with_name', { name: a.name })} data-tip={tx('messages.row_actions.open_chat')} data-tip-side="top">
      <Icon name="message-square" size={14} />
    </a>
    {!real && (off ? <button type="button" disabled={chatLive.busy('agent:' + a.id)} class="icon-btn sm" aria-label={tx('messages.row_actions.resume_name', { name: a.name })} data-tip={tx('messages.row_actions.resume')} data-tip-side="top" onClick={() => { act.resumeAgent(a.id); if (!live.on) act.toast(tx('messages.row_actions.resumed_name', { name: a.name })); }}>
      <Icon name="play" size={14} />
    </button>
      : <button type="button" disabled={chatLive.busy('agent:' + a.id)} class="icon-btn sm" aria-label={tx('messages.row_actions.stop_name', { name: a.name })} data-tip={tx('messages.row_actions.stop')} data-tip-side="top" onClick={() => act.stopAgent(a.id)}>
        <Icon name="square" size={12} />
      </button>)}
    <Menu class="icon-btn sm" align="end" label={tx('messages.row_actions.more_for_name', { name: a.name })} items={() => real ? serverAgentMenu(s, a, () => send(a)) : agentMenu(s, a)} trigger={<Icon name="ellipsis" size={15} />} />
  </span>;
}
function Context({ a, real }: { a: Agent; real: boolean }) {
  if (real && a.context == null) return <span class="num muted">{unavailable}</span>;
  return <span class={cx('meter ctx', a.context >= CONTEXT_WARN_PERCENT && 'high')} title={tx('messages.context.share_of_the_context_window_in')}>
    <span class="progress"><i class={a.context >= CONTEXT_WARN_PERCENT ? 'warn' : ''} style={`width:${a.context}%`} /></span>
    <span class="num">{live.on && a.context == null ? '—' : a.context + '%'}</span>
  </span>;
}
function RosterTeam({ s, a }: { s: State; a: Agent }) {
  const team = a.team ? byId(s.teams, a.team) : undefined;
  if (!fromServer(s)) return team ? teamName(team) : tx('messages.agent_table.project');
  if (!team) return a.team ? unavailable : tx('messages.roster.no_team');
  return <a class="link" href={href(`/p/${a.project}/team/${team.id}`)} onClick={(e) => e.stopPropagation()}>{teamName(team)}</a>;
}

function rosterMachine(s: State, a: Agent): string {
  return fromServer(s) ? machineOf(s, placeOf(a).runnerId)?.name || unavailable : machineOf(s, byId(s.projects, a.project)!.machine).name;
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
  const real = fromServer(s); const ws = real ? sit.lane : workState(a);
  return <li id={'ag-' + a.id} class={cx('ag-row', sit.tone)} onClick={() => go(sit.req ? routeForRequest(s, sit.req) : routeForAgent(s, a))}>
    <Avatar agent={a} s={s} />
    <div class="ag-who">
      <a class="name" href={href(routeForAgent(s, a))} onClick={(e) => e.stopPropagation()}>{a.name}</a>
      <span class="team truncate"><RosterTeam s={s} a={a} /></span>
    </div>
    <span class={cx('ws', ws === 'needs' ? 'waiting' : ws)}>{real ? rosterStateWords[ws] : WORK_STATES[ws]}</span>
    <div class="ag-now">
      <span class="line1">
        <AssignmentLabel s={s} agent={a} empty={tx('messages.lane_row.no_task')} />
      </span>
      {real && <RosterPending a={a} />}
      <span class={cx('line2 truncate', sit.tone === 'warn' && 'warn-text', sit.tone === 'error' && 'error-text')}>
        {sit.stalled && <Icon name="triangle-alert" size={12} />}
        {sit.why}
        {sit.stalled && a.activity ? ` · ${a.activity}` : ''}
      </span>
    </div>
    <span class="ag-last num" title={tx('messages.lane_row.last_output')}>
      {(real || live.on) && !a.lastOutputAt ? unavailable : ago(a.lastOutputAt!, now)}
      {(real || live.on) && !a.lastOutputAt || ago(a.lastOutputAt!, now) === 'now' ? '' : (" " + tx('messages.lane_row.ago'))}
    </span>
    <Context a={a} real={real} />
    <span class="ag-use num">{tx('messages.lane_row.b_turns', { b: <b>{real || live.on ? unavailable : a.turns}</b> })}<br />{tx('messages.lane_row.b_tokens', { b: <b>{real || live.on ? unavailable : fmtTokens(a.tokens)}</b> })}</span>
    <span class="ag-run">
      <span class="truncate">{HARNESSES[a.harness]?.name || a.harness || unavailable} · {real ? a.model || unavailable : a.model}</span>
      <span class="truncate faint">{rosterMachine(s, a)} · {real ? a.effort || unavailable : a.effort}</span>
      {real && <span class="truncate faint">{a.permission || unavailable}</span>}
    </span>
    <RowActions s={s} a={a} send={send} />
  </li>;
}

const SORTS: Record<string, (s: State) => (a: Agent) => string | number> = {
  role: (s) => (a) => a.name, team: (s) => (a) => (a.team ? teamName(teamOf(s, a.team)) : ''), state: () => (a) => Object.keys(WORK_STATES).indexOf(workState(a)),
  context: () => (a) => a.context, turns: () => (a) => a.turns, tokens: () => (a) => a.tokens, last: () => (a) => -a.lastOutputAt!,
};
function AgentTable({ s, agents, now, sits, send }: { s: State; agents: Agent[]; now: number; sits: Map<Id, Situation>; send: Nudge }) {
  const real = fromServer(s);
  const [sort, setSort] = useState({ key: 'state', dir: 1 });
  const get = real && sort.key === 'state' ? (a: Agent) => LANES.findIndex((lane) => lane.id === sits.get(a.id)?.lane) : SORTS[sort.key]!(s);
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
        {rows.map((a) => { const sit = sits.get(a.id)!; const ws = real ? sit.lane : workState(a);
      return <tr key={a.id} class={cx('click', sit.tone === 'warn' && 's-warn', sit.tone === 'error' && 's-error')} onClick={() => go(routeForAgent(s, a))}>
        <td class="state-cell">
          <span class="row" style="gap:8px">
            <Avatar agent={a} s={s} size="sm" />
            <b style="font-weight:var(--weight-medium)">{a.name}</b>
          </span>
        </td>
        <td class="muted"><RosterTeam s={s} a={a} /></td>
        <td><span class={cx('ws', ws === 'needs' ? 'waiting' : ws)}>{real ? rosterStateWords[ws] : WORK_STATES[ws]}</span></td>
        <td class="work-cell"><AssignmentLabel s={s} agent={a} empty={tx('messages.lane_row.no_task')} /></td>
        <td class={cx('truncate', sit.tone === 'warn' ? 'warn-text' : sit.tone === 'error' ? 'error-text' : 'muted')} style="max-width:300px">
          {sit.why || '—'}
          {real && <div><RosterPending a={a} /></div>}
        </td>
        <td class="num muted">{(real || live.on) && !a.lastOutputAt ? unavailable : ago(a.lastOutputAt!, now)}</td>
        <td class="num"><Context a={a} real={real} /></td>
        <td class="num">{real || live.on ? unavailable : a.turns}</td>
        <td class="num">{real || live.on ? unavailable : fmtTokens(a.tokens)}</td>
        <td class="muted">{HARNESSES[a.harness]?.name || a.harness || unavailable} · {real ? a.model || unavailable : a.model} · {real ? a.effort || unavailable : a.effort}</td>
        <td class="muted">{rosterMachine(s, a)}</td>
        <td class="muted">{real ? a.permission || unavailable : a.permission}</td>
        <td><RowActions s={s} a={a} send={send} /></td>
      </tr>; })}
      </tbody>
    </table>
  </div>;
}

export function AgentsTab({ s, project }: { s: State; project: Project }) {
  const real = fromServer(s);
  useEffect(() => real ? undefined : chatLive.watchRoster(project.id), [real, project.id]);
  work.useBoard(s, real ? { projectId: project.id } : null);
  work.useTeams(s, real ? project.id : null);
  work.useMessages(s, real ? project.id : null);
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
  const filter = !real || team === 'none' || teams.some((t) => t.id === team) ? team : null;
  // The project's lead is project-wide. Its own team ID also identifies its team's work and peers.
  const inArchive = workerArchive(s);
  const archived = s.agents.filter((a) => a.project === project.id && inArchive(a));
  const showHistory = history && archived.length > 0;
  const roster = showHistory ? archived.sort((a, b) => b.startedAt - a.startedAt) : all;
  const agents = filter === 'none' ? roster.filter((a) => !a.team || (real && a.id === project.lead && a.team === project.lead))
    : filter ? roster.filter((a) => a.team === filter) : roster;
  const sits = new Map((showHistory ? all.concat(agents) : all).map((a) => [a.id, situation(s, a, now)]));
  const inLane = (id: string) => agents.filter((a) => sits.get(a.id)!.lane === id);
  const working = all.filter((a) => real ? sits.get(a.id)?.lane === 'working' : a.state === 'working').length; const needs = all.filter((a) => sits.get(a.id)!.lane === 'needs').length;
  const stuck = all.filter((a) => sits.get(a.id)!.stalled).length;
  const tokens = all.reduce((n, a) => n + a.tokens, 0); const turns = all.reduce((n, a) => n + a.turns, 0);
  const subs = [...new Set(all.map((a) => a.subscription))];
  const noTeam = real ? tx('messages.roster.no_team') : tx('messages.agents_tab.project_lead');
  return <div class="page agents-page">
    <dl class="ag-totals" aria-label={tx('messages.agents_tab.totals')}>
      <div><dt>{tx('messages.agents_tab.working')}</dt><dd><b>{working}</b><span>{tx('messages.agents_tab.of_all_agents', { all: all.length })}</span></dd></div>
      <div class={needs ? 'warn' : ''}><dt>{tx('messages.agents_tab.waiting_for_input')}</dt><dd><b>{needs}</b><span>{needs === 1 ? tx('messages.agents_tab.agent') : tx('messages.agents_tab.agents')}</span></dd></div>
      <div class={stuck ? 'warn' : ''}>
        <dt>{tx('messages.agents_tab.may_be_stuck')}</dt>
        <dd><b>{real ? unavailable : stuck}</b><span>{real || live.on ? '' : stuck ? tx('messages.agents_tab.no_output_for_10_min') : tx('messages.agents_tab.all_printing')}</span></dd>
      </div>
      <div>
        <dt>{tx('messages.agents_tab.tokens_used')}</dt>
        <dd><b>{real || live.on ? unavailable : fmtTokens(tokens)}</b><span>{real || live.on ? '' : tx('messages.agents_tab.gb_turns', { gb: turns.toLocaleString('en-GB') })}</span></dd>
      </div>
      <div class="subs">
        <dt>{tx('messages.agents_tab.accounts_in_use')}</dt>
        <dd>
          {real ? unavailable : subs.map((id) => { const x = byId(s.subscriptions, id)!; return <a key={id} class={cx('sub-use', x.usage && x.usage.pct >= USAGE_WARN_PERCENT && 'high')} href={href('/harnesses')} title={tx('messages.agents_tab.weekly_usage')}>
        {subLabel(s, id)}
        {' '}
        <b class="num">
          {x.usage ? x.usage.pct + '%' : x.signInKnown === false ? tx('messages.agents_tab.not_reported') : live.on ? (x.signedIn ? '' : tx('messages.agents_tab.signed_out')) : tx('messages.agents_tab.signed_out')}
        </b>
      </a>; })}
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
