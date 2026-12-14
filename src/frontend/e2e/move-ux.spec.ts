import { AgentFilesService, RepositoryFileDecision } from '@lgtm/api/agent_files';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { MockupService } from '@lgtm/api/mockups';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';
import { startSetup } from './support/welcome';

test.use({ ignoreHTTPSErrors: true });

const exact = { exact: true };
const machine = { id: 'machine', name: 'Build machine', state: ClientState.ONLINE, harnessesScanned: true, harnesses: [{ harness: 'codex', version: '1' }] };
const folder = { id: 'folder', clientId: machine.id, resolvedPath: '/fixture/repository' };
const repository = { id: 'repo', name: 'Test repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'project', repositoryId: repository.id, clientId: machine.id, folderId: folder.id, leadAgentId: 'lead', name: 'First project' };
const agent = { id: project.leadAgentId, projectId: project.id, clientId: machine.id, role: AgentRole.REPOSITORY_AGENT,
  name: 'Repository agent', harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const sha256 = new Uint8Array(32).fill(7);
const waiting = 'This repository has an instructions file, CLAUDE.md.';

async function open(page: Page, website: string, mode: 'repository' | 'import' | 'setup' | 'design') {
  const web = await serveWebsite(website);
  const folders = controlledAgentWatch(ProjectService.method.watchRepositories);
  const fresh = mode === 'import' || mode === 'setup';
  let decision = RepositoryFileDecision.WAITING;
  let report = !fresh;
  let starts = 0;
  const approved: string[] = [];
  const server = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: 1, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, AgentFilesService.typeName, MockupService.typeName, SettingsService.typeName],
    }));
    folders.register(router);
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [machine] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: fresh ? [] : [{ ...project, kind: ProjectKind.REPOSITORY }] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: fresh ? [] : [agent] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchThread, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { threadRevision: 1n, items: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [{
        id: 'choice', clientId: machine.id, harness: 'codex', result: { case: 'description', value: { signedIn: true, cut: true } },
      }] } } };
      await untilAborted(signal);
    });
    router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: mode !== 'setup' } }] } } };
      await untilAborted(signal);
    });
    router.rpc(SettingsService.method.setServiceSettings, (body) => ({ settings: body.settings }));
    router.rpc(ProjectService.method.inspectFolder, () => ({
      facts: { name: repository.name, resolvedPath: folder.resolvedPath, mainBranch: 'main', clean: true },
    }));
    router.rpc(ProjectService.method.scanFolders, ({ folders }) => ({
      folders: folders.map((path) => ({ path, resolvedPath: '/fixture', repositories: [{ path: folder.resolvedPath, name: 'repository', branch: 'main', clean: true }] })),
    }));
    router.rpc(ProjectService.method.addRepository, () => {
      folders.attempts.at(-1)!.send({ change: { case: 'saved', value: repository }, position: { value: 2n } });
      return { repository, folder };
    });
    router.rpc(ProjectService.method.createProject, () => {
      starts++;
      report = true;
      return { projectId: project.id, leadAgentId: agent.id };
    });
    router.rpc(AgentFilesService.method.listRepositoryFileApprovals, ({ repositoryId }) => ({
      approvals: report && repositoryId === repository.id ? [
        { name: 'CLAUDE.md', sha256, decision, text: 'Run the unit tests.' },
        { name: 'AGENTS.md', sha256: new Uint8Array(32), decision: RepositoryFileDecision.APPROVED },
      ] : [],
    }));
    router.rpc(AgentFilesService.method.approveRepositoryFile, (body) => {
      approved.push(`${body.repositoryId}:${body.sha256[0]}`);
      decision = RepositoryFileDecision.APPROVED;
      return {};
    });
    router.rpc(MockupService.method.watchDesignFile, async function* (body, { signal }) {
      yield { change: { case: 'all', value: { files: [{
        exists: true, path: 'design/app.fig', commit: 'a'.repeat(40),
        ...(body.inspectFonts && { missingFontFamilies: ['Example Display', 'Example Sans'] }),
      }] } } };
      await untilAborted(signal);
    });
  } });
  try {
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
    await page.goto(web.origin + '/#' + ({ repository: '/r/repo/center', import: '/home', setup: '/setup', design: '/r/repo/design/file' }[mode]));
    await expect.poll(() => folders.attempts.length).toBeGreaterThan(0);
    folders.attempts.at(-1)!.send({ change: { case: 'all', value: { repositories: fresh ? [] : [repository] } }, position: { value: 1n } });
    return { approved, starts: () => starts, stop: () => Promise.all([server.stop(), web.stop()]) };
  } catch (error) {
    await Promise.all([server.stop(), web.stop()]);
    throw error;
  }
}

test('the repository agent column reviews and approves the waiting file', async ({ page, website }) => {
  const site = await open(page, website, 'repository');
  try {
    const toggle = page.getByRole('button', { name: 'Show the conversation with the repository agent', ...exact });
    if (await toggle.isVisible()) await toggle.click();
    const column = page.getByRole('region', { name: 'Repository agent', ...exact });
    await expect(column.getByText(waiting, exact)).toBeVisible();
    await expect(column.getByText('This repository has an instructions file, AGENTS.md.', exact)).toHaveCount(0);
    await column.getByRole('button', { name: 'Open file', ...exact }).click();
    await expect(column.getByText('Run the unit tests.', exact)).toBeVisible();
    await column.getByRole('button', { name: 'Approve', ...exact }).click();
    await expect(column.getByText(waiting, exact)).toHaveCount(0);
    expect(site.approved).toEqual(['repo:7']);
  } finally {
    await site.stop();
  }
});

