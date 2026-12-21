// The Questions view of a project: one question in full beside the conversation, and the list of
// the project's questions on the far right. A question's card anywhere else opens it here.
import type { ComponentChildren } from 'preact';
import { useState, useEffect, useRef } from 'preact/hooks';
import { Icon, cx, href, useMedia, ago, clock, dayLabel, useNow, HOUR } from '../lib';
import { WorkLabel } from '../work-label';
import { agentOf, agentLabel, requestLabel, questionRoute, taskPathById, threadRouteForRequest } from '../data';
import { PermissionAnswers, QuestionForm, RequestSubject, RuleChoice, isServerRequest, requestActionWord, requestOutcomeText, ruleText } from '../thread';
import { questionFeedback } from '../answer-feedback';
import * as act from '../actions';
import { briefOfServer, Avatar, Back, Empty, Cited, CodeBox, ListResizer, Menu } from '../ui';
import { defineOf } from '../define';
import { projectStage } from '../server/work-records';
import type { Id, Project, Request, Route, State } from '../types';
import { t } from '../texts';

// The questions and the approvals of one project that are the owner's to answer, or were. One a
// lead holds for its team is not among them. Approvals are here for now, by the owner's word of
// 2026-11-22. They are an agent's actions, not questions, and their own design comes later.
export const questionsOf = (s: State, pid: Id): Request[] => s.requests.filter((r) => r.project === pid && (r.kind === 'question' || r.kind === 'approval') && (r.status !== 'open' || !r.heldBy));

export const waitingQuestions = (s: State, pid: Id): Request[] => questionsOf(s, pid).filter((r) => r.status === 'open').sort((x, y) => x.createdAt - y.createdAt);

// A section's text as short points, one claim each, so the eye can jump from point to point.
const Points = ({ list }: { list: string | string[] | undefined }) => { const pts = (Array.isArray(list) ? list : [list]).filter((t): t is string => !!t);
  return <ul class={cx('qd-points qd-body', pts.length === 1 && 'one')}>{pts.map((t, i) => <li key={i}><Cited text={t} /></li>)}</ul>; };

interface Choice { id: string; label: string; note?: string | undefined; rec: boolean }

// When a question was answered, as both its page and its row in the list give it: the clock time today, else the day.
const answeredWhen = (at: number, now: number): string => (dayLabel(at, now) === 'Today' ? clock(at) : dayLabel(at, now));
const OWN = '__own'; const REC = '__rec';

