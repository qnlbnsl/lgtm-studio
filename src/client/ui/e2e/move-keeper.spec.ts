import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { AgentFailureReason, AgentRole, AgentService, AgentState, HarnessDescriptionFailure, type AgentSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState, type ApproveRunnerRequest, type RunnerSchema } from '@lgtm/api/runners';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { SignInService } from '@lgtm/api/signins';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';
import { startSetup } from './support/welcome';

const exact = { exact: true };
const machine = { id: 'machine', name: 'Build machine', state: RunnerState.ONLINE, agentLimit: 4, harnessesScanned: true,
  harnesses: [{ harness: 'claude', version: '2.4.1' }] };
const pending = { id: machine.id, name: 'build-box', state: RunnerState.WAITING_FOR_APPROVAL };
const folder = { id: 'folder', runnerId: machine.id, resolvedPath: '/fixture/repository' };
const repository = { id: 'repo', name: 'Repository', mainBranch: 'main', folders: [folder] };
const agent: MessageInitShape<typeof AgentSchema> = {
  id: 'lead', name: 'Repository agent', projectId: 'project', runnerId: machine.id,
  role: AgentRole.REPOSITORY_AGENT, harness: 'claude', state: AgentState.FAILED, threadRevision: 1n,
  signInId: 'account', failure: { beforeStart: true, reason: AgentFailureReason.OTHER },
};
const project = {
  id: 'project', kind: ProjectKind.REPOSITORY, name: repository.name, repositoryId: repository.id,
  folderId: folder.id, runnerId: machine.id, leadAgentId: agent.id,
};

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function open(page: Page, website: string, path: string, firstRun = false) {
  const site = await serveWebsite(website);
  const approvals: ApproveRunnerRequest[] = [];
  let approve!: (value: MessageInitShape<typeof RunnerSchema>) => void;
  const approval = new Promise<MessageInitShape<typeof RunnerSchema>>((resolve) => { approve = resolve; });
  const server = await serveAgentServer({
    pageOrigin: site.origin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, SettingsService.typeName, SignInService.typeName],
      }));
      router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: !firstRun } }] } } };
        await untilAborted(signal);
      });
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [firstRun ? pending : machine] } } };
        if (firstRun) {
          const saved = await Promise.race([approval, untilAborted(signal)]);
          if (saved) yield { change: { case: 'saved', value: saved } };
        }
        await untilAborted(signal);
      });
      router.rpc(RunnerService.method.approveRunner, (body) => {
        approvals.push(body);
        approve({ ...machine, name: body.name });
        return {};
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: firstRun ? [] : [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: firstRun ? [] : [project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: firstRun ? [] : [agent] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchThread, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { threadRevision: 1n } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: firstRun ? [] : [{
          id: 'machine-claude', runnerId: machine.id, harness: 'claude', result: { case: 'failure', value: HarnessDescriptionFailure.SIGNED_OUT },
        }] } } };
        await untilAborted(signal);
      });
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [] } } };
        await untilAborted(signal);
      });
    },
  });
  try {
    await page.route('**/*', (route) => [site.origin, server.origin].includes(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
    await page.goto(site.origin + '/#' + path);
  } catch (error) {
    await server.stop();
    await site.stop();
    throw error;
  }
  return { approvals, close: async () => { await server.stop(); await site.stop(); } };
}

test.use({ ignoreHTTPSErrors: true });

test('a repository agent start failure without an account refusal shows its reason', async ({ page, website }, info) => {
  const rig = await open(page, website, '/r/' + repository.id);
  try {
    if (info.project.name === 'phone') {
      await page.getByRole('button', { name: 'Show the conversation with the repository agent', ...exact }).click();
    }
    const state = page.locator('.composer-state');
    await expect(state).toContainText('Repository agent errored while starting.');
    await expect(state).toContainText('The runner could not start the agent.');
    await expect(state.getByRole('button', { name: 'Sign in', ...exact })).toHaveCount(0);
    await expect(state.getByRole('button', { name: 'Resume', ...exact })).toBeVisible();
  } finally {
    await rig.close();
  }
});

test('first-run Harnesses approves the waiting machine in place', async ({ page, website }) => {
  const rig = await open(page, website, '/setup', true);
  try {
    await startSetup(page);
    const waiting = page.getByRole('region', { name: 'Waiting for approval', ...exact });
    await expect(waiting.getByText('build-box', exact)).toBeVisible();
    await expect(page.getByText('No harness detected', exact)).toHaveCount(0);
    const name = waiting.getByRole('textbox', { name: 'Name for build-box', ...exact });
    await name.fill('Build machine');
    await name.press('Enter');
    await expect.poll(() => rig.approvals.map(({ id, name }) => ({ id, name }))).toEqual([{ id: pending.id, name: machine.name }]);
    await expect(waiting).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
    await expect(page.getByText('Claude Code', exact)).toBeVisible();
  } finally {
    await rig.close();
  }
});

test('Harnesses shows an installed harness without an account as signed out', async ({ page, website }) => {
  const rig = await open(page, website, '/harnesses');
  try {
    const harness = page.locator('#harness-claude').getByRole('group', { name: machine.name, ...exact });
    await expect(harness.getByText('2.4.1', exact)).toBeVisible();
    await expect(harness.getByText('Signed out', exact)).toBeVisible();
    await expect(harness.getByText('Description errored', exact)).toHaveCount(0);
  } finally {
    await rig.close();
  }
});
