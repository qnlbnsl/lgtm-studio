// The Project view: the conversation with the project lead in the centre, and the end
// result beside it. In Define the end result is a draft that the lead rewrites as the owner
// answers. Each question holds one decision. An answered question stays where it was asked.
import { useState, useEffect, useLayoutEffect, useMemo, useRef } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { AgentFailureReason, AgentState, ThreadItemKind, ThreadNoteKind, ToolStatus, type Agent as LeadRecord, type ThreadItem as LeadItem } from '@lgtm/api/agents';
import { Icon, cx, href, go, update, clock, dayLabel, ago, useNow, useMedia, plural } from '../lib';
import { STAGES, ROLES, agentsOfProject, agentOf, leadOf, threadOf, byId, teamsOf, teamName, agentsOfTeam, agentStatus, agentLabel, answerableRequests, routeForRequest, questionRoute, questionsView, KIND_LABEL } from '../data';
import { defineOf, openQuestions, answerQuestion, setAbout, agree } from '../define';
import { Avatar, Paras, RequestBlock, Composer, Resizer, Menu, canMessage, ReadOnlyBar, useRealLeadActions } from '../ui';
import { pasteCommand } from './terminal';
import { ThreadView, messageRefs, sampleRows, type ThreadRow } from '../thread';
import * as act from '../actions';
import { followLeadThread, messageReferences, type LeadThread, type LeadThreadView } from '../server/agent-thread';
import { survivalFailureText, survivalNoteText } from '../server/agent-copy';
import { captureSession, type SessionScope } from '../server/sync';
import * as work from '../server/work-records';
import type { WireStatement } from '../server/work-records';
import { agentRunsLine } from '../harnesses';
import type { ComponentChildren, TextareaHTMLAttributes } from 'preact';
import type { Agent, Id, Ms, Project, Request, State, ThreadItem, UiState } from '../types';
import { t as tx } from '../texts';

/** The Define record of a project, as define.ts holds it. */
type Define = NonNullable<ReturnType<typeof defineOf>>;
type DefineQuestion = Define['questions'][number];
/** An answer marked but not sent yet. */
interface Pick { option: string | null; note: string; always: boolean }
/** The fields of the page's own state that the Project view keeps. */
type MissionUi = UiState & { picks?: Record<string, Pick>; asks?: Record<string, boolean>; docks?: Record<Id, boolean>; mcPane?: string; about?: number | null };
/** A thread item as the Project view reads it: Define adds questions, notes and activity lines. */
type MissionItem = ThreadItem & { q?: Id; about?: number; tone?: string; items?: ThreadItem[] };
interface AskOption { id: string; label: string; example?: string; rec?: boolean; note?: string | null | undefined }
interface Answered { text?: string | undefined; note?: string | undefined; ts?: Ms | undefined; option: string | null }
/** One statement of the end result: a Define draft statement, or one of the workflow's. */
interface StatementRow { n: number; lead: string; rest?: string | null | undefined; state: string; was?: string | null; question?: string | null; asked?: boolean; notes?: string[] }

const RESULT_WORD: Record<string, [string, string]> = { holds: ['success', tx('mission.result_word.holds_holds')], building: ['plain', tx('mission.result_word.building_being_built')], review: ['info', tx('mission.result_word.review_in_review')], stuck: ['warn', tx('mission.result_word.stuck_stuck')], dropped: ['', tx('mission.result_word.dropped_dropped')], open: ['', tx('mission.result_word.open_not_started')] };
const DRAFT_WORD: Record<string, [string, string]> = { changed: ['info', tx('mission.draft_word.changed_changed')], agreed: ['success', tx('mission.draft_word.agreed_agreed')] };

const since = (ts: number, now: number) => { const a = ago(ts, now); return a === 'now' ? 'just now' : a + ' ago'; };
const setPane = (pane: string) => update((s) => { (s.ui as MissionUi).mcPane = pane; });
// Shows the other half of a decision: the statement a question is about, or the question
// that holds a statement open. On a narrow screen it switches to that half first.
function jump(id: string, pane: string) {
  setPane(pane);
  setTimeout(() => {
    const el = document.getElementById(id); if (!el) return;
    el.scrollIntoView({ block: 'center', behavior: 'smooth' });
    el.classList.remove('mc-flash'); void (el as HTMLElement).offsetWidth; el.classList.add('mc-flash');
  }, 30);
}
const focusBox = (agentId: Id) => setTimeout(() => document.getElementById('composer-' + agentId)?.focus(), 30);

// ---- one decision that waits for the owner ---------------------------------------------
// A question of the Define phase, a question from a team, and an approval all read the same
// way: one line that opens and closes on its own, and under it the decision, its answers as
// rows, and one button that sends. Choosing a row only marks it. The decisions that wait sit
// above the message box. An answered one stays in the conversation where it was asked.
const pick = (key: string, patch: Partial<Pick>) => update((s) => { (s.ui as MissionUi).picks = { ...((s.ui as MissionUi).picks || {}), [key]: { option: null, note: '', always: false, ...(((s.ui as MissionUi).picks || {})[key] as Pick | undefined), ...patch } }; });
const setAsk = (id: string, open: boolean) => update((s) => { (s.ui as MissionUi).asks = { ...((s.ui as MissionUi).asks || {}), [id]: open }; });
const forget = (id: string) => update((s) => { if ((s.ui as MissionUi).picks) delete (s.ui as MissionUi).picks![id]; if ((s.ui as MissionUi).asks) delete (s.ui as MissionUi).asks![id]; });
// A text box that grows with its text to six lines, and scrolls after that.
function GrowText(props: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  const el = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const t = el.current; if (!t) return;
    t.style.height = '';
    const cs = getComputedStyle(t); const edges = t.offsetHeight - t.clientHeight;
    const most = 6 * parseFloat(cs.lineHeight) + parseFloat(cs.paddingTop) + parseFloat(cs.paddingBottom) + edges;
    t.style.height = Math.min(Math.max(t.scrollHeight + edges, t.offsetHeight), Math.ceil(most)) + 'px';
  }, [props.value]);
  return <textarea ref={el} {...props} />;
}

// The dock of one project is one line until it is opened.
const setDock = (pid: Id, open: boolean) => update((s) => { (s.ui as MissionUi).docks = { ...((s.ui as MissionUi).docks || {}), [pid]: open }; });
const showAsk = (id: string, pid: Id) => { setDock(pid, true); setAsk(id, true); jump(id, 'talk'); };
const recut = (r: Request | undefined) => r && (r.kind === 'question' || r.kind === 'approval');
const askId = (x: { id: Id; kind?: string }) => (x.kind ? 'mc-r-' : 'mc-q-') + x.id;
// Everything in the lead's conversation that waits for an answer, in the order it was asked.
function waitingOf(s: State, agent: Agent, d: Define | null): (DefineQuestion | Request)[] {
  const list: (DefineQuestion | Request)[] = [];
  for (const it of threadOf(s, agent.id) as MissionItem[]) {
    if (it.type === 'question') { const q = d?.questions.find((x: DefineQuestion) => x.id === it.q); if (q?.status === 'open') list.push(q); }
    for (const rid of it.type === 'request' ? [it.requestId] : it.requests || []) { const r = byId(s.requests, rid); if (recut(r) && r!.status === 'open' && !r!.heldBy) list.push(r!); }
  }
  return list;
}

