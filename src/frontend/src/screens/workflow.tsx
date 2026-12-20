// The Workflow tab: where a project is in the default build loop, its review rounds,
// its test runs, its end-result page, and the settings of the loop.
import { useEffect, useState } from 'preact/hooks';
import { Icon, cx, href, go, swap, useQuery, ago, clock, dayLabel, useNow, update, uid, live, MIN, HOUR, DAY } from '../lib';
import { PHASES, byId, agentOf, agentsOfTeam, sprintsOf, answerableRequests, teamsOf, teamName, leadOf, repoOf, routeForAgent, routeForRequest, KIND_LABEL, agentLabel } from '../data';
import { ACTIONS, actionPath, type ActionFile } from '../actions-data';
import * as act from '../actions';
import { recordedPhaseTimes, type PhaseTime } from '../live/workflow';
import { Avatar, Back, Dialog, Empty, Menu } from '../ui';
import { ProjectSettingRow, Section, ServerWorkflowSettings, Switch, markSaved } from './service';
import type { ComponentChildren } from 'preact';
import type { Agent, Id, Ms, Project, Route, State } from '../types';
import { t as tx } from '../texts';
import { timestampMs, type Timestamp } from '@bufbuild/protobuf/wkt';
import { ProjectMergeState } from '@lgtm/api/projects';
import * as work from '../server/work-records';
import { MoveActor, PhaseScope, SprintLane, type OwnerMove, type PhaseOutput, type WireSprint } from '../server/work-records';
import * as actions from '../server/actions';
import { dispatchDefault, dispatchValues, type DispatchValues } from '../server/action-inputs';
import { stripActionLogEscapes } from '../server/action-log';
import * as checkouts from '../server/checkouts';
import { captureSession, projectRecord, reason } from '../server/sync';
import { failure as settingsFailure, projectSettings, setProjectSettings, type ProjectSettings } from '../server/settings';
import { duration as testDuration, testsOffered, useRunTimes } from '../server/tests';
import { ServerActions } from './tests';
import { CodeEditor } from '../editor';
import { WorkLabel } from '../work-label';

// ---- the workflow slice: one record for each project ---------------------------------
export type Severity = 'minor' | 'major' | 'blocker';
export interface ReviewFinding { id: string; statement: number; sev: Severity; text: string; status: string; by: number }
export interface ReviewRound { n: number; ts: Ms; findings: ReviewFinding[] }
/** `reviewers` names the agents that review, and a finding's `by` is the place of its reviewer in that list. */
export interface WorkflowReview { id: Id; subject: string; kind: string; team: Id; state: string; next: string; reviewers: string[]; rounds: ReviewRound[] }
export interface RunFailure { name: string; file: string; message: string; note?: string }
export interface TestRun {
  id: Id; kind: string; why: string; commit: string; branch: string; dur: string; passed: number; failed: number; skipped: number;
  failures: RunFailure[]; ts: Ms; msAgo?: number; by?: Id | null; note?: string; expected?: boolean; running?: boolean; skippedRun?: boolean;
}
export interface FixSprint { sprint?: Id; label?: string; name?: string; why: string; auto: boolean; state: string; to?: string; column?: string }
export interface StuckStatement { requestId: Id; review: Id; statement: number; text: string; points: number; of: number; round: number; rounds: number; decision?: string }
export interface ResultStatement { text: string; state: string; note?: string | undefined }
export interface WorkflowPr { number: number; title: string; requestId?: Id; source: string; target: string; commits: number; files: number; merged?: boolean; mergedAt?: Ms }
export interface WorkflowSettings { fullRun: string; check: string; maxRounds: number; stuckPoints: number; autoMergeFix: boolean; nightly: boolean }
export interface ProjectWorkflow {
  reviews: WorkflowReview[]; runs: TestRun[]; fixes: FixSprint[]; stuck: StuckStatement | null;
  result: { statements: ResultStatement[]; open: string[]; pr: WorkflowPr | null; draft?: boolean };
  settings: WorkflowSettings;
}
interface TabProps { s: State; p: Project; w: ProjectWorkflow }

const POINTS: Record<Severity, number> = { minor: 1, major: 3, blocker: 9 };
const SEV_LABEL: Record<Severity, string> = { minor: tx('workflow.sev_label.minor'), major: tx('workflow.sev_label.major'), blocker: tx('workflow.sev_label.blocker') };
const fmt = (n: number) => n.toLocaleString('en-US');
const when = (ts: number, now: number) => (dayLabel(ts, now) === 'Today' ? clock(ts) : dayLabel(ts, now) + ', ' + clock(ts));

// ---- sample records --------------------------------------------------------------
const fnd = (statement: number, sev: Severity, text: string, status = 'fixed') => ({ statement, sev, text, status });
const REVIEWERS = [tx('workflow.sample_review.reviewer_1'), tx('workflow.sample_review.reviewer_2'), tx('workflow.sample_review.reviewer_3')];
function review(id: Id, subject: string, kind: string, team: Id, state: string, next: string, rounds: { ts: Ms; findings: Omit<ReviewFinding, 'id' | 'by'>[] }[]): WorkflowReview {
  let n = 0;
  // The sample gives each finding to one of three reviewers in turn.
  return { id, subject, kind, team, state, next, reviewers: REVIEWERS, rounds: rounds.map((r, i) => ({ n: i + 1, ts: r.ts, findings: r.findings.map((f) => ({ ...f, by: n % REVIEWERS.length, id: 'F-' + String(++n).padStart(2, '0') })) })) };
}
const roundPoints = (r: ReviewRound) => r.findings.reduce((sum, f) => sum + POINTS[f.sev], 0);
const roundCount = (r: ReviewRound, sev: Severity) => r.findings.filter((f) => f.sev === sev).length;
// The time of a sample run is set from msAgo once the sample's clock is known.
const run = (kind: string, why: string, commit: string, branch: string, msAgo: number, dur: string, passed: number, failed: number, skipped: number, o: Partial<TestRun> = {}) => ({ id: uid('run'), kind, why, commit, branch, dur, passed, failed, skipped, failures: [], ...o, msAgo }) as TestRun;
const st = (text: string, state = 'open', note?: string): ResultStatement => ({ text, state, note });

function blank(p?: Project): ProjectWorkflow {
  return {
    reviews: [], runs: [], fixes: [], stuck: null,
    result: { statements: [], open: [], pr: null },
    settings: { fullRun: 'pnpm check', check: 'pnpm test --related', maxRounds: 6, stuckPoints: 12, autoMergeFix: true, nightly: true },
  };
}
// The live website gives every project an empty record until the engine holds one.
export const emptyWorkflow = () => blank();
// A project made while the page is open gets an empty record.
export const workflowOf = (s: State, p: Project): ProjectWorkflow => ensure(s, p);
function ensure(s: State, p: Project): ProjectWorkflow { s.workflow = s.workflow || {}; return s.workflow[p.id] || (s.workflow[p.id] = blank(p)); }

export function seedWorkflow(state: State): void {
  const T = state.T; const at = (ms: number) => T - ms;
  const stamp = (w: ProjectWorkflow) => { for (const r of w.runs) { r.ts = at(r.msAgo!); } return w; };
  state.workflow = {};
  const add = (pid: Id, fill: (w: ProjectWorkflow) => void) => { const w = blank(byId(state.projects, pid)); fill(w); state.workflow[pid] = stamp(w); };

  add('console', (w) => {
    w.reviews = [review('rv-sp4', 'LS-A01-4 Narrow-screen pass', 'Code review', 'console-review', 'scoring',
      'Round 3 runs next. After round 3, another round runs only while a blocker or a major is open.', [
        { ts: at(5 * HOUR), findings: [
          fnd(11, 'blocker', 'Tab order skips the composer at 390 pixels.'),
          fnd(12, 'major', 'The focus ring is clipped by the drawer edge.'),
          fnd(13, 'major', 'The bottom key row covers the last line of the terminal.'),
          fnd(14, 'major', 'The drawer opens behind the lead panel.'),
          fnd(11, 'minor', 'The skip link lands on the sidebar, not on the view.'),
          fnd(12, 'minor', 'The focus ring uses a literal colour.'),
          fnd(13, 'minor', 'The Ctrl key has no pressed state.'),
          fnd(14, 'minor', 'The drawer has no label for screen readers.')] },
        { ts: at(35 * MIN), findings: [
          fnd(11, 'major', 'Escape does not return focus to the menu button.', 'open'),
          fnd(11, 'minor', 'Focus leaves the drawer on Tab.', 'open'),
          fnd(13, 'minor', 'Ctrl stays latched after Escape.', 'open'),
          fnd(14, 'minor', 'Service pages come before agents in the drawer.', 'open')] },
      ])];
    w.runs = [
      run('Check', 'LS-A01-24 · Reconnect test waits for the socket to close', 'a41c0d2', 'feat/agent-console/shell', 8 * MIN, '48 s', 40, 0, 0, { by: 'shell-test', note: 'The reconnect test ran 40 times in a row.' }),
      run('Check', 'LS-A01-19 · Tests for scroll position and the Latest button', '7d20f1c', 'feat/agent-console/threads', 46 * MIN, '21 s', 0, 9, 0, { by: 'threads-tw', expected: true, note: 'Written before the code. All 9 fail on their assertion, as they should.' }),
      run('Full run', 'Starting commit for LS-A01-3', '55e1bbd', 'feat/agent-console', 50 * MIN, '6 min 12 s', 7791, 1, 12, { by: 'shell-test', failures: [
        { name: 'reconnects after the socket closes', file: 'packages/client/test/reconnect.test.ts:88', message: 'Expected status "live" within 2000 ms, received "reconnecting".', note: 'Flaky: it failed 3 of 40 runs. LS-A01-9 fixes it.' }] }),
      run('Full run', 'Merge of LS-A01-1 Navigation foundation', '5e12347', 'feat/agent-console', 26 * HOUR, '6 min 3 s', 7792, 0, 12, { by: 'shell-test' }),
      run('Build', 'Merge of LS-A01-1 Navigation foundation', '5e12347', 'feat/agent-console', 26 * HOUR - 7 * MIN, '1 min 41 s', 0, 0, 0, { by: null }),
      run('Full run', 'Starting commit of the project', '79cd51d', 'master', 4 * DAY - HOUR, '5 min 48 s', 7380, 0, 12, { by: 'shell-test' }),
      run('Build', 'Starting commit of the project', '79cd51d', 'master', 4 * DAY - HOUR - 6 * MIN, '1 min 38 s', 0, 0, 0, { by: null }),
    ];
    w.fixes = [
      { sprint: 'fx1', why: 'The starting commit for LS-A01-3 failed its full run.', auto: true, state: 'Check passed. A full run comes next.' },
      { label: 'LS-A01-10', name: 'Reconnect banner says Offline too early', why: 'The banner text changes, and users would notice that.', auto: false, state: 'Waits behind LS-A01-9.' },
    ];
    w.result.statements = [
      st('The sidebar lists repositories, their projects, teams and agents as one tree.', 'holds'),
      st('Each level of the tree opens and closes on its own.', 'holds'),
      st('Control K opens a switcher that finds any project or agent.', 'holds'),
      st('A thread keeps its draft and its scroll position when you leave it.', 'holds'),
      st('A thread opens at its latest message.', 'building'),
      st('Tool calls in a thread fold under one line.', 'building'),
      st('A large item loads only when you ask for it.'),
      st('The sidebar folds to a 48 pixel rail.', 'building'),
      st('The sidebar, the bell and Home count the same open requests.', 'building'),
      st('An agent thread opens from the board.', 'building'),
      st('Keyboard order at 390 pixels follows the visual order.', 'review'),
      st('Every focused control shows a focus ring.', 'review'),
      st('The terminal key row never covers the last line.', 'review'),
      st('The drawer lists the project before the service pages.', 'review'),
    ];
  });

  add('rules', (w) => {
    w.reviews = [review('rv-rules', 'LS-A02-4 Rule storage and matching', 'Plan review', 'rules-plan', 'stuck',
      'Round 4 starts when statement 7 is settled. Rounds 5 and 6 each need your approval.', [
        { ts: at(21 * HOUR), findings: [
          fnd(7, 'blocker', 'Exact command text will not match the same command with other arguments.', 'open'),
          fnd(3, 'blocker', 'The plan stores rules in the settings file, which agents can write.'),
          fnd(2, 'major', 'No citation for where approvals are answered today.'),
          fnd(7, 'major', 'No test names a command with a changed filter.', 'open'),
          fnd(5, 'minor', 'The rule record has no creation time.'),
          fnd(9, 'minor', 'The Rules page is named two ways.'),
          fnd(1, 'minor', 'The statement cites a file that has moved.'),
          fnd(11, 'minor', 'Pause and remove are not told apart.')] },
        { ts: at(9 * HOUR), findings: [
          fnd(7, 'blocker', 'Matching is still by exact text.', 'open'),
          fnd(7, 'major', 'A rule for `pnpm test` would not cover `pnpm --filter web test`.', 'open'),
          fnd(4, 'major', 'A denied request can still create a rule.'),
          fnd(6, 'major', 'Matching runs after the prompt is shown, not before.'),
          fnd(8, 'major', 'Nothing limits how many rules one approval creates.'),
          fnd(3, 'minor', 'The store path is written in two forms.'),
          fnd(10, 'minor', 'Remove has no confirmation in the plan.'),
          fnd(12, 'minor', 'The rule count is not sourced.')] },
        { ts: at(2 * HOUR), findings: [
          fnd(7, 'blocker', 'Exact text misses the command the owner approved when its filter differs.', 'open'),
          fnd(7, 'major', 'The plan has no answer for leading arguments.', 'open'),
          fnd(7, 'minor', 'The example uses a command that no harness sends.', 'open'),
          fnd(7, 'minor', 'The statement does not say how letter case is treated.', 'open'),
          fnd(4, 'blocker', 'A rule made on one machine applies on every machine without saying so.', 'open'),
          fnd(6, 'major', 'Rule lookup has no test that fails first.', 'open'),
          fnd(10, 'major', 'Removing a rule does not cancel a request it already allowed.', 'open'),
          fnd(2, 'minor', 'A citation points at a line that has moved.', 'open'),
          fnd(12, 'minor', 'The end-result page does not name the rule count.', 'open')] },
      ])];
    w.stuck = { requestId: 'q-stuck', review: 'rv-rules', statement: 7, text: 'A rule matches by exact command text.', points: 14, of: 31, round: 3, rounds: 3 };
    w.runs = [run('Full run', 'Starting commit of the project', '4be2d65', 'master', 26 * HOUR, '6 min 9 s', 7792, 0, 12, { by: 'plan-r1' })];
    w.result.statements = [
      st('You can turn an approval into a standing rule with one choice.'),
      st('A standing rule is stored outside any file an agent can write.'),
      st('A rule records the command, the folder and the agent role it covers.'),
      st('A rule applies only on the machine where you made it.'),
      st('A rule records when it was made and by which request.'),
      st('A request that a rule covers is allowed before any prompt is shown.'),
      st('A rule matches by exact command text.', 'stuck', 'Stuck after round 3. Waiting for your decision.'),
      st('One approval makes at most one rule.'),
      st('The Rules page lists every standing rule.'),
      st('You can pause a rule, and you can remove it.'),
      st('A paused rule asks again, and keeps its record.'),
      st('The Rules page shows how often each rule was used.'),
    ];
  });

  add('phone', (w) => {
    w.result.statements = [
      st('The phone shows every request that waits for you, oldest first.'),
      st('You can answer a question or an approval without opening the laptop.'),
      st('You choose which of the four alerts reach the phone.'),
      st('A hidden approval says that its input cannot be seen.'),
    ];
    w.result.draft = true;
  });

  add('apiref', (w) => {
    w.reviews = [review('rv-apiref', 'docs/api-reference', 'Code review', 'apiref-review', 'clean', 'The review is clean. No blocker and no major is open.', [
      { ts: at(26 * HOUR), findings: [
        fnd(2, 'major', 'Three endpoints have no generated example.'),
        fnd(4, 'major', 'Old addresses return 404 instead of redirecting.'),
        fnd(5, 'major', 'The generator runs on every page load in development.'),
        fnd(2, 'minor', 'Two page titles differ from the OpenAPI summary.'),
        fnd(4, 'minor', 'The redirect list is not sorted.'),
        fnd(3, 'minor', 'One code sample is indented with tabs.'),
        fnd(1, 'minor', 'The sidebar order differs from the file.')] },
      { ts: at(2 * HOUR), findings: [] },
    ])];
    w.runs = [
      run('Full run', 'Before the merge into main', '9c1e7aa', 'docs/api-reference', 1 * HOUR + 40 * MIN, '1 min 52 s', 104, 0, 0, { by: 'apiref-r1' }),
      run('Full run', 'Merge of AD-A02-1 Generate the reference', '31f0be4', 'docs/api-reference', 2 * DAY, '1 min 37 s', 96, 0, 0, { by: 'apiref-r1' }),
    ];
    w.result.statements = [
      st('Every endpoint in openapi.yaml has a reference page.', 'holds'),
      st('Each page shows a request example and a response example.', 'holds'),
      st('Code samples come from the OpenAPI file, not from hand-written text.', 'holds'),
      st('Every old page address redirects to its new page.', 'holds'),
      st('The reference is built once, at build time.', 'holds'),
      st('The hand-written reference pages are gone.', 'holds'),
    ];
    w.result.open = ['The search index still lists two removed pages. It refreshes with the nightly run.', 'The changelog entry for this change is not written yet.'];
    w.result.pr = { number: 212, title: 'Generate the API reference from openapi.yaml', requestId: 'q-merge', source: 'docs/api-reference', target: 'main', commits: 14, files: 37 };
  });

  add('exports', (w) => {
    w.runs = [
      run('Check', 'BA-A01-4 · CSV writer with voided invoices', 'c07a5e1', 'feat/invoice-exports/build', 15 * MIN, '34 s', 31, 2, 0, { by: 'exports-b1', failures: [
        { name: 'a voided invoice keeps its original number', file: 'src/exports/csv.test.ts:41', message: 'Expected "INV-0042", received "".' },
        { name: 'the total row leaves out voided amounts', file: 'src/exports/csv.test.ts:67', message: 'Expected 1840.00, received 2310.00.' }] }),
      run('Full run', 'Starting commit of the project', '8e2b9d0', 'main', 2 * DAY - HOUR, '3 min 20 s', 1244, 0, 3, { by: 'exports-b1' }),
    ];
    w.settings.fullRun = 'make check';
    w.settings.check = 'pnpm vitest related';
    w.result.statements = [
      st('A month of invoices exports as one CSV file.', 'building'),
      st('Voided invoices are in the export, and are marked as voided.', 'building'),
      st('Month boundaries follow the account time zone.', 'building', 'Its builder errored while starting on Buildbox.'),
      st('The same month exports as one PDF, with one invoice on each page.'),
      st('A large export downloads as a stream.'),
    ];
  });

  add('docsrefresh', (w) => {
    w.runs = [
      run('Nightly', 'No code changed. The run was skipped.', 'b7710c4', 'main', 9 * HOUR, '0 s', 0, 0, 0, { by: null, skippedRun: true }),
      run('Nightly', 'One commit since the last run', 'b7710c4', 'main', DAY + 9 * HOUR, '1 min 12 s', 88, 0, 1, { by: null, note: 'One skipped test was checked: it waits for the new search index.' }),
      run('Full run', 'Before the merge into main', '6f3d1aa', 'docs/refresh', 19 * DAY, '1 min 9 s', 88, 0, 0, { by: null }),
    ];
    w.result.statements = [
      st('The getting-started guide fits on one page.', 'holds'),
      st('Every command in the guide runs as written.', 'holds'),
      st('The guide links to the API reference, not to removed pages.', 'holds'),
    ];
    w.result.pr = { number: 198, title: 'Rewrite the getting-started guide', merged: true, mergedAt: at(19 * DAY), source: 'docs/refresh', target: 'main', commits: 9, files: 6 };
  });
}

