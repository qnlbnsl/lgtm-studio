import type { StudioServer } from '../host/runtime';
import { Code, ConnectError } from '@connectrpc/connect';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { ProjectService, ProjectMergeState } from '@lgtm/api/projects';
import { AgentService, AgentState, AgentRole } from '@lgtm/api/agents';
import { WorkService, SprintLane, TaskState, ReviewSeriesKind, ReviewSeriesState, ReviewRoundMode, FindingSeverity, StatementDecision, TaskKind, ReviewVerdict, PhaseScope, MoveActor, TaskEventKind, TaskOutcome } from '@lgtm/api/work';
import { RequestService } from '@lgtm/api/requests';
import { GitService } from '@lgtm/api/checkouts';
import { ActionService, ActionRole, RunState } from '@lgtm/api/actions';
const at = (minutes: number) => timestampFromMs(Date.now() - minutes * 60000);
const own = (id: string) => ['console', 'rules', 'phone'].includes(id);
const requireOwn = (id: string) => { if (!own(id)) throw new ConnectError('Another sample owns this record.', Code.Unimplemented); };
const stage = (server: StudioServer, id: string) => server.list<any>(WorkService.method.watchProjectStages).find(x => x.id === id);
const result = (agreed = true) => ({ revision: 1, agreed, ...(agreed && { agreedRevision: 1, agreedAt: at(160) }), goal: 'Follow the work without losing the conversation.', statements: [
  { number: 1, text: 'Repository folders open independently.' },
  { number: 2, text: 'The thread opens at the latest message and keeps the draft.' },
  { number: 3, text: 'Remote deployment is outside this project.', exclusion: true },
], nextSteps: 'Review the thread view, then check the phone layout.' });
export function add(server: StudioServer) {
  server.change(WorkService.method.watchProjectStages, 'console', { endResult: result() });
  server.change(WorkService.method.watchSprints, 'sp1', { statements: [1] });
  server.change(WorkService.method.watchSprints, 'sp2', { statements: [2] });
  // Explicitly recorded review collection, extended only by pages that need it.
  server.set(WorkService.method.watchReviews, server.list(WorkService.method.watchReviews));
  server.answer(WorkService.method.moveSprint, ({ sprintId, toPhaseId }) => {
    if (!['sp2', 'sp7', 'phone-status-followup'].includes(sprintId)) throw new ConnectError('Another sample owns this sprint.', Code.Unimplemented);
    if (!['plan', 'build', 'done'].includes(toPhaseId)) throw new ConnectError('Unknown phase.', Code.InvalidArgument);
    server.change(WorkService.method.watchSprints, sprintId, { phaseId: toPhaseId, lane: toPhaseId === 'done' ? SprintLane.DONE : toPhaseId === 'build' ? SprintLane.IN_PROGRESS : SprintLane.PLANNED, phaseEnteredAt: at(0) });
    return { sprint: server.list<any>(WorkService.method.watchSprints).find(x => x.id === sprintId) };
  });
  server.answer(WorkService.method.agreeEndResult, ({ projectId, revision, acceptNumbers, dropNumbers }) => {
    requireOwn(projectId);
    const old = stage(server, projectId);
    if (!old?.endResult || old.endResult.revision !== revision) throw new ConnectError('Read the newest revision.', Code.FailedPrecondition);
    const statements = old.endResult.statements.map((s: any) => s.pending ? { ...s, pending: false, exclusion: dropNumbers.includes(s.number), droppedByOwner: dropNumbers.includes(s.number) } : s);
    if (old.endResult.statements.some((s: any) => s.pending && !acceptNumbers.includes(s.number) && !dropNumbers.includes(s.number))) throw new ConnectError('Decide every proposal.', Code.InvalidArgument);
    server.change(WorkService.method.watchProjectStages, projectId, { phaseId: old.phaseId === 'define' ? 'building' : old.phaseId, endResult: { ...old.endResult, statements, agreed: true, agreedRevision: revision, agreedAt: at(0) } });
    return { stage: stage(server, projectId) };
  });
  server.answer(WorkService.method.reopenEndResult, ({ projectId }) => {
    requireOwn(projectId); const old = stage(server, projectId);
    if (!old?.endResult?.agreed) throw new ConnectError('No agreed result.', Code.FailedPrecondition);
    server.change(WorkService.method.watchProjectStages, projectId, { endResult: { ...old.endResult, revision: old.endResult.revision + 1, agreed: false } });
    return { stage: stage(server, projectId) };
  });
  server.answer(WorkService.method.decideStatement, ({ seriesId, statement, decision, text, note }) => {
    if (seriesId !== 'console-status-review') throw new ConnectError('Another sample owns this review.', Code.Unimplemented);
    const series = server.list<any>(WorkService.method.watchReviews).find(x => x.id === seriesId);
    if (!series?.stuck.some((s: any) => s.statement === statement)) throw new ConnectError('No waiting statement.', Code.FailedPrecondition);
    const number = Number(statement.slice(1)); const old = stage(server, 'console');
    server.change(WorkService.method.watchProjectStages, 'console', { endResult: { ...old.endResult, statements: old.endResult.statements.map((s: any) => s.number !== number ? s : { ...s, text: decision === StatementDecision.CHANGE ? text : s.text, removed: decision === StatementDecision.DROP }) } });
    const updated = { ...series, state: ReviewSeriesState.OPEN, stuck: series.stuck.map((s: any) => s.statement !== statement ? s : { ...s, decision, newText: text, note, decidedAt: at(0) }) };
    server.save(WorkService.method.watchReviews, updated); return { series: updated };
  });
}
export function statusState(server: StudioServer, screen: string, state: string) {
  server.answer(WorkService.method.getWorkflow, ({ projectId }) => {
    requireOwn(projectId);
    return { workflow: { id: 'status-sample', version: 1, name: 'Sample build loop', phases: [
      { id: 'define', name: 'Define', scope: PhaseScope.PROJECT, first: true },
      { id: 'building', name: 'Build', scope: PhaseScope.PROJECT },
      { id: 'handover', name: 'Hand over', scope: PhaseScope.PROJECT },
      { id: 'plan', name: 'Plan', scope: PhaseScope.SPRINT, lane: SprintLane.PLANNED, first: true },
      { id: 'build', name: 'Build', scope: PhaseScope.SPRINT, lane: SprintLane.IN_PROGRESS },
      { id: 'done', name: 'Done', scope: PhaseScope.SPRINT, lane: SprintLane.DONE },
    ], moves: [
      { fromPhaseId: 'define', toPhaseId: 'building', by: MoveActor.OWNER, label: 'Agree the end result' },
      { fromPhaseId: 'plan', toPhaseId: 'build', by: MoveActor.OWNER, label: 'Plan agreed' },
      { fromPhaseId: 'build', toPhaseId: 'done', by: MoveActor.OWNER, gate: 'tasks_done', label: 'All tasks done' },
    ] } };
  });
  server.change(WorkService.method.watchProjectStages, 'console', { phaseId: 'building' });
  if (screen === 'center') {
    if (state === 'waiting') { server.change(AgentService.method.watchAgents, 'threads-b1', { state: AgentState.IDLE, activity: 'Waiting for the tool disclosure decision' }); server.change(RequestService.method.watchRequests, 'q-large', { agentId: 'threads-b1' }); }
    if (state === 'no-widgets') localStorage.setItem('lgtm-mock:repoCenterHidden', JSON.stringify(['projects','working','workers','progress','acceptance','sprints','checks','tasks','commits','needs','plan','merged','usage','about']));
    if (state === 'merge-waiting') server.change(ProjectService.method.watchProjects, 'console', { merge: { target: 'master', state: ProjectMergeState.WAITING_FOR_OWNER, publishedHead: 'a'.repeat(40), delivery: { method: { case: 'github', value: { number: 27n, url: 'https://example.com/pull/27', title: 'Deliver the console', state: 'open' } } } } });
  }
  if (screen === 'end-result') {
    const id = state === 'draft' ? 'rules' : 'console';
    if (state === 'draft') server.change(WorkService.method.watchProjectStages, id, { phaseId: 'define', endResult: { ...result(false), goal: 'One rule answers the same question every time.', statements: [{ number: 1, text: 'The owner can save a standing permission rule.' }], nextSteps: 'Agree the result before planning the first sprint.' } });
    if (state === 'empty') server.change(WorkService.method.watchProjectStages, id, { endResult: undefined });
    if (state === 'proposal') { const old = stage(server, id); server.change(WorkService.method.watchProjectStages, id, { endResult: { ...old.endResult, revision: 2, statements: [...old.endResult.statements, { number: 4, text: 'Keep a visible Latest button while reading older messages.', proposed: true, pending: true, failurePrevented: 'The latest reply can be missed.', ownerWork: 'Choose whether to include the control.', canDefer: true }] } }); }
  }
  if (screen === 'review' && ['rounds', 'stuck'].includes(state)) {
    const stuck = state === 'stuck';
    server.save(AgentService.method.watchAgents, { id: 'status-reviewer', projectId: 'console', startedByAgentId: 'threads-lead', teamId: 'console-threads', assignmentSprintId: 'sp2', name: 'Reviewer 1', role: AgentRole.REVIEWER, state: AgentState.IDLE, runnerId: 'studio', harness: 'claude', startedAt: at(36), lastOutputAt: at(12) });
    const counts = server.list<any>(WorkService.method.watchSprints).find(x => x.id === 'sp2').taskCounts;
    server.change(WorkService.method.watchSprints, 'sp2', { taskCounts: { ...counts, done: 2 } });
    for (const number of [1, 2]) server.save(WorkService.method.watchTasks, { id: 'status-review-task-' + number, projectId: 'console', sprintId: 'sp2', number: 30 + number, label: 'LS-A01-' + (30 + number), title: 'Review thread behaviour', kind: TaskKind.REVIEW, state: TaskState.DONE, seriesId: 'console-status-review', round: number, holderAgentId: 'status-reviewer', history: [{ kind: TaskEventKind.FINISHED, at: at(number === 1 ? 25 : 12), agentId: 'status-reviewer', outcome: TaskOutcome.COMPLETE, commit: 'b'.repeat(40), note: 'Reviewed the thread behaviour on the recorded commit.' }], verdict: number === 1 || stuck ? ReviewVerdict.CHANGES : ReviewVerdict.PASS, grade: number === 1 || stuck ? 6 : 9, commit: 'b'.repeat(40), summary: 'Reviewed the thread behaviour on the recorded commit.' });
    server.save(WorkService.method.watchReviews, { id: 'console-status-review', projectId: 'console', sprintId: 'sp2', kind: ReviewSeriesKind.PRODUCT, state: stuck ? ReviewSeriesState.STUCK : ReviewSeriesState.CLEAN,
      rounds: [1,2].map(number => ({ number, mode: ReviewRoundMode.FULL, openedAt: at(number === 1 ? 35 : 18), closedAt: at(number === 1 ? 25 : 12), scores: number === 1 || stuck ? [{ statement: 'E2', points: 3, sharePercent: 100, stuck: stuck && number === 2 }] : [], findings: number === 1 || stuck ? [{ id: 'status-finding-' + number, reviewTaskId: 'status-review-task-' + number, finding: { statement: 'E2', text: 'The latest message can scroll out of view after a tool disclosure.', riskScore: 180 }, settled: FindingSeverity.MAJOR }] : [] })),
      stuck: stuck ? [{ statement: 'E2', text: 'The thread opens at the latest message and keeps the draft.', round: 2, reason: 'Repeated findings need an owner decision.' }] : [] });
  }
  if (screen === 'finished') {
    const id = 'phone', merged = state === 'merged';
    // This historical run remains evidence after its workflow was removed from the checkout.
    server.answer(ActionService.method.listActions, ({ projectId }) => {
      if (projectId !== id) throw new ConnectError('Another sample owns these actions.', Code.Unimplemented);
      return { actions: [] };
    });
    server.change(WorkService.method.watchProjectStages, id, { phaseId: 'handover', endResult: { ...result(), goal: 'Answer a question away from the desk.', statements: [{ number: 1, text: 'A question can be answered on a phone.' }, ...(!merged ? [{ number: 2, text: 'The answer confirmation fits the narrow screen.' }] : [])] } });
    server.change(ProjectService.method.watchProjects, id, { merge: { state: merged ? ProjectMergeState.MERGED : ProjectMergeState.WAITING_FOR_OWNER, target: 'master', publishedHead: 'a'.repeat(40), ...(merged && { mergeCommit: 'a'.repeat(40), localSync: 'The local target was updated.' }), delivery: { method: { case: 'github', value: { number: 28n, url: 'https://example.com/pull/28', title: 'Deliver the phone companion', state: merged ? 'merged' : 'open' } } } } });
    server.save(WorkService.method.watchSprints, { id: 'phone-status-sprint', projectId: id, number: 1, label: 'LS-A03-1', name: 'Phone answers', goal: 'Answer a question on a narrow screen.', phaseId: 'done', lane: SprintLane.DONE, statements: [1], taskCounts: { done: 1 } });
    server.save(WorkService.method.watchTasks, { id: 'phone-status-task', projectId: id, sprintId: 'phone-status-sprint', number: 11, label: 'LS-A03-11', title: 'Verify phone answers', state: TaskState.DONE, commit: 'b'.repeat(40) });
    if (!merged) server.save(WorkService.method.watchSprints, { id: 'phone-status-followup', projectId: id, number: 2, label: 'LS-A03-2', name: 'Answer confirmation', phaseId: 'plan', lane: SprintLane.PLANNED, statements: [2], taskCounts: { blocked: 1 } });
    if (!merged) server.save(WorkService.method.watchTasks, { id: 'phone-status-open', projectId: id, sprintId: 'phone-status-followup', number: 12, label: 'LS-A03-12', title: 'Verify answer confirmation', state: TaskState.BLOCKED });
    server.save(AgentService.method.watchAgents, { id: 'phone-status-reviewer', projectId: id, startedByAgentId: 'phone-lead', assignmentSprintId: 'phone-status-sprint', name: 'Reviewer 1', role: AgentRole.REVIEWER, state: AgentState.IDLE, runnerId: 'studio', harness: 'claude', startedAt: at(31), lastOutputAt: at(20) });
    server.save(WorkService.method.watchTasks, { id: 'phone-status-review-task', projectId: id, sprintId: 'phone-status-sprint', number: 13, label: 'LS-A03-13', title: 'Review phone answers', kind: TaskKind.REVIEW, state: TaskState.DONE, seriesId: 'phone-status-review', round: 1, holderAgentId: 'phone-status-reviewer', verdict: ReviewVerdict.PASS, grade: 9, commit: 'b'.repeat(40), summary: 'The phone answer observation passed.', history: [{ kind: TaskEventKind.FINISHED, at: at(20), agentId: 'phone-status-reviewer', outcome: TaskOutcome.COMPLETE, commit: 'b'.repeat(40) }] });
    server.change(WorkService.method.watchSprints, 'phone-status-sprint', { taskCounts: { done: 2 } });
    server.save(WorkService.method.watchReviews, { id: 'phone-status-review', projectId: id, sprintId: 'phone-status-sprint', kind: ReviewSeriesKind.PRODUCT, state: ReviewSeriesState.CLEAN, rounds: [{ number: 1, openedAt: at(30), closedAt: at(20) }] });
    server.save(ActionService.method.watchActionRuns, { id: 'phone-status-run', projectId: id, branch: 'feature/phone', path: '.github/workflows/phone.yml', name: 'Phone checks', commit: 'a'.repeat(40), role: ActionRole.FULL_RUN, state: RunState.PASSED, createdAt: at(8), startedAt: at(8), endedAt: at(5), jobs: [{ id: 'phone-verify', name: 'Verify phone answers', state: RunState.PASSED, steps: [{ name: 'Check phone answer confirmation', state: RunState.PASSED }] }] });
  }
  if (screen === 'finished') server.answer(ActionService.method.readActionLog, ({ runId, offset }) => {
    if (runId !== 'phone-status-run') throw new ConnectError('Another sample owns this log.', Code.Unimplemented);
    const data = new TextEncoder().encode('Phone answer confirmation passed.\n');
    return { data: data.slice(Number(offset)), size: BigInt(data.length) };
  });
  if (screen === 'center' && state === 'loading') {
    localStorage.setItem('lgtm-mock:repoCenterOrder', JSON.stringify(['commits']));
    server.answer(GitService.method.listCommits, async (_, { signal }) => { await new Promise<void>(resolve => signal.addEventListener('abort', () => resolve(), { once: true })); return {}; });
  }
  if (state === 'loading' && screen !== 'center') {
    const method = screen === 'review' ? WorkService.method.watchReviews : WorkService.method.watchProjectStages;
    server.use(router => { router.rpc(method as any, async function* (_, { signal }) { await new Promise<void>(resolve => { if (signal.aborted) resolve(); else signal.addEventListener('abort', () => resolve(), { once: true }); }); }); return [method]; });
  }
}
