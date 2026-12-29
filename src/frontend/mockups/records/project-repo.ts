import type { StudioServer } from '../host/runtime';
import { Code, ConnectError } from '@connectrpc/connect';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { FileService, RepositorySetupRead } from '@lgtm/api/checkouts';
import { ProjectService, RepositorySetupState, CloneFailureReason } from '@lgtm/api/projects';
import { AgentService } from '@lgtm/api/agents';
import { SignInService, SignInMachineState } from '@lgtm/api/signins';
import { TestService, TestRunState, TestScope, TestLegState, TestDefinitionSource, TestResultOutcome } from '@lgtm/api/tests';
import { AgentFilesService } from '@lgtm/api/agent_files';
import { ConnectionService } from '@lgtm/api/connections';
import { ChatService, ChatScope } from '@lgtm/api/chats';
import { WorkService } from '@lgtm/api/work';
const at = () => timestampFromMs(Date.now() - 60000);
const unsupported = () => { throw new ConnectError('Outside the repository sample.', Code.Unimplemented); };
const wait = (signal: AbortSignal) => new Promise<void>(resolve => { if (signal.aborted) resolve(); else signal.addEventListener('abort', () => resolve(), { once: true }); });
const inventory = () => ({ head: 'c'.repeat(40), branch: 'master', setupRead: RepositorySetupRead.VALID, summary: 'The sample console workspace.', files: 11, studioWorkflows: ['.github/workflows/check.yml', '.github/workflows/publish.yml'].map(path => ({ path })), languages: ['TypeScript'], localImportDelivery: true });
const run = () => { const finished = Date.now() - 60000; return ({ id: 'repo-full-run', repositoryId: 'lgtm', scope: TestScope.ALL, commit: 'c'.repeat(40), state: TestRunState.PASSED, createdAt: timestampFromMs(finished - 3000), finishedAt: timestampFromMs(finished), items: 4, itemsDone: 4, testMilliseconds: 800n, wallMilliseconds: 3000n, legs: [{ suiteKey: 'console', os: 'linux', state: TestLegState.PASSED, items: 4, testMilliseconds: 800n }] }); };
const definition = (strict = true) => JSON.stringify({ suites: [{ key: 'console', kind: 'command', paths: ['package.json', 'src/**'], command: { list: "printf '%s\\n' src/app.ts src/state.ts src/routes.ts src/theme.ts", run: strict ? 'node --experimental-strip-types --check {item}' : 'node --experimental-strip-types --no-warnings --check {item}' } }] });
const results = () => ['src/app.ts', 'src/state.ts', 'src/routes.ts', 'src/theme.ts'].map(item => ({ suiteKey: 'console', os: 'linux', item, outcome: TestResultOutcome.PASSED, durationMilliseconds: 200, runnerId: 'studio' }));
// The failed run uses uncommitted edits after commit c, before the later passing run.
const failedRun = () => { const finished = Date.now() - 60 * 60000; return ({ ...run(), id: 'repo-failed-run', commit: 'c'.repeat(40), withChanges: true, state: TestRunState.FAILED, createdAt: timestampFromMs(finished - 3000), finishedAt: timestampFromMs(finished), itemsFailed: 1, legs: [{ suiteKey: 'console', os: 'linux', state: TestLegState.FAILED, items: 4, itemsFailed: 1, testMilliseconds: 800n }] }); };
const failedResults = () => results().map(row => row.item === 'src/state.ts' ? { ...row, outcome: TestResultOutcome.FAILED, output: 'src/state.ts:1\nexport const initialState = { selectedProject: ; };\nSyntaxError: Unexpected token' } : row);
export function add(server: StudioServer) {
  const repository = server.list<any>(ProjectService.method.watchRepositories).find(r => r.id === 'lgtm');
  if (!repository.remote) server.change(ProjectService.method.watchRepositories, 'lgtm', { remote: 'https://example.com/sample-studio/console.git' });
  const pulls = [
    { target: { repositoryId: 'lgtm', repository: 'sample-studio/console', number: 24, head: 'a'.repeat(40), base: 'c'.repeat(40) }, title: 'Review feature/console navigation and selection', author: 'Maya Okafor', baseBranch: 'master', draft: false },
    { target: { repositoryId: 'lgtm', repository: 'sample-studio/console', number: 23, head: 'b'.repeat(40), base: 'c'.repeat(40) }, title: 'Remember the selected project', author: 'Builder 1', baseBranch: 'master', draft: true },
  ];
  const reviews: { number: number; body: string; event: string; reviewUrl: string }[] = [];
  const targetOf = (target: any) => pulls.find(p => target?.repositoryId === 'lgtm' && target.repository === p.target.repository && target.number === p.target.number && target.head === p.target.head && target.base === p.target.base);
  server.answer(ConnectionService.method.listGitHubPulls, ({ repositoryId }) => { if (repositoryId !== 'lgtm') return unsupported(); return { pulls, more: false }; });
  server.answer(ConnectionService.method.prepareGitHubReview, ({ target }) => {
    const pull = targetOf(target); if (!pull) return unsupported();
    const evidence = [
      { filename: 'src/state.ts', patch: '-export const initialState = { selectedProject: null };\n+export const initialState = { selectedProject: "console" };' },
      { filename: 'package.json', patch: '-{"name":"sample-console","private":true}\n+{"name":"sample-console","private":true,"version":"0.1.0"}' },
      ...(pull.target.number === 24 ? [
        { filename: 'src/routes.ts', patch: '-export const projectTabs = ["Files", "Git", "Status"];\n+export const projectTabs = ["Files", "Git", "Status", "Messages"];' },
        { filename: 'docs/decisions.md', patch: '+Use the same tabs for every project.' },
        { filename: 'assets/README.md', patch: '-Local illustrations belong here.\n+Keep illustrations beside the interface.' },
      ] : []),
    ];
    return { totalFiles: evidence.length, includedFiles: evidence.length, checkedOutFiles: 0, evidence: JSON.stringify(evidence) };
  });
  server.answer(ConnectionService.method.submitGitHubReview, ({ target, confirmed, body, event }) => {
    const pull = targetOf(target); if (!pull) return unsupported();
    if (!confirmed || !['APPROVE', 'COMMENT'].includes(event) || pull.draft && event === 'APPROVE') throw new ConnectError('Confirm a permitted sample review.', Code.InvalidArgument);
    const reviewUrl = 'https://example.com/sample-studio/console/pull/' + pull.target.number + '#pullrequestreview-' + (reviews.length + 1);
    reviews.push({ number: pull.target.number, body, event, reviewUrl });
    return { reviewUrl };
  });
  // The review dialog starts without an earlier global reviewer conversation.
  server.answer(ChatService.method.listChats, ({ scope, projectId, repositoryId }) => { if (scope !== ChatScope.GLOBAL || projectId || repositoryId) return unsupported(); return { chats: [] }; });
  server.answer(ProjectService.method.readBaseBranch, ({ repositoryId }) => { if (repositoryId !== 'lgtm') return unsupported(); return { commits: [
    { commit: 'c'.repeat(40), subject: 'Keep the application entry and shared state', author: 'Build lead', committedAt: timestampFromMs(Date.now() - 90 * 60000) },
    { commit: 'd'.repeat(40), subject: 'Document the navigation decisions', author: 'Maya Okafor', committedAt: timestampFromMs(Date.now() - 180 * 60000) },
    { commit: 'e'.repeat(40), subject: 'Start the console workspace', author: 'Project lead', committedAt: timestampFromMs(Date.now() - 240 * 60000) }
  ] }; });
  // The standing notice reads the machine's observed state, not just harness availability.
  for (const signIn of server.list<any>(SignInService.method.watchSignIns)) server.change(SignInService.method.watchSignIns, signIn.id, { machines: signIn.machines.map((m: any) => ({ ...m, state: SignInMachineState.WORKS, checkedAt: at() })) });
  server.answer(FileService.method.repositorySetup, ({ checkout, action }) => {
    if (checkout?.place.case !== 'folderId' || !['lgtm-studio', 'lgtm-buildbox'].includes(checkout.place.value)) return unsupported();
    if (action) return unsupported();
    return { mainCheckout: true, state: 'ready', commit: 'c'.repeat(40), summary: inventory().summary, inventory: inventory() };
  });
  server.save(TestService.method.watchTestRuns, { ...run(), projectId: undefined, agentId: undefined });
  server.answer(TestService.method.getTestSettings, ({ repositoryId }) => {
    if (repositoryId !== 'lgtm') return unsupported();
    return { definition: definition(), source: TestDefinitionSource.FILE, fullRun: 'request', proposals: [], budgets: [{ suiteKey: 'console', testBudgetSeconds: 20, suiteBudgetSeconds: 300, exceptions: [] }] };
  });
  server.answer(TestService.method.getTestTrend, ({ repositoryId }) => { if (repositoryId !== 'lgtm') return unsupported(); return { points: server.list<any>(TestService.method.watchTestRuns).filter(row => row.repositoryId === repositoryId && row.scope === TestScope.ALL && row.finishedAt).map(row => ({ runId: row.id, finishedAt: row.finishedAt, testMilliseconds: row.testMilliseconds, wallMilliseconds: row.wallMilliseconds, state: row.legs[0].state })).reverse() }; });
  server.answer(TestService.method.getTestRun, ({ runId }) => { if (runId !== 'repo-full-run') return unsupported(); return { run: run(), failed: [], slowest: results().slice(0, 3), overBudget: [] }; });
  server.answer(TestService.method.listTestResults, ({ runId }) => { if (runId !== 'repo-full-run') return unsupported(); return { results: results() }; });
  server.save(AgentFilesService.method.watchLevel, { id: 'lgtm-level', repositoryId: 'lgtm', projectId: undefined, revision: 1n, text: 'Keep the repository guide beside the source.', documents: [{ harness: 'claude', text: '{}', mode: 1 }], skills: [], supportsSkillRoles: true });
}
export function repoState(server: StudioServer, screen: string, state: string) {
  if (screen === 'not-set-up' || screen === 'center' && ['start-import', 'importing', 'finish-setup'].includes(state)) {
    const ids = new Set(server.list<any>(ProjectService.method.watchProjects).filter(p => p.repositoryId === 'lgtm').map(p => p.id));
    for (const p of ids) server.remove(ProjectService.method.watchProjects, p);
    for (const a of server.list<any>(AgentService.method.watchAgents)) if (ids.has(a.projectId)) server.remove(AgentService.method.watchAgents, a.id);
    for (const method of [WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchTeams])
      for (const row of server.list<any>(method)) if (ids.has(row.projectId)) server.remove(method, row.id);
    server.remove(TestService.method.watchTestRuns, 'repo-full-run');
  }
  if (screen === 'not-set-up') {
    if (state === 'unknown-repository') { server.remove(ProjectService.method.watchRepositories, 'lgtm'); return; }
    server.change(ProjectService.method.watchRepositories, 'lgtm', { folders: [], cloneLink: 'https://forge.invalid/sample/console.git', setup: state === 'form' ? undefined : { runnerId: 'studio', state: state === 'setting-up' ? RepositorySetupState.CLONING : RepositorySetupState.FAILED, failure: state === 'failed' ? CloneFailureReason.CLONE_FAILED : CloneFailureReason.UNSPECIFIED, startedAt: at() } });
  }
  if (['center', 'setup'].includes(screen)) {
    if (state === 'no-agent') server.remove(AgentService.method.watchAgents, 'talk-canonical');
    if (['reading', 'scan-failed', 'error', 'start-import', 'importing', 'finish-setup'].includes(state)) server.answer(FileService.method.repositorySetup, async ({ checkout, action }, { signal }) => {
      if (checkout?.place.case !== 'folderId' || !['lgtm-studio', 'lgtm-buildbox'].includes(checkout.place.value)) return unsupported();
      if (action) return unsupported();
      if (state === 'reading') { await wait(signal); return {}; }
      if (['scan-failed', 'error'].includes(state)) throw new ConnectError('The sample checkout could not be read.', Code.Unavailable);
      return { ...(state !== 'importing' && { mainCheckout: true }), state: state === 'importing' ? 'importing' : state === 'finish-setup' ? 'committed' : '', directImport: true, activeImportProjectId: state === 'importing' ? 'importlgtm' : '', commit: state === 'finish-setup' ? 'c'.repeat(40) : '', inventory: state === 'start-import' ? { ...inventory(), summary: '', setupRead: RepositorySetupRead.MISSING } : inventory() };
    });
  }
  if (screen === 'center' && state === 'importing') server.change(ProjectService.method.watchProjects, 'importlgtm', { name: 'Import lgtm-studio', repositoryId: 'lgtm', folderId: 'lgtm-studio', mergeTarget: 'master' });
  if (screen === 'tests') {
    if (state === 'run-detail') {
      server.save(TestService.method.watchTestRuns, failedRun());
      server.answer(TestService.method.getTestRun, ({ runId }) => {
        if (runId === 'repo-full-run') return { run: run(), failed: [], slowest: results().slice(0, 3), overBudget: [] };
        if (runId !== 'repo-failed-run') return unsupported();
        return { run: failedRun(), failed: failedResults().filter(row => row.outcome === TestResultOutcome.FAILED), slowest: failedResults().slice(0, 3), overBudget: [] };
      });
      server.answer(TestService.method.listTestResults, ({ runId }) => { if (runId === 'repo-full-run') return { results: results() }; if (runId !== 'repo-failed-run') return unsupported(); return { results: failedResults() }; });
    }
    if (state === 'reading') server.use(router => {
      router.rpc(TestService.method.watchTestRuns, async function* (_request, { signal }) { await wait(signal); });
      return [TestService.method.watchTestRuns];
    });
    if (['empty', 'reading'].includes(state)) server.remove(TestService.method.watchTestRuns, 'repo-full-run');
    if (state === 'reading') server.answer(TestService.method.getTestSettings, async ({ repositoryId }, { signal }) => { if (repositoryId !== 'lgtm') return unsupported(); await wait(signal); return {}; });
    if (state === 'proposals-budgets') server.answer(TestService.method.getTestSettings, ({ repositoryId }) => { if (repositoryId !== 'lgtm') return unsupported(); return { definition: definition(), source: TestDefinitionSource.FILE, proposals: [{ id: 'repo-proposal', definition: definition(false), sha256: 'b'.repeat(64), seenAt: at(), runId: 'repo-full-run' }], budgets: [{ suiteKey: 'console', testBudgetSeconds: 20, suiteBudgetSeconds: 300, exceptions: [] }] }; });
  }
  if (screen === 'board' && state === 'empty') {
    server.set(WorkService.method.watchSprints, []);
    server.set(WorkService.method.watchTasks, []);
  }
  if (screen === 'agent-files' && state === 'empty') server.save(AgentFilesService.method.watchLevel, { id: 'lgtm-level', repositoryId: 'lgtm', projectId: undefined, revision: 1n, text: '', documents: [], skills: [], supportsSkillRoles: true });
}
