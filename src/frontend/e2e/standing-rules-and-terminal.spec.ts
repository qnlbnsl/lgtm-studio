import { WEB_CONTRACT } from '@lgtm/api/revision';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, ThreadItemKind } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { RequestAction, RequestAnswerer, RequestDecision, RequestOutcome, RequestService, RequestState } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const machine = { id: 'rule-machine', name: 'Rules machine', state: ClientState.ONLINE, agentLimit: 4 };
const folder = { id: 'rule-folder', clientId: machine.id, resolvedPath: '/fixture/rules' };
const repository = { id: 'rule-repo', name: 'Rules repository', folders: [folder] };
const project = { id: 'rule-project', name: 'Rules project', leadAgentId: 'rule-lead', repositoryId: repository.id, folderId: folder.id, clientId: machine.id };
const lead = {
  id: project.leadAgentId, name: 'Project lead', projectId: project.id, clientId: machine.id, role: AgentRole.PROJECT_LEAD,
  harness: 'codex', state: AgentState.WORKING, activeTurn: 1n, threadRevision: 3n,
};

const created = '2026-12-05T15:30:00.000Z';
const time = timestampFromMs(Date.parse(created));
const command = {
  id: 'command-rule', projectId: project.id, allow: true, createdAt: time,
  match: { action: RequestAction.EXECUTE, match: { case: 'command' as const, value: 'go test ./example' } },
};
const restricted = {
  id: 'folder-rule', projectId: project.id, allow: false, createdAt: time,
  match: { action: RequestAction.EDIT, match: { case: 'folder' as const, value: 'fixtures/golden' } },
};
const answered = (index: number, allow: boolean, inTerminal?: boolean) => ({
  id: 'answered-' + index, agentId: lead.id, projectId: project.id, clientId: machine.id, turn: 1n,
  threadItem: BigInt(index), askedAt: time, closedAt: time, state: RequestState.CLOSED,
  body: { case: 'permission' as const, value: {
    action: RequestAction.EXECUTE, title: 'Check the fixtures',
    subject: { case: 'command' as const, value: 'make check-' + index },
  } },
  outcome: allow ? RequestOutcome.ALLOWED : RequestOutcome.DENIED,
  answer: { by: RequestAnswerer.OWNER, inTerminal, answer: {
    case: 'decision' as const, value: allow ? RequestDecision.ALLOW : RequestDecision.DENY,
  } },
});
const records = [answered(1, true, true), answered(2, false, true), answered(3, true)];

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

const requestsTest = test.extend<{ rig: Awaited<ReturnType<typeof peer>> & { web: string } }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({ ...server, web: web.origin });
      } finally {
        await server.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
requestsTest.use({ ignoreHTTPSErrors: true });

async function peer(pageOrigin: string) {
  const rules = controlledAgentWatch(RequestService.method.watchRules);
  const remove = controlledAgentUnary(RequestService.method.removeRule);
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, RequestService.typeName],
      }));
      router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { clients: [machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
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
      router.rpc(AgentService.method.watchThread, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { threadRevision: 3n, items: records.map((request) => ({
          number: request.threadItem, turn: request.turn, threadRevision: request.threadItem,
          kind: ThreadItemKind.REQUEST, requestId: request.id,
        })) } } };
        await untilAborted(signal);
      });
      router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { requests: records } } };
        await untilAborted(signal);
      });
      router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { settings: [{ rulesAnswer: true }] } } };
        await untilAborted(signal);
      });
      rules.register(router);
      remove.register(router);
    },
  });
  return { ...server, rules, remove };
}

requestsTest('Project Settings follows standing rules and removes a single rule', async ({ page, rig }) => {
  await page.goto(`${rig.web}/#/p/${project.id}/settings/agents`);
  await expect.poll(() => rig.rules.calls.map(({ body }) => body.projectId)).toEqual([project.id]);
  const stream = rig.rules.attempts[0]!;
  stream.send({ change: { case: 'all', value: { rules: [command] } } });

  const list = page.getByRole('table', { name: 'Standing rules' });
  const commandRow = list.getByRole('row').filter({ hasText: 'go test ./example' });
  await expect(commandRow.getByText('Allow')).toBeVisible();
  await expect(commandRow.locator('time')).toHaveAttribute('datetime', created);
  stream.send({ change: { case: 'saved', value: restricted } });
  const folderRow = list.getByRole('row').filter({ hasText: 'fixtures/golden' });
  await expect(folderRow.getByText('Deny')).toBeVisible();

  await commandRow.getByRole('button', { name: 'Remove', exact: true }).click();
  await expect.poll(() => rig.remove.calls.map(({ body }) => [body.projectId, body.ruleId])).toEqual([[project.id, command.id]]);
  expect(rig.remove.calls[0]!.requestKey).toBeTruthy();
  rig.remove.calls[0]!.reply({});
  stream.send({ change: { case: 'removedId', value: command.id } });
  await expect(commandRow).toHaveCount(0);
  await expect(folderRow).toBeVisible();
  stream.send({ change: { case: 'removedId', value: restricted.id } });
  await expect(list).toHaveCount(0);
  await expect(page.locator('#ps-standing-rules + span')).toHaveText('None');
  expect(rig.remove.calls).toHaveLength(1);
});

requestsTest('a saved standing rule keeps its place in Project Settings', async ({ page, rig }) => {
  await page.goto(`${rig.web}/#/p/${project.id}/settings/agents`);
  await expect.poll(() => rig.rules.calls.map(({ body }) => body.projectId)).toEqual([project.id]);
  const stream = rig.rules.attempts[0]!;
  const decisions = page.getByRole('table', { name: 'Standing rules' }).locator('tbody tr td:first-child');
  stream.send({ change: { case: 'all', value: { rules: [command, restricted] } } });
  await expect(decisions).toHaveText(['Allow', 'Deny']);

  stream.send({ change: { case: 'saved', value: { ...command, allow: false } } });
  await expect(decisions).toHaveText(['Deny', 'Deny']);
  await expect(page.getByRole('table', { name: 'Standing rules' }).locator('tbody tr').first()).toContainText('go test ./example');
});

requestsTest('the thread names terminal decisions and keeps the wording of earlier answers', async ({ page, rig }) => {
  await page.goto(`${rig.web}/#/p/${project.id}/conversation/${lead.id}`);
  const thread = page.locator('[data-thread-layout]');
  await expect(thread.locator('#req-answered-3').getByText('Allowed once by you.', { exact: true })).toBeVisible();
  await expect(thread.getByText('Allowed in the terminal.', { exact: true })).toBeVisible();
  await expect(thread.getByText('Denied in the terminal.', { exact: true })).toBeVisible();
});
