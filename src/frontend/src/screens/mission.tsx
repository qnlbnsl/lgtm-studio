// The Project view: the conversation with the project lead in the centre, and the end
// result beside it. In Define the end result is a draft that the lead rewrites as the owner
// answers. Each question holds one decision. An answered question stays where it was asked.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { Icon, cx, href, go, update, clock, ago, useNow, useMedia, useQuery } from '../lib';
import { STAGES, ROLES, importRetries, agentsOfProject, agentOf, leadOf, threadOf, byId, teamsOf, teamName, agentsOfTeam, agentStatus, agentLabel, answerableRequests, routeForRequest, questionRoute, questionsView, KIND_LABEL, agentWaitWord } from '../data';
import { defineOf, openQuestions, answerQuestion, setAbout, agree } from '../define';
import { Avatar, Paras, RequestBlock, Composer, Resizer, Menu, canMessage, ReadOnlyBar } from '../ui';
import { GoalText, RequirementText, WordingDiff, amendmentOf, proposalSummary } from './requirement-text';
import { pasteCommand } from './terminal';
import { RealAgentThread, shownAgent } from './chat';
import { ThreadView, sampleRows } from '../thread';
import * as act from '../actions';
import { openThreadView } from '../server/agent-thread';
import { captureSession, projectRecord } from '../server/sync';
import * as work from '../server/work-records';
import type { WireStatement } from '../server/work-records';
import { workerStateWord } from '../server/agent-records';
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

