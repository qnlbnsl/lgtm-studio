// The Project view: the conversation with the project lead in the centre, and the end
// result beside it. In Define the end result is a draft that the lead rewrites as the owner
// answers. Each question holds one decision. An answered question stays where it was asked.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { Icon, cx, href, update, clock, useMedia, useQuery } from '../lib';
import { ROLES, importActive, importRetries, agentsOfProject, leadOf, teamsOf, teamName, agentLabel, answerableRequests, routeForRequest, agentWaitWord } from '../data';
import { Avatar, Resizer, Menu } from '../ui';
import { ProjectAcceptance } from './acceptance';
import { GoalText, RequirementText, WordingDiff, amendmentOf, proposalSummary } from './requirement-text';
import { RealAgentThread, shownAgent } from './chat';
import * as act from '../actions';
import { openThreadView } from '../server/agent-thread';
import { captureSession, projectRecord } from '../server/sync';
import { approvalWaits } from './import-center/waits';
import { DeliverableTag } from './import-center/plan';
import { sprintDeliverable } from '../project-run';
import * as work from '../server/work-records';
import type { WireStatement } from '../server/work-records';
import { workerStateWord } from '../server/agent-records';
import type { ComponentChildren } from 'preact';
import type { Agent, Id, Project, Request, State, UiState } from '../types';
import { t as tx } from '../texts';

/** An answer marked but not sent yet. */
interface Pick { option: string | null; note: string; always: boolean }
/** The fields of the page's own state that the Project view keeps. */
type MissionUi = UiState & { picks?: Record<string, Pick>; asks?: Record<string, boolean>; docks?: Record<Id, boolean>; mcPane?: string; about?: number | null };

const RESULT_WORD: Record<string, [string, string]> = { holds: ['success', tx('mission.result_word.holds_holds')], building: ['plain', tx('mission.result_word.building_being_built')], review: ['info', tx('mission.result_word.review_in_review')], stuck: ['warn', tx('mission.result_word.stuck_stuck')], dropped: ['', tx('mission.result_word.dropped_dropped')], open: ['', tx('mission.result_word.open_not_started')] };
const DRAFT_WORD: Record<string, [string, string]> = { changed: ['info', tx('mission.draft_word.changed_changed')], agreed: ['success', tx('mission.draft_word.agreed_agreed')] };

const setPane = (pane: string) => update((s) => { (s.ui as MissionUi).mcPane = pane; });
const focusBox = (agentId: Id) => setTimeout(() => document.getElementById('composer-' + agentId)?.focus(), 30);

// ---- one decision that waits for the owner ---------------------------------------------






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