interface AskProps {
  s: State; id: string; open: boolean; answered?: Answered | null; kind?: string | undefined; from?: Agent | null; askedAt: Ms; title: string;
  children?: ComponentChildren; options: AskOption[]; own?: boolean; standing?: Record<string, string> | null; why?: ComponentChildren;
  thread?: (() => void) | null; details?: string | null; onSend: (option: string | null, note: string, always: boolean) => void;
}
function Ask({ s, id, open, answered = null, kind = 'Question', from, askedAt, title, children, options, own = true, standing = null, why = null, thread = null, details = null, onSend }: AskProps) {
  const now = useNow(); const [whyOpen, setWhyOpen] = useState(false);
  const who = from && agentLabel(s, from, { withTeam: true });
  const chosen: Pick = answered ? { option: answered.option, note: '', always: false } : ((s.ui as MissionUi).picks || {})[id] || { option: null, note: '', always: false };
  const isOwn = chosen.option === 'own'; const ready = isOwn ? !!chosen.note.trim() : !!chosen.option;
  const marked = options.find((o) => o.id === chosen.option);
  const send = () => { if (!ready) return; forget(id); onSend(isOwn ? null : chosen.option, chosen.note.trim(), chosen.always); };
  // A row holds only the short answer. What the marked answer leads to is shown under the rows.
  const row = (o: AskOption, cls?: string) => <button type="button" key={o.id} role="radio" aria-checked={chosen.option === o.id} disabled={!!answered} class={cx('mc-opt', cls)} onClick={() => { pick(id, { option: o.id }); if (o.id === 'own') setTimeout(() => document.getElementById(id + '-note')?.focus(), 30); }}>
    <Icon name={chosen.option === o.id ? 'circle-dot' : 'circle'} size={14} class="radio" />
    <span class="grow">{o.label}{o.example && <> <span class="mono eg">{o.example}</span></>}</span>
    {o.rec && <span class="mc-rec"><Icon name="sparkles" size={12} />{tx('mission.ask.recommended')}</span>}
  </button>;
  const body = open && <div class="mc-ask-body">
    {children}
    <div class={cx('mc-opts', !own && options.length === 2 && 'pair')} role="radiogroup" aria-label={tx('mission.ask.answers')}>
      {options.map((o) => row(o))}
      {own && !answered && row({ id: 'own', label: 'Other' }, 'own')}
    </div>
    {marked?.note && <p class="mc-opt-note">{marked.note}</p>}
    {isOwn && <GrowText id={id + '-note'} class="textarea mc-q-note" rows={2} aria-label={tx('mission.ask.your_answer')} placeholder={tx('mission.ask.your_answer')} value={chosen.note} onInput={(e) => pick(id, { note: e.currentTarget.value })} onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); send(); } }} />}
    {why && whyOpen && <div class="mc-why">{why}</div>}
    {(why || thread || !answered) && <footer>
      {why && <button type="button" class="mc-was-toggle" aria-expanded={whyOpen} onClick={() => setWhyOpen(!whyOpen)}>
        <Icon name="chevron-right" size={12} class="chev" />
        {tx('mission.ask.impact')}
      </button>}
      {thread && <button type="button" class="btn ghost sm" onClick={thread}><Icon name="message-square" size={13} />{tx('mission.ask.open_thread')}</button>}
      {!answered && <span class="mc-q-go">
        {standing && marked && <label class="check mc-standing">
        <input type="checkbox" checked={chosen.always} onChange={(e) => pick(id, { always: e.currentTarget.checked })} />
        {standing[chosen.option!]}
      </label>}
        <button type="button" class="btn mc-send" disabled={!ready} onClick={send}><Icon name="send" size={13} />{tx('mission.ask.send_answer')}</button>
      </span>}
    </footer>}
  </div>;
  const chev = <Icon name="chevron-down" size={13} class="chev" />;
  if (answered) return <div class={cx('mc-q done', open && 'open')} id={id}>
    <button type="button" class="mc-q-asked" aria-expanded={!!open} onClick={() => setAsk(id, !open)}>
      <Icon name="check" size={14} />
      <span>{title}</span>
      {who && <small>{who}</small>}
      {chev}
    </button>
    <div class="mc-q-said">
      <span class="who">{tx('mission.ask.you')}</span>
      <p>{answered.text}{answered.note && <span>{answered.note}</span>}</p>
      <time>{clock(answered.ts!)}</time>
    </div>
    {body}
  </div>;
  // An open decision is two lines: what is asked, then its kind, its asker and its wait. The title has the
  // whole width, so a long one wraps instead of being cut. The arrow beside the fold opens it in the Questions view.
  return <section class={cx('mc-ask', open && 'open', details && 'goes')} id={id} aria-label={`${kind}: ${title}`}>
    <div class="mc-ask-top">
      <button type="button" class="mc-ask-head" aria-expanded={!!open} onClick={() => setAsk(id, !open)}>
        <span class="mc-ask-t">{title}</span>
        <span class="mc-ask-m">
          <span class="mc-label warn">{kind}</span>
          {who && <span class="who">{who}</span>}
          <time>{ago(askedAt, now)}</time>
        </span>
        <Icon name="chevrons-up-down" size={13} class="chev both" />
      </button>
      {details && <a class="icon-btn sm mc-ask-go" href={href(details)} aria-label={tx('mission.ask.open_in_questions_title', { title })} data-tip={tx('mission.ask.open_in_questions')} data-tip-side="left"><Icon name="arrow-up-right" size={14} /></a>}
    </div>
    {body}
  </section>;
}

function Question({ s, project, q, open }: { s: State; project: Project; q: DefineQuestion | undefined; open: boolean }) {
  if (!q) return null;
  const done = q.status !== 'open';
  return <Ask s={s} id={askId(q)} open={open} askedAt={q.askedAt} title={q.title} options={q.options} answered={done ? { text: q.answer!.text, note: q.answer!.note, ts: q.answer!.ts, option: q.answer!.option } : null} onSend={(option: string | null, note: string) => answerQuestion(project.id, q.id, option, note)}>
    <p>
      {q.text}
      {' '}
      <button type="button" class="mc-ref" onClick={() => jump(`mc-st-${project.id}-${q.statement}`, 'doc')}>
        {tx('mission.question.statement', { statement: q.statement })}
      </button>
    </p>
  </Ask>;
}

