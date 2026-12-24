import { WEB_CONTRACT } from '@lgtm/api/revision';
import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentFilesService, RepositoryFileDecision } from '@lgtm/api/agent_files';
import { AgentRole, AgentService, AgentState, ThreadItemKind, ThreadNoteKind } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { RequestSchema, RequestService, RequestState } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { SprintLane, WorkService } from '@lgtm/api/work';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const machine = { id: 'leftovers-machine', name: 'Studio', state: RunnerState.ONLINE };
const folder = { id: 'leftovers-folder', runnerId: machine.id, resolvedPath: '/fixture/leftovers' };
const repository = { id: 'leftovers-repo', name: 'Board tools', folders: [folder] };
const project = { id: 'leftovers-project', name: 'Board filters', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id, leadAgentId: 'leftovers-lead' };
const lead = { id: project.leadAgentId, projectId: project.id, runnerId: machine.id, name: 'Project lead', role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const sprint = { id: 'leftovers-sprint', projectId: project.id, label: '1', name: 'Filter the board', lane: SprintLane.IN_PROGRESS };
const task = { id: 'leftovers-task', projectId: project.id, sprintId: sprint.id, label: '1.1', title: 'Add the phase filter' };
const asked = timestampFromMs(Date.now());
const question = 'Should the board remember the active filter?';
const fallback = 'Should the filter match partial names?';
const unrelated = 'What name should the board use?';
const pendingFile = "Let agents use this repository's instructions file?";
const root = `/p/${project.id}`;
const exact = { exact: true };

function request(id: string, title: string, links: MessageInitShape<typeof RequestSchema> = {}) {
  return create(RequestSchema, {
    id, projectId: project.id, agentId: lead.id, runnerId: machine.id, state: RequestState.OPEN, askedAt: asked,
    body: { case: 'question', value: { questions: [{ text: title }] } }, ...links,
  });
}

const still = <T>(frame: T) => async function* (_: unknown, { signal }: { signal: AbortSignal }) {
  yield frame;
  if (!signal.aborted) await new Promise<void>((resolve) => signal.addEventListener('abort', () => resolve(), { once: true }));
};

const webTest = test.extend<{ fixture: { url: (path: string) => string; decisions: string[] } }>({
  fixture: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    let waiting = true;
    const decisions: string[] = [];
    const sha = (n: number) => new Uint8Array(32).fill(n);
    const server = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
      router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, RequestService.typeName, WorkService.typeName, AgentFilesService.typeName] }));
      router.rpc(RunnerService.method.watchRunners, still({ change: { case: 'all', value: { runners: [machine] } } }));
      router.rpc(ProjectService.method.watchRepositories, still({ change: { case: 'all', value: { repositories: [repository] } } }));
      router.rpc(ProjectService.method.watchProjects, still({ change: { case: 'all', value: { projects: [project] } } }));
      router.rpc(AgentService.method.watchAgents, still({ change: { case: 'all', value: { agents: [lead] } } }));
      router.rpc(AgentService.method.watchThread, still({ change: { case: 'all', value: { threadRevision: 1n, items: [
        { number: 1n, kind: ThreadItemKind.NOTE, content: { case: 'note', value: { kind: ThreadNoteKind.SETUP_RENEWED } } },
        { number: 2n, kind: ThreadItemKind.NOTE, content: { case: 'note', value: { kind: ThreadNoteKind.SIGN_IN_REMOVED } } },
      ] } } }));
      router.rpc(WorkService.method.getWorkflow, () => ({ workflow: { version: 1 } }));
      router.rpc(WorkService.method.watchSprints, still({ change: { case: 'all', value: { sprints: [sprint] } } }));
      router.rpc(WorkService.method.watchTasks, still({ change: { case: 'all', value: { tasks: [task] } } }));
      router.rpc(WorkService.method.watchProjectStages, still({ change: { case: 'all', value: { stages: [
        { id: project.id, endResult: { revision: 1, statements: [{ number: 1, text: 'The board groups sprints by phase.' }, { number: 2, text: 'The board has a phase filter.' }] } },
      ] } } }));
      router.rpc(RequestService.method.watchRequests, still({ change: { case: 'all', value: { requests: [
        request('leftovers-linked', question, { taskId: task.id, sprintId: sprint.id, statement: 2, recommendation: 'Remember the filter.' }),
        request('leftovers-task-only', fallback, { taskId: task.id }),
        request('leftovers-unrelated', unrelated),
      ] } } }));
      router.rpc(AgentFilesService.method.listRepositoryFileApprovals, () => ({ approvals: [
        { name: 'CLAUDE.md', sha256: sha(1), text: 'Run the unit tests.', decision: RepositoryFileDecision.APPROVED, decidedAt: asked },
        { name: 'CLAUDE.md', sha256: sha(2), text: 'Run the browser tests.', decision: waiting ? RepositoryFileDecision.WAITING : RepositoryFileDecision.APPROVED, seenAt: asked },
      ] }));
      router.rpc(AgentFilesService.method.approveRepositoryFile, (body) => {
        decisions.push(`${body.repositoryId}:${body.sha256[0]}`);
        waiting = false;
        return {};
      });
    } });
    try {
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
      await use({ url: (path) => `${web.origin}/#${path}`, decisions });
    } finally {
      await server.stop();
      await web.stop();
    }
  },
});
webTest.use({ ignoreHTTPSErrors: true });