// ---- the end result ----------------------------------------------------------------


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
  const own = work.deliverableOf(x);
  const [was, setWas] = useState(false); const [proof, setProof] = useState(false);
  const sprints = work.sprintsOfStatement(project.id, x.number);
  const tasks = project.kind === 'import' && agreed ? s.tasks.filter((task) => sprints.some((sp) => sp.id === task.sprint)) : [];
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
    <span class="n num">{own?.number ?? x.number}</span>
    <div class="t">
      {own && !x.pending && <h4 class="mc-st-title">{own.title}</h4>}
      {x.pending ? <Proposal x={x} amendment={amendment} rationale={rationale}>{children}</Proposal> : <>
        <RequirementText text={x.text} />
        {amendment && <details class="mc-disclosure">
          <summary>{tx('board.end_result.compare', { number: amendment.target })}</summary>
          <WordingDiff amendment={amendment} />
        </details>}
        <div class="mc-origin">
          {x.proposed ? tx('board.end_result.proposed') : x.outsideExtras ? tx('mission.result_revision.outside_extras') : tx('board.end_result.requested')}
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
        {tasks.length > 0 && <span class="mc-tasks">{tx('import_center.progress.measure.tasks', { done: tasks.filter((task) => task.state === 'done').length, total: tasks.length, b: (c: ComponentChildren) => <b>{c}</b> })}</span>}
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
          {x.pending ? tx('mission.server_statement.discuss_with_the_lead') : tx('board.end_result.ask_the_lead')}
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
  const importing = project.kind === 'import';
  // An import that ends takes no more decisions, so its proposals stay in the list of the statements.
  const active = !importing || importActive(project);
  const statements = all.filter((x) => !x.exclusion && !(x.pending && active));
  const proposals = all.filter((x) => active && x.pending && !x.removed && !x.droppedByOwner);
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
    statements.filter((x) => !x.removed && !x.pending && work.statementDelivery(work.sprintsOfStatement(project.id, x.number)) === k).length, RESULT_WORD[k]![1].toLowerCase(),
  ]).filter(([n]) => n > 0);
  const phase = importing ? work.projectStage(project.id)?.phaseId : undefined;
  const approval = approvalWaits(project);
  const waitingForScope = importing && active && !agreed && (!phase || phase === 'define') && !project.importScopeReady;
  const delivering = work.workBusy('project:' + project.id);
  const merge = importing ? projectRecord(project.id)?.merge : undefined;
  const pull = merge?.delivery?.method.case === 'github' ? merge.delivery.method.value : undefined;
  const heading = importing ? (agreed ? tx('mission.result_revision.import_deliverables') : tx('mission.result_revision.import_requirements')) : tx('mission.end_result.end_result');
  return <aside class="mc-doc" aria-label={heading} aria-busy={!loaded}>
    <header class="mc-doc-head">
      <h2>{heading}</h2>
      {loaded && <span class={cx('badge', badge[0])}>{badge[1]}</span>}
      {tally.length > 0 && <span class="mc-tally">{tally.map(([n, word]) => <span key={word}><b class="num">{n}</b> {word}</span>)}</span>}
      <span class="grow" />
      {agreed && er?.agreedAt && <span class="faint">{tx(er.agreedByExtras ? 'mission.result_revision.approved_by_extras_at_clock' : 'mission.end_result.agreed_at_clock', { clock: clock(timestampMs(er.agreedAt)) })}</span>}
    </header>
    <div class="mc-doc-body">
      {importing && <section>
        {(phase === 'delivery' || phase === 'publishing') && merge?.deliveryError && <p role="alert" class="warn-text">{merge.deliveryError}</p>}
        {project.importGithubRepository && phase === 'delivery' ? <>
          <h3 class="mc-label">{tx('mission.result_revision.github_delivery_paused')}</h3>
          <p>{tx('mission.result_revision.the_verified_work_is_safe_on', { import_github_repository: project.importGithubRepository })}</p>
          {active && <button type="button" class="btn sm primary" disabled={delivering} onClick={() => void work.moveProject(project.id, 'publishing')}>{tx('mission.result_revision.retry_github_delivery')}</button>}
        </> : project.importGithubRepository && phase === 'handover' ? <p>{tx('mission.result_revision.github_merged_the_import_into_import', { import_github_repository: project.importGithubRepository })}</p>
        : project.localImportBase && phase === 'delivery' ? <>
          <h3 class="mc-label">{tx('mission.result_revision.local_merge_pending')}</h3>
          <p>{tx('mission.result_revision.the_verified_setup_is_safe_on', { local_import_base: project.localImportBase })}</p>
          {active && <div><button type="button" class="btn sm primary" disabled={delivering} onClick={() => void work.moveProject(project.id, 'handover')}>{tx('mission.result_revision.retry_local_merge')}</button></div>}
        </> : project.localImportBase && phase === 'handover' ? <p>{tx('mission.result_revision.studio_merged_the_verified_import_into', { local_import_base: project.localImportBase })}</p>
        : phase === 'delivery' ? <>
          <h3 class="mc-label">{tx('mission.result_revision.imported_locally')}</h3>
          <p>{tx('mission.result_revision.the_verified_setup_is_on_the')}</p>
          {active && <div class="row" style={{ flexWrap: 'wrap' }}>
            <button type="button" class="btn sm primary" disabled={delivering} onClick={() => void work.moveProject(project.id, 'handover')}>{tx('mission.result_revision.keep_on_branch')}</button>
            <button type="button" class="btn sm" disabled={delivering} onClick={() => void work.moveProject(project.id, 'publishing')}>{tx('mission.result_revision.push_and_open_pull_request')}</button>
          </div>}
        </> : approval || !active && !project.importEndRequested && !['publishing', 'handover'].includes(phase ?? '') ? null : <p class="muted">{project.importEndRequested ? tx('import_center.status.ending') : phase === 'publishing' ? (pull ? tx('mission.result_revision.github_pull_request_pull_is_awaiting', { pull: pull.number }) : tx('mission.result_revision.imported_locally_studio_is_preparing_the'))
          : phase === 'handover' ? tx('mission.result_revision.the_verified_import_is_on_its')
          : agreed ? tx('mission.result_revision.an_independent_reviewer_checks_each_deliverable')
          : tx('mission.result_revision.the_import_lead_is_preparing_the')}</p>}
        {!written && !goal && !!project.importDeliverables?.length && <><h3 class="mc-label">{tx('mission.result_revision.proposed_deliverables')}</h3>
          <ol>{project.importDeliverables.map((item, index) => <li key={index}>{item}</li>)}</ol></>}
      </section>}
      {approval && !!er?.approvalReasons.length && <section class="mc-proposals" aria-label={tx('mission.result_revision.outside_extras')}>
        <h3 class="mc-label">{tx('mission.result_revision.outside_extras')}</h3>
        <ul class="mc-reasons">{er.approvalReasons.map((reason) => <li key={reason}>{reason}</li>)}</ul>
      </section>}
      {importing && agreed && <section aria-label={tx('acceptance.title')}>
        <h3 class="mc-label">{tx('acceptance.title')}</h3>
        <ProjectAcceptance key={project.id} s={s} projectId={project.id} />
      </section>}
      {importRetries(s, project).map(sp => {
        const finding = work.wireSprint(sp.id)?.outputs.slice().reverse().find(o => o.phaseId === 'verify')?.text;
        return <section key={sp.id} class="mc-proposals" aria-label={tx('mission.result_revision.review_paused_for_name', { name: sprintDeliverable(sp).title })}>
          <div class="mc-decide"><DeliverableTag d={sprintDeliverable(sp)} /><h3 class="mc-label">{tx('chat.real_agent_thread.review_paused')}</h3></div>
          <p>{tx('mission.result_revision.the_team_needs_another_attempt_your')}</p>
          {finding && <details><summary>{tx('mission.result_revision.reviewer_findings')}</summary><p style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{finding}</p></details>}
          <button type="button" class="btn sm" disabled={work.workBusy('sprint:' + sp.id)}
            onClick={() => void work.moveSprint(sp.id, 'execute')}>{tx('mission.result_revision.allow_one_more_fix_and_review')}</button>
        </section>;
      })}
      {proposals.length > 0 && <section ref={pendingPane} class="mc-proposals">
        <h3 class="mc-label">{tx('board.end_result.pending', { count: proposals.length })}</h3>
        <p class="muted">{agreed ? tx('board.end_result.after_agreement') : importing ? tx('mission.result_revision.each_proposal_needs_a_decision_before') : tx('board.end_result.choose')}</p>
        <ol class="mc-sts">
          {proposals.map((x) => <ServerStatement statements={all} key={x.number} s={s} project={project} x={x} agreed={false} lead={lead} questions={questionsFor(x.number)}>
            <div class="mc-decide">{work.deliverableOf(x) && <DeliverableTag d={work.deliverableOf(x)!} />}
            <div class="mc-decision" data-proposal={x.number} data-unanswered={choices[x.number] ? undefined : ""} role="radiogroup" aria-label={tx('board.end_result.decision', { number: work.deliverableOf(x)?.number ?? x.number })}>
              {(['accept', 'drop'] as const).map((choice) => <label key={choice}>
                <input type="radio" name={'proposal-' + x.number} checked={choices[x.number] === choice} disabled={!loaded || busy}
                  onChange={() => setChoices((old) => ({ ...old, [x.number]: choice }))} />
                {choice === 'accept' ? tx('board.end_result.accept') : tx('board.end_result.drop')}
              </label>)}
            </div></div>
          </ServerStatement>)}
        </ol>
      </section>}
      {goal && <section><h3 class="mc-label">{tx('mission.end_result.goal')}</h3><GoalText text={goal} deliverables={importing ? project.importDeliverables : undefined} /></section>}
      <section>
        <h3 class="mc-label">{importing ? tx('mission.result_revision.deliverables') : tx('mission.end_result.statements', { statements: <span class="num">{statements.length || ''}</span> })}</h3>
        <ol class="mc-sts">
          {loaded && statements.length === 0 && <li class="mc-st none" data-empty><span class="n" /><div class="t"><p class="muted">{tx('mission.end_result.no_statements')}</p></div></li>}
          {statements.map((x) => <ServerStatement statements={all} key={x.number} s={s} project={project} x={x} agreed={agreed && !x.pending} lead={lead} questions={questionsFor(x.number)} />)}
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
    {written && (agreed || active && (proposals.length > 0 || statements.some((x) => !x.removed))) && <footer class="mc-doc-foot">
      <span class="mc-foot-say" aria-live="polite">
        {waitingForScope ? tx('mission.result_revision.discovery_and_scope_decisions_are_still') : remaining > 0 ? <button type="button" class="btn sm mc-remaining" onClick={jumpToDecision}>
          <Icon name="arrow-up" size={14} />{tx('board.end_result.remaining', { count: remaining })}
        </button>
          : proposals.length > 0 ? tx('board.end_result.summary', { accept: accept.length, drop: drop.length })
            : agreed && <><Icon name="circle-check" size={15} class="success-text" /><b>{tx('mission.end_result.agreed')}</b></>}
      </span>
      {agreed && <>
        {active && (!importing || phase === 'import') && <button type="button" class="btn" disabled={busy} aria-busy={busy} onClick={() => void work.reopenEndResult(project.id)}>
          <Icon name="pencil" size={13} />
          {tx('board.end_result.reopen')}
        </button>}
        <a class="btn" href={href(`/p/${project.id}/board`)}>{tx('mission.end_result.open_the_board')}</a>
      </>}
      {active && (!agreed && !waitingForScope || agreed && proposals.length > 0) &&
        <button type="button" class="btn primary" disabled={!loaded || busy || !!remaining} aria-busy={busy} onClick={() => void work.agreeEndResult(project.id, er!.revision, accept, drop)}>
          <Icon name="check" size={13} />
          {agreed ? tx('board.end_result.save') : importing ? tx(!phase || phase === 'define' ? 'mission.result_revision.approve_requirements_and_start_import' : 'mission.result_revision.approve_revised_requirements') : next ? tx('board.end_result.agree_and_enter', { phase: next }) : tx('board.end_result.agree')}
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
// The end result as the first view on the right of a project.
export function EndResultView({ s, project }: { s: State; project: Project }) {
  return <ServerEndResult s={s} project={project} lead={leadOf(s, project)} />;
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
  const picker = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const el = picker.current;
    const toggle = el?.previousElementSibling;
    const row = el?.parentElement;
    const button = el?.querySelector('.tab-pick');
    if (!el || !toggle || !row || !button) return;
    const position = () => {
      // Sticky insets start inside the row's padding. The picker's negative
      // button margin must also be included to keep its edge beside the toggle.
      const padding = parseFloat(getComputedStyle(row).paddingLeft);
      const margin = parseFloat(getComputedStyle(button).marginLeft);
      el.style.left = toggle.getBoundingClientRect().right - row.getBoundingClientRect().left - row.clientLeft - padding - margin + 'px';
    };
    position();
    const watch = new ResizeObserver(position);
    watch.observe(toggle);
    watch.observe(row);
    return () => watch.disconnect();
  }, [leads.length > 0]);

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
  return <span ref={picker} style={{ position: 'sticky', zIndex: 2, alignSelf: 'center', flex: 'none', background: 'var(--color-bg)' }}>
    <Menu class="icon-btn tab-pick" align="start" width={250} label={tx('mission.talk_pick.switch_lead_current_agent_label', { agent_label: agentLabel(s, current, { withTeam: true }) })} trigger={<Icon name="chevron-down" size={14} />}
      items={[lead, ...leads].map((a) => ({ label: agentLabel(s, a, { withTeam: true }), icon: ROLES[a.role]?.icon, checked: a.id === current.id, onSelect: () => choose(a) }))} />
  </span>;
}
// Choosing a view on a narrow screen shows the view, also when it is the view already chosen.
export const showView = () => setPane('doc');


