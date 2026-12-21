// The project watch and AnswerRequest can finish in either order.
// Only the owner who approved the proposal should be sent to Define.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, ThreadItemKind } from '@lgtm/api/agents';
import { FileService, RepositorySetupRead } from '@lgtm/api/checkouts';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { RequestAnswerer, RequestOutcome, RequestService, RequestState, type RequestSchema } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { PhaseScope, WorkService } from '@lgtm/api/work';
import { expect } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';

const machine = { id: 'build', name: 'Build machine', state: ClientState.ONLINE };
const folder = { id: 'folder', clientId: machine.id, resolvedPath: '/fixture/sample' };
const repo = { id: 'sample', name: 'Sample', folders: [folder] };
const survey = {
  id: 'survey', name: 'Sample', repositoryId: repo.id, folderId: folder.id, clientId: machine.id,
  leadAgentId: 'survey-agent', kind: ProjectKind.REPOSITORY,
};
const source = {
  id: survey.leadAgentId, projectId: survey.id, clientId: machine.id, role: AgentRole.REPOSITORY_AGENT,
  state: AgentState.IDLE, harness: 'claude', name: 'Import agent', threadRevision: 2n,
};
const items = ['Identify existing design sources', 'Create screens with sample data', 'Save the repository setup'];
const project = {
  ...survey, id: 'import-work', name: 'Import Sample', kind: ProjectKind.WORK, leadAgentId: 'import-lead',
  importRequestId: 'owner-proposal', importSourceAgentId: source.id, importDeliverables: items,
  goal: 'The owner approved the import project. Continue the import conversation here as the import lead. Begin Define with these proposed deliverables:\n\n- ' + items.join('\n- '), branch: 'import-sample',
};
const lead = {
  ...source, id: project.leadAgentId, name: 'Import lead', role: AgentRole.PROJECT_LEAD,
  projectId: project.id, threadRevision: 0n, state: AgentState.STARTING,
};
const pending = {
  id: project.importRequestId, agentId: source.id, projectId: survey.id, clientId: machine.id, turn: 1n, threadItem: 2n,
  state: RequestState.OPEN, askedAt: timestampFromMs(Date.now()),
  body: { case: 'question', value: { questions: [{
    header: 'Import project', ownText: true,
    text: 'Proposed deliverables\n\n• ' + items.join('\n• ') + '\n\nWould you like to start the project?',
    options: [
      { label: 'Start import project', description: 'Start an import lead in a separate worktree and define the requirements.' },
      { label: 'Not now', description: 'Keep the repository available without starting a project.' },
    ],
  }] } },
} satisfies MessageInitShape<typeof RequestSchema>;
const closed = {
  ...pending, state: RequestState.CLOSED, outcome: RequestOutcome.ANSWERED, closedAt: timestampFromMs(Date.now()),
  answer: { by: RequestAnswerer.OWNER, answer: { case: 'answers', value: { answers: [{ options: [0] }] } } },
} satisfies MessageInitShape<typeof RequestSchema>;

test.use({ ignoreHTTPSErrors: true });