// ---- phases ----------------------------------------------------------------------
interface MadeItem { icon: string; label: string; sub: string; to?: string }
interface PhaseInfo { ran: string[]; yours: string; ends: string; made: (s: State, p: Project, w: ProjectWorkflow) => (MadeItem | false | undefined)[] }
const INFO: Record<string, PhaseInfo> = {
  define: { ran: [tx('workflow.ran.project_lead')], yours: tx('workflow.info.say_what_to_change_read_the'), ends: tx('workflow.info.ends_when_you_agree_to_the'),
    made: (s, p, w) => [
      { icon: 'file-text', label: 'End-result page', sub: w.result.statements.length ? tx('workflow.stage_checklist.statements', { count: w.result.statements.length }) : 'Not written', to: `/p/${p.id}/end-result` },
      { icon: 'file-code', label: '.lgtm config file', sub: `Tests ${p.tests}, agent review ${p.agentReview}`, to: `/p/${p.id}/settings/workflow` }] },
  design: { ran: [tx('workflow.ran.project_lead'), tx('workflow.ran.test_writer')], yours: tx('workflow.info.open_the_mockups_when_screens_change'), ends: tx('workflow.info.ends_when_every_team_has_been'),
    made: (s, p, w) => { const sp = sprintsOf(s, p.id), tm = teamsOf(s, p.id); return [
      // The mockups are made from the agreed end result, in 2 Design and teams (issue 1545).
      p.hasMocks && { icon: 'frame', label: 'Design', sub: 'Screens drawn by the Design team', to: `/p/${p.id}/design` },
      { icon: 'test-tube-diagonal', label: 'Full-run report for the starting commit', sub: w.runs.length ? 'Kept with the runs in Actions' : 'No run', to: `/p/${p.id}/actions` },
      { icon: 'kanban', label: tx('workflow.stage_checklist.sprints', { count: sp.length }), sub: 'Sized low, medium or high and ordered by what depends on what', to: `/p/${p.id}/board` },
      { icon: 'users', label: tx('workflow.stage_checklist.teams', { count: tm.length }), sub: tm.map(teamName).join(', ') || tx('workflow.stage_checklist.no_teams'), to: `/p/${p.id}/status` },
      { icon: 'route', label: 'User-flow tests', sub: 'Written before any code' }]; } },
  plan: { ran: [tx('workflow.ran.planning_lead'), tx('workflow.ran.planners'), tx('workflow.ran.reviewer')], yours: tx('workflow.info.answer_a_planning_question_settle_a'), ends: tx('workflow.info.ends_when_each_plan_review_is'),
    made: (s, p, w) => [
      { icon: 'clipboard-list', label: 'One plan for each team', sub: 'Every statement cites the code it changes' },
      { icon: 'gauge', label: 'Plan review rounds', sub: 'Findings scored in points', to: `/p/${p.id}/status/review` }] },
  build: { ran: [tx('workflow.ran.build_leads'), tx('workflow.ran.builders'), tx('workflow.ran.test_writer'), tx('workflow.ran.test_runner')], yours: tx('workflow.info.answer_questions_and_approvals_as_they'), ends: tx('workflow.info.ends_when_every_sprint_has_merged'),
    made: (s, p, w) => [
      { icon: 'list-checks', label: 'Tests that failed first', sub: 'Each test fails on its assertion before code is written' },
      { icon: 'git-commit-horizontal', label: 'Commits on the team branches', sub: 'One writer for each set of files', to: `/p/${p.id}/git` },
      { icon: 'test-tube-diagonal', label: 'Check reports', sub: 'A merge needs a passing report for that exact commit', to: `/p/${p.id}/actions` }] },
  verify: { ran: [tx('workflow.ran.test_runner')], yours: tx('workflow.info.nothing_unless_a_user_flow_needs'), ends: tx('workflow.info.ends_when_the_smoke_test_the'),
    made: (s, p, w) => [
      { icon: 'play', label: 'Install and smoke test', sub: 'The product starts from a clean checkout' },
      { icon: 'test-tube-diagonal', label: 'Full-suite report', sub: 'On the merged project branch', to: `/p/${p.id}/actions` },
      { icon: 'image', label: 'User-flow screenshots', sub: 'Web, phone size and the Mac simulator' }] },
  review: { ran: [tx('workflow.ran.review_lead'), tx('workflow.ran.reviewer')], yours: tx('workflow.info.sort_findings_if_asked_settle_a'), ends: tx('workflow.info.ends_when_no_blocker_and_no'),
    made: (s, p, w) => [
      { icon: 'scan-search', label: 'Review findings', sub: 'Each one tied to a statement of the end-result page', to: `/p/${p.id}/status/review` },
      { icon: 'shield-check', label: 'Verdict', sub: 'Shown as evidence on the merge' }] },
  handover: { ran: [tx('workflow.ran.project_lead')], yours: tx('workflow.info.try_the_product_approve_the_merge'), ends: tx('workflow.info.ends_when_the_work_is_merged'),
    made: (s, p, w) => [
      { icon: 'git-pull-request', label: 'Pull request to the base branch', sub: w.result.pr ? `#${w.result.pr.number}` : 'Opened when the review is clean', to: `/p/${p.id}/status/result` },
      { icon: 'file-text', label: 'Finished page', sub: 'Deliverables and evidence', to: `/p/${p.id}/status/result` }] },
  running: { ran: [tx('workflow.ran.test_runner')], yours: tx('workflow.info.read_the_one_line_summary'), ends: tx('workflow.info.runs_every_night_while_the_code'),
    made: (s, p, w) => [
      { icon: 'history', label: 'Nightly report', sub: 'Failures are explained before you are told', to: `/p/${p.id}/actions` },
      { icon: 'book-open', label: 'Lessons', sub: 'Written into the skills the agents read' }] },
};
function phaseTimes(s: State, p: Project, cur: number): (PhaseTime | null)[] {
  if (p.phaseTimes !== undefined) return recordedPhaseTimes(p);
  const end = p.archived ? p.createdAt + 2 * DAY : s.T; const wt = [1, 2, 6, 9, 3, 4, 2, 1]; const total = wt.slice(0, cur + 1).reduce((a, b) => a + b, 0);
  let t = p.createdAt;
  return PHASES.map((_, i) => { if (i > cur) return null; const start = t; t += (end - p.createdAt) * wt[i]! / total; return { start, end: i < cur ? t : null }; });
}

function StuckCard({ s, p, w }: TabProps) {
  const now = useNow(); const k = w.stuck; if (!k) return null;
  const r = byId(s.requests, k.requestId); if (!r) return null;
  const a = agentOf(s, r.agent); const open = r.status === 'open';
  const settle = (id: string) => { act.answerRequest(r.id, id); update(() => {
    k.decision = id; const stt = w.result.statements[k.statement - 1]; const rv = byId(w.reviews, k.review);
    if (stt) { stt.state = id === 'drop' ? 'dropped' : 'open'; stt.note = id === 'drop' ? tx('workflow.stuck_card.you_dropped_it_after_round_3') : id === 'change' ? tx('workflow.stuck_card.the_planning_lead_is_rewriting_it') : tx('workflow.stuck_card.you_kept_it_as_written'); }
    if (rv) { rv.state = 'running'; rv.next = tx('workflow.stuck_card.round_4_is_running_rounds_5'); } }); };
  return <section class={cx('req wf-stuck', !open && 'closed')} aria-label={tx('workflow.stuck_card.stuck_statement')}>
    <div class="req-head">
      <span class={cx('kind', open ? 'question' : 'closed')}>{tx('workflow.stuck_card.stuck_statement')}</span>
      <span class="tag">{tx('workflow.stuck_card.statement', { statement: k.statement })}</span>
      <span class="age">{open ? tx('workflow.stuck_card.waiting_ago', { ago: ago(r.createdAt, now) }) : r.answer + ' · ' + clock(r.answeredAt!)}</span>
    </div>
    <blockquote class="wf-quote">{k.text}</blockquote>
    <ul class="wf-why">
      <li>
        {tx('workflow.stuck_card.points_of_points_in_round_of', { b: (children) => <b class="num">{children}</b>, points: k.points, of: k.of, round: k.round, span: (children) => <span class="muted">{children}</span>, of_2: Math.round(k.points / k.of * 100), stuck_points: w.settings.stuckPoints })}
      </li>
      <li>{tx('workflow.stuck_card.a_major_or_a_blocker_in', { rounds: <b class="num">{k.rounds}</b> })}</li>
    </ul>
    {r.recommendation && <p class="rec"><Icon name="sparkles" size={14} /><span>{<>{tx('workflow.stuck_card.name_recommends', { b: (children) => <b>{children}</b>, name: a.name })}{" "}</>}{r.recommendation}</span></p>}
    {open ? <div class="wf-choices">
      <button type="button" class="wf-choice primary" onClick={() => settle('change')}>
        <b>{tx('workflow.stuck_card.rewrite')}</b>
        <span>{tx('workflow.stuck_card.the_planning_lead_rewrites_the_statement')}</span>
      </button>
      <button type="button" class="wf-choice" onClick={() => settle('keep')}>
        <b>{tx('workflow.stuck_card.keep')}</b>
        <span>{tx('workflow.stuck_card.it_stays_as_written_reviewers_stop')}</span>
      </button>
      <button type="button" class="wf-choice" onClick={() => settle('drop')}>
        <b>{tx('workflow.stuck_card.drop')}</b>
        <span>{tx('workflow.stuck_card.it_leaves_the_end_result_page')}</span>
      </button>
    </div> : <div class="answer">
      <Icon name="check" size={14} />
      <span>{k.decision ? tx('workflow.stuck_card.you_chose_to_decision_it_round', { decision: k.decision }) : tx('workflow.stuck_card.you_chose_to_answer_round_4')}</span>
    </div>}
    <div class="req-foot">
      <Avatar agent={a} s={s} size="sm" />
      <span class="muted">{a.name}</span>
      <span class="grow" />
      <button type="button" class="btn sm ghost" onClick={() => act.openSidePanel(a.id, r.id)}>
        <Icon name="message-square" size={13} />
        {tx('workflow.stuck_card.open_thread')}
      </button>
    </div>
  </section>;
}

// The project's agents in three groups. Waiting hides when empty. Working and Idle show
// whenever the project has agents, and one hides only when it is empty and another shows.
export interface AgentGroup { id: string; label: string; agents: Agent[] }
export function agentGroups(s: State, p: Project): AgentGroup[] {
  const all = s.agents.filter((a) => a.project === p.id);
  if (!all.length) return [{ id: 'all', label: tx('workflow.agent_labels.agents'), agents: [] }];
  const g: AgentGroup[] = [
    { id: 'waiting', label: tx('workflow.agent_labels.waiting'), agents: all.filter((a) => a.crashed || a.state === 'waiting' || a.state === 'failed') },
    { id: 'working', label: tx('workflow.agent_labels.working'), agents: all.filter((a) => a.state === 'working') },
    { id: 'idle', label: tx('workflow.agent_labels.idle'), agents: all.filter((a) => !a.crashed && (a.state === 'idle' || a.state === 'stopped')) },
  ];
  const shown = (x: AgentGroup) => x.agents.length > 0;
  return g.filter((x) => x.id === 'waiting' ? shown(x) : shown(x) || !g.some((y) => y !== x && shown(y)));
}
function Agents({ s, p }: { s: State; p: Project }) {
  const groups = agentGroups(s, p);
  return <section class="wf-agents" aria-label={tx('workflow.agents.agents')}>
    {groups.map((g) => <div key={g.id} class={cx('wf-group', g.id)}>
      <div class="wf-group-head"><h3>{g.label}</h3>{g.id !== 'all' && <span class="count">{g.agents.length}</span>}</div>
      {g.agents.length === 0 ? <p class="muted wf-none" data-empty>{tx('workflow.agents.no_agents_running')}</p>
      : <ul class="wf-made">
        {g.agents.map((a) => <li key={a.id}>
        <a class={cx('wf-item', g.id === 'waiting' && 'warn')} href={href(routeForAgent(s, a))}>
          <Avatar agent={a} s={s} size="sm" />
          <span class="lbl">{agentLabel(s, a, { withTeam: true })}</span>
          <span class="sub truncate">{a.activity}</span>
          <Icon name="chevron-right" size={14} class="go" />
        </a>
      </li>)}
      </ul>}
    </div>)}
  </section>;
}

// The two checks of the build loop, each as one line that opens its own tab.
function Checks({ p, w }: { p: Project; w: ProjectWorkflow }) {
  const now = useNow(); const rv = w.reviews[0]; const round = rv?.rounds[rv.rounds.length - 1];
  const run = lastFullRun(w);
  const failed = !!run && run.failed > 0 && !run.expected && !run.running;
  const review = rv && { subject: rv.subject, round: rv.rounds.length, max: w.settings.maxRounds };
  const points = round ? roundPoints(round) : 0;
  const runText = run && { kind: run.kind, why: run.why, age: ago(run.ts, now) };
  return <section class="wf-agents" aria-label={tx('workflow.checks.checks')}>
    <div class="wf-group">
      <div class="wf-group-head"><h3>{tx('workflow.checks.checks')}</h3></div>
      <ul class="wf-made">
        <li>
          <a class="wf-item" href={href(`/p/${p.id}/status/review`)}>
            <Icon name="scan-search" size={15} />
            <span class="lbl">{tx('workflow.checks.review')}</span>
            <span class="sub truncate">{review ? (points ? tx('workflow.checks.review_points', { ...review, count: points })
              : round ? tx('workflow.checks.review_clean', review) : tx('workflow.checks.review_round', review)) : tx('workflow.checks.no_review')}</span>
            <Icon name="chevron-right" size={14} class="go" />
          </a>
        </li>
        <li>
          <a class={cx('wf-item', failed && 'error')} href={href(`/p/${p.id}/actions`)}>
            <Icon name="test-tube-diagonal" size={15} />
            <span class="lbl">{tx('workflow.checks.actions')}</span>
            <span class="sub truncate">{run && runText ? (run.running ? tx('workflow.checks.run_running', runText)
              : run.failed ? tx('workflow.checks.run_failed', { ...runText, count: run.failed })
              : tx('workflow.checks.run_passed', { ...runText, passed: run.passed.toLocaleString('en-US') })) : tx('workflow.checks.no_run')}</span>
            <Icon name="chevron-right" size={14} class="go" />
          </a>
        </li>
      </ul>
    </div>
  </section>;
}

function Overview({ s, p, w }: TabProps) {
  const now = useNow(); const cur = Math.max(0, PHASES.findIndex((x) => x.id === p.phase));
  // The open phase is in the address, so Back returns to it.
  const [pq, setPq] = useQuery('phase'); const at = PHASES.findIndex((x) => x.id === pq); const sel = at < 0 ? null : at; const setSel = (n: number | null) => setPq(n == null ? null : PHASES[n]!.id);
  const i = sel == null ? cur : sel; const ph = PHASES[i]!; const info = INFO[ph.id]!;
  const times = phaseTimes(s, p, cur); const tm = times[i]; const status = i < cur ? 'done' : i === cur ? 'now' : 'next';
  const reqs = answerableRequests(s, { project: p.id });
  const ran = ph.id === 'design' && p.hasMocks ? [...info.ran, tx('workflow.overview.design_lead'), tx('workflow.phases.designer')] : info.ran;
  const made = info.made(s, p, w).filter((m): m is MadeItem => !!m);
  const sps = sprintsOf(s, p.id); const done = sps.filter((x) => x.column === 'Done').length; const doing = sps.filter((x) => x.column === 'In progress' || x.column === 'Review').length;
  const fixes = w.fixes.map((f): FixSprint => { const sp = f.sprint && byId(s.sprints, f.sprint); return sp ? { ...f, label: sp.label, name: sp.name, to: `/p/${p.id}/sprint/${sp.id}`, column: sp.column } : f; });
  const started = times[cur];
  return <div class="wf-body">
    <ol class="wf-strip" aria-label={tx('workflow.overview.phases_of_the_build_loop')}>
      {PHASES.map((x, n) => { const stt = n < cur ? 'done' : n === cur ? 'now' : 'next';
        return <li key={x.id} class={stt}>
          <button type="button" aria-expanded={sel === n} aria-current={n === cur ? 'step' : undefined} aria-label={tx(stt === 'done' ? 'workflow.phases.done' : stt === 'now' ? 'workflow.phases.now' : 'workflow.phases.not_started', { n: x.n, name: x.name })} onClick={() => setSel(sel === n ? null : n)}>
            <span class="mark">{stt === 'done' ? <Icon name="check" size={11} /> : stt === 'now' ? <i /> : x.n}</span>
            <span class="name">{x.name}</span>
          </button>
        </li>; })}
    </ol>
    <p class="wf-status">
      {p.archived ? <span class="badge">{tx('workflow.overview.archived')}</span> : null}
      <span>{started ? tx('workflow.overview.phase_cur_of_8_started_ago', { cur: <b class="num">{cur + 1}</b>, ago: ago(started.start, now) }) : tx('workflow.overview.phase_cur_of_8', { cur: <b class="num">{cur + 1}</b> })}</span>
      <span>
        {sps.length ? <>{tx('workflow.overview.done_of_count_sprints_done_doing', { count: sps.length, done: <b class="num">{done}</b>, doing: <b class="num">{doing}</b> })}</> : tx('workflow.overview.no_sprints')}
      </span>
      {w.result.statements.length > 0 && <a class="link" href={href(`/p/${p.id}/end-result`)}>
        {tx('workflow.overview.holds_of_statements_hold', { holds: <b class="num">{w.result.statements.filter((x) => x.state === 'holds').length}</b>, statements: w.result.statements.length })}
      </a>}
    </p>
    {sel != null && <section class="wf-detail wf-open" aria-label={ph.name}>
        <header>
          <h2><span class="faint num">{ph.n}</span> {ph.name}</h2>
          {status !== 'now' && <span class="muted">{status === 'done' ? tx('workflow.overview.done') : tx('workflow.overview.not_started')}</span>}
          <span class="grow" />
          <span class="muted wf-time">
            {status === 'done' ? (tm?.end != null ? tx('workflow.overview.when_took_ago', { when: when(tm.start, now), ago: ago(tm.start, tm.end) }) : '') : status === 'now' ? (tm ? tx('workflow.overview.started_ago', { ago: ago(tm.start, now) }) : '') : tx('workflow.overview.after_name', { name: PHASES[i - 1]!.name })}
          </span>
        </header>
        <dl class="wf-parts">
          <dt>{tx('workflow.overview.description')}</dt>
          <dd>{ph.what}</dd>
          <dt>{tx('workflow.overview.agents')}</dt>
          <dd class="row" style="flex-wrap:wrap;gap:4px">{ran.map((r) => <span class="badge outline" key={r}>{r}</span>)}</dd>
          <dt>{tx('workflow.overview.owner_input')}</dt>
          <dd>{info.yours}</dd>
          <dt>{tx('workflow.overview.exit_condition')}</dt>
          <dd>{info.ends.replace(/^Ends when /, 'When ').replace(/^Runs /, 'It runs ')}</dd>
          <dt>{status === 'next' ? tx('workflow.overview.planned_outputs') : tx('workflow.overview.outputs')}</dt>
          <dd>
            <ul class="wf-made">
              {made.map((m) => { const C = (m.to && status !== 'next' ? 'a' : 'div') as 'a';
            return <li key={m.label}>
              <C class="wf-item" href={m.to && status !== 'next' ? href(m.to) : undefined}>
                <Icon name={m.icon} size={15} />
                <span class="lbl">{m.label}</span>
                <span class="sub truncate">{status === 'next' ? '' : m.sub}</span>
                {m.to && status !== 'next' && <Icon name="chevron-right" size={14} class="go" />}
              </C>
            </li>; })}
            </ul>
          </dd>
        </dl>
      </section>}
    <StuckCard s={s} p={p} w={w} />
    <Agents s={s} p={p} />
    <Checks p={p} w={w} />
    <div class="section-head wf-sec"><h2>{tx('workflow.overview.fix_sprints')}</h2><span class="count">{fixes.length}</span></div>
    <div class="table-wrap">
      <table class="table wf-fixes">
        <thead><tr><th>{tx('workflow.overview.sprint')}</th><th>{tx('workflow.overview.name')}</th><th>{tx('workflow.overview.reason')}</th><th>{tx('workflow.overview.merge')}</th><th>{tx('workflow.overview.state')}</th></tr></thead>
        <tbody>
          {fixes.length === 0 ? <tr><td colspan={5} class="muted" data-empty>{tx('workflow.overview.no_fix_sprints')}</td></tr>
      : fixes.map((f) => <tr key={f.label} class={cx(f.to && 'click', !f.auto && 's-warn')} onClick={() => f.to && go(f.to)}>
        <td class="wrap"><span class="tag">{f.label}</span></td>
        <td class="wrap">{f.to ? <a class="wf-strong" href={href(f.to)}>{f.name}</a> : <span class="wf-strong">{f.name}</span>}</td>
        <td class="wrap muted">{f.why}</td>
        <td class="wrap">
          {f.auto && w.settings.autoMergeFix ? <span class="muted">{tx('workflow.overview.automatic')}</span> : <span class="warn-text">{tx('workflow.overview.approval_required')}</span>}
        </td>
        <td class="wrap muted">{f.column === 'Done' ? tx('workflow.overview.merged') : f.state}</td>
      </tr>)}
        </tbody>
      </table>
    </div>
  </div>;
}

