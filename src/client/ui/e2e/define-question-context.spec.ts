import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { RequestService, RequestState } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { PhaseScope, WorkService } from '@lgtm/api/work';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const machine = { id: 'builder', name: 'Build machine', state: RunnerState.ONLINE };
const folder = { id: 'folder', runnerId: machine.id, resolvedPath: '/fixture/reports' };
const repo = { id: 'reports', name: 'Reports', folders: [folder] };
const project = { id: 'weekly', name: 'Weekly reports', repositoryId: repo.id, folderId: folder.id, runnerId: machine.id, leadAgentId: 'lead' };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE };
const title = 'Which release should carry the report?';
const background = 'Weekly reports already exist in the dashboard.';
const impact = 'The release sets when readers see the report.';
const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

test.use({ ignoreHTTPSErrors: true });

test('a question from 1 Define appears in Questions with its background and impact', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    const server = await serveAgentServer({
      pageOrigin: web.origin, tls: true,
      routes(router) {
        router.rpc(SessionService.method.getServer, () => ({
          product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
          services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, RequestService.typeName],
        }));
        router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { runners: [machine] } } };
          await untilAborted(signal);
        });
        router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { repositories: [repo] } } };
          await untilAborted(signal);
        });
        router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { projects: [project] } } };
          await untilAborted(signal);
        });
        router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { agents: [lead] } } };
          await untilAborted(signal);
        });
        router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { choices: [] } } };
          await untilAborted(signal);
        });
        router.rpc(WorkService.method.getWorkflow, () => ({ workflow: {
          version: 1, name: 'Build loop', phases: [{ id: 'define', name: '1 Define', scope: PhaseScope.PROJECT, first: true }],
        } }));
        router.rpc(WorkService.method.watchProjectStages, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { stages: [{
            id: project.id, phaseId: 'define', endResult: { revision: 1, statements: [{ number: 1, text: 'Readers see a weekly report.' }] },
          }] } } };
          await untilAborted(signal);
        });
        router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { requests: [{
            id: 'release-question', agentId: lead.id, projectId: project.id, runnerId: machine.id, state: RequestState.OPEN,
            statement: 1, body: { case: 'question', value: { questions: [{ text: title, background, impact, ownText: true }] } },
          }] } } };
          await untilAborted(signal);
        });
        router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { settings: [] } } };
          await untilAborted(signal);
        });
      },
    });
    try {
      const allowed = new Set([web.origin, server.origin]);
      await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
      await page.goto(`${web.origin}/#/p/${project.id}/questions`);
      const list = page.getByRole('navigation', { name: 'Questions and approvals of this project' });
      await list.getByRole('link', { name: new RegExp(title.slice(0, -1)) }).click();
      const doc = page.getByRole('article', { name: title });
      await expect(doc.getByRole('heading', { name: 'Background', exact: true })).toBeVisible();
      await expect(doc.getByText(background, { exact: true })).toBeVisible();
      await expect(doc.getByRole('heading', { name: 'Impact', exact: true })).toBeVisible();
      await expect(doc.getByText(impact, { exact: true })).toBeVisible();
      await expect(doc.getByRole('link', { name: '1. Readers see a weekly report.' })).toBeVisible();
    } finally {
      await server.stop();
    }
  } finally {
    await web.stop();
  }
});