// A question or an approval that a team sent up. The owner answers it here. A question has
// Details, which opens it in the Questions view. Where the shell has that view, an approval has
// Details too, in place of its reason and its thread.
const ALWAYS: Record<string, string> = { allow: tx('mission.always.allow'), deny: tx('mission.always.deny') };
function TeamAsk({ s, project, r, lead, open }: { s: State; project: Project; r: Request; lead: Agent; open: boolean }) {
  const a = agentOf(s, r.agent); const isQ = r.kind === 'question'; const id = askId(r);
  const title = r.brief || r.title; const from = a && a.id !== lead.id ? a : null;
  if (r.status === 'open' && r.heldBy) return <div class="mc-note" id={id}><Icon name="clock" size={13} /><span>{tx('mission.team_ask.title_waiting_on_name', { title, name: agentOf(s, r.heldBy)?.name })}</span></div>;
  const text = r.summary || (r.body && r.body !== title ? r.body : null);
  const first = <T,>(x: T | T[] | undefined): T | null => (Array.isArray(x) ? x[0] : x) || null;
  const options: AskOption[] = isQ
    ? (r.options || []).map((o) => ({ id: o.id, label: o.label, note: o.primary ? first(r.recWhy) : o.note, rec: !!o.primary && !!(r.recommendation || r.recShort) }))
    : [{ id: 'allow', label: 'Allow once' }, { id: 'deny', label: 'Deny' }];
  const send = (option: string | null, note: string, always: boolean) => {
    if (!isQ) return act.answerRequest(r.id, always ? (option === 'deny' ? 'never' : 'always') : option);
    const opt = (r.options || []).find((o) => o.id === option);
    act.answerRequest(r.id, opt?.id || null, opt ? undefined : note);
  };
  const answered = r.status === 'open' ? null : { text: r.answer, ts: r.answeredAt,
    option: isQ ? (r.options || []).find((o) => o.label === r.answer)?.id || null : /^Allowed/.test(r.answer || '') ? 'allow' : /^Denied/.test(r.answer || '') ? 'deny' : null };
  const why = r.whyText || r.why;
  return <Ask s={s} id={id} open={open} answered={answered} kind={KIND_LABEL[r.kind]} from={from} askedAt={r.createdAt} title={title} options={options} own={isQ} standing={isQ ? null : ALWAYS} onSend={send} thread={from && !isQ && !questionsView.on ? () => act.openSidePanel(r.agent, r.id) : null} details={isQ || questionsView.on ? questionRoute(r) : null} why={!isQ && !questionsView.on && (why || r.blocks) && <><Paras list={why} />{r.blocks && <p>{tx('mission.team_ask.blocks', { blocks: r.blocks })}</p>}</>}>
    {text && <p>
      {text}
      {r.statement && <>
      {' '}
      <button type="button" class="mc-ref" onClick={() => jump(`mc-st-${project.id}-${r.statement}`, 'doc')}>
        {tx('mission.team_ask.statement', { statement: r.statement })}
      </button>
    </>}
    </p>}
    {!isQ && <div class="mc-cmd">
      {r.command ? <pre>{r.command}</pre> : <pre class="hid">Input hidden by the harness</pre>}
      <small>{r.tool ? tx('mission.team_ask.tool_in', { tool: r.tool }) : tx('mission.team_ask.in')}<span class="mono">{r.folder}</span></small>
    </div>}
  </Ask>;
}
// The decisions that wait, above the message box. Each line opens and closes on its own.
// The first one starts open.
function Dock({ s, project, lead, d }: { s: State; project: Project; lead: Agent; d: Define | null }) {
  const list = waitingOf(s, lead, d);
  if (!list.length) return null;
  const shown = !!((s.ui as MissionUi).docks || {})[project.id];
  const approvals = list.filter((x) => x.kind === 'approval').length; const questions = list.length - approvals;
  const kinds = [questions && tx('mission.dock.count_questions', { count: questions }), approvals && tx('mission.dock.count_approvals', { count: approvals })].filter(Boolean).join(' · ');
  return <div class={cx('mc-dock', shown && 'open')}>
    <button type="button" class="mc-dock-head" aria-expanded={shown} onClick={() => setDock(project.id, !shown)}>
      <b>{tx('mission.dock.waiting_on_count_answers', { count: list.length })}</b>
      {approvals > 0 && <span class="faint">{kinds}</span>}
      <span class="grow" />
      <Icon name="chevron-down" size={13} class="chev" />
    </button>
    {shown && list.map((x) => {
      // A lone decision opens with the dock. Several start closed, and each opens on its own.
      const open = ((s.ui as MissionUi).asks || {})[askId(x)] ?? list.length === 1;
      return x.kind ? <TeamAsk key={askId(x)} s={s} project={project} r={x as Request} lead={lead} open={open} /> : <Question key={askId(x)} s={s} project={project} q={x as DefineQuestion} open={open} />;
    })}
  </div>;
}

// The sample lead's column. A decision that still waits sits above the message box, not in the thread.
function SampleLead({ s, project, agent, d }: { s: State; project: Project; agent: Agent; d: Define | null }) {
  const now = useNow();
  const isOpen = (id: string) => !!((s.ui as MissionUi).asks || {})[id];
  const block = (r: Request, who = true) => (!recut(r)
    ? <div class="mc-reqs" key={r.id}>
      <RequestBlock s={s} request={r} openThread={r.agent === agent.id ? null : () => act.openSidePanel(r.agent, r.id)} who={who} />
    </div>
    : r.status === 'open' && !r.heldBy ? null
      : <TeamAsk key={r.id} s={s} project={project} r={r} lead={agent} open={isOpen(askId(r))} />);
  const rows = sampleRows(s, agent.id, {
    now,
    statement: (about) => ({ label: tx('mission.sample_lead.about_statement_about', { about }), jump: () => jump(`mc-st-${project.id}-${about}`, 'doc') }),
    question: (it) => {
      const q = d?.questions.find((x: DefineQuestion) => x.id === (it as MissionItem).q);
      return q && q.status !== 'open' ? <Question key={it.id} s={s} project={project} q={q} open={isOpen(askId(q))} /> : null;
    },
    onCommand: (cmd) => { pasteCommand(s, project, cmd); go(`/p/${project.id}/terminal`); },
    requests: (ids) => ids.some((id) => { const r = byId(s.requests, id); return r && !(recut(r) && r.status === 'open' && !r.heldBy); })
      ? ids.map((id) => { const r = byId(s.requests, id); return r ? block(r) : null; }) : null,
    request: (r) => block(r, r.agent !== agent.id),
  });
  return <ThreadView layout="column" rows={rows} resetKey={agent.id} empty={tx('mission.sample_lead.no_messages')}
    label={tx('mission.sample_lead.conversation_with_the_name', { name: agent.name.toLowerCase() })} />;
}

// ---- the real project lead -------------------------------------------------------------
// A real lead's column reads only the eligible Agent of its thread view, so the state it shows waits for
// the words that belong to it. The head menu and the composer share one action binding.