// ---- review rounds -----------------------------------------------------------------
function Review({ s, p, w }: TabProps) {
  const now = useNow(); const [rid, setRid] = useQuery('round'); const [fq, setFq] = useQuery('finding'); const [sq, setSq] = useQuery('show');
  // The round, the open finding and the filter are in the address, so Back returns to them.
  const sel = fq == null ? null : +fq; const setSel = (n: number | null) => setFq(n == null ? null : String(n)); const filter = sq || 'all'; const setFilter = (v: string) => setSq(v === 'all' ? null : v);
  // With no review yet, the page keeps its rounds and its findings table, empty.
  if (!w.reviews.length) return <div class="wf-body">
    <p class="wf-status">
      <span>{tx('workflow.review.no_review')}</span>
      <span class="grow" />
      <span class="badge">{p.agentReview === 'off' ? tx('workflow.review.agent_review_off') : tx('workflow.review.not_started')}</span>
    </p>
    <div class="wf-rounds">
      {Array.from({ length: w.settings.maxRounds }, (_, k) => <div key={k} class="wf-round empty"><div class="bar" /><b>{tx('workflow.review.round_k', { k: k + 1 })}</b><span>{k + 1 >= 5 ? tx('workflow.review.approval_required') : '—'}</span></div>)}
    </div>
    <p class="muted wf-none" data-empty>{tx('workflow.review.no_findings')}</p>
  </div>;
  const rv = byId(w.reviews, rid) || w.reviews[0]!; const max = w.settings.maxRounds;
  const n = Math.min(sel || rv.rounds.length, rv.rounds.length); const round = rv.rounds[n - 1]!;
  // The tallest bar of any round sets the scale, so the rounds can be compared.
  const top = Math.max(1, ...rv.rounds.flatMap((r) => rv.reviewers.map((_, who) => r.findings.filter((f) => f.by === who).reduce((sum, f) => sum + POINTS[f.sev], 0)))); const team = byId(s.teams, rv.team);
  const list = round.findings.filter((f) => filter === 'all' || f.status === filter).sort((a, b) => POINTS[b.sev] - POINTS[a.sev] || a.statement - b.statement);
  const openN = round.findings.filter((f) => f.status === 'open').length;
  const state = ({ stuck: ['warn', tx('workflow.check_status.stuck')], scoring: ['info', tx('workflow.review.state.scoring_being_scored')], running: ['info', tx('workflow.review.state.running_round_running')], clean: ['success', tx('workflow.check_status.clean')] } as Record<string, string[]>)[rv.state] || ['', rv.state];
  return <div class="wf-body">
    {w.reviews.length > 1 && <div class="seg" style="justify-self:start">
      {w.reviews.map((x) => <button type="button" key={x.id} aria-pressed={x.id === rv.id} onClick={() => { setRid(x.id); setSel(null); }}>{x.subject}</button>)}
    </div>}
    <header class="wf-rvhead">
      <div class="grow">
        <h2>{rv.subject}</h2>
        <p class="muted">
          {team ? tx('workflow.review.kind_by_the_team_name_round', { kind: rv.kind, team_name: <a class="link" href={href(`/p/${p.id}/team/${team.id}`)}>{teamName(team)}</a>, rounds: rv.rounds.length, max }) : tx('workflow.review.kind_round_rounds_of_max', { kind: rv.kind, rounds: rv.rounds.length, max })}
        </p>
      </div>
      <span class={cx('badge', state[0])}>{state[1]}</span>
    </header>
    <StuckCard s={s} p={p} w={w.stuck && w.stuck.review === rv.id ? w : { ...w, stuck: null }} />
    <div class="wf-rounds" role="tablist" aria-label={tx('workflow.review.review_rounds')}>
      {Array.from({ length: Math.max(max, rv.rounds.length) }, (_, k) => { const r = rv.rounds[k]; const pts = r ? roundPoints(r) : 0;
        if (!r) return <div key={k} class="wf-round empty">
          <div class="bar" />
          <b>{tx('workflow.review.round_k', { k: k + 1 })}</b>
          <span>
            {k + 1 >= 5 ? tx('workflow.review.approval_required') : k === rv.rounds.length ? (rv.state === 'clean' ? tx('workflow.review.not_needed') : rv.state === 'running' ? tx('workflow.review.running') : tx('workflow.review.next')) : tx('workflow.review.only_if_needed')}
          </span>
        </div>;
        const per = rv.reviewers.map((_, who) => r.findings.filter((f) => f.by === who).reduce((sum, f) => sum + POINTS[f.sev], 0));
        return <button type="button" key={k} role="tab" class="wf-round" aria-selected={n === k + 1} onClick={() => setSel(k + 1)}>
          <div class="bar" role="img" aria-label={rv.reviewers.map((name, who) => tx('workflow.review.points_by_reviewer', { name, count: per[who]! })).join(', ')}>
            {pts === 0 ? <Icon name="check" size={14} class="success-text" /> : per.map((v, who) => <span key={who} class="wf-col">
              <span class="num">{v}</span>
              <i class={'by' + who} style={{ height: v ? Math.max(3, v / top * 100) + '%' : '1px' }} />
            </span>)}
          </div>
          <b>{tx('workflow.review.round_k', { k: k + 1 })}</b>
          <span class="num">{pts === 0 ? tx('workflow.review.clean') : tx('workflow.review.count_points', { count: pts })}</span>
        </button>; })}
    </div>
    <p class="wf-legend">
      {rv.reviewers.map((name, who) => <span key={name}><i class={'sw by' + who} />{name}</span>)}
    </p>
    <div class="section-head wf-sec">
      <h2>{tx('workflow.review.round_n_findings', { n })}</h2>
      <span class="count">{round.findings.length}</span>
      <span class="muted wf-time">{tx('workflow.review.scored_when', { when: when(round.ts, now) })}</span>
      <span class="grow" />
      {round.findings.length > 0 && <div class="seg">
        {[['all', tx('workflow.workflow_filter.all')], ['open', `Not fixed ${openN}`], ['fixed', `Fixed ${round.findings.length - openN}`]].map(([id, label]) => <button type="button" key={id} aria-pressed={filter === id} onClick={() => setFilter(id)}>{label}</button>)}
      </div>}
    </div>
    {list.length === 0 ? <p class="muted wf-none" data-empty>{round.findings.length === 0 ? tx('workflow.review.no_findings_the_review_is_clean') : tx('workflow.review.no_filter_findings', { filter })}</p>
    : <ul class="wf-finds">
      {list.map((f) => <li key={f.id} class={cx(f.status === 'fixed' && 'fixed')}>
        <span class={cx('wf-sev', f.sev)}><i />{SEV_LABEL[f.sev]}<span class="num">{tx('workflow.review.points_pts', { count: POINTS[f.sev], points: POINTS[f.sev] })}</span></span>
        <div>
          <p>{f.text}</p>
          <small>
            <span class="mono">{f.id}</span>
            <a class="link" href={href(`/p/${p.id}/end-result`)} title={w.result.statements[f.statement - 1]?.text}>{tx('workflow.review.statement', { statement: f.statement })}</a>
            <span><i class={'sw by' + f.by} />{rv.reviewers[f.by]}</span>
            {w.stuck && w.stuck.statement === f.statement && w.stuck.review === rv.id && !w.stuck.decision && <span class="warn-text">{tx('workflow.review.stuck')}</span>}
          </small>
        </div>
        {f.status === 'fixed' ? <span class="wf-find-state success-text"><Icon name="check" size={13} />{tx('workflow.review.fixed')}</span> : <span class="wf-find-state">{tx('workflow.review.not_fixed')}</span>}
      </li>)}
    </ul>}
  </div>;
}

// ---- actions -----------------------------------------------------------------------
// The runs of the repository's actions, laid out like GitHub Actions: the runs on the
// left, and the selected run's jobs, their steps, and the log of the selected step on the right.
const fileOf = (kind: string) => ACTIONS.find((x) => x.kind === kind) || ACTIONS[0]!;
// The newest run that says whether the whole product passes its tests.
export const lastFullRun = (w: ProjectWorkflow) => w.runs.filter((r) => r.kind !== 'Check' && r.kind !== 'Build' && !r.skippedRun).sort((a, b) => b.ts - a.ts)[0];
const toneOf = (r: TestRun) => (r.running ? 'run' : r.skippedRun ? 'skip' : r.failed ? (r.expected ? 'exp' : 'fail') : 'pass');
const TONE_ICON: Record<string, string> = { run: 'loader-circle', skip: 'minus', cancel: 'circle-x', exp: 'circle-dot', fail: 'circle-x', pass: 'circle-check' };
const TONE_WORD: Record<string, string> = { run: tx('workflow.tone_word.run'), skip: tx('workflow.tone_word.skip'), exp: tx('workflow.tone_word.exp'), fail: tx('workflow.tone_word.fail'), pass: tx('workflow.tone_word.pass') };
const secs = (d: string) => { const m = /(?:(\d+) min)?\s*(?:(\d+) s)?/.exec(d || '')!; return (+(m[1] || 0)) * 60 + (+(m[2] || 0)); };
const dur = (n: number) => (n >= 60 ? tx('workflow.duration.minutes_and_seconds', { minutes: Math.floor(n / 60), seconds: n % 60 }) : tx('workflow.duration.seconds', { seconds: n }));
// The jobs and steps of a run, made from its record so every run has the same shape.
interface RunStep { name: string; tone: string; dur: string; log: string[] }
interface RunJob { name: string; tone: string; steps: RunStep[] }
function jobsOf(s: State, p: Project, r: TestRun): RunJob[] {
  const t = toneOf(r); const total = secs(r.dur); const cmd = r.kind === 'Check' ? ensure(s, p).settings.check : ensure(s, p).settings.fullRun;
  const st = (name: string, tone: string, n: number, log: string[]): RunStep => ({ name, tone, dur: dur(Math.max(1, Math.round(n))), log });
  const setup = (n: number) => [
    st(tx('workflow.jobs_of.check_out'), 'pass', 2, [`Checking out ${r.commit} on ${r.branch}`, `HEAD is now at ${r.commit}`]),
    st(tx('workflow.action_labels.install'), 'pass', n, ['Lockfile is up to date', 'Packages are installed from the cache', 'Done']),
  ];
  if (r.skippedRun) return [{ name: tx('workflow.action_labels.changes'), tone: 'skip', steps: [st('Compare with the last run', 'skip', 1, [`No commit since ${r.commit}`, 'The run was skipped'])] }];
  const failLog = r.failures.flatMap((f) => [tx('workflow.jobs_of.fail_file', { file: f.file }), `  ✕ ${f.name}`, `    ${f.message}`, '']);
  const testTone = t === 'run' ? 'run' : t;
  const testLog = [`> ${cmd}`, '', ...failLog,
    t === 'run' ? 'Running…' : `Tests: ${r.failed ? r.failed + ' failed, ' : ''}${r.passed} passed${r.skipped ? ', ' + r.skipped + ' skipped' : ''}, ${r.passed + r.failed + r.skipped} total`,
    ...(r.note ? ['', r.note] : [])];
  if (r.kind === tx('workflow.action_labels.build')) return [{ name: tx('workflow.action_labels.build'), tone: testTone, steps: [...setup(total * 0.2), st(tx('workflow.jobs_of.build_the_website'), testTone, total * 0.6, ['> pnpm build', '', t === 'run' ? 'Building…' : 'Built 4 packages']), st(tx('workflow.jobs_of.keep_the_build'), t === 'run' ? 'queued' : 'pass', total * 0.15, [tx('workflow.jobs_of.saved_the_build_of_commit', { commit: r.commit })])] }];
  if (r.kind === tx('workflow.action_labels.check')) return [{ name: tx('workflow.action_labels.check'), tone: testTone, steps: [...setup(total * 0.2), st(tx('workflow.jobs_of.run_the_related_tests'), testTone, total * 0.75, testLog), st(tx('workflow.jobs_of.write_the_report'), t === 'run' ? 'queued' : 'pass', 1, [tx('workflow.jobs_of.report_saved_for_commit', { commit: r.commit })])] }];
  const unit = Math.round(total * 0.55), flows = Math.round(total * 0.3);
  return [
    { name: tx('workflow.action_labels.set_up'), tone: 'pass', steps: setup(total * 0.1) },
    { name: tx('workflow.action_labels.tests'), tone: testTone, steps: [st(tx('workflow.jobs_of.run_the_full_suite'), testTone, unit, testLog), st(tx('workflow.jobs_of.write_the_report'), t === 'run' ? 'queued' : 'pass', 1, [tx('workflow.jobs_of.report_saved_for_commit', { commit: r.commit })])] },
    { name: tx('workflow.action_labels.user_flows'), tone: t === 'run' ? 'queued' : 'pass', steps: [st(tx('workflow.jobs_of.start_the_product'), t === 'run' ? 'queued' : 'pass', flows * 0.3, [tx('workflow.jobs_of.steps.the_product_started_from_a_clean')]), st(tx('workflow.jobs_of.run_the_user_flows'), t === 'run' ? 'queued' : 'pass', flows * 0.7, [tx('workflow.jobs_of.steps.web_phone_size_and_the_mac'), tx('workflow.jobs_of.steps.all_flows_passed')])] },
  ];
}
const StepIcon = ({ tone, size = 14 }: { tone: string; size?: number }) => tone === 'queued' ? <span class="wf-res queued"><Icon name="circle" size={size} /></span>
  : <span class={cx('wf-res', tone)}><Icon name={TONE_ICON[tone]} size={size} class={tone === 'run' ? 'wf-spin' : ''} /></span>;