for (const first of ['answer', 'project']) {
  test('approving an import in the composer opens Define when the ' + first + ' arrives first', async ({ page, website }, info) => {
    const web = await serveWebsite(website);
    const projects = controlledAgentWatch(ProjectService.method.watchProjects);
    const agents = controlledAgentWatch(AgentService.method.watchAgents);
    const requests = controlledAgentWatch(RequestService.method.watchRequests);
    const answer = controlledAgentUnary(RequestService.method.answerRequest);
    try {
      const server = await serveAgentServer({
        pageOrigin: web.origin, tls: true,
        routes(router) {
          for (const route of [projects, agents, requests, answer]) route.register(router);
          router.rpc(SessionService.method.getServer, () => ({
            product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
            services: [FileService.typeName, ProjectService.typeName, AgentService.typeName, RequestService.typeName, WorkService.typeName],
          }));
          router.rpc(FileService.method.repositorySetup, () => ({
            state: 'ready', summary: 'Survey of the repository', agentState: 'idle',
            inventory: { head: 'b'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.MISSING },
          }));
          router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
            yield { change: { case: 'all', value: { clients: [machine] } } };
            await untilAborted(signal);
          });
          router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
            yield { change: { case: 'all', value: { repositories: [repo] } } };
            await untilAborted(signal);
          });
          router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
            yield { change: { case: 'all', value: { choices: [] } } };
            await untilAborted(signal);
          });
          router.rpc(AgentService.method.watchThread, async function* ({ agentId }, { signal }) {
            yield { change: { case: 'all', value: agentId === source.id ? { threadRevision: 2n, items: [
              { number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT, content: { case: 'text', value: 'The survey is complete.' } },
              { number: 2n, turn: 1n, threadRevision: 2n, kind: ThreadItemKind.REQUEST, requestId: pending.id },
            ] } : { threadRevision: 0n, items: [] } } };
            await untilAborted(signal);
          });
          router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
            yield { change: { case: 'all', value: { settings: [] } } };
            await untilAborted(signal);
          });
          router.rpc(WorkService.method.getWorkflow, () => ({ workflow: {
            version: 1, name: 'Import', phases: [{ id: 'define', name: '1 Define', scope: PhaseScope.PROJECT, first: true }],
          } }));
          router.rpc(WorkService.method.watchProjectStages, async function* ({ projectId }, { signal }) {
            yield { change: { case: 'all', value: { stages: !projectId || projectId === project.id ? [{
              id: project.id, phaseId: 'define', endResult: { revision: 1,
                statements: items.map((text, index) => ({ number: index + 1, text })),
                nextSteps: 'Review the requirements with the import lead, then approve the deliverables.',
              },
            }] : [] } } };
            await untilAborted(signal);
          });
        },
      });
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', route => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript(origin => localStorage.setItem('lgtm:server', origin), server.origin);
        const start = web.origin + '/#/r/' + repo.id;
        await page.goto(start);
        await expect.poll(() => projects.attempts.length).toBeGreaterThan(0);
        projects.attempts.at(-1)!.send({ change: { case: 'all', value: { projects: [survey] } } });
        await expect.poll(() => agents.attempts.length).toBeGreaterThan(0);
        agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [source] } } });
        await expect.poll(() => requests.attempts.length).toBeGreaterThan(0);
        requests.attempts.at(-1)!.send({ change: { case: 'all', value: { requests: [pending] } } });
        if (info.project.name === 'phone') await page.getByRole('button', { name: 'Show the conversation with the repository agent' }).click();
        const dock = page.locator('[data-waiting-dock] #req-' + pending.id);
        const send = dock.getByRole('button', { name: 'Send answer' });
        await expect(send).toBeDisabled();
        await dock.getByRole('radio', { name: /Start import project/ }).check();
        await send.click();
        await expect.poll(() => answer.calls.length).toBe(1);
        const call = answer.calls[0]!;
        expect(call.body.requestId).toBe(pending.id);
        expect(call.body.answer).toMatchObject({ case: 'answers', value: { answers: [{ options: [0] }] } });

        const deliverProject = () => {
          projects.attempts.at(-1)!.send({ change: { case: 'saved', value: project } });
          agents.attempts.at(-1)!.send({ change: { case: 'saved', value: lead } });
        };
        const confirm = () => {
          call.reply({ request: closed });
          requests.attempts.at(-1)!.send({ change: { case: 'saved', value: closed } });
        };
        if (first === 'answer') {
          confirm();
          await expect(dock).toHaveCount(0);
          await expect(page).toHaveURL(start);
          deliverProject();
        } else {
          deliverProject();
          if (info.project.name === 'phone') {
            await page.getByRole('button', { name: 'Open navigation' }).click();
            await page.getByRole('button', { name: 'Expand Sample' }).click();
          }
          await expect(page.locator('a[href*="/p/' + project.id + '/"]').first()).toBeAttached();
          if (info.project.name === 'phone') await page.keyboard.press('Escape');
          await expect(page).toHaveURL(start);
          confirm();
        }
        await expect(page).toHaveURL(web.origin + '/#/p/' + project.id + '/end-result');
        const doc = page.getByRole('complementary', { name: 'Import requirements' });
        await expect(doc.getByRole('heading', { name: 'Import requirements' })).toBeVisible();
        await expect(doc).toHaveAttribute('aria-busy', 'false');
        await expect(doc.getByRole('heading', { name: 'Deliverables', exact: true })).toBeVisible();
        await expect(doc.locator('.mc-sts > li')).toContainText(items);
        await expect(doc.locator('.mc-goal .mc-scope li')).toHaveText(items);
        const instructions = doc.locator('.mc-goal details');
        await expect(instructions.locator('p')).toBeHidden();
        await instructions.locator('summary').click();
        await expect(instructions.locator('p')).toContainText('Continue the import conversation');
        await expect(instructions.locator('li')).toHaveText(items);
        await expect(doc.getByRole('button', { name: 'Approve requirements and start import' })).toBeEnabled();
        // The survey is complete. A portable setup is still optional until a commit exists.
        await page.goto(web.origin + '/#/r/' + repo.id + '/settings/import');
        await expect(page.getByLabel('Repository summary', { exact: true })).toHaveValue('Survey of the repository');
        await expect(page.getByRole('button', { name: 'Commit setup', exact: true })).toBeEnabled();
        expect(answer.calls).toHaveLength(1);
      } finally { await server.stop(); }
    } finally { await web.stop(); }
  });
}