// The fixed sentences of the contract for a lead's failure.
const LEAD_FAILURE: Partial<Record<AgentFailureReason, string>> = {
  [AgentFailureReason.ADAPTER_MISSING]: tx('mission.lead_failure.adapter_missing'),
  [AgentFailureReason.SIGNED_OUT]: tx('mission.lead_failure.signed_out'),
  [AgentFailureReason.CHOICE_REFUSED]: tx('mission.lead_failure.choice_refused'),
  [AgentFailureReason.START_TIMED_OUT]: tx('mission.lead_failure.start_timed_out'),
  [AgentFailureReason.START_NOT_DELIVERED]: tx('mission.lead_failure.start_not_delivered'),
  [AgentFailureReason.START_INTERRUPTED]: tx('mission.lead_failure.start_interrupted'),
  [AgentFailureReason.FOLDER_MISSING]: tx('mission.lead_failure.folder_missing'),
  [AgentFailureReason.FOLDER_CHANGED]: tx('mission.lead_failure.folder_changed'),
  [AgentFailureReason.PROCESS_ENDED]: tx('mission.lead_failure.process_ended'),
  [AgentFailureReason.CANCEL_IGNORED]: tx('mission.lead_failure.cancel_ignored'),
  [AgentFailureReason.CLIENT_RESTARTED]: tx('mission.lead_failure.client_restarted'),
  [AgentFailureReason.MACHINE_DID_NOT_ANSWER]: tx('mission.lead_failure.machine_did_not_answer'),
  [AgentFailureReason.MACHINE_REMOVED]: tx('mission.lead_failure.machine_removed'),
  [AgentFailureReason.HISTORY_RESTORED]: tx('mission.lead_failure.history_restored'),
  [AgentFailureReason.PROCESS_NOT_REPORTED]: tx('mission.lead_failure.process_not_reported'),
  [AgentFailureReason.SESSION_MISSING]: tx('mission.lead_failure.session_missing'),
  [AgentFailureReason.INSTRUCTIONS_MISSING]: tx('mission.lead_failure.instructions_missing'),
  [AgentFailureReason.WORKTREE_REFUSED]: tx('mission.lead_failure.worktree_refused'),
  [AgentFailureReason.ACCOUNT_CHANGED]: tx('usage.live.account_changed'),
  ...survivalFailureText,
};
const leadFailure = (record: LeadRecord): string => (record.failure && LEAD_FAILURE[record.failure.reason]) || tx('mission.lead_failure.the_agent_failed');

// A lead that failed before its start uses the failed composer. A lead that failed after it uses the stopped one.
const SHOWN_STATE: Partial<Record<AgentState, string>> = {
  [AgentState.STARTING]: 'starting', [AgentState.WORKING]: 'working', [AgentState.IDLE]: 'idle', [AgentState.STOPPED]: 'stopped',
};
const STATE_WORD: Partial<Record<AgentState, string>> = {
  [AgentState.STARTING]: tx('mission.state_word.starting'), [AgentState.WORKING]: tx('mission.state_word.working'), [AgentState.IDLE]: tx('mission.state_word.idle'),
  [AgentState.STOPPED]: tx('mission.state_word.stopped'), [AgentState.FAILED]: tx('mission.state_word.failed'),
};
const isFinal = (record: LeadRecord) => record.state === AgentState.STOPPED || record.state === AgentState.FAILED;

/** The lead as its column shows it: the display record with the state of the thread's eligible Agent. */
function shownLead(lead: Agent, record: LeadRecord | undefined): Agent {
  if (!record) return { ...lead, state: 'unknown', failure: null };
  const failed = record.state === AgentState.FAILED;
  return {
    ...lead,
    state: failed ? (record.failure?.beforeStart ? 'failed' : 'stopped') : SHOWN_STATE[record.state] ?? 'unknown',
    failure: failed ? { reason: leadFailure(record) } : null,
  };
}
function stateWord(record: LeadRecord | undefined): string | null {
  if (!record) return null;
  if (record.stopping && !isFinal(record)) return tx('mission.state_word.stopping');
  return STATE_WORD[record.state] ?? null;
}

/** Opens the one thread watch of a shown lead, and closes it when the column leaves the page. */
function useLeadThread(scope: SessionScope, agentId: Id): LeadThread {
  const handle = useMemo(() => followLeadThread(scope, agentId), [scope, agentId]);
  useEffect(() => () => handle.close(), [handle]);
  return handle;
}

const leadNoteText: Partial<Record<ThreadNoteKind, string>> = {
  [ThreadNoteKind.CANCELLED]: tx('mission.lead_note_text.cancelled'),
  [ThreadNoteKind.REFUSED]: tx('mission.lead_note_text.refused'),
  [ThreadNoteKind.NO_USAGE_LEFT]: tx('mission.lead_note_text.no_usage_left'),
  [ThreadNoteKind.SIGNED_OUT]: tx('mission.lead_note_text.signed_out'),
  [ThreadNoteKind.TURN_FAILED]: tx('mission.lead_note_text.turn_failed'),
  [ThreadNoteKind.PERMISSION_REFUSED]: tx('mission.lead_note_text.permission_refused'),
  [ThreadNoteKind.AGENT_STOPPED]: tx('mission.lead_note_text.agent_stopped'),
  [ThreadNoteKind.AGENT_STOPPED_DURING_TURN]: tx('mission.lead_note_text.agent_stopped_during_turn'),
  [ThreadNoteKind.MESSAGE_NOT_DELIVERED]: tx('mission.lead_note_text.message_not_delivered'),
  [ThreadNoteKind.CANCELLATION_NOT_DELIVERED]: tx('mission.lead_note_text.cancellation_not_delivered'),
  [ThreadNoteKind.OUTPUT_MISSING]: tx('mission.lead_note_text.output_missing'),
  [ThreadNoteKind.CLIENT_RESTARTED]: tx('mission.lead_note_text.client_restarted'),
  [ThreadNoteKind.HISTORY_RESTORED]: tx('mission.lead_note_text.history_restored'),
  [ThreadNoteKind.CANCELLATION_UNCONFIRMED]: tx('mission.lead_note_text.cancellation_unconfirmed'),
  [ThreadNoteKind.AGENT_FAILED]: tx('mission.lead_note_text.agent_failed'),
  [ThreadNoteKind.AGENT_RESUMED]: tx('mission.lead_note_text.agent_resumed'),
  ...survivalNoteText,
};

const leadToolStatus: Partial<Record<ToolStatus, string>> = {
  [ToolStatus.PENDING]: tx('mission.lead_tool_status.pending'),
  [ToolStatus.IN_PROGRESS]: tx('mission.lead_tool_status.in_progress'),
  [ToolStatus.COMPLETED]: tx('mission.lead_tool_status.completed'),
  [ToolStatus.FAILED]: tx('mission.lead_tool_status.failed'),
};

// The watch supplies item order. The two uncertain actions move next to their own
// message or reply when it is present. A note without a visible target stays in order.
function placeLeadNotes(items: readonly LeadItem[]): readonly LeadItem[] {
  const messages = new Map<bigint, bigint>();
  const replies = new Map<bigint, bigint>();
  for (const item of items) {
    if (item.kind === ThreadItemKind.USER) messages.set(item.turn, item.number);
    if (item.kind === ThreadItemKind.AGENT || item.kind === ThreadItemKind.TOOLS) replies.set(item.turn, item.number);
  }

  const notesAfter = new Map<bigint, LeadItem[]>();
  const rows: LeadItem[] = [];
  for (const item of items) {
    const note = item.content.case === 'note' ? item.content.value.kind : undefined;
    const target = note === ThreadNoteKind.HISTORY_RESTORED ? messages.get(item.turn)
      : note === ThreadNoteKind.CANCELLATION_UNCONFIRMED ? replies.get(item.turn) ?? messages.get(item.turn)
        : undefined;
    if (target === undefined) rows.push(item);
    else {
      const notes = notesAfter.get(target);
      if (notes) notes.push(item);
      else notesAfter.set(target, [item]);
    }
  }
  return rows.flatMap((item) => [item, ...(notesAfter.get(item.number) ?? [])]);
}