function RunDetail({ s, p, r, now }: { s: State; p: Project; r: TestRun | undefined; now: number }) {
  const jobs = r ? jobsOf(s, p, r) : [];
  const firstBad = jobs.findIndex((j) => j.tone === 'fail' || j.tone === 'run');
  const [ji, setJi] = useState(Math.max(0, firstBad));
  const job = jobs[ji] || jobs[0];
  const pick = (j: RunJob | undefined) => { if (!j) return -1; const k = j.steps.findIndex((x) => x.tone === 'fail' || x.tone === 'run'); return k >= 0 ? k : j.steps.findIndex((x) => /^(Run|Compare|Build)/.test(x.name)); };
  const [open, setOpen] = useState(() => pick(job));
  const by = r && r.by && agentOf(s, r.by);
  return <section class="wf-rundetail" aria-label={tx('workflow.run_detail.run')}>
    <header class="wf-runhead">
      {r ? <>
      <StepIcon tone={toneOf(r)} size={16} />
      <b>{r.kind}</b>
      <span class="truncate">{r.why}</span>
      <span class="grow" />
      <span class="tag commit" title={r.branch}>{r.commit}</span>
    </> : <span class="muted">{tx('workflow.run_detail.no_run_selected')}</span>}
    </header>
    {r && <div class="wf-runmeta">
      <span class={cx('wf-res', toneOf(r))}>{TONE_WORD[toneOf(r)]}</span>
      {!r.running && !r.skippedRun && fileOf(r.kind).tests && <>
        <span class="num">{tx('workflow.run_detail.fmt_passed', { fmt: fmt(r.passed) })}</span>
        {r.failed > 0 && <span class={cx('num', r.expected ? 'muted' : 'error-text')}>{tx('workflow.run_detail.fmt_failed', { fmt: fmt(r.failed) })}</span>}
        {r.skipped > 0 && <span class="num muted">{tx('workflow.run_detail.fmt_skipped', { fmt: fmt(r.skipped) })}</span>}
      </>}
      <span class="muted"><span class="mono">{r.branch}</span></span>
      <span class="muted num">
        {r.running ? tx('workflow.run_detail.started') : r.dur + ' ·'}
        {' '}
        {ago(r.ts, now) === 'now' ? tx('workflow.run_detail.just_now') : tx('workflow.run_detail.ago', { ago: ago(r.ts, now) })}
      </span>
      <span class="muted">{by ? by.name : tx('workflow.run_detail.lgtm_studio')}</span>
      <span class="muted mono">.github/workflows/{fileOf(r.kind).file}</span>
    </div>}
    <div class="wf-jobs">
      <nav class="wf-joblist" aria-label={tx('workflow.run_detail.jobs')}>
        <h3>{tx('workflow.run_detail.jobs')}</h3>
        {jobs.length === 0 && <p class="muted wf-none" data-empty>{tx('workflow.run_detail.no_jobs')}</p>}
        {jobs.map((j, k) => <button type="button" key={j.name} aria-current={k === ji ? 'true' : undefined} onClick={() => { setJi(k); setOpen(pick(j)); }}>
          <StepIcon tone={j.tone} />
          <span class="truncate">{j.name}</span>
        </button>)}
      </nav>
      <div class="wf-steps">
        <h3>{job ? job.name : tx('workflow.run_detail.steps')}</h3>
        {!job && <p class="muted wf-none" data-empty>{tx('workflow.run_detail.no_steps')}</p>}
        {job && job.steps.map((x, k) => <div key={x.name} class={cx('wf-step-row', open === k && 'open')}>
          <button type="button" aria-expanded={open === k} onClick={() => setOpen(open === k ? -1 : k)}>
            <Icon name="chevron-right" size={13} class="twist" />
            <StepIcon tone={x.tone} />
            <span class="grow truncate">{x.name}</span>
            <span class="muted num">{x.tone === 'queued' ? '' : x.dur}</span>
          </button>
          {open === k && <pre class="wf-log">
            {x.log.map((line, n) => <span key={n} class={cx(/^(FAIL|  ✕)/.test(line) && 'bad')}><i>{n + 1}</i>{line}</span>)}
          </pre>}
        </div>)}
      </div>
    </div>
  </section>;
}
// The Actions view: the runs on the left with the open run beside them, and a rail on the right
// that lists the actions themselves: each file, when it runs, and its jobs and steps.
// A run started by hand copies the numbers of the last run of its action.
function startRun(w: ProjectWorkflow, p: Project, wf: ActionFile): Id | null {
  if (act.refused()) return null;
  const id = uid('run');
  const prev = w.runs.filter((r) => r.kind === wf.kind && !r.skippedRun && !r.running).sort((a, b) => b.ts - a.ts)[0];
  update(() => { w.runs.push({ id, kind: wf.kind, why: tx('workflow.start_run.started_by_you'), commit: (prev && prev.commit) || 'HEAD', branch: p.branch, ts: Date.now(), dur: '—', passed: 0, failed: 0, skipped: 0, failures: [], running: true, by: null }); });
  act.sampleLater(() => update(() => { const r = byId(w.runs, id)!; r.running = false; r.passed = wf.tests ? (prev ? prev.passed + prev.failed : 1240) : 0; r.skipped = prev ? prev.skipped : 0; r.dur = prev ? prev.dur : tx('workflow.sample_run.duration'); r.ts = Date.now(); act.toast(tx('workflow.workflow_run.passed', { workflow: wf.kind })); }), 3200);
  return id;
}
const slugOf = (a: ActionFile) => a.file.replace(/\.ya?ml$/, '');
function Runs({ s, p, w, route }: TabProps & { route: Route }) {
  const now = useNow(5000);
  // The chosen action and the open run are in the address, so Back from another view returns to them.
  // A choice takes the place of the last one, so Back leaves the view in one step.
  const kind = ACTIONS.find((a) => slugOf(a) === route.query.get('action'))?.kind ?? 'all'; const rid = route.query.get('run');
  const show = (k: string, r: Id | null) => { const a = ACTIONS.find((x) => x.kind === k); const q = new URLSearchParams(); if (a) q.set('action', slugOf(a)); if (r) q.set('run', r);
    swap(`/p/${p.id}/actions${q.size ? '?' + q : ''}`); };
  const setKind = (k: string) => show(k, null); const setRid = (r: Id) => show(kind, r);
  const runs = w.runs.filter((r) => kind === 'all' || r.kind === kind).sort((a, b) => b.ts - a.ts);
  const sel = runs.find((r) => r.id === rid) || runs[0];
  const busy = w.runs.some((r) => r.running);
  const start = (wf: ActionFile) => { const id = startRun(w, p, wf); if (id) show('all', id); };
  const off = busy || p.archived;
  return <div class="wf-body wf-wide ac-outer">
    <div class="wf-bar">
      <Back path={route.path} />
      <div class="seg">
        {['all', ...ACTIONS.map((x) => x.kind)].map((k) => <button type="button" key={k} aria-pressed={kind === k} onClick={() => setKind(k)}>
        {k === 'all' ? tx('workflow.runs.all') : k}
        <span class="faint num">{k === 'all' ? w.runs.length : w.runs.filter((r) => r.kind === k).length}</span>
      </button>)}
      </div>
      <span class="grow" />
      {p.tests === 'off' && <span class="muted wf-time">{tx('workflow.runs.tests_are_off')}</span>}
      <Menu class="btn" label={tx('workflow.runs.run_an_action')} align="end" width={248} disabled={off} trigger={<><Icon name="play" size={13} />{tx('workflow.runs.run_action')}<Icon name="chevron-down" size={13} /></>} items={ACTIONS.map((x) => ({ label: x.kind, hint: x.file, disabled: x.tests && p.tests === 'off', onSelect: () => start(x) }))} />
    </div>
    <div class="ac-wrap">
      <div class="wf-actions">
        <ul class="wf-runlist" aria-label={tx('workflow.runs.runs')}>
          {runs.length === 0 && <li class="muted wf-none" data-empty>{tx('workflow.runs.no_runs')}</li>}
          {runs.map((r) => { const t = toneOf(r); return <li key={r.id}>
            <button type="button" aria-current={sel && sel.id === r.id ? 'true' : undefined} onClick={() => setRid(r.id)}>
              <StepIcon tone={t} />
              <span class="what">
                <b title={r.why}>{r.why}</b>
                <small class="muted">
                  {(ago(r.ts, now) === 'now') ? tx('workflow.runs.tone_word_kind_commit_just_now', { tone_word: <span class={t === 'fail' ? 'error-text' : undefined}>{TONE_WORD[t]}</span>, kind: <span>{r.kind}</span>, commit: <span class="mono">{r.commit}</span> }) : tx('workflow.runs.tone_word_kind_commit_ago', { tone_word: <span class={t === 'fail' ? 'error-text' : undefined}>{TONE_WORD[t]}</span>, kind: <span>{r.kind}</span>, commit: <span class="mono">{r.commit}</span>, ago: ago(r.ts, now) })}
                </small>
              </span>
            </button>
          </li>; })}
        </ul>
        <RunDetail key={sel ? sel.id + (sel.running ? 'r' : '') : 'none'} s={s} p={p} r={sel} now={now} />
      </div>
      <aside class="ac-rail" aria-label={tx('workflow.runs.actions')}>
        <h3>{tx('workflow.runs.actions')}</h3>
        {ACTIONS.map((a) => <div key={a.file} class="ac-def">
          {/* The name shows the runs of this action, and a second click shows every run again. */}
          <button type="button" class="ac-def-name" aria-pressed={kind === a.kind} data-tip={a.on} data-tip-side="left" onClick={() => setKind(kind === a.kind ? 'all' : a.kind)}>{a.kind}</button>
          <a class="link mono ac-def-file" href={href(`/p/${p.id}/files?f=${encodeURIComponent(actionPath(a))}`)} aria-label={tx('workflow.runs.open_action_path', { action_path: actionPath(a) })}>{a.file}</a>
        </div>)}
      </aside>
    </div>
  </div>;
}

// ---- end-result page ---------------------------------------------------------------
const ST_WORD: Record<string, [string, string]> = { holds: ['success', tx('workflow.st_word.holds_holds')], building: ['info', tx('workflow.st_word.building_being_built')], review: ['info', tx('workflow.st_word.review_in_review')], stuck: ['warn', tx('workflow.st_word.stuck_stuck')], dropped: ['', tx('workflow.st_word.dropped_dropped')], open: ['', tx('workflow.st_word.open_not_started')] };
function Result({ s, p, w }: TabProps) {
  const now = useNow(); const res = w.result; const sts = res.statements; const lead = leadOf(s, p);
  const live = sts.filter((x) => x.state !== 'dropped'); const holds = live.filter((x) => x.state === 'holds').length;
  const finished = p.phase === 'handover' || p.phase === 'running'; const pr = res.pr; const merged = pr && (pr.merged || p.merged);
  const req = pr && pr.requestId && byId(s.requests, pr.requestId);
  const sprints = sprintsOf(s, p.id); const lastFull = lastFullRun(w); const rv = w.reviews[0];
  return <div class="wf-body">
    <div class="wf-status">
      {res.draft ? <span class="badge">{tx('workflow.result.draft')}</span> : finished ? <span class={cx('badge', merged ? 'success' : 'info')}>{merged ? tx('workflow.result.merged') : tx('workflow.result.ready')}</span> : null}
      <span>{tx('workflow.result.holds_of_count_statements_hold', { count: live.length, holds: <b class="num">{holds}</b> })}</span>
      <span class="grow" />
      <div class="progress wf-prog" title={tx('workflow.result.holds_of_live', { holds, live: live.length })}>
        {live.map((x, i) => <i key={i} class={cx(x.state === 'stuck' && 'warn', (x.state === 'building' || x.state === 'review') && 'active')} style={{ flex: 1, background: x.state === 'open' ? 'transparent' : undefined }} />)}
      </div>
    </div>
    {pr && <section class={cx('wf-pr', merged ? 'merged' : 'wait')}>
      <Icon name={merged ? 'git-merge' : 'git-pull-request'} size={18} />
      <div class="grow">
        <b>{pr.title} <span class="muted num">#{pr.number}</span></b>
        <p class="muted">
          {tx(merged ? (pr.mergedAt ? 'workflow.pull_request.merged_ago' : 'workflow.pull_request.merged_by_you') : 'workflow.pull_request.waiting', {
            branch: (children) => <span class="mono">{children}</span>,
            source: pr.source, target: pr.target, commits: pr.commits, files: pr.files,
            ...(merged && pr.mergedAt ? { age: ago(pr.mergedAt, now) } : {}),
          })}
        </p>
      </div>
      {merged ? <span class="badge success">{tx('workflow.result.merged')}</span> : req && req.status === 'open' ? <button type="button" class="btn primary" onClick={() => act.openDialog({ type: 'merge-review', requestId: req.id })}>
        {tx('workflow.result.review_and_merge')}
      </button> : <span class="badge">{req ? req.answer : tx('workflow.result.open')}</span>}
    </section>}
    {finished && <div class="wf-two">
      <section>
        <h3>{tx('workflow.result.deliverables')}</h3>
        <ul class="wf-built">
          {sprints.map((sp) => <li key={sp.id}><WorkLabel number={sp.label} title={sp.name} to={`/p/${p.id}/sprint/${sp.id}`} /></li>)}
          {sprints.length === 0 && <li><WorkLabel title={p.name} to={`/p/${p.id}/end-result`} /></li>}
        </ul>
      </section>
      <section>
        <h3>{tx('workflow.result.evidence')}</h3>
        <ul class="wf-ev">
          {lastFull && <li>
          <Icon name={lastFull.failed ? 'triangle-alert' : 'circle-check'} size={14} class={lastFull.failed ? 'warn-text' : 'success-text'} />
          <span>
            {lastFull.failed ? tx('workflow.result.full_run_failed_fmt_tests_commit', { fmt: fmt(lastFull.passed), commit: <span class="mono">{lastFull.commit}</span> }) : tx('workflow.result.full_run_passed_fmt_tests_commit', { fmt: fmt(lastFull.passed), commit: <span class="mono">{lastFull.commit}</span> })}
          </span>
          <a class="link" href={href(`/p/${p.id}/actions`)}>{tx('workflow.result.runs')}</a>
        </li>}
          {rv && <li>
          <Icon name={rv.state === 'clean' ? 'circle-check' : 'triangle-alert'} size={14} class={rv.state === 'clean' ? 'success-text' : 'warn-text'} />
          <span>{(rv.state === 'clean') ? tx('workflow.result.review_clean_after_round_rounds', { rounds: rv.rounds.length }) : tx('workflow.result.review_open_in_round_rounds', { rounds: rv.rounds.length })}</span>
          <a class="link" href={href(`/p/${p.id}/status/review`)}>{tx('workflow.result.rounds')}</a>
        </li>}
          <li><Icon name="circle-check" size={14} class="success-text" /><span>{tx('workflow.result.holds_of_live_statements_hold', { holds, live: live.length })}</span></li>
        </ul>
        <h3 style="margin-top:var(--space-4)">{tx('workflow.result.open_items')}</h3>
        {res.open.length ? <ul class="wf-open">{res.open.map((o, i) => <li key={i}>{o}</li>)}</ul> : <p class="muted">{tx('workflow.result.none')}</p>}
      </section>
    </div>}
    <div class="section-head wf-sec">
      <h2>{tx('workflow.result.end_result_page')}</h2>
      <span class="count">{sts.length}</span>
      <span class="grow" />
      <a class="btn sm ghost" href={href(routeForAgent(s, lead))}><Icon name="message-square" size={13} />{tx('workflow.result.request_change')}</a>
    </div>
    <ol class="wf-statements">
      {sts.length === 0 && <li class="open" data-empty><span class="n num" /><div class="t"><span>{tx('workflow.result.no_statements')}</span></div><span /></li>}
      {sts.map((x, i) => { const [tone, word] = ST_WORD[x.state] || ST_WORD.open!;
      return <li key={i} class={x.state}>
        <span class="n num">{i + 1}</span>
        <div class="t"><span>{x.text}</span>{x.note && <small>{x.note}</small>}</div>
        <span class={cx('badge', tone)}>{x.state === 'holds' && <Icon name="check" size={11} />}{word}</span>
      </li>; })}
    </ol>
  </div>;
}

// ---- settings --------------------------------------------------------------------
// The page has the same rows as the project's other settings: the name at the left, and its control
// in one column beside it. A setting is on this page only, under one name.
function Settings({ s, p, w }: TabProps) {
  const Row = ProjectSettingRow;
  const set = w.settings;
  const save = <K extends keyof WorkflowSettings>(k: K, v: WorkflowSettings[K]) => { if (set[k] === v) return; update(() => { set[k] = v; }); markSaved(); };
  const proj = (k: 'tests' | 'agentReview', v: boolean) => { update(() => { p[k] = v ? 'on' : 'off'; }); markSaved(); };
  const step = (k: 'maxRounds' | 'stuckPoints', d: number, lo: number, hi: number) => save(k, Math.min(hi, Math.max(lo, set[k] + d)));
  const command = (k: 'fullRun' | 'check', label: string) => <input id={'wf-' + k} class="input mono" aria-label={label} disabled={p.tests !== 'on'} value={set[k]}
    onBlur={(e) => save(k, e.currentTarget.value.trim() || set[k])} onKeyDown={(e) => e.key === 'Enter' && e.currentTarget.blur()} />;
  const stepper = (k: 'maxRounds' | 'stuckPoints', lo: number, hi: number, less: string, more: string, unit?: string) => <div class="wf-step">
    <button type="button" class="btn icon sm" aria-label={less} disabled={set[k] <= lo} onClick={() => step(k, -1, lo, hi)}><Icon name="minus" size={13} /></button>
    <b class="num">{set[k]}</b>
    <button type="button" class="btn icon sm" aria-label={more} disabled={set[k] >= hi} onClick={() => step(k, 1, lo, hi)}><Icon name="plus" size={13} /></button>
    {unit && <span class="muted">{unit}</span>}
  </div>;
  return <div class="page svc-project">
    <dl class="ps-facts">
      <div><dt>{tx('workflow.settings.workflow')}</dt><dd><a class="link" href={href('/workflows')}>{tx('workflow.settings.build_loop')}</a></dd></div>
      <div><dt>{tx('workflow.settings.saved_to')}</dt><dd class="mono">.lgtm/config</dd></div>
      <div><dt>{tx('workflow.settings.on')}</dt><dd class="mono truncate-start" title={p.branch}>{'‎' + p.branch}</dd></div>
    </dl>
    <Section title={tx('workflow.settings.tests')}>
      <div class="svc-rows">
        <Row label={tx('workflow.settings.write_tests_first')} hint={tx('workflow.settings.tests_are_written_before_the_code')}>
          <Switch on={p.tests === 'on'} onChange={(v) => proj('tests', v)} label={tx('workflow.settings.write_tests_first')} />
        </Row>
        <Row label={tx('workflow.settings.full_run_command')} id="wf-fullRun" hint={tx('workflow.settings.runs_the_whole_suite_on_a')}>{command('fullRun', 'Full-run command')}</Row>
        <Row label={tx('workflow.settings.check_command')} id="wf-check" hint={tx('workflow.settings.runs_the_tests_of_one_task')}>{command('check', 'Check command')}</Row>
        <Row label={tx('workflow.settings.nightly_full_run')} hint={tx('workflow.settings.runs_when_the_code_changed_that')}>
          <Switch on={set.nightly} onChange={(v) => save('nightly', v)} label={tx('workflow.settings.nightly_full_run')} />
        </Row>
      </div>
    </Section>
    <Section title={tx('workflow.settings.review')}>
      <div class="svc-rows">
        <Row label={tx('workflow.settings.agent_review')} hint={tx('workflow.settings.reviewers_score_each_plan_and_each')}>
          <Switch on={p.agentReview === 'on'} onChange={(v) => proj('agentReview', v)} label={tx('workflow.settings.agent_review')} />
        </Row>
        <Row label={tx('workflow.settings.most_review_rounds')} hint={tx('workflow.settings.at_the_last_round_you_cut')}>
          {stepper('maxRounds', 1, 6, 'One round fewer', 'One round more')}
        </Row>
        <Row label={tx('workflow.settings.stuck_at')} hint={tx('workflow.settings.a_statement_is_stuck_when_it')}>
          {stepper('stuckPoints', 9, 27, 'Fewer points', 'More points', 'points')}
        </Row>
      </div>
    </Section>
    <Section title={tx('workflow.settings.merging')}>
      <div class="svc-rows">
        <Row label={tx('workflow.settings.fix_sprints_merge_on_their_own')} hint={tx('workflow.settings.only_a_fix_that_users_would')}>
          <Switch on={set.autoMergeFix} onChange={(v) => save('autoMergeFix', v)} label={tx('workflow.settings.fix_sprints_merge_on_their_own')} />
        </Row>
        <Row label={tx('workflow.settings.remove_agent_credits')} hint={tx('workflow.settings.a_merge_strips_the_co_author')}>
          <Switch on={p.removeCredits ?? s.settings.removeCredits} label={tx('workflow.settings.remove_agent_credits')} onChange={(v) => { update(() => { p.removeCredits = v; }); markSaved(); }} />
        </Row>
      </div>
    </Section>
  </div>;
}

// ---- the tab ---------------------------------------------------------------------
// The workflow's settings, as a page of the project's Settings.
// On a server, the page reads and writes the project's settings there.
export function WorkflowSettings({ s, project }: { s: State; project: Project }) {
  if (s.server.agentMode) return <>
    <ServerWorkflowSettings s={s} project={project} />
    {actions.actionsOffered() && <ServerTestSettings project={project} />}
  </>;
  return <Settings s={s} p={project} w={ensure(s, project)} />;
}
// Actions is a view of its own in the row of views: it is where a run is started and read.
export const actionsFailed = (s: State, project: Project) => { const last = lastFullRun(ensure(s, project)); return !!last && last.failed > 0 && !last.expected && !last.running; };
export function ActionsTab({ s, project, route }: { s: State; project: Project; route: Route }) {
  if (s.server.agentMode && actions.actionsOffered()) return <ServerActionsTab s={s} route={route} place={{ projectId: project.id }} project={project} />;
  return <div class="wf" data-main><Runs key={project.id} s={s} p={project} w={ensure(s, project)} route={route} /></div>;
}
/** True when the newest finished full run on a server project's branch failed, while the project is shown. */
export function useFailedFullRun(project: Project, on: boolean): boolean {
  const { runs } = actions.useActionRuns(on ? captureSession() : null, on ? { projectId: project.id } : null);
  return on && actions.fullRunFailed(runs, project.branch);
}

// ---- the Actions view on a server --------------------------------------------------------------
const runTone = (state: actions.RunState) => actions.tone(state);
/** The action files of a project, read when a page that shows them opens. */
function useActionFiles(place: actions.Place, revision = 0): { files: actions.ActionFile[] | null; error: string } {
  const scope = captureSession();
  const key = checkouts.placeKey(place);
  const [got, setGot] = useState<{ files: actions.ActionFile[] | null; error: string }>({ files: null, error: '' });
  useEffect(() => {
    if (!scope) return undefined;
    let current = true;
    actions.listActions(scope, place).then((files) => { if (current) setGot({ files, error: '' }); },
      (e: unknown) => { if (current) setGot((g) => ({ files: g.files, error: reason(e) })); });
    return () => { current = false; };
  }, [scope, key, revision]);
  return got;
}
type ServerActionsProps = {
  s: State; route: Route; place: actions.Place; project?: Project; folderId?: string;
};

export function ServerActionsTab(props: ServerActionsProps) {
  return <ServerRuns key={checkouts.placeKey(props.place)} {...props} />;
}

