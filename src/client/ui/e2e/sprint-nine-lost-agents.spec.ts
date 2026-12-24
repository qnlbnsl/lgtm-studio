import { WEB_CONTRACT } from '@lgtm/api/revision';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentFailureReason, AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

// Sprint 9: the bell names the agents that a restart of the runner ended, and a removed worktree leaves no path.
const exact = { exact: true };
const minute = 60_000;
const hour = 60 * minute;
const machine = { id: 'lost-machine', name: 'Build machine', state: RunnerState.ONLINE, agentLimit: 6 };
const folder = { id: 'lost-folder', runnerId: machine.id, resolvedPath: '/fixture/lost' };
const repository = { id: 'lost-repo', name: 'Lost repository', folders: [folder] };
const project = { id: 'lost-project', name: 'Lost project', leadAgentId: 'lost-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
const older = { ...project, id: 'older-project', name: 'Older project', leadAgentId: 'older-lead' };
const restarted = { reason: AgentFailureReason.RUNNER_RESTARTED };
const lead = {
  id: project.leadAgentId, name: 'Lost lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD,
  harness: 'claude', state: AgentState.FAILED, failure: restarted, canResume: true, threadRevision: 2n,
};
const builder = {
  ...lead, id: 'lost-builder', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id,
  task: 'Build the file view.', branch: 'lgtm/builder-1-3fa9c2', worktreePath: '/fixture/workspace/worktrees/lost-builder',
};
const second = { ...builder, id: 'lost-builder-2', name: 'Builder 2', branch: 'lgtm/builder-2-8d01e4', worktreePath: '/fixture/workspace/worktrees/lost-builder-2' };
const olderLead = { ...lead, id: older.leadAgentId, name: 'Older lead', projectId: older.id };
// The repository's own project, whose lead is the repository agent.
const own = { ...project, id: 'lost-repo-project', name: 'Lost repository', kind: ProjectKind.REPOSITORY, leadAgentId: 'lost-repo-agent' };
const repoAgent = { ...lead, id: own.leadAgentId, name: 'Repository agent', projectId: own.id, role: AgentRole.REPOSITORY_AGENT };
const root = `/p/${project.id}`;

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

const lostTest = test.extend<{ rig: Awaited<ReturnType<typeof peer>> & { websiteOrigin: string } }>({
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

async function peer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project, older, own] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      for (const endpoint of [agents, thread]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, agents, thread };
}

const bell = (page: Page) => page.locator('.topbar button.bell');
const lostEntry = (page: Page) => page.getByRole('menu').getByRole('menuitem').filter({ hasText: /agents? of .+ errored/ });

lostTest('the bell names the agents a restart ended, opens the lead, and leaves when they are resumed', async ({ page, rig }) => {
  const lostAt = timestampFromMs(Date.now() - 5 * minute);
  // A loss older than 24 hours is no longer on the bell.
  const old = timestampFromMs(Date.now() - 25 * hour);
  await page.goto(`${rig.websiteOrigin}/#${root}/center`);
  await expect.poll(() => rig.agents.attempts.length).toBe(1);
  const watch = rig.agents.attempts[0]!;
  watch.send({ change: { case: 'all', value: { agents: [
    { ...lead, lostAt }, { ...builder, lostAt }, { ...second, lostAt }, { ...olderLead, lostAt: old },
  ] } } });

  await expect(page.getByRole('region', { name: 'Workers', ...exact })).toBeVisible();
  // The lead's column starts closed, so the bell is what opens it.
  const toggle = page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
  if (await toggle.isVisible() && await toggle.getAttribute('aria-pressed') === 'true') await toggle.click();
  const column = page.getByRole('region', { name: lead.name, ...exact });
  await expect(column).toBeHidden();

  await expect(bell(page)).toHaveAccessibleName('1 · Agents lost in 1 project, No open requests');
  await expect(bell(page).locator('.count.error')).toHaveText('1');
  await bell(page).click();
  const entry = lostEntry(page);
  await expect(entry).toHaveCount(1);
  await expect(entry.getByText('3 agents of Lost project errored', exact)).toBeVisible();
  await expect(entry.getByText('The runner on Build machine restarted 5 min ago.', exact)).toBeVisible();
  await expect(page.getByRole('menu').getByText(/Older project/)).toHaveCount(0);
  await entry.click();
  await expect(page).toHaveURL(new RegExp(`#${root}/end-result$`));
  await expect(column).toBeVisible();

  // A resume clears an agent's mark, and the entry counts the agents still lost.
  watch.send({ change: { case: 'saved', value: { ...lead, state: AgentState.WORKING, failure: undefined, activeTurn: 3n } } });
  await expect(bell(page)).toHaveAccessibleName('1 · Agents lost in 1 project, No open requests');
  await bell(page).click();
  await expect(lostEntry(page).getByText('2 agents of Lost project errored', exact)).toBeVisible();
  await page.keyboard.press('Escape');

  watch.send({ change: { case: 'saved', value: { ...builder, state: AgentState.WORKING, failure: undefined } } });
  watch.send({ change: { case: 'saved', value: { ...second, state: AgentState.WORKING, failure: undefined } } });
  await expect(bell(page)).toHaveAccessibleName('No open requests');
  await expect(bell(page).locator('.count')).toHaveCount(0);
});

lostTest('a worker whose worktree was removed keeps its branch and has no worktree path', async ({ page, rig }) => {
  await page.goto(`${rig.websiteOrigin}/#${root}/center`);
  await expect.poll(() => rig.agents.attempts.length).toBe(1);
  const watch = rig.agents.attempts[0]!;
  const stopped = { ...builder, state: AgentState.STOPPED, failure: undefined };
  watch.send({ change: { case: 'all', value: { agents: [{ ...lead, state: AgentState.IDLE, failure: undefined }, stopped] } } });

  const workers = page.getByRole('region', { name: 'Workers', ...exact });
  const row = workers.getByRole('listitem').filter({ has: page.getByRole('link', { name: /Builder 1/ }) });
  await expect(row.getByText(builder.branch, exact)).toBeVisible();
  const path = () => page.evaluate((id) => {
    const agent = window.lgtm.store.state.agents.find((a) => a.id === id) as { worktreePath?: string } | undefined;
    return agent ? agent.worktreePath ?? null : 'missing';
  }, builder.id);
  await expect.poll(path).toBe(builder.worktreePath);

  watch.send({ change: { case: 'saved', value: { ...stopped, worktreePath: undefined } } });
  await expect.poll(path).toBeNull();
  await expect(row.getByText(builder.branch, exact)).toBeVisible();
  await expect(page.getByText(builder.worktreePath)).toHaveCount(0);
});

lostTest('a lost repository agent is on the bell, and its entry opens the repository page', async ({ page, rig }) => {
  await page.goto(`${rig.websiteOrigin}/#/home`);
  await expect.poll(() => rig.agents.attempts.length).toBe(1);
  rig.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [
    { ...lead, state: AgentState.IDLE, failure: undefined }, { ...repoAgent, lostAt: timestampFromMs(Date.now() - 5 * minute) },
  ] } } });
  await expect(bell(page)).toHaveAccessibleName('1 · Agents lost in 1 project, No open requests');
  await bell(page).click();
  const entry = lostEntry(page);
  await expect(entry.getByText('1 agent of Lost repository errored', exact)).toBeVisible();
  await entry.click();
  await expect(page).toHaveURL(new RegExp(`#/r/${repository.id}$`));
});