/** Maps the server's items of a real lead into rows. A note of an unknown kind draws nothing. */
function leadRows(view: LeadThreadView, lead: Agent, now: number): ThreadRow[] {
  const rows: ThreadRow[] = [];
  if (view.hasOlderItems) rows.push({ kind: 'older', key: 'older', text: tx('mission.lead_rows.earlier_messages_are_outside_this_view') });
  let lastDay: string | null = null;
  for (const item of placeLeadNotes(view.items)) {
    const { content } = item;
    const key = String(item.number);
    const ts = item.beganAt ? timestampMs(item.beganAt) : undefined;
    let row: ThreadRow | null = null;
    if (content.case === 'tool') {
      row = {
        kind: 'tool', key, order: Number(item.number), title: content.value.title,
        status: leadToolStatus[content.value.status], errored: content.value.status === ToolStatus.FAILED,
        tool: { item: item.number, details: content.value },
      };
    } else if (content.case === 'note') {
      const sentence = leadNoteText[content.value.kind];
      if (sentence) row = { kind: 'note', key, icon: 'dot', text: sentence, subject: content.value.subject || undefined };
    } else if (content.case === 'text') {
      const refs = messageRefs(lead.project, messageReferences(item));
      row = item.kind === ThreadItemKind.USER
        ? { kind: 'mine', key, text: { mode: 'inert', text: content.value }, ts, refs }
        : { kind: 'agent', key, speaker: lead.id, agent: lead, name: lead.name, text: { mode: 'inert', text: content.value }, ts, everyClock: true, refs };
    }
    if (!row) continue;
    const day = ts === undefined ? null : dayLabel(ts, now);
    if (day && day !== lastDay) rows.push({ kind: 'day', key: 'd' + key, label: day });
    if (day) lastDay = day;
    rows.push(row);
  }
  if (view.eligibleAgent?.state === AgentState.WORKING) {
    rows.push({ kind: 'working', key: 'working', typing: false, text: tx('mission.lead_rows.working'), agent: lead, name: lead.name });
  }
  return rows;
}

function RealLeadColumn({ s, lead, scope }: { s: State; lead: Agent; scope: SessionScope }) {
  const thread = useLeadThread(scope, lead.id); const view = thread.read(); const now = useNow();
  const actions = useRealLeadActions(scope, lead.id, view);
  const record = view.eligibleAgent;
  const shown = shownLead(lead, record);
  const word = stateWord(record);
  const runs = agentRunsLine(s, shown);
  // The composer reads the lead from the state it is given, so it sees the shown lead.
  const composerState: State = { ...s, agents: s.agents.map((a) => (a.id === lead.id ? shown : a)) };
  return <>
    <div class="panel-head">
      <Avatar agent={shown} size="sm" status={false} />
      <span class="who truncate">{lead.name}</span>
      <span class="what truncate grow" title={runs}>{word && <span class="muted">{word}</span>}<span class="faint">{word ? ' · ' + runs : runs}</span></span>
      {actions.showStop && <Menu class="icon-btn" align="end" label={tx('mission.real_lead_column.agent_actions')} trigger={<Icon name="ellipsis" size={16} />} items={[
        { label: tx('mission.real_lead_column.stop_agent'), icon: 'circle-stop', disabled: !actions.canStop, onSelect: actions.stop },
      ]} />}
    </div>
    <ThreadView key={lead.id} layout="column" real rows={leadRows(view, shown, now)} resetKey={lead.id} history={thread}
      label={tx('mission.lead_rows.conversation_with_the_name', { name: lead.name.toLowerCase() })}
      empty={view.ready || view.revision > 0n ? tx('mission.lead_rows.no_messages') : tx('mission.lead_rows.loading_thread')} />
    <div class="mc-box">
      <div class="mc-unit">
        <Composer s={composerState} agentId={lead.id} bare leadActions={actions} />
      </div>
    </div>
  </>;
}

// The line that says the next message is about one statement.
function ReplyTarget({ s, d }: { s: State; d: Define | null }) {
  const about = d && (s.ui as MissionUi).about;
  if (!about) return null;
  return <div class="mc-target">
    <Icon name="corner-down-right" size={13} />
    <span class="truncate">{tx('mission.reply_target.about_statement_about', { b: (children) => <b>{children}</b>, about })}</span>
    <button type="button" class="icon-btn sm" aria-label={tx('mission.reply_target.cancel')} onClick={() => setAbout(null)}><Icon name="x" size={13} /></button>
  </div>;
}

// ---- the end result ----------------------------------------------------------------
function Statement({ project, x, d, agentId, draft, asks = [] }: { project: Project; x: StatementRow; d: Define | null; agentId: Id; draft: boolean; asks?: Request[] }) {
  const [was, setWas] = useState(false);
  const [tone, word] = (x.asked ? ['warn', tx('mission.statement.tone_word.change_requested')] : draft ? DRAFT_WORD[x.state] : RESULT_WORD[x.state] || RESULT_WORD.open) || [];
  const q = draft && x.question && d!.questions.find((y: DefineQuestion) => y.id === x.question && y.status === 'open');
  const showWas = draft && x.was && x.state === 'changed';
  const canChange = draft;
  return <li id={`mc-st-${project.id}-${x.n}`} class={cx('mc-st', x.state, q && 'asks')}>
    <span class="n num">{x.n}</span>
    <div class="t">
      <p>{x.rest || draft ? <b>{x.lead}</b> : x.lead}{x.rest && <> {x.rest}</>}</p>
      {(q || showWas || canChange || asks.length > 0) && <div class="mc-st-foot">
        {asks.map((r) => <a key={r.id} class="mc-open-q" href={href(questionRoute(r))}>
          <Icon name="circle-help" size={13} />
          {r.brief || r.title}
        </a>)}
        {q && <button type="button" class="mc-open-q" onClick={() => showAsk('mc-q-' + q.id, project.id)}>
          <Icon name="circle-help" size={13} />
          {q.title}
        </button>}
        {showWas && <button type="button" class="mc-was-toggle" aria-expanded={was} onClick={() => setWas(!was)}>
          <Icon name="chevron-right" size={12} class="chev" />
          {tx('mission.statement.previous_wording')}
        </button>}
        {canChange && <button type="button" class="mc-change" onClick={() => { setAbout(x.n); setPane('talk'); focusBox(agentId); }}>
          <Icon name="pencil" size={12} />
          {tx('mission.statement.ask_for_a_change')}
        </button>}
      </div>}
      {was && showWas && <p class="mc-was">{x.was}</p>}
      {draft && x.notes?.map((t, i) => <p key={i} class="mc-st-note"><span>{tx('mission.statement.note')}</span>{t}</p>)}
    </div>
    {word ? <span class={cx('mc-st-state', tone)}>
      {word}
      {!x.asked && (x.state === 'agreed' || x.state === 'holds') ? <Icon name="check" size={12} /> : null}
    </span> : <span />}
  </li>;
}

