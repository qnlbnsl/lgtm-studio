// Sprint 8: Codex beside Claude Code on every screen that the Go server drives.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { AgentRole, AgentService, AgentState, HarnessDescriptionFailure, PermissionLevel, ThreadItemKind, type HarnessChoiceSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type Choice = MessageInitShape<typeof HarnessChoiceSchema>;
const exact = { exact: true };
// The desk finds Claude Code on its search path, and runs the pinned Codex that its scan does not see.
const desk = {
  id: 'desk', name: 'Desk machine', state: RunnerState.ONLINE, agentLimit: 4, harnessesScanned: true,
  harnesses: [{ harness: 'claude', version: '2.4.1' }],
};
const laptop = {
  id: 'laptop', name: 'Laptop machine', state: RunnerState.ONLINE, agentLimit: 4, harnessesScanned: true,
  harnesses: [{ harness: 'codex', version: '0.172.0' }],
};
const folder = { id: 'desk-folder', runnerId: desk.id, resolvedPath: '/fixture/desk' };
const repository = { id: 'repo', name: 'Codex repository', folders: [folder] };
const project = { id: 'codex-project', name: 'Codex project', leadAgentId: 'codex-lead', repositoryId: repository.id, folderId: folder.id, runnerId: desk.id };
const lead = {
  id: project.leadAgentId, name: 'Codex lead', projectId: project.id, runnerId: desk.id, role: AgentRole.PROJECT_LEAD,
  harness: 'codex', modelId: 'gpt-6.1-sol', effortId: 'high', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, state: AgentState.IDLE, threadRevision: 1n,
};
const worker = {
  ...lead, id: 'claude-worker', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id, harness: 'claude',
  modelId: undefined, effortId: undefined, permissionLevel: PermissionLevel.EDIT_WITHOUT_ASKING, state: AgentState.WORKING, task: 'Build the list.',
};

const codexModes = [
  { id: 'read-only', label: 'Read Only' }, { id: 'workspace-write', label: 'Workspace Write' },
  { id: 'agent', label: 'Agent' }, { id: 'agent-full-access', label: 'Agent Full Access' },
];
const codexEfforts = [{ id: 'low', label: 'Low' }, { id: 'medium', label: 'Medium' }, { id: 'high', label: 'High' }];
const deskCodex: Choice = {
  id: 'desk-codex', runnerId: desk.id, harness: 'codex',
  result: { case: 'description', value: {
    adapterVersion: '2.12.1', signedIn: true, modes: codexModes, defaultModelEfforts: codexEfforts,
    models: [{ id: 'gpt-6.1-sol', label: 'GPT-6.1 Sol', efforts: codexEfforts }, { id: 'gpt-6-luna', label: 'GPT-6 Luna', efforts: [codexEfforts[0]!] }],
  } },
};
const deskClaude: Choice = {
  id: 'desk-claude', runnerId: desk.id, harness: 'claude',
  result: { case: 'description', value: {
    adapterVersion: '0.31.0', signedIn: true, modes: [{ id: 'auto', label: 'Auto' }],
    defaultModelEfforts: [{ id: 'medium', label: 'Medium' }], models: [{ id: 'opus', label: 'Opus 5.5', efforts: [] }], cut: true,
  } },
};
const laptopCodex: Choice = { id: 'laptop-codex', runnerId: laptop.id, harness: 'codex', result: { case: 'failure', value: HarnessDescriptionFailure.SIGNED_OUT } };

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const clients = controlledAgentWatch(RunnerService.method.watchRunners);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const scan = controlledAgentUnary(RunnerService.method.scanRunnerHarnesses);
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [deskCodex, laptopCodex, deskClaude] } } };
        await untilAborted(signal);
      });
      for (const endpoint of [clients, agents, thread, scan]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, clients, agents, thread, scan };
}

type Rig = Awaited<ReturnType<typeof peer>> & { websiteOrigin: string };
const codexTest = test.extend<{ rig: Rig }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({ ...server, websiteOrigin: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});

async function open(page: Page, rig: Rig, path: string) {
  await page.goto(`${rig.websiteOrigin}/#${path}`);
  await expect.poll(() => rig.clients.attempts.length).toBe(1);
  rig.clients.attempts[0]!.send({ change: { case: 'all', value: { runners: [desk, laptop] } } });
  await expect.poll(() => rig.agents.attempts.length).toBe(1);
  rig.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [lead, worker] } } });
}

for (const screen of ['machines', 'harnesses'] as const) {
  codexTest(`each machine keeps its place on the ${screen} page when it reports`, async ({ page, rig }) => {
    await open(page, rig, `/${screen}`);
    const names = screen === 'machines'
      ? page.locator('tbody .svc-name b')
      : page.getByRole('region', { name: 'Codex', ...exact }).getByRole('group').getByRole('heading');
    await expect(names).toHaveText([desk.name, laptop.name]);

    const watch = rig.clients.attempts[0]!;
    const deskName = `${desk.name} updated`;
    const laptopName = `${laptop.name} updated`;
    watch.send({ change: { case: 'saved', value: { ...desk, name: deskName } } });
    await expect(names).toHaveText([deskName, laptop.name]);
    watch.send({ change: { case: 'saved', value: { ...laptop, name: laptopName } } });
    await expect(names).toHaveText([deskName, laptopName]);
  });
}