// A project in the mock: the lead's conversation keeps to the left, and the chosen view takes the rest.
// `tabrow` is the row of views, `other` is another agent's thread in place of the lead's, and
// `children` is the chosen view. On a narrow screen one half shows at a time.
// `list` says whether the chosen view shows its own list on the far right.
interface ProjectShellProps {
  s: State; project: Project; path: string; home?: boolean; tabrow?: ComponentChildren; notice?: ComponentChildren; other?: ComponentChildren;
  flush?: boolean; focus?: boolean; talkOpen?: boolean; list?: boolean; children?: ComponentChildren;
}
export function ProjectShell({ s, project, path, home, tabrow, notice, other, flush, focus, talkOpen, list = true, children }: ProjectShellProps) {
  const lead = leadOf(s, project);
 const scope = captureSession();
  // A narrow screen opens on the conversation where the end result is the project's first view, which is a
  // project in Define. It opens on the view for any other address.
  const narrow = useMedia('(max-width: 1100px)'); const pane = (s.ui as MissionUi).mcPane || (home ? 'talk' : 'doc');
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
  const talk = talkOpen ?? (!focus && (narrow ? pane === 'talk' : s.prefs.panelOpen || !!other));
  const side = focus || !narrow || (talkOpen === undefined ? pane === 'doc' : !talkOpen);
  // The import center holds choices that are not saved yet, so the conversation only covers it.
  const covered = !side && talkOpen !== undefined;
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
    {notice}
    <div ref={cols} class={cx('mc-cols', !(talk && side) && 'solo')} style={both && s.prefs.talkWidth ? { '--talk-w': s.prefs.talkWidth + 'px' } : undefined}>
      {talk && <section ref={talkEl} class="mc-talk" aria-label={other ? tx('mission.project_shell.agent_thread') : lead.name}>
        {other || (scope && <RealAgentThread key={lead.id} s={s} agent={lead} scope={scope} />)}
        {both && <Resizer side="right" label={tx('mission.project_shell.resize_the_conversation')} tip={false} value={box.talk} min={320} max={Math.max(320, box.all - 360)} reset={null} onChange={(v) => act.setPref('talkWidth', v)} />}
      </section>}
      {(side || covered) && <div class={cx('mc-pane', !list && 'no-list')} hidden={covered} style={s.prefs.listWidth ? { '--list-w': s.prefs.listWidth + 'px' } : undefined}>
        <div class="view-body" style={flush ? 'overflow:hidden;display:flex;flex-direction:column' : ''}>{children}</div>
      </div>}
    </div>
  </div>;
}