test('the last step of adding a folder shows a newly reported approval', async ({ page, website }) => {
  const site = await open(page, website, 'import');
  try {
    await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.synced)).toBe(true);
    await page.evaluate(() => window.lgtm.act.openDialog({ type: 'add-repository' }));
    const add = page.getByRole('dialog', { name: 'Add repository', ...exact });
    await add.getByRole('textbox', { name: /^Folder/ }).fill(folder.resolvedPath);
    await add.getByRole('button', { name: 'Add repository', ...exact }).click();
    const start = page.getByRole('dialog', { name: 'Start repository agent', ...exact });
    await start.getByRole('textbox', { name: 'First message', ...exact }).fill('Read the repository.');
    await start.getByRole('button', { name: 'Start repository agent', ...exact }).click();
    await expect(start.getByText(waiting, exact)).toBeVisible({ timeout: 10_000 });
    await start.getByRole('button', { name: 'Open file', ...exact }).click();
    await start.getByRole('button', { name: 'Approve', ...exact }).click();
    await expect(start.getByText(waiting, exact)).toHaveCount(0);
    await start.getByRole('button', { name: 'Open repository', ...exact }).click();
    await expect(page).toHaveURL(/#\/r\/repo/);
    expect(site.starts()).toBe(1);
    expect(site.approved).toEqual(['repo:7']);
  } finally {
    await site.stop();
  }
});

test('first run opens the repository agent pane without starting a project', async ({ page, website }) => {
  const site = await open(page, website, 'setup');
  try {
    await startSetup(page);
    await expect(page.getByRole('list', { name: 'Detected harnesses' })).toContainText('Ready');
    await page.getByRole('button', { name: 'Continue', ...exact }).click();
    await expect(page.getByRole('button', { name: 'Refresh', ...exact })).toBeVisible();
    await page.getByRole('button', { name: /^(Keep defaults and continue|Continue without changing models)$/ }).click();
    await expect(page.getByRole('checkbox', { name: /^repository/ })).toHaveAttribute('aria-checked', 'false');
    await page.getByRole('checkbox', { name: /^repository/ }).click();
    await page.getByRole('button', { name: 'Add 1 repository', ...exact }).click();
    await expect(page.getByRole('heading', { name: 'Choose your add-ons', ...exact })).toBeVisible();
    await page.getByRole('button', { name: 'Continue', ...exact }).click();
    await expect(page.getByRole('heading', { name: 'repository is ready', ...exact })).toBeVisible();
    const talk = page.getByRole('button', { name: 'Talk to a repository', ...exact });
    await expect(talk).toBeInViewport();
    expect(await page.locator('.guided').evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await talk.click();
    await expect(page).toHaveURL(/#\/r\/repo$/);
    const column = page.getByRole('region', { name: 'Repository agent', ...exact });
    await column.getByRole('textbox', { name: 'First message', ...exact }).fill('Read the repository.');
    expect(site.starts()).toBe(0);
    await column.getByRole('button', { name: 'Start repository agent', ...exact }).click();
    await expect(column.getByText(waiting, exact)).toBeVisible({ timeout: 10_000 });
    await column.getByRole('button', { name: 'Open file', ...exact }).click();
    await column.getByRole('button', { name: 'Approve', ...exact }).click();
    await expect(column.getByText(waiting, exact)).toHaveCount(0);
    expect(site.starts()).toBe(1);
    expect(site.approved).toEqual(['repo:7']);
  } finally {
    await site.stop();
  }
});

test('Design file lists the unavailable families before the editor opens', async ({ page, website }) => {
  const site = await open(page, website, 'design');
  try {
    await expect(page.getByText('Missing font families: Example Display, Example Sans.', exact)).toBeVisible();
    await expect(page.getByRole('button', { name: 'Open in OpenPencil', ...exact })).toBeVisible();
  } finally {
    await site.stop();
  }
});

test('Home keeps Needs attention and resumes the repository chat', async ({ page, website }, info) => {
  const site = await open(page, website, 'repository');
  try {
    if (info.project.name === 'phone') await page.setViewportSize({ width: 320, height: 640 });
    await page.goto(new URL('#/home', page.url()).href);
    await expect(page.getByRole('heading', { name: 'Needs attention' })).toBeVisible();
    const recent = page.getByRole('region', { name: 'Recent repositories' });
    const resume = recent.getByRole('button', { name: 'Test repository Resume chat' });
    await expect(resume).toBeInViewport();
    expect(await recent.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await resume.press('Enter');
    await expect(page).toHaveURL(/#\/r\/repo$/);
    await expect(page.getByRole('region', { name: 'Repository agent', ...exact })).toBeVisible();
    expect(site.starts()).toBe(0);
  } finally {
    await site.stop();
  }
});
