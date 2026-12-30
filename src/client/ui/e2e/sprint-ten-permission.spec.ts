import { WEB_CONTRACT } from '@lgtm/api/revision';
import { create } from '@bufbuild/protobuf';
import { AgentService, PermissionLevel } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { RunMode } from '@lgtm/api/harness_settings';
import { CreateProjectRequestSchema, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SignInMachineState, SignInService } from '@lgtm/api/signins';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

// Sprint 10, item W10-2: New project offers the five permission levels of the lead, with "Automatic review" first chosen.
const exact = { exact: true };
const machine = { id: 'level-machine', name: 'Level machine', state: RunnerState.ONLINE, agentLimit: 4, workspace: '/checkouts' };
const folder = { id: 'level-folder', runnerId: machine.id, resolvedPath: '/checkouts/level' };
const repository = { id: 'level-repo', name: 'Level checkout', mainBranch: 'main', folders: [folder] };
const choice = {
  id: machine.id + '-claude', runnerId: machine.id, harness: 'claude',
  signInId: '11111111-1111-4111-8111-111111111111',
  result: { case: 'description' as const, value: { signedIn: true, cut: true, models: [], defaultModelEfforts: [] } },
};
const levels = ['Read only', 'Ask before every change', 'Edit files without asking', 'Automatic review', 'Full access'];

async function peer(pageOrigin: string) {
  const machines = controlledAgentWatch(RunnerService.method.watchRunners);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const harnesses = controlledAgentWatch(AgentService.method.watchHarnessChoices);
  const makeProject = controlledAgentUnary(ProjectService.method.createProject);
  const watches = { machines, repositories, projects, agents, harnesses };
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName],
      }));
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [{
          id: choice.signInId, harness: 'claude', name: 'Personal', enabled: true, hasToken: true,
          machines: [{ runnerId: machine.id, state: SignInMachineState.WORKS, preferred: true }],
        }] } } };
        await new Promise<void>((done) => signal.addEventListener('abort', () => done(), { once: true }));
      });
      for (const watch of Object.values(watches)) watch.register(router);
      makeProject.register(router);
    },
  });
  return { ...server, ...watches, watches, makeProject };
}

const levelTest = test.extend<{ rig: { web: string; peer: Awaited<ReturnType<typeof peer>> } }>({
  rig: async ({ website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try { await use({ web: web.origin, peer: server }); } finally { await server.stop(); }
    } finally {
      await web.stop();
    }
  },
});
levelTest.use({ ignoreHTTPSErrors: true });

const dialog = (page: Page) => page.getByRole('dialog', { name: 'New project', ...exact });
const permission = (page: Page) => dialog(page).getByRole('combobox', { name: 'Permission', ...exact });

async function openNewProject(page: Page, rig: { web: string; peer: Awaited<ReturnType<typeof peer>> }) {
  await page.addInitScript((origin) => { localStorage.setItem('lgtm:server', origin); }, rig.peer.origin);
  await page.goto(rig.web + '/#/machines');
  await expect.poll(() => Object.values(rig.peer.watches).every((watch) => watch.attempts.length > 0)).toBe(true);
  rig.peer.machines.attempts[0]!.send({ change: { case: 'all', value: { runners: [machine] } } });
  rig.peer.repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
  rig.peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [] } } });
  rig.peer.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [] } } });
  rig.peer.harnesses.attempts[0]!.send({ change: { case: 'all', value: { choices: [choice] } } });
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.synced)).toBe(true);
  await page.evaluate(() => window.lgtm.act.openDialog({ type: 'new-project' }));
  await expect(dialog(page)).toBeVisible();
  await dialog(page).getByRole('textbox', { name: 'Goal', ...exact }).fill('Build the level.');
}

levelTest('New project offers the five levels and sends the chosen one', async ({ page, rig }) => {
  await openNewProject(page, rig);
  await expect(permission(page).locator('option')).toHaveText(levels);
  await expect(permission(page)).toHaveValue('Automatic review');
  const box = (await permission(page).boundingBox())!;
  expect(box.x + box.width).toBeLessThanOrEqual(page.viewportSize()!.width);

  await permission(page).selectOption('Full access');
  await dialog(page).getByRole('button', { name: 'Create project', ...exact }).click();
  await expect.poll(() => rig.peer.makeProject.calls.length).toBe(1);
  expect(rig.peer.makeProject.calls[0]!.body).toEqual(create(CreateProjectRequestSchema, {
    runnerId: machine.id, repositoryId: repository.id, goal: 'Build the level.', harness: 'claude',
    permissionLevel: PermissionLevel.FULL_ACCESS, runMode: RunMode.ACP, signInId: choice.signInId, signInPreferred: true,
  }));
});

levelTest('New project sends Automatic review when the level is left as it is', async ({ page, rig }) => {
  await openNewProject(page, rig);
  await dialog(page).getByRole('button', { name: 'Create project', ...exact }).click();
  await expect.poll(() => rig.peer.makeProject.calls.length).toBe(1);
  expect(rig.peer.makeProject.calls[0]!.body.permissionLevel).toBe(PermissionLevel.AUTOMATIC_REVIEW);
});