codexTest('the Harnesses page shows Codex beside Claude Code with its version, sign-in and description', async ({ page, rig }) => {
  await open(page, rig, '/harnesses');
  const cards = page.locator('section.svc-harness');
  await expect(cards.locator('h2')).toHaveText(['Claude Code', 'Codex', 'Antigravity CLI', 'Cursor', 'OpenCode']);

  const codex = page.getByRole('region', { name: 'Codex', ...exact });
  await expect(codex.getByText('Signed in on 1 machine', exact)).toBeVisible();
  const onDesk = codex.getByRole('group', { name: desk.name, ...exact });
  for (const word of ['Signed in', 'Not found', '2.12.1', 'GPT-6.1 Sol', 'GPT-6 Luna', 'Low, Medium, High', 'Read Only, Workspace Write, Agent, Agent Full Access']) {
    await expect(onDesk.getByText(word, exact).first()).toBeVisible();
  }
  const onLaptop = codex.getByRole('group', { name: laptop.name, ...exact });
  await expect(onLaptop.getByText('Signed out', exact)).toBeVisible();
  await expect(onLaptop.getByText('0.172.0', exact)).toBeVisible();
  await expect(onLaptop.getByText('Models and efforts', exact)).toHaveCount(0);

  const claude = page.getByRole('region', { name: 'Claude Code', ...exact });
  const claudeOnDesk = claude.getByRole('group', { name: desk.name, ...exact });
  await expect(claudeOnDesk.getByText('2.4.1', exact)).toBeVisible();
  await expect(claudeOnDesk.getByText('Opus 5.5', exact)).toBeVisible();
  await expect(claudeOnDesk.getByText('Some choices were left out to fit the size limit.', exact)).toBeVisible();
  await expect(claude.getByRole('group', { name: laptop.name, ...exact })).toHaveCount(0);

  await page.getByRole('button', { name: 'Scan harnesses again', ...exact }).click();
  // The fixture answers each scan as it arrives, so a later call is not held behind an earlier one.
  const answered = new Set<unknown>();
  await expect.poll(() => {
    for (const call of rig.scan.calls) if (!answered.has(call)) { answered.add(call); call.reply({}); }
    return rig.scan.calls.map(({ body }) => body.id).sort();
  }).toEqual([desk.id, laptop.id]);
});

codexTest('an agent names the harness, model, effort and level it runs, and a machine names its harnesses', async ({ page, rig }) => {
  await open(page, rig, `/p/${project.id}/conversation/${lead.id}`);
  const leadPage = page.getByRole('region', { name: lead.name, ...exact });
  await expect(leadPage.getByRole('heading', { name: lead.name, ...exact })).toBeVisible();
  await expect.poll(() => rig.thread.attempts.length).toBe(1);
  rig.thread.attempts[0]!.send({ change: { case: 'all', value: { threadRevision: 1n, items: [
    { number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.USER, content: { case: 'text', value: 'Build the list.' } },
  ] } } });
  await expect(leadPage.locator('.chat-head')).toContainText('Codex · GPT-6.1 Sol · High · Automatic review');
  await expect(leadPage.locator('[data-agent-activity]')).toContainText('Idle');

  await page.goto(`${rig.websiteOrigin}/#/p/${project.id}/conversation/${worker.id}`);
  const workerPage = page.getByRole('region', { name: worker.name, ...exact });
  await expect(workerPage.locator('.chat-head')).toContainText('Claude Code · Edit files without asking');
  await expect(workerPage.locator('.chat-head')).not.toContainText('GPT');

  await page.goto(`${rig.websiteOrigin}/#/p/${project.id}/center`);
  const workers = page.getByRole('region', { name: 'Workers', ...exact });
  const row = workers.getByRole('listitem').filter({ has: page.getByRole('link', { name: /Builder 1/ }) });
  await expect(row.getByText('Claude Code', exact)).toBeVisible();

  await page.goto(`${rig.websiteOrigin}/#/p/${project.id}/end-result`);
  const toggle = page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
  await expect(toggle).toBeVisible();
  // A narrow screen settles which half it shows after the project's records arrive, so the toggle is read again.
  await expect(async () => {
    if (await toggle.getAttribute('aria-pressed') === 'false') await toggle.click();
    await expect(page.locator('.mc-talk .panel-head')).toContainText('Codex · GPT-6.1 Sol · High · Automatic review', { timeout: 1000 });
  }).toPass();

  await page.goto(`${rig.websiteOrigin}/#/machines`);
  const deskRow = page.getByRole('row', { name: new RegExp(desk.name) }).first();
  await expect(deskRow).toContainText('Claude Code');
  await expect(deskRow).toContainText('Codex');
  await page.getByRole('button', { name: `Show details for ${laptop.name}`, ...exact }).click();
  await expect(page.locator('.svc-detail')).toContainText('Codex0.172.0 · Signed out');
});