function EndResult({ s, project, d, lead }: { s: State; project: Project; d: Define | null; lead: Agent }) {
  const now = useNow();
  const w = s.workflow?.[project.id];
  const statements: StatementRow[] = d ? d.statements : (w?.result.statements || []).map((x, i) => ({ n: i + 1, lead: x.text, rest: x.note, state: x.state }));
  const open = openQuestions(d); const teams = teamsOf(s, project.id);
  const needs = d ? [] : answerableRequests(s, { project: project.id });
  const goal = d?.goal || '';
  const badge = !d ? null : d.agreedAt ? ['success', 'Agreed'] : d.draft ? ['', `Draft ${d.draft}`] : ['', tx('mission.end_result.badge.not_written')];
  const nextStage = d?.screens ? 'Design' : 'Plan';
  // How far the end result is, in the words its statements carry. A draft has no such count.
  const tally: [number, string][] = d ? [] : (['holds', 'building', 'review', 'stuck', 'open'] as const)
    .map((k): [number, string] => [statements.filter((x) => (RESULT_WORD[x.state] ? x.state : 'open') === k).length, RESULT_WORD[k]![1].toLowerCase()]).filter(([n]) => n > 0);
  // A waiting question or approval that names a statement shows at that statement.
  const asksOf = (n: number) => needs.filter((r) => r.statement === n);
  return <aside class="mc-doc" aria-label={tx('mission.end_result.end_result')}>
    <header class="mc-doc-head">
      <h2>{tx('mission.end_result.end_result')}</h2>
      {badge && <span class={cx('badge', badge[0])}>{badge[1]}</span>}
      {tally.length > 0 && <span class="mc-tally">{tally.map(([n, word]) => <span key={word}><b class="num">{n}</b> {word}</span>)}</span>}
      <span class="grow" />
      {needs.length > 0 && <a class="btn sm mc-needs" href={href(`/p/${project.id}/questions`)}>{tx('mission.end_result.open_requests_needs', { needs: <span class="num">{needs.length}</span> })}</a>}
      {d?.changedAt && !d.agreedAt && <span class="faint">{tx('mission.end_result.changed_since', { since: since(d.changedAt, now) })}</span>}
      {d?.agreedAt && <span class="faint">{d.changes ? tx('mission.end_result.count_changes_asked_since_agreed_at', { count: d.changes, clock: clock(d.agreedAt) }) : tx('mission.end_result.agreed_at_clock', { clock: clock(d.agreedAt) })}</span>}
    </header>
    <div class="mc-doc-body">
      {goal && <section><h3 class="mc-label">{tx('mission.end_result.goal')}</h3><p class="mc-goal">{goal}</p></section>}
      <section>
        <h3 class="mc-label">{tx('mission.end_result.statements', { statements: <span class="num">{statements.length || ''}</span> })}</h3>
        <ol class="mc-sts">
          {statements.length === 0 && <li class="mc-st none" data-empty><span class="n" /><div class="t"><p class="muted">{tx('mission.end_result.no_statements')}</p></div></li>}
          {statements.map((x) => <Statement key={x.n} project={project} x={x} d={d} agentId={lead.id} draft={!!d} asks={asksOf(x.n)} />)}
        </ol>
      </section>
      {d && <section>
        <h3 class="mc-label">{tx('mission.end_result.out_of_scope')}</h3>
        {d.leftOut.length ? <ul class="mc-out">{d.leftOut.map((t: string, i: number) => <li key={i}>{t}</li>)}</ul> : <p class="muted">{tx('mission.end_result.none')}</p>}
      </section>}
      {(d?.next?.length ?? 0) > 0 && <section>
        <h3 class="mc-label">{tx('mission.end_result.next')}</h3>
        <dl class="mc-path">
          {d!.next!.map((x: { stage: string; text: string }) => <><dt key={x.stage}>{x.stage}</dt><dd>{x.text}</dd></>)}
          <dt>{tx('mission.end_result.agents')}</dt>
          <dd>{d!.agents}</dd>
        </dl>
      </section>}
      {teams.length > 0 && <section>
        <h3 class="mc-label">{tx('mission.end_result.teams', { teams: <span class="num">{teams.length}</span> })}</h3>
        <ul class="mc-rows">
          {teams.map((t) => { const tl = agentsOfTeam(s, t.id).find((a) => a.role === 'team-lead'); const st = tl ? agentStatus(s, tl) : null; const n = answerableRequests(s, { team: t.id }).length;
          return <li key={t.id}>
            <a href={href(`/p/${project.id}/team/${t.id}`)}>
              {tl && <Avatar agent={tl} s={s} size="sm" />}
              <span class="truncate grow">{teamName(t)}</span>
              <span class={cx('truncate', st?.tone === 'warn' ? 'warn-text' : 'faint')}>
                {n ? tx('mission.end_result.count_requests', { count: n }) : tl?.activity || st?.word}
              </span>
            </a>
          </li>; })}
        </ul>
      </section>}
    </div>
    {d && statements.length > 0 && <footer class="mc-doc-foot">
      {d.agreedAt ? <>
        <span class="mc-foot-say"><Icon name="circle-check" size={15} class="success-text" /><b>{tx('mission.end_result.agreed')}</b></span>
        {project.hasMocks ? <a class="btn" href={href(`/p/${project.id}/design`)}>{tx('mission.end_result.open_the_design')}</a> : <a class="btn" href={href(`/p/${project.id}/board`)}>{tx('mission.end_result.open_the_board')}</a>}
      </>
        : <>
          <span class="mc-foot-say">
            {open.length > 0 && <><Icon name="circle-help" size={15} class="warn-text" /><b>{tx('mission.end_result.count_questions_open', { count: open.length })}</b></>}
          </span>
          <button type="button" class="btn primary" disabled={open.length > 0} onClick={() => agree(project.id, () => act.startDesignTeam(project.id))}>
            <Icon name="check" size={13} />
            {tx('mission.end_result.agree_and_start_next_stage', { next_stage: nextStage })}
          </button>
        </>}
    </footer>}
  </aside>;
}

