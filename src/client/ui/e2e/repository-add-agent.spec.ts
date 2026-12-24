import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentService } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SignInMachineState, SignInService } from '@lgtm/api/signins';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { addedFolderDialog } from '../src/server/folders';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

test.use({ ignoreHTTPSErrors: true });

test('a saved folder continues the caller and otherwise opens no dialog', () => {
  const selection = { repo: 'saved-repository', machine: 'selected-machine' };
  const back = { type: 'new-project', draft: { goal: 'Read the repository.' } };
  expect(addedFolderDialog({ ...selection, back })).toEqual({ ...back, ...selection });
  expect(addedFolderDialog(selection)).toBeNull();
});

function untilAborted(signal: AbortSignal) {
  return new Promise<void>((resolve) => {
    if (signal.aborted) resolve();
    else signal.addEventListener('abort', () => resolve(), { once: true });
  });
}

test('an added folder starts its repository agent only from the first message, on the selected machine', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The repository and conversation are visible together on a laptop.');
  const first = { id: 'first', name: 'First machine', state: RunnerState.ONLINE };
  const selected = { id: 'selected', name: 'Selected machine', state: RunnerState.ONLINE };
  const otherFolder = { id: 'first-folder', runnerId: first.id, resolvedPath: '/fixture/first' };
  const folder = { id: 'new-folder', runnerId: selected.id, resolvedPath: '/fixture/repository' };
  const repo = { id: 'new-repository', name: 'Test repository', mainBranch: 'main', folders: [otherFolder, folder] };
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const starts: { repositoryId?: string; runnerId?: string; goal: string; kind: ProjectKind }[] = [];
  const web = await serveWebsite(website);
  const peer = await serveAgentServer({
    pageOrigin: web.origin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [first, selected] } }, position: { value: 1n } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [] } }, position: { value: 1n } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [] } }, position: { value: 1n } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [{
          id: 'choice', runnerId: selected.id, harness: 'claude', signInId: 'claude-personal',
          result: { case: 'description', value: { signedIn: true, cut: true } },
        }] } }, position: { value: 1n } };
        await untilAborted(signal);
      });
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [{
          id: 'claude-personal', name: 'Claude Agent', harness: 'claude', enabled: true,
          machines: [{ runnerId: selected.id, state: SignInMachineState.WORKS, description: { signedIn: true } }],
        }, {
          id: 'codex-personal', name: 'Personal', harness: 'codex', enabled: true,
          machines: [{ runnerId: selected.id, state: SignInMachineState.WORKS, description: { signedIn: true } }],
        }, {
          id: 'cursor-selected', name: 'Cursor remote', harness: 'cursor', registryId: 'cursor', enabled: true,
          machines: [{ runnerId: selected.id, state: SignInMachineState.WORKS, description: { signedIn: true } }],
        }] } }, position: { value: 1n } };
        await untilAborted(signal);
      });
      repositories.register(router);
      router.rpc(ProjectService.method.inspectFolder, () => ({
        facts: { resolvedPath: folder.resolvedPath, mainBranch: 'main', name: repo.name, clean: true },
      }));
      router.rpc(ProjectService.method.addRepository, () => {
        repositories.attempts.at(-1)!.send({ change: { case: 'saved', value: repo }, position: { value: 2n } });
        return { repository: repo, folder };
      });
      router.rpc(ProjectService.method.createProject, (request) => {
        starts.push(request);
        return { projectId: 'repository-project', leadAgentId: 'agent' };
      });
    },
  });
  try {
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(web.origin + '/#/home');
    await expect.poll(() => repositories.attempts.length).toBeGreaterThan(0);
    repositories.attempts.at(-1)!.send({ change: { case: 'all', value: { repositories: [] } }, position: { value: 1n } });
    await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.synced)).toBe(true);
    await page.evaluate(() => window.lgtm.act.openDialog({ type: 'add-repository' }));

    const add = page.getByRole('dialog', { name: 'Add repository', exact: true });
    await add.getByLabel('Machine', { exact: true }).selectOption(selected.id);
    await add.getByRole('textbox', { name: /^Folder/ }).fill(folder.resolvedPath);
    await add.getByRole('button', { name: 'Add repository', exact: true }).click();

    await expect(add).toBeHidden();
    await expect(page.getByRole('dialog', { name: 'Start repository agent', exact: true })).toHaveCount(0);
    await expect(page).toHaveURL(/#\/home/);
    expect(starts).toHaveLength(0);
    await page.goto(web.origin + `/#/r/${repo.id}`);
    const column = page.getByRole('region', { name: 'Repository agent', exact: true });
    await column.getByRole('button', { name: 'Settings', exact: true }).click();
    await expect(column.getByLabel('Run on', { exact: true })).toHaveValue(selected.id);
    const harness = column.getByLabel('Harness', { exact: true });
    const subscription = column.getByLabel('Subscription', { exact: true });
    await expect(harness.locator('option:checked')).toHaveText('Claude Code');
    await expect(subscription.locator('option')).toHaveText(['Claude Agent']);
    await harness.selectOption('codex');
    await expect(harness.locator('option:checked')).toHaveText('Codex');
    await expect(subscription.locator('option')).toHaveText(['Personal']);
    await expect(subscription).toHaveValue('codex-personal');
    await harness.selectOption('cursor');
    await column.getByLabel('Message', { exact: true }).fill('Read the repository.');
    await column.getByRole('button', { name: 'Send', exact: true }).click();
    await expect.poll(() => starts).toMatchObject([{
      kind: ProjectKind.REPOSITORY, repositoryId: repo.id, runnerId: selected.id, goal: 'Read the repository.',
      harness: 'cursor', signInId: 'cursor-selected', ownerHarnessDefault: true,
    }]);
  } finally {
    await Promise.all([peer.stop(), web.stop()]);
  }
});