const since = (ts: number, now: number) => { const a = ago(ts, now); return a === 'now' ? tx('mission.age.just_now') : tx('mission.age.ago', { age: a }); };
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
function Ask({ s, id, open, answered = null, kind = tx('mission.ask.question'), from, askedAt, title, children, options, own = true, standing = null, why = null, thread = null, details = null, onSend }: AskProps) {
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
      {own && !answered && row({ id: 'own', label: tx('mission.ask.other') }, 'own')}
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
    : [{ id: 'allow', label: tx('mission.ask.allow_once') }, { id: 'deny', label: tx('mission.ask.deny') }];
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
      {r.command ? <pre>{r.command}</pre> : <pre class="hid">{tx('mission.input.hidden')}</pre>}
      <small>{r.tool ? (tx('mission.team_ask.tool_in', { tool: r.tool }) + " ") : (tx('mission.team_ask.in') + " ")}<span class="mono">{r.folder}</span></small>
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
// A real lead's column is the agent page's thread in its column layout, so both draw a real lead's conversation
// with one set of rules.

/**
 * The lead as the sidebar shows it. While a column shows the lead's thread, the sidebar takes the state of the
 * thread's eligible Agent, as the column does, so the two never disagree on screen. Otherwise it shows the record.
 */
export function leadAsShown(lead: Agent): Agent {
  const record = openThreadView(lead.id)?.eligibleAgent;
  return record ? shownAgent(lead, record) : lead;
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
  const badge = !d ? null : d.agreedAt ? ['success', tx('mission.ask.agreed')] : d.draft ? ['', `Draft ${d.draft}`] : ['', tx('mission.end_result.badge.not_written')];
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
      {goal && <section><h3 class="mc-label">{tx('mission.end_result.goal')}</h3><GoalText text={goal} /></section>}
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
function Proposal({ x, amendment, children, rationale }: {
  x: WireStatement; amendment: ReturnType<typeof amendmentOf>; children: ComponentChildren; rationale: ComponentChildren;
}) {
  const { brief, condition, retry } = proposalSummary(x, amendment);
  const long = !!amendment || x.text.trim() !== brief;
  return <>
    <div class="mc-origin">
      {tx('board.end_result.proposed')}
      {amendment && <> · {tx('board.end_result.replaces', { number: amendment.target })}</>}
    </div>
    <h4 class="mc-decision-title">{brief}</h4>
    {condition && <div class="mc-condition">{condition}</div>}
    {retry && <small>{tx('board.end_result.another_round')}</small>}
    {rationale}
    {children}
    {amendment && <WordingDiff amendment={amendment} />}
    {long && <details class="mc-disclosure">
      <summary>{tx('board.end_result.full_proposal')}</summary>
      <RequirementText text={x.text} />
    </details>}
  </>;
}

function ServerStatement({ s, project, x, agreed, lead, questions, children, statements }: { statements: WireStatement[]; s: State; project: Project; x: WireStatement; agreed: boolean; lead: Agent; questions: Request[]; children?: ComponentChildren }) {
  const [was, setWas] = useState(false); const [proof, setProof] = useState(false);
  const sprints = work.sprintsOfStatement(project.id, x.number);
  const evidence = sprints.flatMap((sp) => sp.outputs.filter((o) => o.text || o.url).map((o) => ({ sp, o })));
  const state = x.removed ? 'dropped' : !agreed ? (x.earlier.length ? 'changed' : '') : work.statementDelivery(sprints);
  const [tone, word] = (x.removed ? RESULT_WORD.dropped : !agreed ? DRAFT_WORD[state] : RESULT_WORD[state]) || [];
  const ask = () => { work.askAboutStatement(lead.id, x.number); setPane('talk'); act.setPref('panelOpen', true); focusBox(lead.id); };
  const amendment = amendmentOf(x, statements);
  const rationale = (x.proposed || x.failurePrevented || x.ownerWork || x.canDefer !== undefined) && <dl class="mc-rationale">
    <dt>{tx('board.end_result.failure')}</dt><dd><RequirementText text={x.failurePrevented || tx('board.end_result.unspecified')} /></dd>
    <dt>{tx('board.end_result.owner_work')}</dt><dd><RequirementText text={x.ownerWork || tx('board.end_result.unspecified')} /></dd>
    <dt>{tx('board.end_result.defer')}</dt><dd>{x.canDefer === undefined ? tx('board.end_result.unspecified') : x.canDefer ? tx('board.end_result.yes') : tx('board.end_result.no')}</dd>
  </dl>;
  return <li id={`mc-st-${project.id}-${x.number}`} class={cx('mc-st', state)}>
    <span class="n num">{x.number}</span>
    <div class="t">
      {x.pending ? <Proposal x={x} amendment={amendment} rationale={rationale}>{children}</Proposal> : <>
        <RequirementText text={x.text} />
        {amendment && <details class="mc-disclosure">
          <summary>{tx('board.end_result.compare', { number: amendment.target })}</summary>
          <WordingDiff amendment={amendment} />
        </details>}
        <div class="mc-origin">
          {x.proposed ? tx('board.end_result.proposed') : tx('board.end_result.requested')}
          {x.droppedByOwner ? <> · <b>{tx('board.end_result.dropped')}</b></>
            : x.proposed && !x.removed && !x.exclusion && <> · <b>{tx('board.end_result.accepted')}</b></>}
        </div>
        {rationale}
      </>}
      <div class="mc-st-foot">
        {questions.map((q) => <a key={q.id} class="mc-open-q" href={href(routeForRequest(s, q))}>
          <Icon name="circle-help" size={13} />
          {q.title}
        </a>)}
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
          {x.pending ? 'Discuss with the lead' : tx('board.end_result.ask_the_lead')}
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

interface ResultProps { s: State; project: Project; lead: Agent }

function ServerEndResult({ s, project, lead }: ResultProps) {
  const offered = work.workOffered();
  work.useStage(s, project.id);
  work.useBoard(s, offered ? { projectId: project.id } : null);
  const loaded = !offered || work.stageLoaded(project.id);
  const er = work.projectStage(project.id)?.endResult;
  // A new revision needs fresh decisions, even when the lead kept the same statement numbers.
  return <ResultRevision key={project.id + ':' + er?.revision} s={s} project={project} lead={lead} loaded={loaded} er={er} />;
}

function ResultRevision({ s, project, lead, loaded, er }: ResultProps & { loaded: boolean; er: work.ProjectStage['endResult'] }) {
  const [choices, setChoices] = useState<Record<number, 'accept' | 'drop'>>({});
  const all = [...(er?.statements ?? [])].sort((a, b) => a.number - b.number);
  const statements = all.filter((x) => !x.exclusion && !x.pending);
  const proposals = all.filter((x) => x.pending && !x.removed && !x.droppedByOwner);
  const accept = proposals.filter((x) => choices[x.number] === 'accept').map((x) => x.number);
  const drop = proposals.filter((x) => choices[x.number] === 'drop').map((x) => x.number);
  const remaining = proposals.length - accept.length - drop.length;
  const pendingPane = useRef<HTMLElement>(null);
  const [destination] = useQuery('proposal');
  useEffect(() => {
    if (!loaded || !destination || !proposals.some(x => String(x.number) === destination)) return;
    showView();
    const frame = requestAnimationFrame(() => {
      const row = pendingPane.current?.querySelector<HTMLElement>(`[data-proposal="${destination}"]`)?.closest<HTMLElement>('.mc-st');
      const pane = row?.closest<HTMLElement>('.mc-doc-body');
      if (!row || !pane) return;
      pane.scrollTop += row.getBoundingClientRect().top - pane.getBoundingClientRect().top - 16;
      row.tabIndex = -1;
      row.focus({ preventScroll: true });
    });
    return () => cancelAnimationFrame(frame);
  }, [destination, loaded, er?.revision]);
  const jumpToDecision = () => {
    const group = pendingPane.current?.querySelector<HTMLElement>('.mc-decision[data-unanswered]');
    const pane = group?.closest<HTMLElement>('.mc-doc-body');
    const row = group?.closest<HTMLElement>('.mc-st');
    if (!group || !pane || !row) return;
    // Only scroll the document. Keep the conversation and the outer page in place.
    const target = row.offsetHeight <= pane.clientHeight ? row : group;
    pane.scrollTop += target.getBoundingClientRect().top - pane.getBoundingClientRect().top - 16;
    group.querySelector<HTMLInputElement>('input')?.focus({ preventScroll: true });
  };
  const exclusions = all.filter((x) => x.exclusion && !x.removed);
  const questions = answerableRequests(s, { project: project.id, kind: 'question' });
  const questionsFor = (statement: number) => questions.filter((q) => q.statement === statement);
  const written = !!er && er.revision > 0;
  const agreed = !!er?.agreed;
  const busy = work.workBusy('end-result:' + project.id);
  const next = work.agreementPhase(project.id);
  const discovering = !!project.importDiscovery?.length;
  const goal = discovering && (!er?.goal || er.goal === project.goal) ? '' : er?.goal || project.goal;
  const badge = !written ? ['', tx('mission.end_result.badge.not_written')] : agreed && proposals.length ? ['warn', tx('board.end_result.proposal_revision', { revision: er!.revision })]
    : agreed ? ['success', tx('mission.end_result.agreed')] : ['', tx('board.end_result.draft', { revision: er!.revision })];
  // How far the agreed end result is, in the words its statements carry.
  const tally: [number, string][] = !agreed ? [] : (['holds', 'building', 'review', 'open'] as const).map((k): [number, string] => [
    statements.filter((x) => !x.removed && work.statementDelivery(work.sprintsOfStatement(project.id, x.number)) === k).length, RESULT_WORD[k]![1].toLowerCase(),
  ]).filter(([n]) => n > 0);
  const importing = !!project.importRequestId;
  const phase = importing ? work.projectStage(project.id)?.phaseId : undefined;
  const delivering = work.workBusy('project:' + project.id);
  const merge = importing ? projectRecord(project.id)?.merge : undefined;
  const pull = merge?.delivery?.method.case === 'github' ? merge.delivery.method.value : undefined;
  const heading = importing ? (agreed ? 'Import deliverables' : 'Import requirements') : tx('mission.end_result.end_result');
  return <aside class="mc-doc" aria-label={heading} aria-busy={!loaded}>
    <header class="mc-doc-head">
      <h2>{heading}</h2>
      {loaded && <span class={cx('badge', badge[0])}>{badge[1]}</span>}
      {tally.length > 0 && <span class="mc-tally">{tally.map(([n, word]) => <span key={word}><b class="num">{n}</b> {word}</span>)}</span>}
      <span class="grow" />
      {agreed && er?.agreedAt && <span class="faint">{tx('mission.end_result.agreed_at_clock', { clock: clock(timestampMs(er.agreedAt)) })}</span>}
    </header>
    <div class="mc-doc-body">
      {importing && <section>
        {(phase === 'delivery' || phase === 'publishing') && merge?.deliveryError && <p role="alert" class="warn-text">{merge.deliveryError}</p>}
        {project.importGithubRepository && phase === 'delivery' ? <>
          <h3 class="mc-label">GitHub delivery paused</h3>
          <p>The verified work is safe on the import branch. Delivery requires access to {project.importGithubRepository} and an unchanged base branch.</p>
          <button type="button" class="btn sm primary" disabled={delivering} onClick={() => void work.moveProject(project.id, 'publishing')}>Retry GitHub delivery</button>
        </> : project.importGithubRepository && phase === 'handover' ? <p>GitHub merged the import into {project.importGithubRepository}. Your local checkout was left alone.</p>
        : project.localImportBase && phase === 'delivery' ? <>
          <h3 class="mc-label">Local merge pending</h3>
          <p>The verified setup is safe on the import branch. A local merge requires a clean, unchanged {project.localImportBase} checkout on the original machine with no remote.</p>
          <div><button type="button" class="btn sm primary" disabled={delivering} onClick={() => void work.moveProject(project.id, 'handover')}>Retry local merge</button></div>
        </> : project.localImportBase && phase === 'handover' ? <p>Studio merged the verified import into {project.localImportBase} on the original machine.</p>
        : phase === 'delivery' ? <>
          <h3 class="mc-label">Imported locally</h3>
          <p>The verified setup is committed on this machine. You can publish it to GitHub later.</p>
          <div class="row" style={{ flexWrap: 'wrap' }}>
            <button type="button" class="btn sm primary" disabled={delivering} onClick={() => void work.moveProject(project.id, 'publishing')}>Push and open pull request</button>
          </div>
        </> : <p class="muted">{phase === 'publishing' ? (pull ? 'GitHub pull request #' + pull.number + ' is awaiting merge.' : 'Imported locally. Studio is preparing the GitHub pull request.')
          : phase === 'handover' ? 'The import is complete. Each deliverable includes its evidence.'
          : agreed ? 'An independent reviewer checks each deliverable. Failed checks return to the team for fixes.'
          : 'The import lead is preparing the requirements. After approval, independent deliverables can run together.'}</p>}
        {discovering && !agreed && <ImportDiscovery project={project} />}
        {!written && !goal && !!project.importDeliverables?.length && <><h3 class="mc-label">Proposed deliverables</h3>
          <ol>{project.importDeliverables.map((item, index) => <li key={index}>{item}</li>)}</ol></>}
      </section>}
      {importRetries(s, project).map(sp => {
        const finding = work.wireSprint(sp.id)?.outputs.slice().reverse().find(o => o.phaseId === 'verify')?.text;
        return <section key={sp.id} class="mc-proposals" aria-label={`Review paused for ${sp.name}`}>
          <h3 class="mc-label">Review paused · {sp.name}</h3>
          <p>The team needs another attempt. Your agreed requirements stay the same.</p>
          {finding && <details><summary>Reviewer findings</summary><p style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{finding}</p></details>}
          <button type="button" class="btn sm" disabled={work.workBusy('sprint:' + sp.id)}
            onClick={() => void work.moveSprint(sp.id, 'execute')}>Allow one more fix and review</button>
        </section>;
      })}
      {proposals.length > 0 && <section ref={pendingPane} class="mc-proposals">
        <h3 class="mc-label">{tx('board.end_result.pending', { count: proposals.length })}</h3>
        <p class="muted">{agreed ? tx('board.end_result.after_agreement') : importing ? 'Each proposal needs a decision before approval.' : tx('board.end_result.choose')}</p>
        <ol class="mc-sts">
          {proposals.map((x) => <ServerStatement statements={all} key={x.number} s={s} project={project} x={x} agreed={false} lead={lead} questions={questionsFor(x.number)}>
            <div class="mc-decision" data-proposal={x.number} data-unanswered={choices[x.number] ? undefined : ""} role="radiogroup" aria-label={tx('board.end_result.decision', { number: x.number })}>
              {(['accept', 'drop'] as const).map((choice) => <label key={choice}>
                <input type="radio" name={'proposal-' + x.number} checked={choices[x.number] === choice} disabled={!loaded || busy}
                  onChange={() => setChoices((old) => ({ ...old, [x.number]: choice }))} />
                {choice === 'accept' ? tx('board.end_result.accept') : tx('board.end_result.drop')}
              </label>)}
            </div>
          </ServerStatement>)}
        </ol>
      </section>}
      {goal && <section><h3 class="mc-label">{tx('mission.end_result.goal')}</h3><GoalText text={goal} deliverables={importing ? project.importDeliverables : undefined} /></section>}
      <section>
        <h3 class="mc-label">{importing ? 'Deliverables' : tx('mission.end_result.statements', { statements: <span class="num">{statements.length || ''}</span> })}</h3>
        <ol class="mc-sts">
          {loaded && statements.length === 0 && <li class="mc-st none" data-empty><span class="n" /><div class="t"><p class="muted">{tx('mission.end_result.no_statements')}</p></div></li>}
          {statements.map((x) => <ServerStatement statements={all} key={x.number} s={s} project={project} x={x} agreed={agreed} lead={lead} questions={questionsFor(x.number)} />)}
        </ol>
      </section>
      {written && <section>
        <h3 class="mc-label">{tx('mission.end_result.out_of_scope')}</h3>
        {exclusions.length ? <ol class="mc-sts">{exclusions.map((x) => <ServerStatement statements={all} key={x.number} s={s} project={project} x={x} agreed={false} lead={lead} questions={questionsFor(x.number)} />)}</ol>
          : <p class="muted">{tx('mission.end_result.none')}</p>}
      </section>}
      {er?.nextSteps && <section>
        <h3 class="mc-label">{tx('mission.end_result.next')}</h3>
        <RequirementText text={er.nextSteps} />
      </section>}
      <ServerResultTeams s={s} project={project} />
    </div>
    {written && (agreed || proposals.length > 0 || statements.some((x) => !x.removed)) && <footer class="mc-doc-foot">
      <span class="mc-foot-say" aria-live="polite">
        {remaining > 0 ? <button type="button" class="btn sm mc-remaining" onClick={jumpToDecision}>
          <Icon name="arrow-up" size={14} />{tx('board.end_result.remaining', { count: remaining })}
        </button>
          : proposals.length > 0 ? tx('board.end_result.summary', { accept: accept.length, drop: drop.length })
            : agreed && <><Icon name="circle-check" size={15} class="success-text" /><b>{tx('mission.end_result.agreed')}</b></>}
      </span>
      {agreed && <>
        <button type="button" class="btn" disabled={busy} aria-busy={busy} onClick={() => void work.reopenEndResult(project.id)}>
          <Icon name="pencil" size={13} />
          {tx('board.end_result.reopen')}
        </button>
        <a class="btn" href={href(`/p/${project.id}/board`)}>{tx('mission.end_result.open_the_board')}</a>
      </>}
      {(!agreed || proposals.length > 0) &&
        <button type="button" class="btn primary" disabled={!loaded || busy || !!remaining} aria-busy={busy} onClick={() => void work.agreeEndResult(project.id, er!.revision, accept, drop)}>
          <Icon name="check" size={13} />
          {agreed ? tx('board.end_result.save') : importing ? 'Approve requirements and start import' : next ? tx('board.end_result.agree_and_enter', { phase: next }) : tx('board.end_result.agree')}
        </button>}
    </footer>}
  </aside>;
}

// The teams of team leads that work on the end result, each with its lead's state or its open requests. The
// project lead's own team is the conversation beside the end result, and a deleted team is gone from the store.
function ServerResultTeams({ s, project }: { s: State; project: Project }) {
  const teams = teamsOf(s, project.id).filter((t) => t.lead !== project.lead);
  if (!teams.length) return null;
  return <section>
    <h3 class="mc-label">{tx('mission.end_result.teams', { teams: <span class="num">{teams.length}</span> })}</h3>
    <ul class="mc-rows" aria-label={tx('board.team.teams')}>
      {teams.map((t) => { const tl = s.agents.find((a) => a.id === t.lead); const n = answerableRequests(s, { team: t.id }).length;
      return <li key={t.id}>
        <a href={href(`/p/${project.id}/team/${t.id}`)}>
          {tl && <Avatar agent={tl} s={s} size="sm" status={false} />}
          <span class="truncate grow">{teamName(t)}</span>
          <span class={cx('truncate', n || (tl && agentWaitWord(s, tl)) ? 'warn-text' : 'faint')}>{n ? tx('mission.end_result.count_requests', { count: n }) : tl ? agentWaitWord(s, tl) ?? workerStateWord(tl) : ''}</span>
        </a>
      </li>; })}
    </ul>
  </section>;
}

// ---- the view ----------------------------------------------------------------------
// The end result as the first view on the right of a project. A project of the server has no Define record.
export function EndResultView({ s, project }: { s: State; project: Project }) {
  const d = defineOf(s, project.id);
  if (!d && s.server.agentMode) return <ServerEndResult s={s} project={project} lead={leadOf(s, project)} />;
  return <EndResult s={s} project={project} d={d} lead={leadOf(s, project)} />;
}

// Both the tree and the switcher open the same conversation, even when the
// column was hidden or the owner picked the already selected lead again.
export function showLead(s: State, teamLeadId: string | null) {
  if (teamLeadId) act.openSidePanel(teamLeadId);
  else act.closeSidePanel();
  if (matchMedia('(max-width: 1100px)').matches) setPane('talk');
  else if (!s.prefs.panelOpen) act.setPref('panelOpen', true);
}

// The button at the left end of the row of views. On a wide screen it shows or hides the conversation
// beside the view. On a narrow screen one half shows at a time, and it switches between the two.
// `locked` says another agent's thread holds the conversation's column, which then cannot be hidden.
export function TalkToggle({ s, home, locked, who = tx('mission.talk_toggle.project_lead'), short = tx('mission.ask.lead') }: { s: State; home: boolean; locked: boolean; who?: string; short?: string }) {
  const narrow = useMedia('(max-width: 1100px)'); const pane = (s.ui as MissionUi).mcPane || (home ? 'talk' : 'doc');
  // A view that holds the column with its own conversation hands it back when the agent is asked for.
  const viewSide = !narrow && !!s.ui.sideView;
  const on = narrow ? pane === 'talk' : (!!s.prefs.panelOpen && !viewSide) || locked; const label = on ? tx('mission.talk_toggle.hide_the_conversation') : tx('mission.talk_toggle.show_the_conversation');
  const toggle = () => {
    if (narrow) setPane(on ? 'doc' : 'talk');
    else if (viewSide) { update((st) => { st.ui.sideView = null; }); act.setPref('panelOpen', true); }
    else act.setPref('panelOpen', !s.prefs.panelOpen);
  };
  return <button type="button" class="btn sm ghost tab-start" aria-pressed={on} disabled={!narrow && locked} aria-label={tx('mission.talk_toggle.label_with_the_who', { label, who: who.toLowerCase() })} title={label} onClick={toggle}>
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
  const [selection, setSelection] = useQuery('lead');
  const selected = leads.find((a) => a.id === selection);
  const narrow = useMedia('(max-width: 1100px)');
  const picker = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    if (!narrow) return;
    const el = picker.current;
    const toggle = el?.previousElementSibling;
    if (!el || !toggle) return;
    const position = () => { el.style.left = toggle.getBoundingClientRect().width + 'px'; };
    position();
    const watch = new ResizeObserver(position);
    watch.observe(toggle);
    return () => watch.disconnect();
  }, [narrow, leads.length > 0]);

  // Restore a bookmarked lead through the same panel state used by the two project layouts.
  const restored = useRef<string | undefined>(undefined);
  useLayoutEffect(() => {
    const previous = restored.current;
    restored.current = selected?.id;
    if (!selected) {
      if (previous && s.ui.panelAgent === previous && !s.ui.panelReq) act.closeSidePanel();
      return;
    }
    if (s.ui.panelAgent !== selected.id) act.openSidePanel(selected.id);
    if (matchMedia('(max-width: 1100px)').matches) setPane('talk');
    else if (!s.prefs.panelOpen) act.setPref('panelOpen', true);
  }, [s, project.id, selected?.id]);
  const displayed = useRef<string | undefined>(undefined);
  useLayoutEffect(() => {
    if (selected && displayed.current === selected.id && current.id === lead.id && !s.ui.panelAgent) setSelection(null);
    displayed.current = current.id;
  }, [selected?.id, current.id]);

  if (!leads.length) return null;
  const choose = (a: Agent) => {
    const id = a.id === lead.id ? null : a.id;
    setSelection(id);
    showLead(s, id);
  };
  return <span ref={picker} style={narrow ? { position: 'sticky', zIndex: 2, alignSelf: 'center', flex: 'none', background: 'var(--color-bg)' } : { display: 'contents' }}>
    <Menu class="icon-btn tab-pick" align="start" width={250} label={tx('mission.talk_pick.switch_lead_current_agent_label', { agent_label: agentLabel(s, current, { withTeam: true }) })} trigger={<Icon name="chevron-down" size={14} />}
      items={[lead, ...leads].map((a) => ({ label: agentLabel(s, a, { withTeam: true }), icon: ROLES[a.role]?.icon, checked: a.id === current.id, onSelect: () => choose(a) }))} />
  </span>;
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
    const row = root.current?.querySelector(':scope > .tabrow'); const tab = row?.querySelector('.tab[aria-current="page"]'); if (!row || !tab) return;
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
        {other || (real ? scope && <RealAgentThread key={lead.id} s={s} agent={lead} scope={scope} /> : <>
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

const discoveryNames: Record<string, string> = {
  products: 'Products', dependencies: 'Dependencies', interface: 'Screens and design', tests: 'Test suites', architecture: 'Architecture',
};
const discoveryStatus: Record<string, string> = {
  pending: 'Waiting', working: 'Working', reported: 'Report ready', interrupted: 'Interrupted',
  reused: 'Map reused', partial: 'Partial map', failed: 'Failed', blocked: 'Blocked', mapped: 'Boundaries submitted',
};

function ImportDiscovery({ project }: { project: Project }) {
  return <section aria-label="Repository discovery">
    <h3 class="mc-label">Repository discovery</h3>
    <ul class="mc-discovery">
      {project.importDiscovery?.map(item => {
        const path = item.workerId ? '/p/' + project.id + '/conversation/' + item.workerId
          : item.part === 'architecture' ? '/r/' + project.repo + '/design/architecture' : '';
        const title = discoveryNames[item.part] ?? item.part;
        return <li key={item.part}>
          {path ? <a href={href(path)}>{title}</a> : <span>{title}</span>}
          <span class="muted">{discoveryStatus[item.state] ?? item.state}</span>
          {item.detail && <small>{item.detail}</small>}
        </li>;
      })}
    </ul>
  </section>;
}