// One question as a report to skim. The question stands alone at the top, over a block of facts.
// Ruled sections follow: its background and its impact, each as short points. The answers are one
// choice among radio buttons, or several among checkboxes, and one button sends the answer. Deny on
// a card opens the page with the agent's recommendation declined.
function QuestionDoc({ s, r, declined }: { s: State; r: Request; declined: boolean }) {
  const now = useNow(); const a = agentOf(s, r.agent); const own = useRef<HTMLInputElement>(null);
  // A request from the server answers through its own record: its rule choices, the choices of a Mode request, and a form.
  const srv = isServerRequest(r) ? r : null;
  const wireBody = srv?.record.body;
  const wireQuestions = wireBody?.case === 'question' ? wireBody.value.questions : undefined;
  const [rule, setRule] = useState<number>(); const [busy, setBusy] = useState(false);
  const run = (sent: unknown) => { if (sent instanceof Promise) { setBusy(true); void sent.finally(() => setBusy(false)); } };
  const [pick, setPick] = useState<string[]>([]); const [text, setText] = useState('');
  const done = r.status !== 'open'; const off = r.status === 'cancelled'; const opts = r.options || []; const isA = r.kind === 'approval';
  const multi = !isA && !!r.multi;
  const rec = isA ? null : opts.find((o) => o.primary) || null; const recText = isA ? null : r.recShort || r.recommendation || null;
  const title = r.brief || r.title; const why = r.whyText || r.why;
  const picked = done && !off && !isA ? opts.filter((o) => r.answerOptionIds ? r.answerOptionIds.includes(o.id) : o.label === r.answer) : [];
  // An answer that is none of the listed ones is the owner's own words, or the agent's recommendation in its words.
  const typed = done && !off && !isA && (!picked.length || picked.map((o) => o.label).join(', ') !== r.answer) ? r.answer : null;
  const choices: Choice[] = isA ? [] : [
    ...(rec ? [{ id: rec.id, label: rec.label, note: r.recWhy || rec.note, rec: true }]
      : recText && !(done && typed === recText) ? [{ id: REC, label: recText, note: r.recWhy, rec: true }] : []),
    ...opts.filter((o) => o !== rec).map((o) => ({ id: o.id, label: o.label, note: o.note, rec: false })),
  ];
  useEffect(() => { if (declined && !done) own.current?.focus(); }, [r.id, declined]);
  const toggle = (id: string) => setPick(multi ? (pick.includes(id) ? pick.filter((x) => x !== id) : [...pick, id]) : [id]);
  const ownOn = pick.includes(OWN); const ready = pick.length > 0 && (!ownOn || !!text.trim());
  const send = () => {
    if (!ready) return;
    const only = pick.length === 1 ? pick[0]! : null;
    if (only && only !== OWN && only !== REC) return act.answerRequest(r.id, only);
    act.answerRequest(r.id, null, pick.map((id) => (id === OWN ? text.trim() : choices.find((c) => c.id === id)!.label)).join(', '),
      pick.filter((id) => id !== OWN && id !== REC));
  };
  const when = done && r.answeredAt != null ? answeredWhen(r.answeredAt, now) : null;
  const mine = <span class="qd-mine"><Icon name="check" size={13} />{t('questions.question_doc.answer')}</span>;
  const kind = multi ? 'checkbox' : 'radio';
  const row = (c: Choice) => { const struck = c.rec && declined && !done; const isMine = picked.some((option) => option.id === c.id);
    return <li key={c.id} class={cx(struck && 'declined', done && !isMine && 'off')}>
      <label class="qd-opt">
        <input type={kind} name={'qd-' + r.id} checked={done ? isMine : pick.includes(c.id)} disabled={done || struck} onChange={() => toggle(c.id)} />
        <span class="qd-opt-t">
          <b><span class="qd-label">{c.label}</span>{c.rec && !struck && <span class="qd-rec"><Icon name="sparkles" size={12} />{t('questions.question_doc.recommended')}</span>}{struck && <span class="qc-tag">{t('questions.question_doc.declined')}</span>}</b>
          {c.note && <p><Cited text={c.note} /></p>}
        </span>
      </label>
      {isMine && mine}
    </li>; };
  const st = r.statement ? (srv ? projectStage(r.project)?.endResult?.statements.find((x) => x.number === r.statement && !x.removed)?.text
    : defineOf(s, r.project)?.statements.find((x) => x.n === r.statement)?.lead || s.workflow?.[r.project]?.result.statements[r.statement - 1]?.text) : null;
  const asker = <span>{agentLabel(s, a, { withTeam: true })}</span>;
  const discuss = srv
    ? <a class="btn sm qd-thread" href={href(threadRouteForRequest(s, r))}><Icon name="message-square" size={13} />{t('questions.question_doc.discuss')}</a>
    : <button type="button" class="btn sm qd-thread" onClick={() => act.openSidePanel(r.agent)}><Icon name="message-square" size={13} />{t('questions.question_doc.discuss')}</button>;
  const blocks = r.blocks && (r.task ? <a class="link mono" href={href(taskPathById(r.project, r.task))}>{r.blocks}</a> : <span class="mono">{r.blocks}</span>);
  const about = st && <a class="link" href={href(`/p/${r.project}/end-result`)}>{r.statement}. {st}</a>;
  const state: [string, ComponentChildren, string?] = off ? [t('questions.request_state.status'), t('questions.request_state.cancelled')] : done ? [t('questions.question_labels.answered'), when || t('questions.request_state.yes'), 'num']
    : [t('questions.question_labels.waiting'), ago(r.createdAt, now), cx('num', now - r.createdAt >= HOUR && 'long')];
  // One line of facts under the title. The owner chose it over a list of labelled rows on 2026-11-23.
  const facts = <p class="qd-meta">{asker}{blocks && <span><i>{t('questions.question_doc.blocks')}</i>{blocks}</span>}{isA && r.tool && <span><i>{t('questions.question_doc.tool')}</i>{r.tool}</span>}<span class={state[2]}><i>{state[0]}</i>{state[1]}</span>{about && <span class="qd-about"><i>{t('questions.question_doc.statement')}</i>{about}</span>}</p>;
  // A section is a ruled part of the report.
  const sec = (name: string, body: ComponentChildren) => <section class="qd-sec" key={name}><h3>{name}</h3>{body}</section>;
  const command = isA && srv ? sec(requestActionWord(srv) || t('questions.request_state.command'), <div class="qd-body qd-cmd"><RequestSubject r={srv} /></div>)
    : isA && sec(t('questions.request_state.command'), <div class="qd-body qd-cmd">
    {r.command ? <CodeBox text={r.command} label={t('questions.question_doc.command')} /> : <p>{t('questions.question_doc.hidden_by_the_harness_you_cannot')}</p>}
    <h4>{t('questions.question_doc.folder')}</h4>
    <CodeBox text={r.folder} label={t('questions.question_doc.folder_2')} />
  </div>);
  const context = (background: string | string[] | undefined, impact: string | string[] | undefined) => <>
    {background && sec(t('questions.question_doc.background'), <Points list={background} />)}
    {impact && sec(t('questions.question_doc.impact'), <Points list={impact} />)}
  </>;
  const reasons = wireQuestions ? (wireQuestions.length === 1 ? context(wireQuestions[0]?.background, wireQuestions[0]?.impact)
    : wireQuestions.map((q, i) => (q.background || q.impact) && <div key={i}>
      <h3 class="qd-body">{q.header || q.text}</h3>
      {context(q.background, q.impact)}
    </div>)) : context(r.what || (r.body && r.body !== title ? r.body : undefined), why);
  // An approval is allowed or denied once. The arrow beside each button makes the answer a standing one.
  const allowLabel = opts.find((o) => o.id === 'allow')?.label;
  const split = (label: string, icon: string, o: string, always: string, alwaysId: string) => <span class="split">
    <button type="button" class="btn" onClick={() => act.answerRequest(r.id, o)}><Icon name={icon} size={14} />{label}</button>
    <Menu class="btn split-more" label={t('questions.question_doc.more_ways_to_o', { o })} trigger={<Icon name="chevron-down" size={14} />} items={[{ label: always, onSelect: () => act.answerRequest(r.id, alwaysId) }]} />
  </span>;
  const outcome = srv && done ? requestOutcomeText(srv) : '';
  const made = srv && done && srv.record.rule ? ruleText(srv.record.rule.match) : '';
  const serverAnswers = srv && (isA
    ? sec(t('questions.question_labels.decision'), done ? <p class="qd-body qd-decided">
      {off ? outcome || t('questions.question_doc.cancelled') : <>{r.answer}{mine}</>}
      {!off && outcome && <span class="muted"> {outcome}</span>}
      {made && <span class="muted"> {t('permissions.rule.made', { rule: made })}</span>}
    </p> : <div class="qd-body" aria-busy={busy || undefined}>
      {srv.action !== 'mode' && <RuleChoice r={srv} value={rule} onChange={setRule} />}
      <div class="qd-decide"><PermissionAnswers r={srv} rule={rule} busy={busy} onAnswer={(o) => run(act.answerRequest(r.id, o))} /></div>
    </div>)
    : sec(t('questions.question_labels.answers'), <div class="qd-body">
      {done ? <><p class="qd-decided">{outcome || r.answer}</p>{questionFeedback(srv, briefOfServer(srv)).feedback}</> : <QuestionForm r={srv} />}
    </div>));
  const answers = serverAnswers || (isA
    ? sec(t('questions.question_labels.decision'), done ? <p class="qd-body qd-decided">{off ? t('questions.question_doc.cancelled') : <>{r.answer}{mine}</>}</p> : <div class="qd-body qd-decide">
      {split(allowLabel && allowLabel !== 'Allow' ? allowLabel : 'Allow', 'check', 'allow', 'Always allow', 'always')}
      {split('Deny', 'x', 'deny', 'Always deny', 'never')}
    </div>)
    : (choices.length > 0 || typed || !done) && sec(t('questions.question_labels.answers'), <div class="qd-body">
      <ul class="qd-choices" role={multi ? 'group' : 'radiogroup'} aria-label={t('questions.question_doc.answers')}>
        {typed && <li><span class="qd-opt"><Icon name="check" size={14} class="qd-tick" /><span class="qd-opt-t"><b>{typed}</b></span></span>{mine}</li>}
        {choices.map(row)}
        {!done && <li class="own"><span class="qd-opt">
          <input type={kind} name={'qd-' + r.id} aria-label={t('questions.question_doc.your_own_answer')} checked={ownOn} onChange={() => { toggle(OWN); own.current?.focus(); }} />
          <input ref={own} class="input" placeholder={t('questions.question_doc.your_own_answer')} aria-label={t('questions.question_doc.your_own_answer_in_your_words')} value={text}
            onInput={(e) => { setText(e.currentTarget.value); if (!ownOn) setPick(multi ? [...pick, OWN] : [OWN]); }}
            onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); send(); } }} />
        </span></li>}
      </ul>
      {!done && <button type="button" class="btn qd-send" disabled={!ready} onClick={send}><Icon name="send" size={13} />{t('questions.question_doc.send_answer')}</button>}
    </div>));
  const refs = (r.refs?.length ?? 0) > 0 && sec(t('questions.question_labels.references'), <ol class="qd-refs qd-body">{r.refs!.map((f, i) => <li key={f}><span class="qc-cite">[{i + 1}]</span><a class="link mono" href={href(`/p/${r.project}/files?f=${encodeURIComponent(f)}`)}>{f}</a></li>)}</ol>);
  return <article class={cx('qd', done && 'done')} id={'req-' + r.id} aria-labelledby={'qd-' + r.id}>
    <header class="qd-head"><h2 id={'qd-' + r.id}>{title}</h2>{discuss}</header>
    {facts}
    {done && wireQuestions?.length === 1 && r.body && r.body !== title && <p class="qd-body"><Cited text={r.body} /></p>}
    {command}
    {reasons}
    {answers}
    {refs}
  </article>;
}