// The workflows on the left, grouped by approval, and on the right either every run or the chosen workflow: its file in
// colour, Approve and Run, and its runs. The chosen workflow, its view and the open run are in the address.
function ServerRuns({ s, place, project, folderId, route }: ServerActionsProps) {
  const base = 'repositoryId' in place ? `/r/${place.repositoryId}` : `/p/${place.projectId}`;
  const openFile = (path: string) => folderId
    ? checkouts.filePath(base, 'f:' + folderId, path)
    : `${base}/files?f=${encodeURIComponent(path)}`;
  const scope = captureSession();
  const now = useNow(5000);
  const { runs, ready } = actions.useActionRuns(scope, place);
  const [revision, refresh] = useState(0);
  const { files, error } = useActionFiles(place, revision);
  const [starting, setStarting] = useState(false);
  const [approving, setApproving] = useState(false);
  const [withdrawing, setWithdrawing] = useState<actions.ActionFile>();
  const [dispatch, setDispatch] = useState<actions.ActionFile>();
  // The file as the owner last read it on the File view, so an approval is of the text that was shown.
  const [reviewed, setReviewed] = useState<actions.ActionFile>();
  const rid = route.query.get('run');
  const view = route.query.get('view');
  const testsView = !!project && view === 'tests' && testsOffered();
  const show = (q: Record<string, string | null | undefined>) => { const n = new URLSearchParams(); for (const [k, v] of Object.entries(q)) if (v) n.set(k, v); swap(`${base}/actions${n.size ? '?' + n : ''}`); };
  // Every action file, and the file of a run whose file is no longer listed.
  const paths = [...new Set([...(files ?? []).map((f) => f.path), ...runs.map((r) => r.path)])];
  const fileOf = (path: string) => files?.find((f) => f.path === path);
  const name = (path: string) => { const f = fileOf(path); return f ? actions.nameOf(f) : runs.find((r) => r.path === path)?.name || actions.slugOf(path); };
  const runsOf = (path: string) => runs.filter((r) => r.path === path);
  const waiting = (files ?? []).filter((f) => !f.approved);
  const approved = (files ?? []).filter((f) => f.approved);
  const removed = paths.filter((path) => !fileOf(path));
  // Right after an import nothing has run, so the page opens on the first workflow that waits for approval.
  const first = !rid && !view && files && ready && runs.length === 0 ? waiting[0] : undefined;
  const chosen = route.query.get('action') ?? (first ? actions.slugOf(first.path) : null);
  const path = chosen ? paths.find((p) => actions.slugOf(p) === chosen) : undefined;
  const file = path ? fileOf(path) : undefined;
  const shown = path ? runsOf(path) : runs;
  const sel = shown.find((r) => r.id === rid) ?? shown[0];
  const original = sel?.retryOfRunId ? runs.find((r) => r.id === sel.retryOfRunId) : undefined;
  const retryLink = original && {
    to: href(base + '/actions?' + new URLSearchParams(chosen ? { action: chosen, run: original.id } : { run: original.id })),
    name: original.name || name(original.path),
  };
  const canRun = (f: actions.ActionFile) => f.approved && !!f.workflowSha256 && f.unsupported.length === 0;
  const runnable = (files ?? []).filter(canRun);
  const tab = path && (route.query.get('tab') ?? (rid ? 'runs' : file && !file.approved ? 'file' : runsOf(path).length ? 'runs' : 'file'));
  const start = async (f: actions.ActionFile, values?: DispatchValues) => {
    if (!scope || starting) return;
    setStarting(true);
    try {
      const run = await actions.runAction(scope, place, f, values);
      if (scope.isCurrent()) {
        setDispatch(undefined);
        if (run) show(chosen ? { action: chosen, run: run.id } : { run: run.id });
      }
    } catch (e) {
      if (scope.isCurrent()) act.toast(reason(e), 'error');
    } finally {
      setStarting(false);
    }
  };
  const run = (f: actions.ActionFile) => { if (f.dispatchInputs.length) setDispatch(f); else void start(f); };
  const approve = async (targets: actions.ActionFile[], on: boolean) => {
    if (!scope || approving || !targets.length) return;
    setApproving(true);
    try {
      for (const f of targets) await actions.setActionApproval(scope, place, f, on);
      if (scope.isCurrent() && targets.length > 1) act.toast(tx('action_runs.approval.approved_many', { count: targets.length }));
    } catch (e) {
      if (scope.isCurrent()) act.toast(reason(e), 'error');
    } finally {
      setApproving(false);
      setWithdrawing(undefined);
      if (scope.isCurrent()) refresh((n) => n + 1);
    }
  };
  const item = (p: string) => {
    const f = fileOf(p); const last = runsOf(p)[0];
    return <li key={p}>
      <button type="button" aria-current={path === p ? 'true' : undefined} onClick={() => show({ action: actions.slugOf(p) })}>
        {f && !f.approved ? <span class="dot waiting" aria-hidden="true" /> : last ? <StepIcon tone={runTone(last.state)} /> : <span class="ac-mark" aria-hidden="true" />}
        <span class="what">
          <b>{name(p)}</b>
          <small class="mono muted">{p.split('/').pop()}</small>
        </span>
      </button>
    </li>;
  };
  const group = (label: string, list: string[]) => list.length > 0 && <>
    <h4 class={cx('ac-group', label === tx('action_runs.group.waiting') && 'warn-text')}><span>{label}</span><span class="num">{list.length}</span></h4>
    <ul aria-label={label}>{list.map(item)}</ul>
  </>;
  const runsSplit = <div class="wf-actions">
    <ul class="wf-runlist" aria-label={tx('workflow.runs.runs')} aria-busy={!ready}>
      {ready && shown.length === 0 && <li class="muted wf-none" data-empty>{tx('workflow.runs.no_runs')}</li>}
      {shown.map((r) => { const t = runTone(r.state); const at = actions.createdMs(r);
        const values = { tone_word: <span class={t === 'fail' ? 'error-text' : undefined}>{actions.stateWord(r.state, r.tests)}</span>, kind: <span class="mono">{r.branch}</span>, commit: <span class="mono">{actions.shortCommit(r.commit)}</span> };
        return <li key={r.id}>
          <button type="button" aria-current={sel?.id === r.id ? 'true' : undefined} onClick={() => show({ action: chosen, run: r.id })}>
            <StepIcon tone={t} />
            <span class="what">
              <b title={r.path}>{r.name || name(r.path)}</b>
              <small class="muted">
                {ago(at, now) === 'now' ? tx('workflow.runs.tone_word_kind_commit_just_now', values) : tx('workflow.runs.tone_word_kind_commit_ago', { ...values, ago: ago(at, now) })}
                {r.retryOfRunId && <> · {tx('action_runs.retry')}</>}
              </small>
            </span>
          </button>
        </li>; })}
    </ul>
    {/* The open job and step are chosen again when the run gets its jobs and when it ends. */}
    <ServerRunDetail key={sel ? `${sel.id}:${sel.jobs.length}:${actions.open(sel.state)}` : 'none'} r={sel} now={now}
      openFile={openFile} file={sel && fileOf(sel.path)} retryLink={retryLink} />
  </div>;
  const total = files?.length ?? 0;
  const list = <aside class="ac-list" aria-label={tx('action_runs.workflows')}>
    <div class="ac-list-head">
      <Back path={route.path} />
      <h3>{tx('action_runs.workflows')}</h3>
      <span class="grow" />
      {waiting.length > 0 && <button type="button" class="btn sm" disabled={approving || project?.archived} aria-busy={approving}
        onClick={() => void approve(waiting.filter((f) => f.workflowSha256), true)}>
        <Icon name="check" size={13} />{tx('action_runs.approval.approve_all')}
      </button>}
    </div>
    {total > 0 && <div class="ac-progress">
      <div class="progress" aria-hidden="true"><i style={{ width: `${(approved.length / total) * 100}%` }} /></div>
      <span class="muted num">{tx('action_runs.approval.approved_count', { approved: approved.length, total })}</span>
    </div>}
    <ul class="ac-top">
      <li><button type="button" aria-current={!path && !testsView ? 'true' : undefined} onClick={() => show({ view: 'runs' })}>
        <Icon name="history" size={14} /><span class="what"><b>{tx('action_runs.all_runs')}</b></span><span class="muted num">{runs.length}</span>
      </button></li>
      {project && testsOffered() && <li><button type="button" aria-current={testsView ? 'true' : undefined} onClick={() => show({ view: 'tests' })}>
        <Icon name="test-tube-diagonal" size={14} /><span class="what"><b>{tx('action_runs.test_runs')}</b></span>
      </button></li>}
    </ul>
    {error && <p class="error-text ac-note" role="alert">{error}</p>}
    {files?.length === 0 && <p class="muted ac-note" data-empty>{tx('action_runs.no_action_files')}</p>}
    {group(tx('action_runs.group.waiting'), waiting.map((f) => f.path))}
    {group(tx('action_runs.group.approved'), approved.map((f) => f.path))}
    {group(tx('action_runs.group.removed'), removed)}
  </aside>;
  const heading = path ? name(path) : tx('action_runs.all_runs');
  const pane = testsView ? <section class="ac-pane ac-tests" aria-label={tx('action_runs.test_runs')}>
    <ServerActions s={s} project={project} route={route} />
  </section> : <section class="ac-pane" aria-label={heading}>
    <header class="ac-head">
      <h2 class="truncate" title={heading}>{heading}</h2>
      <span class="grow" />
      {!path && <Menu class="btn" label={tx('workflow.runs.run_an_action')} align="end" width={248} disabled={project?.archived || starting || !runnable.length}
        trigger={<><Icon name="play" size={13} />{tx('workflow.runs.run_action')}<Icon name="chevron-down" size={13} /></>}
        items={runnable.map((f) => ({ label: actions.nameOf(f), hint: f.path.split('/').pop(), onSelect: () => run(f) }))} />}
      {file && <button type="button" class="btn" disabled={!canRun(file) || starting || project?.archived} aria-busy={starting}
        data-tip={file.approved ? null : tx('action_runs.approval.runs_after')} onClick={() => run(file)}>
        <Icon name="play" size={13} />{tx('action_runs.run')}
      </button>}
      {file?.approved && <button type="button" class="btn" disabled={approving} onClick={() => setWithdrawing(file)}>{tx('action_runs.approval.withdraw')}</button>}
      {file && !file.approved && file.workflowSha256 && <button type="button" class="btn primary" disabled={approving || project?.archived} aria-busy={approving}
        onClick={() => void approve([reviewed?.path === file.path ? reviewed : file], true)}>
        <Icon name="check" size={13} />{tx('action_runs.approval.approve')}
      </button>}
    </header>
    {path && <div class="ac-meta muted">
      <a class="link mono" href={href(openFile(path))} aria-label={tx('workflow.runs.open_action_path', { action_path: path })}>{path.split('/').pop()}</a>
      {file && <span>{tx('action_runs.jobs', { count: file.jobs.length })}</span>}
    </div>}
    {file && (!file.approved || file.unsupported.length > 0) && <div class="ac-notes">
      {!file.approved && <p class="muted">{tx('action_runs.approval.hint')}</p>}
      {file.unsupported.length > 0 && <p class="warn-text">{tx('action_runs.not_run_here', { keys: file.unsupported.join(', ') })}</p>}
    </div>}
    {path && <div class="tabrow ac-tabs" role="tablist" aria-label={tx('action_runs.views', { name: name(path) })}>
      <button type="button" role="tab" class="tab" aria-selected={tab === 'file'} disabled={!file} onClick={() => show({ action: chosen, tab: 'file' })}>
        <span>{tx('action_runs.tab.file')}</span>
      </button>
      <button type="button" role="tab" class="tab" aria-selected={tab === 'runs'} onClick={() => show({ action: chosen, tab: 'runs' })}>
        <span>{tx('action_runs.tab.runs')}</span><span class="count muted num">{runsOf(path).length}</span>
      </button>
    </div>}
    {path && tab === 'file' && file ? <WorkflowFile key={path + ':' + revision} place={place} path={path} onRead={setReviewed} /> : runsSplit}
  </section>;
  return <div class="ac-c" data-main>
    {list}
    {pane}
    {dispatch && <DispatchDialog file={dispatch} pending={starting}
      close={() => { if (!starting) setDispatch(undefined); }}
      start={(values) => void start(dispatch, values)} />}
    {withdrawing && <Dialog title={tx('action_runs.approval.withdraw')} size="narrow" onClose={() => { if (!approving) setWithdrawing(undefined); }} foot={<>
      <button type="button" class="btn" disabled={approving} onClick={() => setWithdrawing(undefined)}>{tx('action_runs.dispatch.cancel')}</button>
      <button type="button" class="btn danger" disabled={approving} aria-busy={approving} onClick={() => void approve([withdrawing], false)}>{tx('action_runs.approval.withdraw')}</button>
    </>}>
      <p>{tx('action_runs.approval.withdraw_hint')}</p>
    </Dialog>}
  </div>;
}
/** The full text of one workflow, read for review, in the read-only editor with its colours. */
function WorkflowFile({ place, path, onRead }: { place: actions.Place; path: string; onRead: (file: actions.ActionFile) => void }) {
  const scope = captureSession();
  const [got, setGot] = useState<{ text?: string; error: string }>({ error: '' });
  useEffect(() => {
    if (!scope) return undefined;
    let current = true;
    actions.reviewAction(scope, place, path).then(({ file, text }) => { if (current) { setGot({ text, error: '' }); onRead(file); } },
      (e: unknown) => { if (current) setGot({ error: reason(e) }); });
    return () => { current = false; };
  }, [scope, path]);
  if (got.error) return <p class="error-text ac-note" role="alert">{got.error}</p>;
  if (got.text === undefined) return <p class="muted ac-note" aria-busy="true">{tx('action_runs.file_loading')}</p>;
  return <div class="ac-code"><CodeEditor doc={got.text} path={path} readOnly scrollLabel={path} /></div>;
}
function DispatchDialog({ file, pending, close, start }: {
  file: actions.ActionFile; pending: boolean; close: () => void; start: (values: DispatchValues) => void;
}) {
  return <Dialog title={tx('action_runs.dispatch.title', { name: actions.nameOf(file) })} size="narrow" onClose={close}
    onSubmit={(e) => { if (!pending) start(dispatchValues(file.dispatchInputs, new FormData(e.currentTarget as HTMLFormElement))); }} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{tx('action_runs.dispatch.cancel')}</button>
      <button type="submit" class="btn primary" disabled={pending} aria-busy={pending}>{tx('workflow.runs.run_action')}</button>
    </>}>
    {file.dispatchInputs.map((field, index) => {
      const id = `dispatch-input-${index}`;
      const descriptionId = field.description.trim() ? id + '-description' : undefined;
      const initial = dispatchDefault(field);
      const attributes = { id, name: field.name, required: field.required, disabled: pending, class: 'input', 'aria-describedby': descriptionId };
      return <div class="field" key={field.name}>
        <label for={id}>{field.name}{field.required && <span aria-hidden="true"> *</span>}</label>
        {field.type === 'boolean' || field.type === 'choice' ? <select {...attributes}>
          <option value=""></option>
          {field.type === 'boolean' ? <>
            <option value="true" selected={initial === 'true'}>{tx('action_runs.dispatch.true')}</option>
            <option value="false" selected={initial === 'false'}>{tx('action_runs.dispatch.false')}</option>
          </> : field.options.map((option) => <option key={option} value={option} selected={initial === option}>{option}</option>)}
        </select> : field.type === 'number'
          ? <input {...attributes} defaultValue={initial} type="number" step="any" />
          : <input {...attributes} defaultValue={initial} type="text" />}
        {descriptionId && <p class="hint ac-input-description" id={descriptionId}>{field.description}</p>}
      </div>;
    })}
  </Dialog>;
}
/** The triggers of an action file, and its jobs with their steps. */
/** One run: its outcome, counts, commit, branch and times, its jobs with their steps and logs, and its failed tests. */
function ServerRunDetail({ r, now, file, openFile, retryLink }: {
  r: actions.ActionRun | undefined; now: number; file: actions.ActionFile | undefined; openFile: (path: string) => string;
  retryLink?: { to: string; name: string };
}) {
  const [stopping, setStopping] = useState(false);
  const stop = async (runId: string) => {
    const scope = captureSession();
    if (!scope || stopping) return;
    setStopping(true);
    try {
      await actions.cancelActionRun(scope, runId);
    } catch (e) {
      setStopping(false);
      if (scope.isCurrent()) act.toast(reason(e), 'error');
    }
  };
  const jobs = r?.jobs ?? [];
  const pick = (items: readonly { state: actions.RunState }[], state?: actions.RunState) => {
    if (state === actions.RunState.CANCELLED) {
      const interrupted = items.findIndex((item) => item.state === actions.RunState.CANCELLED);
      if (interrupted >= 0) return interrupted;
    }
    return items.findIndex((item) => { const tone = runTone(item.state); return tone === 'fail' || tone === 'run'; });
  };
  const [ji, setJi] = useState(() => Math.max(0, pick(jobs, r?.state)));
  const job = jobs[ji] ?? jobs[0];
  const [open, setOpen] = useState(() => pick(job?.steps ?? [], job?.state));
  const t = r ? runTone(r.state) : 'queued';
  const stateInTitle = t === 'fail' || t === 'cancel';
  const state = r && <span class={cx('wf-res', t)}>{actions.stateWord(r.state, r.tests)}</span>;
  const took = r ? actions.elapsed(r.startedAt, r.endedAt, now) : undefined;
  const at = r ? actions.createdMs(r) : 0;
  const counts = r?.tests;
  return <section class="wf-rundetail" aria-label={tx('workflow.run_detail.run')}>
    <header class="wf-runhead">
      {r ? <>
        <StepIcon tone={t} size={16} />
        <b class="truncate">{r.name || actions.slugOf(r.path)}</b>
        {stateInTitle && state}
        <span class="truncate muted">{r.role === actions.ActionRole.CHECK ? tx('action_runs.role.check') : r.role === actions.ActionRole.FULL_RUN ? tx('action_runs.role.full_run') : ''}</span>
        <span class="grow" />
        <span class="tag commit" title={r.commit}>{actions.shortCommit(r.commit)}</span>
      </> : <span class="muted">{tx('workflow.run_detail.no_run_selected')}</span>}
    </header>
    {r && <div class="wf-runmeta">
      {!stateInTitle && state}
      {retryLink ? <a class="link" href={retryLink.to}>{tx('action_runs.retry_of', { name: retryLink.name })}</a>
        : r.retryOfRunId && <span class="muted">{tx('action_runs.retry')}</span>}
      {counts && <>
        <span class="num">{tx('workflow.run_detail.fmt_passed', { fmt: fmt(counts.passed) })}</span>
        {counts.failed > 0 && <span class="num error-text">{tx('workflow.run_detail.fmt_failed', { fmt: fmt(counts.failed) })}</span>}
        {counts.skipped > 0 && <span class="num muted">{tx('workflow.run_detail.fmt_skipped', { fmt: fmt(counts.skipped) })}</span>}
      </>}
      <span class="muted"><span class="mono">{r.branch}</span></span>
      <span class="muted num">
        {took !== undefined && !actions.open(r.state) ? actions.span(took) + ' ·' : r.state === actions.RunState.RUNNING ? tx('workflow.run_detail.started') : ''}
        {' '}
        {ago(at, now) === 'now' ? tx('workflow.run_detail.just_now') : tx('workflow.run_detail.ago', { ago: ago(at, now) })}
      </span>
      <a class="link mono" href={href(openFile(r.path))}>{r.path}</a>
      {(r.state === actions.RunState.QUEUED || r.state === actions.RunState.RUNNING) &&
        <button type="button" class="btn sm" disabled={stopping} aria-busy={stopping} onClick={() => void stop(r.id)}>
          <Icon name="square" size={12} />{tx(stopping ? 'action_runs.stopping' : 'action_runs.stop')}
        </button>}
      {r.reason && <span class={cx(t === 'fail' ? 'error-text' : 'muted')}>{r.reason}</span>}
    </div>}
    <div class="wf-jobs">
      <nav class="wf-joblist" aria-label={tx('workflow.run_detail.jobs')}>
        <h3>{tx('workflow.run_detail.jobs')}</h3>
        {jobs.length === 0 && <p class="muted wf-none" data-empty>{tx('workflow.run_detail.no_jobs')}</p>}
        {jobs.map((j, k) => <button type="button" key={j.id || k} aria-current={k === ji ? 'true' : undefined} onClick={() => { setJi(k); setOpen(pick(j.steps, j.state)); }}>
          <StepIcon tone={runTone(j.state)} />
          <span class="truncate">{j.name || j.id}</span>
          {j.state === actions.RunState.CANCELLED && <small class="wf-res cancel">{actions.stateWord(j.state, undefined)}</small>}
        </button>)}
      </nav>
      <div class="wf-steps">
        <h3>{job ? job.name || job.id : tx('workflow.run_detail.steps')}</h3>
        {(!job || job.steps.length === 0) && <p class="muted wf-none" data-empty>{tx('workflow.run_detail.no_steps')}</p>}
        {r && job && job.steps.map((x, k) => { const step = actions.elapsed(x.startedAt, x.endedAt, now);
          return <div key={k} class={cx('wf-step-row', open === k && 'open')}>
            <button type="button" aria-expanded={open === k} onClick={() => setOpen(open === k ? -1 : k)}>
              <Icon name="chevron-right" size={13} class="twist" />
              <StepIcon tone={runTone(x.state)} />
              <span class="grow truncate">{x.name}</span>
              <span class="muted num">{step === undefined ? '' : actions.span(step)}</span>
            </button>
            {open === k && <StepLog runId={r.id} job={jobs.indexOf(job)} step={k} growing={actions.open(x.state)} />}
          </div>; })}
      </div>
    </div>
    {counts && counts.failures.length > 0 && <div class="wf-steps" aria-label={tx('action_runs.failed_tests')}>
      <h3>{tx('action_runs.failed_tests')}</h3>
      <pre class="wf-log">
        {counts.failures.flatMap((f, n) => [
          <span key={n + 'f'} class="bad"><i>{n + 1}</i>{f.file ? `${f.file} · ${f.name}` : f.name}</span>,
          ...(f.message ? [<span key={n + 'm'}><i />{f.message}</span>] : []),
        ])}
      </pre>
    </div>}
    {file && file.unsupported.length > 0 && <p class="warn-text" style="padding:0 var(--space-4) var(--space-3)">{tx('action_runs.not_run_here', { keys: file.unsupported.join(', ') })}</p>}
  </section>;
}
// The log of a step stays on its machine. The page reads it in parts, and again every two seconds while the step runs.
const LOG_SHOWN = 1 << 20;
function StepLog({ runId, job, step, growing }: { runId: string; job: number; step: number; growing: boolean }) {
  const [log, setLog] = useState<{ text: string; gone: boolean; error: string; read: boolean }>({ text: '', gone: false, error: '', read: false });
  useEffect(() => {
    const scope = captureSession();
    if (!scope) return undefined;
    let current = true; let offset = 0n; let timer: ReturnType<typeof setTimeout> | undefined;
    const decoder = new TextDecoder();
    const strip = stripActionLogEscapes();
    setLog({ text: '', gone: false, error: '', read: false });
    const read = async (): Promise<void> => {
      try {
        const part = await actions.readActionLog(scope, runId, job, step, offset);
        if (!current) return;
        offset += BigInt(part.data.length);
        const more = strip(decoder.decode(part.data, { stream: growing || offset < part.size }));
        setLog((l) => { const text = l.text + more; return { text: text.length > LOG_SHOWN ? text.slice(text.length - LOG_SHOWN) : text, gone: part.gone, error: '', read: true }; });
        if (part.gone) return;
        if (part.data.length > 0 && offset < part.size) { void read(); return; }
        if (growing) timer = setTimeout(() => void read(), 2000);
      } catch (e) {
        if (current) setLog((l) => ({ ...l, error: reason(e), read: true }));
      }
    };
    void read();
    return () => { current = false; if (timer) clearTimeout(timer); };
  }, [runId, job, step, growing]);
  if (log.error) return <p class="error-text wf-none" role="alert">{log.error}</p>;
  if (log.gone) return <p class="muted wf-none">{tx('action_runs.log_gone')}</p>;
  const lines = log.text ? log.text.replace(/\n$/, '').split('\n') : [];
  return <pre class="wf-log" aria-busy={!log.read} aria-label={tx('action_runs.log')}>
    {lines.length === 0 && log.read ? <span class="muted"><i />{tx('action_runs.no_output')}</span>
      : lines.map((line, n) => <span key={n} class={cx(/^(FAIL|\s*✕|Error|##\[error\])/.test(line) && 'bad')}><i>{n + 1}</i>{line}</span>)}
  </pre>;
}

// ---- the tests of a project's Workflow settings on a server ----------------------------------------
// A project names its check and its full run among the action files. A run of one of them carries that role.
function ServerTestSettings({ project: p }: { project: Project }) {
  const Row = ProjectSettingRow;
  const { files, error } = useActionFiles({ projectId: p.id });
  const record = projectSettings(p.id);
  const [busy, setBusy] = useState(false);
  const save = async (edit: (n: ProjectSettings) => void) => {
    if (busy) return;
    setBusy(true);
    const scope = captureSession();
    try {
      await setProjectSettings(p.id, edit);
      if (scope?.isCurrent()) markSaved();
    } catch (e) {
      if (scope?.isCurrent()) act.toast(settingsFailure(e), 'error');
    } finally {
      setBusy(false);
    }
  };
  const choose = (value: string | undefined, id: string, label: string, set: (n: ProjectSettings, v: string | undefined) => void) => {
    const paths = [...new Set([...(files ?? []).map((f) => f.path), ...(value ? [value] : [])])];
    return <select id={id} class="select mono" aria-label={label} disabled={busy || files === null} value={value ?? ''}
      onChange={(e) => { const v = e.currentTarget.value || undefined; if (v !== value) void save((n) => set(n, v)); }}>
      <option value="">{tx('action_runs.settings.none')}</option>
      {paths.map((path) => { const f = files?.find((x) => x.path === path); return <option key={path} value={path}>{f ? `${actions.nameOf(f)} · ${path.split('/').pop()}` : path}</option>; })}
    </select>;
  };
  return <div class="page svc-project" style="padding-top:0" aria-busy={busy}>
    <Section title={tx('workflow.settings.tests')}>
      <div class="svc-rows">
        <Row label={tx('action_runs.role.full_run')} id="wf-full-run-action" hint={tx('workflow.settings.runs_the_whole_suite_on_a')}>
          {choose(record.fullRunAction, 'wf-full-run-action', tx('action_runs.role.full_run'), (n, v) => { n.fullRunAction = v; })}
        </Row>
        <Row label={tx('action_runs.role.check')} id="wf-check-action" hint={tx('workflow.settings.runs_the_tests_of_one_task')}>
          {choose(record.checkAction, 'wf-check-action', tx('action_runs.role.check'), (n, v) => { n.checkAction = v; })}
        </Row>
        <Row label={tx('workflow.settings.nightly_full_run')} hint={tx('workflow.settings.runs_when_the_code_changed_that')}>
          <Switch on={record.nightlyFullRun} disabled={busy} onChange={(v) => void save((n) => { n.nightlyFullRun = v; })} label={tx('workflow.settings.nightly_full_run')} />
        </Row>
      </div>
      {error && <p class="error-text" role="alert">{error}</p>}
    </Section>
  </div>;
}

// ---- the current checks on Status, on a server ----------------------------------------------------
/** The newest run of the project's check and of its full run on the project's branch. */
function ServerChecks({ p }: { p: Project }) {
  const now = useNow();
  const { runs, ready } = actions.useActionRuns(captureSession(), { projectId: p.id });
  const line = (role: actions.ActionRole, label: string) => {
    const run = actions.newestOf(runs, role, p.branch);
    const t = run ? runTone(run.state) : 'queued';
    const to = run ? `/p/${p.id}/actions?action=${encodeURIComponent(actions.slugOf(run.path))}&run=${encodeURIComponent(run.id)}` : `/p/${p.id}/actions`;
    const counts = run?.tests;
    const parts = run ? [
      actions.stateWord(run.state, run.tests),
      ...(counts ? [counts.failed ? tx('workflow.run_detail.fmt_failed', { fmt: fmt(counts.failed) }) : tx('workflow.run_detail.fmt_passed', { fmt: fmt(counts.passed) })] : []),
      actions.shortCommit(run.commit),
      ago(actions.createdMs(run), now) === 'now' ? tx('workflow.run_detail.just_now') : tx('workflow.run_detail.ago', { ago: ago(actions.createdMs(run), now) }),
    ] : [ready ? tx('workflow.checks.no_run') : ''];
    return <li key={role}>
      <a class={cx('wf-item', t === 'fail' && 'error')} href={href(to)}>
        <Icon name="test-tube-diagonal" size={15} />
        <span class="lbl">{label}</span>
        <span class="sub truncate">{parts.join(' · ')}</span>
        <Icon name="chevron-right" size={14} class="go" />
      </a>
    </li>;
  };
  return <section class="wf-agents" aria-label={tx('workflow.checks.checks')} aria-busy={!ready}>
    <div class="wf-group">
      <div class="wf-group-head"><h3>{tx('workflow.checks.checks')}</h3></div>
      <ul class="wf-made">
        {line(actions.ActionRole.CHECK, tx('action_runs.role.check'))}
        {line(actions.ActionRole.FULL_RUN, tx('action_runs.role.full_run'))}
      </ul>
    </div>
  </section>;
}
// The tabs of the Status view. The message board is the third one in the mock: Status is where the
// agents are, and the board is where they talk. Its address is its own.
export function StatusNav({ s, project, current }: { s: State; project: Project; current: string }) {
  const w = ensure(s, project); const stuck = w.stuck && byId(s.requests, w.stuck.requestId)?.status === 'open';
  const views = [
    { id: 'overview', label: tx('workflow.workflow_navigation.overview'), to: `/p/${project.id}/status` },
    { id: 'review', label: tx('workflow.workflow_navigation.reviews'), to: `/p/${project.id}/status/review`, mark: !!stuck },
    ...(live.on ? [] : [{ id: 'messages', label: tx('workflow.workflow_navigation.message_board'), to: `/p/${project.id}/message-board` }]),
    // A project in Define has the end result as its first view, so it is not a tab here.
    ...(live.on || project.stage === 'Define' ? [] : [{ id: 'result', label: tx('workflow.workflow_navigation.end_result'), to: `/p/${project.id}/end-result` }]),
  ];
  const here = current === 'messages' ? 'message-board' : current === 'result' ? 'end-result' : 'status';
  return <nav class="wf-nav" aria-label={tx('workflow.status_nav.status_views')}>
    <Back path={`/p/${project.id}/${here}`} class="wf-back" />
    {views.map((v) => <a key={v.id} class="wf-tab" aria-current={current === v.id ? 'page' : undefined} href={href(v.to)}>
      {v.label}
      {'mark' in v && v.mark && <span class="warn-text">{tx('workflow.status_nav.stuck')}</span>}
    </a>)}
  </nav>;
}
// ---- the Status view of a project on a server ----------------------------------------------
// The server sends the project's phase, its sprints with the gates of their next moves, and its
// agents. The Reviews of the Status view come with sprint C. The End result is a view of Status
// once the project left 1 Define.
const GATE_WORD: Record<string, string> = {
  end_result_agreed: tx('board.status.gate.end_result_agreed'), tasks_done: tx('board.status.gate.tasks_done'),
  review_closed: tx('board.status.gate.review_closed'), fix_users_cannot_see: tx('board.status.gate.fix_users_cannot_see'),
};
const gateWord = (gate: string) => GATE_WORD[gate] ?? gate;
const timeOf = (t: Timestamp | undefined) => (t ? timestampMs(t) : undefined);

export function isFinishedPhase(phaseId?: string): boolean {
  return phaseId === 'handover' || phaseId === 'running';
}

/** The views of Status on a server. Finished is available from Hand over onward. */
export function ServerStatusNav({ project, current }: { project: Project; current: 'overview' | 'review' | 'result' | 'finished' }) {
  // The Reviews say in a word when a stuck statement or a round waits for the owner.
  const waiting = work.reviewsWaiting(project.id);
  const mark = waiting.some((x) => work.stuckWaiting(x).length > 0) ? tx('board.reviews.nav.stuck')
    : waiting.length ? tx('board.reviews.nav.waits') : '';
  const views = [
    { id: 'overview', label: tx('board.status.nav.overview'), to: `/p/${project.id}/status` },
    ...(work.workOffered() ? [{ id: 'review', label: tx('board.reviews.nav.reviews'), to: `/p/${project.id}/status/review`, mark }] : []),
    { id: 'result', label: tx('board.status.nav.end_result'), to: `/p/${project.id}/end-result` },
    ...(isFinishedPhase(work.projectStage(project.id)?.phaseId)
      ? [{ id: 'finished', label: tx('workflow.finished.title'), to: `/p/${project.id}/status/result` }] : []),
    { id: 'messages', label: tx('board.status.nav.message_board'), to: `/p/${project.id}/message-board` },
  ];
  return <nav class="wf-nav" aria-label={tx('workflow.status_nav.status_views')}>
    {views.map((v) => <a key={v.id} class="wf-tab" aria-current={current === v.id ? 'page' : undefined} href={href(v.to)}>
      {v.label}
      {'mark' in v && v.mark && <span class="warn-text">{v.mark}</span>}
    </a>)}
  </nav>;
}

/** One output of a move: what the phase that it left produced. */
function OutputLine({ projectId, o, now }: { projectId: Id; o: PhaseOutput; now: number }) {
  const at = timeOf(o.at);
  return <li>
    <div class="wf-item">
      <Icon name={o.gateOverridden ? 'triangle-alert' : 'file-text'} size={15} class={o.gateOverridden ? 'warn-text' : undefined} />
      <span class="lbl">{o.text || tx('board.status.no_text')}</span>
      <span class="sub truncate">
        {tx('board.status.output_of', { phase: work.phaseName(projectId, o.phaseId), by: o.byOwner ? tx('board.status.by_you') : tx('board.status.by_lead') })}
        {at != null && ' · ' + tx('board.status.ago', { ago: ago(at, now) })}
        {o.gateOverridden && ' · ' + tx('board.status.gate_overridden')}
      </span>
      {o.url && <a class="link" href={o.url} target="_blank" rel="noreferrer">{tx('board.status.open_link')}</a>}
    </div>
  </li>;
}

/** The gates of a sprint's next moves, each with the server's sentence when it is not met. */
function GateList({ sp }: { sp: WireSprint }) {
  const moves = work.ownerMovesOf(sp);
  if (!moves.length) return <span class="faint">—</span>;
  return <ul class="wf-gates">
    {moves.map((m) => <li key={m.to}>
      <b>{m.name}</b>
      {' · '}
      {m.met ? <span class="success-text">{tx('board.status.gate_met')}</span> : <span class="warn-text">{m.sentence || tx('board.status.gate_not_met')}</span>}
    </li>)}
  </ul>;
}

/** The Overview of Status for a project on a server. */
export function ServerOverview({ s, p }: { s: State; p: Project }) {
  // A server without the Board's service has no phases and no sprints, so the Overview shows its agents only.
  const offered = work.workOffered();
  work.useStage(s, p.id);
  work.useBoard(s, offered ? { projectId: p.id } : null);
  const now = useNow();
  const [confirm, setConfirm] = useState<{ sp: WireSprint; move: OwnerMove } | null>(null);
  if (offered && (!work.stageLoaded(p.id) || !work.boardLoaded({ projectId: p.id }))) return <div class="wf-body" aria-busy="true" />;
  const stage = work.projectStage(p.id);
  const phases = work.phasesOf(p.id, PhaseScope.PROJECT);
  const cur = phases.findIndex((x) => x.id === stage?.phaseId);
  const entered = timeOf(stage?.phaseEnteredAt);
  const sprints = work.sprintsOfProject(p.id);
  const open = sprints.filter((sp) => sp.lane !== SprintLane.DONE);
  const done = sprints.length - open.length;
  const fixes = sprints.filter((sp) => sp.fix);
  const { holds, count, pending } = work.statementProgress(p.id);
  const moves = work.projectMoves(p.id);
  const choose = (sp: WireSprint, move: OwnerMove) => { if (move.met) void work.moveSprint(sp.id, move.to); else setConfirm({ sp, move }); };
  const override = async () => { if (confirm && await work.moveSprint(confirm.sp.id, confirm.move.to, true)) setConfirm(null); };
  return <div class="wf-body">
    <ReviewsWaiting s={s} p={p} />
    <ol class="wf-strip" style={{ gridTemplateColumns: `repeat(${Math.max(1, phases.length)}, minmax(0, 1fr))` }} aria-label={tx('board.status.phases_of_the_project')}>
      {phases.map((x, n) => { const st = n < cur ? 'done' : n === cur ? 'now' : 'next';
        return <li key={x.id} class={st}>
          <button type="button" aria-current={st === 'now' ? 'step' : undefined}>
            <span class="mark">{st === 'done' ? <Icon name="check" size={11} /> : st === 'now' ? <i /> : (/^\d+/.exec(x.name)?.[0] ?? '')}</span>
            <span class="name">{x.name}</span>
          </button>
        </li>; })}
    </ol>
    <p class="wf-status">
      {stage && <span>{entered != null ? tx('board.status.in_phase_for', { phase: work.phaseName(p.id, stage.phaseId), ago: ago(entered, now) }) : work.phaseName(p.id, stage.phaseId)}</span>}
      <span>{sprints.length ? tx('board.status.sprints_done', { done, count: sprints.length }) : tx('workflow.overview.no_sprints')}</span>
      {count > 0 && <a class="link" href={href(`/p/${p.id}/end-result`)}>{tx('board.status.statements_hold', { holds, count })}</a>}
      {pending > 0 && <a class="link" href={href(`/p/${p.id}/end-result`)}>{tx('board.end_result.pending', { count: pending })}</a>}
    </p>
    <section class="wf-detail wf-open" aria-label={tx('board.status.the_project')}>
      <dl class="wf-parts">
        <dt>{tx('board.status.next_moves')}</dt>
        <dd>
          {moves.length === 0 ? <span class="muted">{tx('board.status.no_moves')}</span> : <ul class="wf-made" aria-label={tx('board.status.next_moves_of_the_project')}>
            {moves.map((m) => <li key={m.to + m.by}>
              <div class="wf-item">
                <Icon name="arrow-right" size={15} />
                <span class="lbl">{m.name}</span>
                <span class="sub truncate">
                  {m.label}
                  {' · '}
                  {m.by === MoveActor.OWNER ? tx('board.status.by_you_word') : tx('board.status.by_lead_word')}
                  {m.gate && <>{' · '}{m.met ? tx('board.status.gate_met') : gateWord(m.gate)}</>}
                </span>
                {m.by === MoveActor.OWNER && m.met && <button type="button" class="btn sm" disabled={work.workBusy('project:' + p.id)} onClick={() => void work.moveProject(p.id, m.to)}>
                  {tx('board.status.move_to', { phase: m.name })}
                </button>}
              </div>
            </li>)}
          </ul>}
        </dd>
        <dt>{tx('workflow.overview.outputs')}</dt>
        <dd>
          {(stage?.outputs.length ?? 0) === 0 ? <span class="muted">{tx('board.status.no_outputs')}</span> : <ul class="wf-made" aria-label={tx('board.status.outputs_of_the_project')}>
            {[...stage!.outputs].reverse().map((o, i) => <OutputLine key={i} projectId={p.id} o={o} now={now} />)}
          </ul>}
        </dd>
      </dl>
    </section>
    <div class="section-head wf-sec"><h2>{tx('board.status.sprints')}</h2><span class="count">{open.length}</span></div>
    <div class="table-wrap">
      <table class="table" aria-label={tx('board.status.sprints')}>
        <thead><tr>
          <th>{tx('workflow.overview.sprint')}</th><th>{tx('board.status.phase')}</th><th>{tx('board.status.in_phase')}</th>
          <th>{tx('board.status.next_moves')}</th><th>{tx('board.status.hand_over')}</th><th aria-label={tx('board.status.move')} />
        </tr></thead>
        <tbody>
          {open.length === 0 ? <tr><td colspan={6} class="muted" data-empty>{tx('board.status.no_open_sprints')}</td></tr>
          : open.map((sp) => { const since = timeOf(sp.phaseEnteredAt); const link = work.handoverLink(sp); const own = work.ownerMovesOf(sp);
            return <tr key={sp.id}>
              <td class="wrap">
                <span class="tag">{sp.label}</span>{' '}
                <a class="wf-strong" href={href(`/p/${p.id}/sprint/${sp.id}`)}>{sp.name}</a>
                {sp.fix && <span class="badge warn" style="margin-left:6px">{tx('board.status.fix')}</span>}
              </td>
              <td class="wrap">{work.phaseName(p.id, sp.phaseId)}</td>
              <td class="muted num">{since != null ? ago(since, now) : '—'}</td>
              <td class="wrap"><GateList sp={sp} /></td>
              <td class="wrap">{link ? <a class="link" href={link} target="_blank" rel="noreferrer">{tx('board.status.hand_over_link')}</a> : <span class="faint">—</span>}</td>
              <td>
                <Menu class="btn sm" align="end" width={260} label={tx('board.status.move_sprint', { label: sp.label })} disabled={!own.length || work.workBusy('sprint:' + sp.id)}
                  trigger={<>{tx('board.status.move')}<Icon name="chevron-down" size={13} /></>}
                  items={own.map((m) => ({ label: m.name, hint: m.met ? undefined : tx('board.status.gate_not_met'), onSelect: () => choose(sp, m) }))} />
              </td>
            </tr>; })}
        </tbody>
      </table>
    </div>
    {confirm && <section class="wf-detail wf-open" role="alertdialog" aria-label={tx('board.status.move_sprint_to', { label: confirm.sp.label, phase: confirm.move.name })}>
      <header><h2>{tx('board.status.move_sprint_to', { label: confirm.sp.label, phase: confirm.move.name })}</h2></header>
      <p><Icon name="triangle-alert" size={14} class="warn-text" /> {confirm.move.sentence || tx('board.status.gate_not_met')}</p>
      <div class="row" style="gap:8px">
        <button type="button" class="btn primary" disabled={work.workBusy('sprint:' + confirm.sp.id)} onClick={() => void override()}>{tx('board.status.move_past_the_gate')}</button>
        <button type="button" class="btn" onClick={() => setConfirm(null)}>{tx('board.status.cancel')}</button>
      </div>
    </section>}
    <Agents s={s} p={p} />
    {actions.actionsOffered() && <ServerChecks p={p} />}
    <div class="section-head wf-sec"><h2>{tx('workflow.overview.fix_sprints')}</h2><span class="count">{fixes.length}</span></div>
    <div class="table-wrap">
      <table class="table wf-fixes" aria-label={tx('workflow.overview.fix_sprints')}>
        <thead><tr><th>{tx('workflow.overview.sprint')}</th><th>{tx('workflow.overview.name')}</th><th>{tx('workflow.overview.reason')}</th><th>{tx('board.status.phase')}</th></tr></thead>
        <tbody>
          {fixes.length === 0 ? <tr><td colspan={4} class="muted" data-empty>{tx('workflow.overview.no_fix_sprints')}</td></tr>
          : fixes.map((sp) => <tr key={sp.id}>
            <td class="wrap"><span class="tag">{sp.label}</span></td>
            <td class="wrap"><a class="wf-strong" href={href(`/p/${p.id}/sprint/${sp.id}`)}>{sp.name}</a></td>
            <td class="wrap muted">{sp.fixReason ?? ''}</td>
            <td class="wrap muted">{work.phaseName(p.id, sp.phaseId)}</td>
          </tr>)}
        </tbody>
      </table>
    </div>
  </div>;
}

// ---- the Reviews of a project on a server ------------------------------------------------
// The server keeps each review series of a sprint: its rounds, findings and points, its stuck
// statements and the owner's decisions. The owner decides a stuck statement and approves a late
// round here, on the Overview, and from the bell.
const KIND_WORD: Record<number, string> = { [work.ReviewSeriesKind.PLAN]: tx('board.reviews.kind.plan'), [work.ReviewSeriesKind.PRODUCT]: tx('board.reviews.kind.product') };
const KIND_LOWER: Record<number, string> = { [work.ReviewSeriesKind.PLAN]: tx('board.reviews.kind_lower.plan'), [work.ReviewSeriesKind.PRODUCT]: tx('board.reviews.kind_lower.product') };
const SERIES_STATE: Record<number, [string, string]> = {
  [work.ReviewSeriesState.OPEN]: ['info', tx('board.reviews.state.open')], [work.ReviewSeriesState.CLEAN]: ['success', tx('board.reviews.state.clean')],
  [work.ReviewSeriesState.STUCK]: ['warn', tx('board.reviews.state.stuck')], [work.ReviewSeriesState.WAITING_FOR_APPROVAL]: ['warn', tx('board.reviews.state.waiting')],
  [work.ReviewSeriesState.ACCEPTED]: ['success', tx('board.reviews.state.accepted')],
};
const SEVERITY_WORD: Record<number, [Severity, string]> = {
  [work.FindingSeverity.MINOR]: ['minor', SEV_LABEL.minor], [work.FindingSeverity.MAJOR]: ['major', SEV_LABEL.major], [work.FindingSeverity.BLOCKER]: ['blocker', SEV_LABEL.blocker],
};
const VERDICT_WORD: Record<number, string> = { [work.ReviewVerdict.PASS]: tx('board.reviews.verdict.pass'), [work.ReviewVerdict.CHANGES]: tx('board.reviews.verdict.changes') };

/** Uses the published source commit when the merge record supplies it. */
export function finishedFullRun(runs: readonly actions.ActionRun[], branch: string, head: string): actions.ActionRun | undefined {
  if (!branch) return undefined;
  const fullRuns = runs.filter((run) => run.role === actions.ActionRole.FULL_RUN && run.branch === branch)
    .sort((a, b) => actions.createdMs(b) - actions.createdMs(a) || b.id.localeCompare(a.id));
  if (!head) return fullRuns[0];
  return fullRuns.find((run) => run.commit === head) ?? fullRuns.find((run) => run.commit) ?? fullRuns[0];
}

const FINISHED_MERGE_WORD: Partial<Record<ProjectMergeState, string>> = {
  [ProjectMergeState.WAITING_FOR_OWNER]: tx('repositories.merge.waiting'),
  [ProjectMergeState.MERGING]: tx('repositories.merge.merging'),
  [ProjectMergeState.MERGED]: tx('repositories.merge.merged'),
  [ProjectMergeState.REFUSED]: tx('repositories.merge.refused'),
  [ProjectMergeState.DECLINED]: tx('repositories.merge.declined'),
};

export function ServerFinished({ s, p }: { s: State; p: Project }) {
  const offered = work.workOffered();
  const scope = captureSession();
  work.useStage(s, p.id);
  work.useBoard(s, offered ? { projectId: p.id } : null);
  work.useReviews(s, p.id);
  const { runs, ready: runsReady } = actions.useActionRuns(scope, { projectId: p.id });
  const base = `/p/${p.id}`;
  const record = projectRecord(p.id);
  const merge = record?.merge;
  const delivery = merge?.delivery?.method;
  const pr = delivery?.case === 'github' ? delivery.value : undefined;
  const prLink = pr && /^https?:\/\//i.test(pr.url) ? pr.url : undefined;
  const merged = merge?.state === ProjectMergeState.MERGED;
  const head = merge?.publishedHead ?? '';
  const run = finishedFullRun(runs, record?.branch ?? p.branch, head);
  const runCommit = run?.commit && <span class="mono" title={run.commit}>{actions.shortCommit(run.commit)}</span>;
  const runHead = runCommit && tx(head ? (run?.commit === head ? 'workflow.finished.delivered_head' : 'workflow.finished.earlier_commit') : 'workflow.finished.commit', { commit: runCommit });
  const boardReady = offered && work.boardLoaded({ projectId: p.id });
  const reviewsReady = offered && work.reviewsLoaded(p.id);
  const sprints = work.sprintsOfProject(p.id);
  const done = sprints.filter((sp) => sp.lane === SprintLane.DONE);
  const unfinished = sprints.filter((sp) => sp.lane !== SprintLane.DONE);
  const tasks = work.tasksOfProject(p.id).filter((task) => task.state !== work.TaskState.DONE && task.state !== work.TaskState.DROPPED);
  const reviews = work.reviewsOfProject(p.id);
  const latestProduct = reviews.filter((series) => series.kind === work.ReviewSeriesKind.PRODUCT && series.rounds.length > 0)
    .sort((a, b) => (timeOf(b.rounds.at(-1)?.openedAt) ?? 0) - (timeOf(a.rounds.at(-1)?.openedAt) ?? 0))[0];
  const round = latestProduct?.rounds.at(-1);
  const statements = (work.projectStage(p.id)?.endResult?.statements ?? []).filter((statement) => !statement.removed && !statement.exclusion && !statement.pending);
  const stuck = reviews.flatMap((series) => work.stuckWaiting(series).map((item) => ({ series, item })));
  const unresolved = statements.filter((statement) => work.statementDelivery(work.sprintsOfStatement(p.id, statement.number)) !== 'holds' ||
    stuck.some(({ item }) => item.statement === `E${statement.number}`));
  const otherStuck = stuck.filter(({ item }) => !statements.some((statement) => item.statement === `E${statement.number}`));
  const reviewLink = (series: work.WireReviewSeries, number?: number) =>
    href(`${base}/status/review?series=${encodeURIComponent(series.id)}${number ? '&round=' + number : ''}`);
  const sprintLink = (sp: WireSprint) => <WorkLabel number={sp.label} title={sp.name} to={`${base}/sprint/${sp.id}`} />;
  return <div class="wf-body">
    <div class="section-head wf-sec"><h2>{tx('workflow.finished.title')}</h2></div>
    <section class={cx('wf-pr', merged ? 'merged' : 'wait')} aria-label={tx('workflow.finished.integration')}>
      <Icon name={merged ? 'git-merge' : 'git-pull-request'} size={18} />
      <div class="grow">
        <b>{prLink && pr ? <a class="link" href={prLink} target="_blank" rel="noreferrer">{pr.title || tx('workflow.finished.pull_request')} #{pr.number.toString()}</a>
          : pr ? <>{pr.title || tx('workflow.finished.pull_request')} #{pr.number.toString()}</> : tx('workflow.finished.integration')}</b>
        <p class="muted">
          {merge?.target && <span class="mono">{merge.target}</span>}
          {pr?.state && <> · {pr.state}</>}
          {delivery?.case === 'localReason' && <>{merge?.target && ' · '}{delivery.value}</>}
          {merge?.deliveryPending && <> · {tx('dialogs.merge_review.preparing_github')}</>}
          {merge?.localSync && <> · {merge.localSync}</>}
          {merge?.mergeCommit && <> · <span class="mono" title={merge.mergeCommit}>{actions.shortCommit(merge.mergeCommit)}</span></>}
        </p>
        {merge?.deliveryError && <p class="warn-text">{merge.deliveryError}</p>}
      </div>
      <span class={cx('badge', merged && 'success')}>{merge && FINISHED_MERGE_WORD[merge.state] || tx('workflow.finished.no_merge')}</span>
    </section>
    <div class="wf-two">
      <section aria-label={tx('workflow.result.deliverables')} aria-busy={offered && !boardReady}>
        <h3>{tx('workflow.result.deliverables')}</h3>
        <ul class="wf-built">
          {done.map((sp) => <li key={sp.id}>{sprintLink(sp)}</li>)}
        </ul>
        {!done.length && <p class="muted">{tx(!offered ? 'workflow.finished.unavailable' : boardReady ? 'workflow.finished.no_deliverables' : 'app.app.loading')}</p>}
      </section>
      <section aria-label={tx('workflow.result.evidence')}>
        <h3>{tx('workflow.result.evidence')}</h3>
        <ul class="wf-ev">
          <li>
            {run ? <><StepIcon tone={actions.tone(run.state)} />
              <span>{tx('workflow.finished.full_run', { state: actions.stateWord(run.state, run.tests) })}{runHead && <> · {runHead}</>}</span>
              <a class="link" href={href(`${base}/actions?run=${encodeURIComponent(run.id)}`)}>{tx('workflow.result.runs')}</a>
            </> : <span class="muted">{tx(!actions.actionsOffered() ? 'workflow.finished.run_unavailable' : runsReady ? 'action_runs.merge.no_full_run' : 'app.app.loading')}</span>}
          </li>
          <li>
            {latestProduct && round ? <><Icon name="file-check" size={14} />
              <span>{KIND_WORD[latestProduct.kind]} · {tx('action_runs.merge.round', { round: round.number })} · {SERIES_STATE[latestProduct.state]?.[1] || tx('workflow.finished.unavailable')}</span>
              <a class="link" href={reviewLink(latestProduct, round.number)}>{tx('workflow.result.rounds')}</a>
            </> : <span class="muted">{tx(!offered ? 'workflow.finished.review_unavailable' : reviewsReady ? 'workflow.checks.no_review' : 'app.app.loading')}</span>}
          </li>
        </ul>
        <section aria-label={tx('workflow.result.open_items')} style="margin-top:var(--space-4)">
          <h3>{tx('workflow.result.open_items')}</h3>
          {unresolved.length + otherStuck.length + unfinished.length + tasks.length > 0 ? <ul class="wf-open">
            {unresolved.map((statement) => <li key={statement.number}>
              {tx('workflow.server_finished.e_statement_text', { a: (children) => <a class="link" href={href(`${base}/end-result`)}>{children}</a>, statement: statement.number, text: statement.text })}
            </li>)}
            {otherStuck.map(({ series, item }) => <li key={`${series.id}/${item.statement}`}><a class="link" href={reviewLink(series)}>{item.statement}</a>{' '}{item.text}</li>)}
            {unfinished.map((sp) => <li key={sp.id}>{sprintLink(sp)}</li>)}
            {tasks.map((task) => <li key={task.id}><WorkLabel number={task.label} title={task.title} to={`${base}/sprint/${task.sprintId}/tasks/${task.id}`} /></li>)}
          </ul> : <p class="muted">{tx(!offered ? 'workflow.finished.unavailable' : boardReady && reviewsReady ? 'workflow.result.none' : 'app.app.loading')}</p>}
        </section>
      </section>
    </div>
  </div>;
}

const FLAG_WORD: Record<number, string> = {
  [work.LedgerFlag.UNVERIFIED_CLAIM]: tx('board.reviews.flag.unverified_claim'), [work.LedgerFlag.INSTRUCTION_BREACH]: tx('board.reviews.flag.instruction_breach'),
  [work.LedgerFlag.TEST_GAMING]: tx('board.reviews.flag.test_gaming'), [work.LedgerFlag.SCOPE_CREEP]: tx('board.reviews.flag.scope_creep'), [work.LedgerFlag.STUB]: tx('board.reviews.flag.stub'),
};
/** A review's verdict, with the test time and wall time of the run that let its build task complete. */
function VerdictCell({ t }: { t: work.WireTask }) {
  const times = useRunTimes(work.testRunOfReview(t));
  return <td class="wrap">
    {VERDICT_WORD[t.verdict ?? 0] ?? '—'}
    {times && <span class="muted num">
      {' · '}{tx('tests.runs.test_time', { time: testDuration(times.test) })}{' · '}{tx('tests.runs.wall_time', { time: testDuration(times.wall) })}
    </span>}
  </td>;
}

function TaskReviewTable({ projectId, tasks }: { projectId: Id; tasks: work.WireTask[] }) {
  const title = tx('board.reviews.task_reviews');
  return <>
    <div class="section-head wf-sec"><h2>{title}</h2><span class="count">{tasks.length}</span></div>
    <div class="table-wrap">
      <table class="table" aria-label={title}>
        <thead><tr><th>{tx('board.reviews.col.task')}</th><th>{tx('board.reviews.col.verdict')}</th></tr></thead>
        <tbody>{tasks.map((t) => <tr key={t.id}>
          <td class="work-cell"><WorkLabel number={t.label} title={t.title} to={`/p/${projectId}/sprint/${t.sprintId}/tasks/${t.id}`} /></td>
          <VerdictCell t={t} />
        </tr>)}</tbody>
      </table>
    </div>
  </>;
}

/** "You kept E2", "You changed E2" or "You dropped E2". */
function decisionWords(x: work.WireStuckStatement): string {
  const values = { statement: x.statement };
  if (x.decision === work.StatementDecision.CHANGE) return tx('board.reviews.stuck.changed', values);
  if (x.decision === work.StatementDecision.DROP) return tx('board.reviews.stuck.dropped', values);
  return tx('board.reviews.stuck.kept', values);
}

/** "sprint 3", or "a sprint" while the board has not sent the sprint. */
const sprintWords = (sprintId: Id) => { const sp = work.wireSprint(sprintId); return sp ? tx('board.reviews.sprint_label', { label: sp.label }) : tx('board.reviews.a_sprint'); };
const agentName = (s: State, id: Id | undefined) => (id && s.agents.find((a) => a.id === id)?.name) || tx('board.reviews.ended_agent');
/** The number of an end-result statement such as E3, or nothing for a statement of the plan or of the owner. */
const endResultNumber = (statement: string) => { const m = /^E(\d+)$/.exec(statement); return m ? Number(m[1]) : undefined; };

/** A statement that a finding names: an end-result statement links to the End result. */
function StatementRef({ p, statement }: { p: Project; statement: string }) {
  if (!statement) return <span class="faint">—</span>;
  const n = endResultNumber(statement);
  const text = n === undefined ? undefined : work.projectStage(p.id)?.endResult?.statements.find((x) => x.number === n)?.text;
  return n === undefined ? <span class="mono">{statement}</span> : <a class="link mono" href={href(`/p/${p.id}/end-result`)} title={text}>{statement}</a>;
}

function reviewMode(mode: work.ReviewRoundMode): string {
  if (mode === work.ReviewRoundMode.BLOCKERS_ONLY) return tx('board.reviews.mode.blockers_only');
  if (mode === work.ReviewRoundMode.BLOCKERS_AND_MAJORS) return tx('board.reviews.mode.blockers');
  return tx('board.reviews.mode.full');
}

/** Keep the round and the server's duplicate mark with every report about the same end result. */
function PlanFindings({ series, select }: { series: work.WireReviewSeries; select: (round: number) => void }) {
  const groups = new Map<string, { round: number; record: work.FindingRecord }[]>();
  for (const round of series.rounds) {
    for (const record of round.findings) {
      const statement = record.finding?.statement ?? '';
      if (endResultNumber(statement) === undefined) continue;
      const group = groups.get(statement) ?? [];
      group.push({ round: round.number, record });
      groups.set(statement, group);
    }
  }
  const repeated = [...groups].filter(([, findings]) => findings.length > 1);
  if (!repeated.length) return null;
  return <section class="wf-plan-findings" aria-label={tx('board.reviews.by_result')}>
    <h2>{tx('board.reviews.by_result')}</h2>
    {repeated.map(([statement, findings]) => <details key={statement}>
      <summary>{tx('board.reviews.reports', { statement, count: findings.length })}</summary>
      <ul>{findings.map(({ round, record }) => <li key={record.id}>
        <button type="button" class="link" onClick={() => select(round)}>{tx('workflow.review.round_k', { k: round })}</button>
        {' · '}{SEVERITY_WORD[record.settled]?.[1]}
        {record.repeatsFindingId && <> · <span class="muted">{tx('board.reviews.outcome.repeats')}</span></>}
        <p>{record.finding?.text}</p>
      </li>)}</ul>
    </details>)}
  </section>;
}

/** One stuck statement that waits for the owner: its text, its points, and keep, change and drop. */
function StuckChoice({ series, x }: { series: work.WireReviewSeries; x: work.WireStuckStatement }) {
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState(x.text);
  const [note, setNote] = useState('');
  const busy = work.workBusy('stuck:' + series.id + ':' + x.statement);
  const score = work.scoreOf(series, x.statement, x.round);
  const decide = (decision: work.StatementDecision, newText?: string) => void work.decideStatement(series.id, x.statement, decision, note.trim(), newText);
  return <div class="wf-stuck-one">
    <p class="row" style="gap:8px">
      <span class="tag mono">{x.statement}</span>
      {score && <span>{tx('board.reviews.stuck.points', { b: (children) => <b class="num">{children}</b>, points: score.points, share: score.share, round: x.round })}</span>}
    </p>
    <blockquote class="wf-quote">{x.text}</blockquote>
    {x.reason && <p class="muted">{x.reason}</p>}
    {editing ? <div class="col" style="gap:8px">
      <textarea class="textarea" rows={3} aria-label={tx('board.reviews.stuck.new_text', { statement: x.statement })} value={text} onInput={(e) => setText(e.currentTarget.value)} />
      <textarea class="textarea" rows={2} aria-label={tx('board.reviews.stuck.note', { statement: x.statement })} value={note} onInput={(e) => setNote(e.currentTarget.value)} />
      <div class="row" style="gap:8px">
        <button type="button" class="btn primary" disabled={busy || !text.trim() || text.trim() === x.text} onClick={() => decide(work.StatementDecision.CHANGE, text.trim())}>
          {tx('board.reviews.stuck.save', { statement: x.statement })}
        </button>
        <button type="button" class="btn" onClick={() => { setEditing(false); setText(x.text); }}>{tx('board.status.cancel')}</button>
      </div>
    </div> : <>
      <textarea class="textarea" rows={1} aria-label={tx('board.reviews.stuck.note', { statement: x.statement })} value={note} onInput={(e) => setNote(e.currentTarget.value)} />
      <div class="wf-choices">
        <button type="button" class="wf-choice primary" disabled={busy} onClick={() => setEditing(true)}><b>{tx('board.reviews.stuck.change', { statement: x.statement })}</b></button>
        <button type="button" class="wf-choice" disabled={busy} onClick={() => decide(work.StatementDecision.KEEP)}><b>{tx('board.reviews.stuck.keep', { statement: x.statement })}</b></button>
        <button type="button" class="wf-choice" disabled={busy} onClick={() => decide(work.StatementDecision.DROP)}><b>{tx('board.reviews.stuck.drop', { statement: x.statement })}</b></button>
      </div>
    </>}
  </div>;
}

/** The stuck statements of one series: each one that waits, with its choices, and each one the owner decided. */
function ServerStuckCard({ series, all = false }: { series: work.WireReviewSeries; all?: boolean }) {
  const now = useNow();
  const waiting = work.stuckWaiting(series);
  if (!waiting.length && !(all && series.stuck.length)) return null;
  const round = series.rounds.find((r) => r.number === waiting[0]?.round);
  const closed = round?.closedAt ? timestampMs(round.closedAt) : undefined;
  const title = tx('board.reviews.stuck.title', { kind: KIND_LOWER[series.kind] ?? '', sprint: sprintWords(series.sprintId) });
  return <section class={cx('req wf-stuck', !waiting.length && 'closed')} aria-label={title}>
    <div class="req-head">
      <span class={cx('kind', waiting.length ? 'question' : 'closed')}>{tx('workflow.stuck_card.stuck_statement')}</span>
      <span class="tag">{title}</span>
      {closed != null && waiting.length > 0 && <span class="age">{tx('workflow.stuck_card.waiting_ago', { ago: ago(closed, now) })}</span>}
    </div>
    {waiting.map((x) => <StuckChoice key={x.statement + ':' + x.round} series={series} x={x} />)}
    {all && series.stuck.filter(work.decided).map((x) => <div key={x.statement + ':' + x.round} class="answer">
      <Icon name="check" size={14} />
      <span>
        {decisionWords(x)}
        {x.newText && <> · <q>{x.newText}</q></>}
        {x.note && <span class="muted"> · {x.note}</span>}
      </span>
    </div>)}
  </section>;
}

/** A plan can continue for blockers. A product review can also continue for majors. */
function openAfter(series: work.WireReviewSeries): string {
  const last = series.rounds.filter((r) => r.closedAt).at(-1);
  if (!last) return '';
  const counted = last.findings.filter((f) => !f.repeatsFindingId);
  const blockers = counted.filter((f) => f.settled === work.FindingSeverity.BLOCKER).length;
  const majors = series.kind === work.ReviewSeriesKind.PLAN ? 0 : counted.filter((f) => f.settled === work.FindingSeverity.MAJOR).length;
  const parts = [blockers && tx('board.reviews.approval.blockers', { count: blockers }), majors && tx('board.reviews.approval.majors', { count: majors })].filter(Boolean);
  return parts.length ? tx('board.reviews.approval.open_after', { open: parts.join(', '), round: last.number }) : tx('board.reviews.approval.closed', { round: last.number });
}

/** A round that waits for the owner's approval, with approve and stop. */
function ServerApprovalCard({ series }: { series: work.WireReviewSeries }) {
  const [note, setNote] = useState('');
  const round = work.roundWaiting(series);
  if (round === undefined) return null;
  const busy = work.workBusy('approve:' + series.id);
  const last = series.rounds.at(-1);
  const title = tx('board.reviews.approval.title', { round, kind: KIND_LOWER[series.kind] ?? '', sprint: sprintWords(series.sprintId) });
  return <section class="req wf-stuck" aria-label={title}>
    <div class="req-head">
      <span class="kind question">{tx('board.reviews.approval.kind')}</span>
      <span class="tag">{title}</span>
    </div>
    <p>{openAfter(series)}</p>
    {series.kind === work.ReviewSeriesKind.PLAN && last?.planGrowthWarning && <p class="warn-text">{tx('board.reviews.plan_growth', { round: last.number })}</p>}
    <textarea class="textarea" rows={1} aria-label={tx('board.reviews.approval.note')} value={note} onInput={(e) => setNote(e.currentTarget.value)} />
    <div class="row" style="gap:8px;flex-wrap:wrap">
      <button type="button" class="btn primary" disabled={busy} onClick={() => void work.approveReviewRound(series.id, round, true, note.trim())}>
        {tx('board.reviews.approval.approve', { round })}
      </button>
      <button type="button" class="btn" disabled={busy} onClick={() => void work.approveReviewRound(series.id, round, false, note.trim())}>
        {tx('board.reviews.approval.stop')}
      </button>
    </div>
  </section>;
}

/** Every review of a project that waits for the owner, on the Overview. */
function ReviewsWaiting({ s, p }: { s: State; p: Project }) {
  work.useReviews(s, p.id);
  const waiting = work.reviewsWaiting(p.id);
  if (!waiting.length) return null;
  return <>
    {waiting.map((x) => <div key={x.id} class="col" style="gap:var(--space-3)">
      <ServerStuckCard series={x} />
      <ServerApprovalCard key={x.id + ':' + (work.roundWaiting(x) ?? 0)} series={x} />
    </div>)}
  </>;
}

/** The bell's entries: one for each round with stuck statements that wait, and one for each round that waits for approval. */
export function useReviewBellEntries(s: State): { entries: { id: string; label: string; hint: string; onSelect: () => void }[]; stuck: number; rounds: number } {
  work.useReviewBell(s);
  const entries: { id: string; label: string; hint: string; onSelect: () => void }[] = [];
  let stuck = 0; let rounds = 0;
  for (const p of s.projects) {
    if (p.archived) continue;
    for (const series of work.reviewsWaiting(p.id)) {
      const kind = KIND_LOWER[series.kind] ?? '';
      const sprint = sprintWords(series.sprintId);
      const open = () => go(`/p/${p.id}/status`);
      const waiting = work.stuckWaiting(series);
      if (waiting.length) {
        stuck++;
        const points = waiting.map((x) => { const score = work.scoreOf(series, x.statement, x.round); return score ? tx('board.reviews.bell.points', { statement: x.statement, points: score.points }) : x.statement; });
        entries.push({
          id: 'stuck:' + series.id, onSelect: open,
          label: tx('board.reviews.bell.stuck', { statements: waiting.map((x) => x.statement).join(', '), kind, sprint }),
          hint: points.join(', ') + ' · ' + p.name,
        });
      }
      const round = work.roundWaiting(series);
      if (round !== undefined) {
        rounds++;
        entries.push({ id: 'approve:' + series.id, onSelect: open, label: tx('board.reviews.bell.round', { round, kind, sprint }), hint: p.name });
      }
    }
  }
  return { entries, stuck, rounds };
}

/** The Reviews of Status for a project on a server: each series with its rounds, points, reviewers and findings. */
export function ServerReviews({ s, p }: { s: State; p: Project }) {
  work.useStage(s, p.id);
  work.useBoard(s, { projectId: p.id });
  work.useReviews(s, p.id);
  const [sid, setSid] = useQuery('series'); const [rq, setRq] = useQuery('round');
  if (!work.reviewsLoaded(p.id) || !work.boardLoaded({ projectId: p.id })) return <div class="wf-body" aria-busy="true" />;
  const all = work.reviewsOfProject(p.id);
  const taskReviews = work.taskReviewVerdicts(work.tasksOfProject(p.id));
  const verdicts = taskReviews.length ? <TaskReviewTable projectId={p.id} tasks={taskReviews} /> : null;
  if (!all.length) return <div class="wf-body">
    {verdicts ?? <>
      <p class="wf-status"><span>{tx('workflow.review.no_review')}</span></p>
      <p class="muted wf-none" data-empty>{tx('workflow.review.no_findings')}</p>
    </>}
  </div>;
  const series = all.find((x) => x.id === sid) ?? all[0]!;
  const importing = !!p.importRequestId;
  const plan = series.kind === work.ReviewSeriesKind.PLAN;
  const sprint = work.wireSprint(series.sprintId);
  const last = series.rounds.at(-1);
  const n = Math.min(Number(rq) || last?.number || 0, last?.number ?? 0);
  const round = series.rounds.find((r) => r.number === n);
  const state = SERIES_STATE[series.state] ?? ['', ''];
  // The statements of the series, the most points first, then by their names.
  const total = (statement: string) => series.rounds.reduce((sum, r) => sum + (r.scores.find((x) => x.statement === statement)?.points ?? 0), 0);
  const statements = [...new Set(series.rounds.flatMap((r) => r.scores.map((x) => x.statement)))].sort((a, b) => total(b) - total(a) || a.localeCompare(b));
  const top = Math.max(1, ...series.rounds.map((r) => r.scores.reduce((sum, x) => sum + x.points, 0)));
  const reviewers = round ? work.reviewTasksOf(series, round.number) : [];
  const reviewerName = (task?: work.WireTask) => agentName(s, task?.holderAgentId ?? task?.history.at(-1)?.agentId);
  const passedWithNotes = importing && series.state === work.ReviewSeriesState.CLEAN && !!last?.findings.length;
  const stuckIn = new Set(series.stuck.filter((x) => x.round === n).map((x) => x.statement));
  if (importing) for (const score of round?.scores ?? []) if (score.stuck) stuckIn.add(score.statement);
  const findings = round ? [...round.findings].sort((a, b) => work.findingPoints(b) - work.findingPoints(a) || a.finding!.statement.localeCompare(b.finding!.statement)) : [];
  return <div class="wf-body">
    {all.length > 1 && <div class="seg" role="group" aria-label={tx('board.reviews.series')} style="justify-self:start">
      {all.map((x) => <button type="button" key={x.id} aria-pressed={x.id === series.id} onClick={() => { setSid(x.id); setRq(null); }}>
        {importing ? tx('board.reviews.import_series', { label: work.wireSprint(x.sprintId)?.number ?? '?' }) : tx('board.reviews.series_button', { label: work.wireSprint(x.sprintId)?.label ?? '?', kind: KIND_WORD[x.kind] ?? '' })}
      </button>)}
    </div>}
    <header class="wf-rvhead">
      <div class="grow">
        <h2>
          {importing ? tx('board.reviews.import_heading', { label: sprint?.number ?? '?' }) : tx('board.reviews.heading', { kind: KIND_WORD[series.kind] ?? '', label: sprint?.label ?? '?' })}
          {sprint && <>{' '}<a class="link" href={href(`/p/${p.id}/sprint/${sprint.id}`)}>{sprint.name}</a></>}
        </h2>
        <p class="muted">
          {last ? tx('board.reviews.round_of', { round: last.number, mode: reviewMode(last.mode) }) : tx('board.reviews.no_rounds')}
        </p>
      </div>
      <span class={cx('badge', state[0])}>{passedWithNotes ? tx('board.reviews.with_notes') : state[1]}</span>
    </header>
    {importing && series.state === work.ReviewSeriesState.STUCK && <p>
      <a class="link" href={href(`/p/${p.id}/end-result`)}>{tx('board.reviews.import_pause')}</a>
    </p>}
    <ServerStuckCard series={series} all />
    <ServerApprovalCard key={series.id + ':' + (work.roundWaiting(series) ?? 0)} series={series} />
    {series.rounds.length > 0 && <div class="wf-rounds" role="tablist" aria-label={tx('workflow.review.review_rounds')}>
      {series.rounds.map((r) => { const pts = r.scores.reduce((sum, x) => sum + x.points, 0);
        return <button type="button" key={r.number} role="tab" class="wf-round" aria-selected={n === r.number} onClick={() => setRq(String(r.number))}>
          <div class="bar" aria-hidden="true">
            {pts === 0 ? <Icon name="check" size={14} class="success-text" /> : <span class="wf-col"><span class="num">{pts}</span><i class="by0" style={{ height: Math.max(3, pts / top * 100) + '%' }} /></span>}
          </div>
          <b>{tx('workflow.review.round_k', { k: r.number })}</b>
          <span class="num">{pts === 0 ? tx('workflow.review.clean') : tx('workflow.review.count_points', { count: pts })}</span>
          <span class="muted">
            {reviewMode(r.mode)}
            {r.approvedByOwner && ' · ' + tx('board.reviews.approved_by_you')}
            {!r.closedAt && ' · ' + tx('board.reviews.round_open')}
          </span>
          {plan && <span class="wf-plan-size">
            {r.planBytes === undefined ? tx('board.reviews.unmeasured') : tx('board.reviews.plan_bytes', { count: r.planBytes })}
            {r.planGrowthWarning && <b class="warn-text">{tx('board.reviews.doubled')}</b>}
          </span>}
        </button>; })}
    </div>}
    {plan && round?.planGrowthWarning && (round !== last || work.roundWaiting(series) === undefined) &&
      <p class="warn-text">{tx('board.reviews.plan_growth', { round: round.number })}</p>}
    {round?.scopeChange && <p class="muted">{tx('board.reviews.scope_change', { reason: round.scopeChange })}</p>}
    {plan && <PlanFindings key={series.id} series={series} select={(number) => setRq(String(number))} />}
    <div class="section-head wf-sec"><h2>{tx('board.reviews.points_title')}</h2><span class="count">{statements.length}</span></div>
    <div class="table-wrap">
      <table class="table" aria-label={tx('board.reviews.points_title')}>
        <thead><tr>
          <th>{tx('board.reviews.col.statement')}</th>
          {series.rounds.map((r) => <th key={r.number} class="num">{tx('workflow.review.round_k', { k: r.number })}</th>)}
        </tr></thead>
        <tbody>
          {statements.length === 0 ? <tr><td colspan={series.rounds.length + 1} class="muted" data-empty>{tx('workflow.review.no_findings')}</td></tr>
          : statements.map((statement) => <tr key={statement}>
            <td><StatementRef p={p} statement={statement} /></td>
            {series.rounds.map((r) => { const score = r.scores.find((x) => x.statement === statement);
              return <td key={r.number} class="num">
                {score ? score.points : '—'}
                {score?.stuck && <> <span class="warn-text">{tx('board.reviews.stuck_mark')}</span></>}
              </td>; })}
          </tr>)}
        </tbody>
      </table>
    </div>
    {round && <>
      <div class="section-head wf-sec"><h2>{tx('board.reviews.reviewers_of_round', { n: round.number })}</h2><span class="count">{reviewers.length}</span></div>
      <div class="table-wrap">
        <table class="table" aria-label={tx('board.reviews.reviewers_of_round', { n: round.number })}>
          <thead><tr>
            <th>{tx('board.reviews.col.task')}</th><th>{tx('board.reviews.col.reviewer')}</th><th>{tx('board.reviews.col.verdict')}</th>
            <th>{tx('board.reviews.col.grade')}</th><th>{tx('board.reviews.col.flags')}</th>
          </tr></thead>
          <tbody>
            {reviewers.length === 0 ? <tr><td colspan={5} class="muted" data-empty>{tx('board.reviews.no_reviewers')}</td></tr>
            : reviewers.map((t) => <tr key={t.id}>
              <td class="work-cell"><WorkLabel number={t.label} title={t.title} to={`/p/${p.id}/sprint/${t.sprintId}/tasks/${t.id}`} /></td>
              <td class="wrap">
                {reviewerName(t)}
                {t.holderVendor && <span class="muted"> · {t.holderVendor}</span>}
                {t.sameVendor && <span class="badge warn" style="margin-left:6px">{tx('board.reviews.same_vendor')}</span>}
              </td>
              <VerdictCell t={t} />
              <td class="num">{t.grade !== undefined ? tx('board.reviews.grade', { grade: t.grade }) : '—'}</td>
              <td class="wrap">{t.flags.length ? t.flags.map((f) => FLAG_WORD[f] ?? '').filter(Boolean).join(', ') : <span class="faint">—</span>}</td>
            </tr>)}
          </tbody>
        </table>
      </div>
      <div class="section-head wf-sec"><h2>{tx('board.reviews.findings_of_round', { n: round.number })}</h2><span class="count">{round.findings.length}</span></div>
      <div class="table-wrap">
        <table class="table" aria-label={tx('board.reviews.findings_of_round', { n: round.number })}>
          <thead><tr>
            <th>{tx('board.reviews.col.severity')}</th><th class="num">{tx('board.reviews.col.points')}</th><th>{tx('board.reviews.col.statement')}</th>
            <th>{tx('board.reviews.col.finding')}</th><th>{tx('board.reviews.col.reviewer')}</th><th>{tx('board.reviews.col.outcome')}</th>
          </tr></thead>
          <tbody>
            {findings.length === 0 ? <tr><td colspan={6} class="muted" data-empty>{tx('workflow.review.no_findings_the_review_is_clean')}</td></tr>
            : findings.map((f) => { const sev = SEVERITY_WORD[f.settled]; const statement = f.finding?.statement ?? ''; const pts = work.findingPoints(f);
              const decision = series.stuck.find((x) => x.round === n && x.statement === statement && work.decided(x));
              return <tr key={f.id}>
                <td class="wrap">
                  {sev ? <span class={cx('wf-sev', sev[0])}><i />{sev[1]}</span> : '—'}
                  {f.finding?.riskScore !== undefined && <span class="muted"> · {tx('board.reviews.risk', { score: f.finding.riskScore })}</span>}
                </td>
                <td class="num">{f.repeatsFindingId ? '—' : pts}</td>
                <td><StatementRef p={p} statement={statement} /></td>
                <td class="wrap">{f.finding?.text}</td>
                <td class="wrap">{reviewerName(work.wireTask(f.reviewTaskId))}</td>
                <td class="wrap">
                  {f.repeatsFindingId ? tx('board.reviews.outcome.repeats') : importing && f.settled === work.FindingSeverity.MINOR ? tx('board.reviews.note') : tx('board.reviews.outcome.counted')}
                  {!f.repeatsFindingId && statement && stuckIn.has(statement) && <> · <span class="warn-text">{decision ? decisionWords(decision) : tx('board.reviews.stuck_mark')}</span></>}
                </td>
              </tr>; })}
          </tbody>
        </table>
      </div>
    </>}
    {verdicts}
  </div>;
}

export function WorkflowTab({ s, project, route }: { s: State; project: Project; route: Route }) {
  const w = ensure(s, project); const view = route.parts[3] || 'overview';
  // The end result and Actions are views of the project, and the settings are a page of the project's Settings.
  // None is a tab here. The finished page of a project that is handed over still opens at its old address.
  const V = ({ review: Review, result: Result } as Record<string, (props: TabProps) => ComponentChildren>)[view] || Overview;
  return <div class="wf" data-main>
    <StatusNav s={s} project={project} current={V === Overview ? 'overview' : view} />
    <V key={project.id + view} s={s} p={project} w={w} />
  </div>;
}