// ---- the end result from the server -----------------------------------------------------
// A project of the server keeps its end result on the server. The lead writes it, and the owner agrees
// it or reopens it here. Each statement shows its earlier wordings, the sprints that deliver it with
// their phase, and the outputs of those sprints as its evidence.
function ServerStatement({ project, x, agreed, lead }: { project: Project; x: WireStatement; agreed: boolean; lead: Agent }) {
  const [was, setWas] = useState(false); const [proof, setProof] = useState(false);
  const sprints = work.sprintsOfStatement(project.id, x.number);
  const evidence = sprints.flatMap((sp) => sp.outputs.filter((o) => o.text || o.url).map((o) => ({ sp, o })));
  const state = x.removed ? 'dropped' : !agreed ? (x.earlier.length ? 'changed' : '') : work.statementDelivery(sprints);
  const [tone, word] = (x.removed ? RESULT_WORD.dropped : !agreed ? DRAFT_WORD[state] : RESULT_WORD[state]) || [];
  const ask = () => { work.askAboutStatement(lead.id, x.number); setPane('talk'); act.setPref('panelOpen', true); focusBox(lead.id); };
  return <li id={`mc-st-${project.id}-${x.number}`} class={cx('mc-st', state)}>
    <span class="n num">{x.number}</span>
    <div class="t">
      <p>{x.text}</p>
      <div class="mc-st-foot">
        {sprints.map((sp) => <a key={sp.id} class="mc-open-q" href={href(`/p/${project.id}/sprint/${sp.id}`)}>
          <Icon name="flag" size={13} />
          {tx('board.end_result.sprint_phase', { label: sp.label, name: sp.name, phase: work.phaseName(sp.projectId, sp.phaseId) })}
        </a>)}
        {x.earlier.length > 0 && <button type="button" class="mc-was-toggle" aria-expanded={was} onClick={() => setWas(!was)}>
          <Icon name="chevron-right" size={12} class="chev" />
          {tx('board.end_result.earlier_wording', { count: x.earlier.length })}
        </button>}
        {evidence.length > 0 && <button type="button" class="mc-was-toggle" aria-expanded={proof} onClick={() => setProof(!proof)}>
          <Icon name="chevron-right" size={12} class="chev" />
          {tx('board.end_result.evidence', { count: evidence.length })}
        </button>}
        {!x.removed && <button type="button" class="mc-change" onClick={ask}>
          <Icon name="pencil" size={12} />
          {tx('board.end_result.ask_the_lead')}
        </button>}
      </div>
      {was && x.earlier.map((e) => <p key={e.revision} class="mc-was">
        <b>{tx('board.end_result.revision', { revision: e.revision })}</b>
        {' '}
        {e.text}
      </p>)}
      {proof && evidence.map(({ sp, o }, i) => <p key={i} class="mc-was">
        <b>{tx('board.end_result.output_of', { label: sp.label, phase: work.phaseName(sp.projectId, o.phaseId) })}</b>
        {' '}
        {o.text}
        {o.url && <>{' '}<a class="link" href={o.url} target="_blank" rel="noopener">{tx('board.end_result.open_link')}</a></>}
      </p>)}
    </div>
    {word ? <span class={cx('mc-st-state', tone)}>
      {word}
      {state === 'holds' ? <Icon name="check" size={12} /> : null}
    </span> : <span />}
  </li>;
}

function ServerEndResult({ s, project, lead }: { s: State; project: Project; lead: Agent }) {
  const offered = work.workOffered();
  work.useStage(s, project.id);
  work.useBoard(s, offered ? { projectId: project.id } : null);
  const loaded = !offered || work.stageLoaded(project.id);
  const er = work.projectStage(project.id)?.endResult;
  const all = [...(er?.statements ?? [])].sort((a, b) => a.number - b.number);
  const statements = all.filter((x) => !x.exclusion);
  const exclusions = all.filter((x) => x.exclusion && !x.removed);
  const written = !!er && er.revision > 0;
  const agreed = !!er?.agreed;
  const busy = work.workBusy('end-result:' + project.id);
  const next = work.agreementPhase(project.id);
  const goal = er?.goal || project.goal;
  const badge = !written ? ['', tx('mission.end_result.badge.not_written')] : agreed ? ['success', tx('mission.end_result.agreed')] : ['', tx('board.end_result.draft', { revision: er!.revision })];
  // How far the agreed end result is, in the words its statements carry.
  const tally: [number, string][] = !agreed ? [] : (['holds', 'building', 'review', 'open'] as const).map((k): [number, string] => [
    statements.filter((x) => !x.removed && work.statementDelivery(work.sprintsOfStatement(project.id, x.number)) === k).length, RESULT_WORD[k]![1].toLowerCase(),
  ]).filter(([n]) => n > 0);
  return <aside class="mc-doc" aria-label={tx('mission.end_result.end_result')} aria-busy={!loaded}>
    <header class="mc-doc-head">
      <h2>{tx('mission.end_result.end_result')}</h2>
      {loaded && <span class={cx('badge', badge[0])}>{badge[1]}</span>}
      {tally.length > 0 && <span class="mc-tally">{tally.map(([n, word]) => <span key={word}><b class="num">{n}</b> {word}</span>)}</span>}
      <span class="grow" />
      {agreed && er?.agreedAt && <span class="faint">{tx('mission.end_result.agreed_at_clock', { clock: clock(timestampMs(er.agreedAt)) })}</span>}
    </header>
    <div class="mc-doc-body">
      {goal && <section><h3 class="mc-label">{tx('mission.end_result.goal')}</h3><p class="mc-goal">{goal}</p></section>}
      <section>
        <h3 class="mc-label">{tx('mission.end_result.statements', { statements: <span class="num">{statements.length || ''}</span> })}</h3>
        <ol class="mc-sts">
          {loaded && statements.length === 0 && <li class="mc-st none" data-empty><span class="n" /><div class="t"><p class="muted">{tx('mission.end_result.no_statements')}</p></div></li>}
          {statements.map((x) => <ServerStatement key={x.number} project={project} x={x} agreed={agreed} lead={lead} />)}
        </ol>
      </section>
      {written && <section>
        <h3 class="mc-label">{tx('mission.end_result.out_of_scope')}</h3>
        {exclusions.length ? <ol class="mc-sts">{exclusions.map((x) => <ServerStatement key={x.number} project={project} x={x} agreed={false} lead={lead} />)}</ol>
          : <p class="muted">{tx('mission.end_result.none')}</p>}
      </section>}
      {er?.nextSteps && <section>
        <h3 class="mc-label">{tx('mission.end_result.next')}</h3>
        <Paras list={er.nextSteps.split(/\n+/).filter(Boolean)} />
      </section>}
    </div>
    {written && statements.some((x) => !x.removed) && <footer class="mc-doc-foot">
      {agreed ? <>
        <span class="mc-foot-say"><Icon name="circle-check" size={15} class="success-text" /><b>{tx('mission.end_result.agreed')}</b></span>
        <button type="button" class="btn" disabled={busy} aria-busy={busy} onClick={() => void work.reopenEndResult(project.id)}>
          <Icon name="pencil" size={13} />
          {tx('board.end_result.reopen')}
        </button>
        <a class="btn" href={href(`/p/${project.id}/board`)}>{tx('mission.end_result.open_the_board')}</a>
      </> : <>
        <span class="mc-foot-say" />
        <button type="button" class="btn primary" disabled={busy} aria-busy={busy} onClick={() => void work.agreeEndResult(project.id, er!.revision)}>
          <Icon name="check" size={13} />
          {next ? tx('board.end_result.agree_and_enter', { phase: next }) : tx('board.end_result.agree')}
        </button>
      </>}
    </footer>}
  </aside>;
}

// ---- the view ----------------------------------------------------------------------
// The end result as the first view on the right of a project. A project of the server has no Define record.
export function EndResultView({ s, project }: { s: State; project: Project }) {
  const d = defineOf(s, project.id);
  if (!d && s.server.agentMode) return <ServerEndResult s={s} project={project} lead={leadOf(s, project)} />;
  return <EndResult s={s} project={project} d={d} lead={leadOf(s, project)} />;
}