webTest('the sprint lists requests attached directly and by task, and the end result links questions at their statement', async ({ page, fixture }) => {
  await page.goto(fixture.url(`${root}/sprint/${sprint.id}`));
  const requests = page.getByRole('tabpanel', { name: 'Requests', ...exact });
  await expect(requests.getByText(question, exact)).toBeVisible();
  await expect(requests.getByText(fallback, exact)).toBeVisible();
  await expect(requests.getByText(unrelated, exact)).toHaveCount(0);
  // The recommendation is one of the choices. It is marked, and nothing is chosen in advance.
  const recommended = requests.getByRole('radio', { name: /^Remember the filter\..*Recommended/ });
  await expect(recommended).toBeVisible();
  await expect(recommended).not.toBeChecked();

  await page.goto(fixture.url(`/r/${repository.id}/center`));
  await page.getByRole('link', { name: /1 question about the end result/ }).click();
  const statement = page.locator(`#mc-st-${project.id}-2`);
  const related = statement.getByRole('link', { name: question, ...exact });
  await expect(related).toHaveAttribute('href', /req=leftovers-linked$/);
  await expect(page.locator(`#mc-st-${project.id}-1`).getByRole('link', { name: question, ...exact })).toHaveCount(0);
});

webTest('Home shows a waiting repository file, its text and diff, and removes it after approval', async ({ page, fixture }) => {
  await page.goto(fixture.url('/home'));
  const row = page.getByRole('row').filter({ hasText: pendingFile });
  await row.getByRole('button', { name: `Show ${pendingFile}`, ...exact }).click();
  await expect(page.getByText('Run the browser tests.', exact)).toBeVisible();
  const diff = page.getByLabel('Difference of CLAUDE.md from the approved text', exact);
  await expect(diff.locator('[data-kind="del"]')).toHaveText('- Run the unit tests.');
  await expect(diff.locator('[data-kind="add"]')).toHaveText('+ Run the browser tests.');
  await page.getByRole('button', { name: 'Approve', ...exact }).click();
  await expect(row).toHaveCount(0);
  expect(fixture.decisions).toEqual([`${repository.id}:2`]);
});

webTest('the conversation renders distinct notes for a renewed setup and a removed sign-in', async ({ page, fixture }) => {
  await page.goto(fixture.url(`${root}/conversation/${lead.id}`));
  await expect(page.getByText('The agent started again with the new setup.', exact)).toBeVisible();
  await expect(page.getByText(/sign-in was removed/i)).toBeVisible();
});