export function QuestionsTab({ s, project, route }: { s: State; project: Project; route: Route }) {
  const now = useNow(); const phone = useMedia('(max-width: 860px)');
  const waiting = waitingQuestions(s, project.id);
  const answered = questionsOf(s, project.id).filter((r) => r.status !== 'open').sort((x, y) => (y.answeredAt ?? y.createdAt) - (x.answeredAt ?? x.createdAt));
  const all = [...waiting, ...answered]; const asked = route.parts[3];
  // With no question in the address, the one that has waited longest shows. A phone shows the list first.
  const cur = all.find((r) => r.id === asked) || (phone ? null : all[0] || null);
  if (!all.length) return <div class="qv none"><Empty title={t('questions.questions_tab.no_questions')} /></div>;
  const row = (r: Request) => { const a = agentOf(s, r.agent); const done = r.status !== 'open';
    return <li key={r.id}>
      <a class={cx('qv-row', r.status === 'cancelled' && 'off')} aria-current={cur?.id === r.id ? 'page' : undefined} href={href(questionRoute(r))}>
        <span class="qv-t"><WorkLabel title={r.brief || requestLabel(r)} /></span>
        <span class="qv-m">
          {/* An answered row marks the answer, so the answer does not read as the asking agent's words (issue 1567). */}
          {done ? <Icon name={r.status === 'cancelled' ? 'x' : 'check'} size={13} class="qv-done" /> : <Avatar agent={a} s={s} size="sm" status={false} />}
          {done ? <span class="qv-said" title={r.status !== 'cancelled' && (r.answer?.length ?? 0) > 60 ? r.answer : ''}>
          {r.status === 'cancelled' ? t('questions.questions_tab.cancelled') : r.answer}
        </span> : <span class="truncate">{r.kind === 'approval' && (t('questions.questions_tab.approval') + " ")}{agentLabel(s, a, { withTeam: true })}</span>}
          <time class={cx('num', !done && now - r.createdAt >= HOUR && 'long')}>
            {done ? answeredWhen(r.answeredAt ?? r.createdAt, now) : ago(r.createdAt, now)}
          </time>
        </span>
      </a>
    </li>; };
  const group = (label: string, list: Request[]) => list.length > 0 && <><h3>{label}</h3><ul>{list.map(row)}</ul></>;
  const declined = !!cur && !!s.ui.declined?.[cur.id];
  return <div class={cx('qv', phone && (cur ? 'one' : 'all'))}>
    {!phone && <ListResizer s={s} fallback={280} />}
    {cur && <div class="qv-main" data-space-waive="empty-pane">
      {phone && <a class="btn sm ghost qv-back" href={href(`/p/${project.id}/questions`)}><Icon name="arrow-left" size={13} />{t('questions.questions_tab.questions')}</a>}
      {!phone && <Back path={`/p/${project.id}/questions`} class="qv-back" />}
      <QuestionDoc key={cur.id} s={s} r={cur} declined={declined} />
    </div>}
    {(!phone || !cur) && <nav class="qv-list" aria-label={t('questions.questions_tab.questions_and_approvals_of_this_project')} data-main data-space-waive="empty-pane">
      {group(t('questions.question_labels.waiting'), waiting)}
      {group(t('questions.question_labels.answered'), answered)}
    </nav>}
  </div>;
}