// The button at the left end of the row of views. On a wide screen it shows or hides the conversation
// beside the view. On a narrow screen one half shows at a time, and it switches between the two.
// `locked` says another agent's thread holds the conversation's column, which then cannot be hidden.
export function TalkToggle({ s, home, locked, who = tx('mission.talk_toggle.project_lead'), short = 'Lead' }: { s: State; home: boolean; locked: boolean; who?: string; short?: string }) {
  const narrow = useMedia('(max-width: 1100px)'); const pane = (s.ui as MissionUi).mcPane || (home ? 'talk' : 'doc');
  const on = narrow ? pane === 'talk' : !!s.prefs.panelOpen || locked; const label = on ? tx('mission.talk_toggle.hide_the_conversation') : tx('mission.talk_toggle.show_the_conversation');
  return <button type="button" class="btn sm ghost tab-start" aria-pressed={on} disabled={!narrow && locked} aria-label={tx('mission.talk_toggle.label_with_the_who', { label, who: who.toLowerCase() })} title={label} onClick={() => (narrow ? setPane(on ? 'doc' : 'talk') : act.setPref('panelOpen', !s.prefs.panelOpen))}>
    <Icon name="message-square" size={15} />
    <span class="tab-start-k">{who}</span>
    {/* A narrow window has no room for the whole name, so the button says a short one. */}
    <span class="tab-start-s" aria-hidden="true">{short}</span>
  </button>;
}
/**
 * Who the conversation beside a view is with: the project lead, or the lead of one team.
 * The owner asked on 2026-11-23 to message a build lead from any view.
 */
export function TalkPick({ s, project, current }: { s: State; project: Project; current: Agent }) {
  const lead = leadOf(s, project); const leads = agentsOfProject(s, project.id).filter((a) => a.role === 'team-lead');
  if (!leads.length) return null;
  const choose = (a: Agent) => { if (a.id === lead.id) act.closeSidePanel(); else act.openSidePanel(a.id); };
  return <Menu class="icon-btn tab-pick" align="start" width={250} label={tx('mission.talk_pick.switch_lead_current_agent_label', { agent_label: agentLabel(s, current, { withTeam: true }) })} trigger={<Icon name="chevron-down" size={14} />}
    items={[lead, ...leads].map((a) => ({ label: agentLabel(s, a, { withTeam: true }), icon: ROLES[a.role]?.icon, checked: a.id === current.id, onSelect: () => choose(a) }))} />;
}
// Choosing a view on a narrow screen shows the view, also when it is the view already chosen.
export const showView = () => setPane('doc');

// The right end of the row of views. `mid` is the list button of a view that has a list. The stage
// is no longer here: the Status tab carries it, and the Status view shows every phase.
export function StageMark({ mid }: { s: State; project: Project; mid?: ComponentChildren }) {
  return <>{mid}</>;
}

// A project in the mock: the lead's conversation keeps to the left, and the chosen view takes the rest.
// `tabrow` is the row of views, `other` is another agent's thread in place of the lead's, and
// `children` is the chosen view. On a narrow screen one half shows at a time.
// `list` says whether the chosen view shows its own list on the far right.
interface ProjectShellProps {
  s: State; project: Project; path: string; home?: boolean; tabrow?: ComponentChildren; other?: ComponentChildren;
  flush?: boolean; focus?: boolean; list?: boolean; children?: ComponentChildren;
}
export function ProjectShell({ s, project, path, home, tabrow, other, flush, focus, list = true, children }: ProjectShellProps) {
  const lead = leadOf(s, project); const d = defineOf(s, project.id);
  // A project of the real workspace shows its lead through the thread watch of the session.
  const real = !!s.server.agentMode; const scope = real ? captureSession() : null;
  // A narrow screen opens on the conversation where the end result is the project's first view, which is a
  // project in Define. It opens on the view for any other address.
  const narrow = useMedia('(max-width: 1100px)'); const pane = (s.ui as MissionUi).mcPane || (home ? 'talk' : 'doc');
  useEffect(() => () => setAbout(null), [project.id]);
  // Following a link to another view on a narrow screen shows that view.
  const first = useRef(true);
  useEffect(() => { if (first.current) { first.current = false; return; } if (narrow) setPane('doc'); }, [path]);
  // Where the row is too narrow for every tab, the chosen view's tab is brought into sight, clear of the row's end.
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const row = root.current?.querySelector(':scope > .tabrow'); const tab = row?.querySelector('.tab[aria-selected="true"]'); if (!row || !tab) return;
    const end = row.querySelector<HTMLElement>('.tab-end'); const r = row.getBoundingClientRect(); const t = tab.getBoundingClientRect();
    const start = row.querySelector('.tab-start');
    const hi = (end?.offsetParent ? end.getBoundingClientRect().left : r.right) - 16; const lo = (start ? start.getBoundingClientRect().right : r.left) + 10;
    if (t.right > hi) row.scrollLeft += t.right - hi; else if (t.left < lo) row.scrollLeft -= lo - t.left;
  }, [path, narrow]);
  const talk = !focus && (narrow ? pane === 'talk' : s.prefs.panelOpen || !!other);
  const side = focus || !narrow || pane === 'doc';
  // The divider between the two parts drags. It needs the widths that are on the page now.
  const both = talk && side && !narrow;
  const cols = useRef<HTMLDivElement>(null); const talkEl = useRef<HTMLElement>(null); const [box, setBox] = useState({ talk: 520, all: 1200 });
  useLayoutEffect(() => {
    const el = cols.current; if (!el || typeof ResizeObserver === 'undefined') return undefined;
    const read = () => setBox((b) => { const n = { talk: talkEl.current?.offsetWidth || b.talk, all: el.offsetWidth }; return n.talk === b.talk && n.all === b.all ? b : n; });
    read(); const ro = new ResizeObserver(read); ro.observe(el); if (talkEl.current) ro.observe(talkEl.current);
    return () => ro.disconnect();
  }, [both]);
  return <div ref={root} class={cx('mc', narrow && 'narrow')}>
    {!focus && tabrow}
    <div ref={cols} class={cx('mc-cols', !(talk && side) && 'solo')} style={both && s.prefs.talkWidth ? { '--talk-w': s.prefs.talkWidth + 'px' } : undefined}>
      {talk && <section ref={talkEl} class="mc-talk" aria-label={other ? tx('mission.project_shell.agent_thread') : lead.name}>
        {other || (real ? scope && <RealLeadColumn s={s} lead={lead} scope={scope} /> : <>
        <SampleLead s={s} project={project} agent={lead} d={d} />
        <div class="mc-box">
          <div class="mc-unit">
            <Dock s={s} project={project} lead={lead} d={d} />
            <ReplyTarget s={s} d={d} />
            {canMessage(s, lead) ? <Composer s={s} agentId={lead.id} bare /> : <ReadOnlyBar s={s} agent={lead} />}
          </div>
        </div>
      </>)}
        {both && <Resizer side="right" label={tx('mission.project_shell.resize_the_conversation')} tip={!real} value={box.talk} min={320} max={Math.max(320, box.all - 360)} reset={null} onChange={(v) => act.setPref('talkWidth', v)} />}
      </section>}
      {side && <div class={cx('mc-pane', !list && 'no-list')} style={s.prefs.listWidth ? { '--list-w': s.prefs.listWidth + 'px' } : undefined}>
        <div class="view-body" style={flush ? 'overflow:hidden;display:flex;flex-direction:column' : ''}>{children}</div>
      </div>}
    </div>
  </div>;
}
