import { ProjectService } from '@lgtm/api/projects';
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { SettingsService } from '@lgtm/api/settings';
import { expect, type Page } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';
import { listFolders, scanFolders } from './support/studio/onboarding';
import { studioTest, type StudioSite } from './support/studio/server';
import { workspace } from './support/studio/workspace';
import { startSetup } from './support/welcome';

const exact = { exact: true };
const setupTest = studioTest(() => workspace()
  .set(SettingsService.method.watchServiceSettings, [{ settings: { revision: 1n, firstRunDone: false } }])
  .answer(ProjectService.method.scanFolders, scanFolders)
  .answer(ProjectService.method.listFolders, listFolders));
setupTest.use({ ignoreHTTPSErrors: true });

/** Walks the first run of a new server to the repository step. */
async function repositoryStep(page: Page, studio: StudioSite) {
  await page.goto(studio.origin + '/#/setup');
  await startSetup(page);
  await page.getByRole('button', { name: 'Continue', ...exact }).click();
  await page.getByRole('button', { name: /^(Keep defaults and continue|Continue without changing models)$/ }).first().click();
  await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
}

setupTest('the folder picker browses the selected machine and adds an opened folder', async ({ page, studio }, info) => {
  await repositoryStep(page, studio);
  await page.getByRole('button', { name: 'Add folder', ...exact }).click();
  const picker = page.getByRole('dialog', { name: 'Add folder', ...exact });
  await expect(picker.getByRole('button', { name: 'Open atlas-web', ...exact })).toBeVisible();
  await expect(picker.getByText('Git repository', exact)).toHaveCount(3);
  await picker.getByRole('button', { name: 'Up', ...exact }).click();
  await expect(picker.getByRole('button', { name: 'Open code', ...exact })).toBeVisible();
  await expect(picker.getByRole('button', { name: 'Open .config', ...exact })).toHaveCount(0);
  await picker.getByLabel('Show hidden folders', exact).check();
  await expect(picker.getByRole('button', { name: 'Open .config', ...exact })).toBeVisible();
  await picker.getByRole('button', { name: 'Open code', ...exact }).click();
  await picker.getByRole('button', { name: 'Open clients', ...exact }).click();
  await picker.getByRole('navigation', { name: 'Folder breadcrumbs', ...exact }).getByRole('button', { name: 'code', ...exact }).click();
  await picker.getByLabel('Folder on Workstation', exact).fill('~/missing');
  await picker.getByRole('button', { name: 'Go', ...exact }).click();
  await expect(picker.getByRole('alert')).toHaveText('Nothing exists at ~/missing on Workstation.');
  await expect(picker.getByRole('button', { name: 'Add this folder', ...exact })).toBeDisabled();
  await picker.getByLabel('Folder on Workstation', exact).fill('~/code');
  await picker.getByRole('button', { name: 'Go', ...exact }).click();
  await expect(picker.getByRole('button', { name: 'Open design-system', ...exact })).toBeVisible();
  if (info.project.name === 'phone') {
   const box = await picker.boundingBox();
   expect(box?.x).toBe(0);
   expect(box?.y).toBe(0);
   expect(box?.width).toBe(390);
   expect(box?.height).toBe(844);
   expect(await picker.evaluate((node) => node.scrollWidth <= node.clientWidth)).toBe(true);
   await page.screenshot({ path: info.outputPath('folder-picker-phone.png') });
  }
  await picker.getByRole('button', { name: 'Add this folder', ...exact }).click();
  await expect(picker).toHaveCount(0);
  await expect(page.getByRole('checkbox', { name: /^design-system/ })).toBeVisible();
});

// A server fixture exercises remote machine choice, refusals, truncation and a live disconnect.
test('the picker follows machine choice, reports a cut and refusals, and retains a disconnected machine', async ({ page, website }) => {
 const { RunnerService, RunnerState } = await import('@lgtm/api/runners');
 const { FolderScanRefusal } = await import('@lgtm/api/projects');
 const { SessionService } = await import('@lgtm/api/session');
 const { controlledAgentWatch, serveAgentServer } = await import('./support/agent-server');
 const { untilAborted } = await import('./support/final-gaps-pages');
 const served = await serveWebsite(website);
 const clients = controlledAgentWatch(RunnerService.method.watchRunners);
 const first = { id: 'first', name: 'First computer', state: RunnerState.ONLINE, workspace: '~/work', agentLimit: 4 };
 const second = { ...first, id: 'second', name: 'Remote computer' };
 const calls: { runnerId: string; path: string }[] = [];
 let releaseListing!: () => void;
 const listingGate = new Promise<void>((resolve) => { releaseListing = resolve; });
 const server = await serveAgentServer({ pageOrigin: served.origin, routes(router) {
  router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, SettingsService.typeName] }));
  clients.register(router);
  router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
   yield { change: { case: 'all', value: { repositories: [] } } }; await untilAborted(signal);
  });
  router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
   yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: false } }] } } }; await untilAborted(signal);
  });
  router.rpc(SettingsService.method.watchModelDefaults, async function* ({ scope }, { signal }) {
   yield { change: { case: 'all', value: { views: [{ scope, signedInHarnesses: [] }] } } };
   await untilAborted(signal);
  });
  router.rpc(ProjectService.method.scanFolders, (body) => ({ folders: body.folders.map((path) => ({ path, resolvedPath: '/work', repositories: [] })) }));
  router.rpc(ProjectService.method.listFolders, async (body) => {
   calls.push({ runnerId: body.runnerId, path: body.path });
   if (calls.length === 1) await listingGate;
   if (body.path === '/denied') return { refusal: FolderScanRefusal.NOT_READABLE };
   if (body.path === '/file') return { refusal: FolderScanRefusal.NOT_A_FOLDER };
   if (body.path === '/missing') return { refusal: FolderScanRefusal.NOT_FOUND };
   return { resolvedPath: '/work', cut: true, folders: [{ name: body.runnerId === 'first' ? 'local-repo' : 'remote-repo', isRepository: true }] };
  });
 } });
 try {
  await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
  await page.goto(served.origin + '/#/setup');
  await expect.poll(() => clients.attempts.length).toBeGreaterThan(0);
  clients.attempts.at(-1)!.send({ change: { case: 'all', value: { runners: [first, second] } } });
  await startSetup(page);
  await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
  await expect(page.getByText('Sign in to an agent to choose models.', exact)).toBeVisible();
  await page.getByRole('button', { name: 'Continue without changing models', ...exact }).click();
  await page.getByLabel('Machine', exact).selectOption('second');
  await page.getByRole('button', { name: 'Add folder', ...exact }).click();
  const picker = page.getByRole('dialog', { name: 'Add folder', ...exact });
  await expect.poll(() => calls.length).toBe(1);
  const shortcut = picker.getByLabel('Folder on Remote computer', exact);
  await shortcut.fill('/later-shortcut');
  releaseListing();
  await expect(picker.getByRole('button', { name: 'Open remote-repo', ...exact })).toBeVisible();
  await expect(shortcut).toHaveValue('/later-shortcut');
  await expect(picker.getByRole('button', { name: 'Add this folder', ...exact })).toBeDisabled();
  await expect(picker.getByRole('status')).toContainText('Only the first 1,000 folders are shown.');
  expect(calls).toEqual([{ runnerId: 'second', path: '~/work' }]);
  for (const [path, sentence] of [
   ['/denied', 'Studio cannot read that folder.'],
   ['/file', '/file is not a folder on Remote computer.'],
   ['/missing', 'Nothing exists at /missing on Remote computer.'],
  ]) {
   await picker.getByLabel('Folder on Remote computer', exact).fill(path!);
   await picker.getByRole('button', { name: 'Go', ...exact }).click();
   await expect(picker.getByRole('alert')).toHaveText(sentence!);
   await expect(picker.getByRole('button', { name: 'Add this folder', ...exact })).toBeDisabled();
  }
  await shortcut.fill('~/work');
  await picker.getByRole('button', { name: 'Go', ...exact }).click();
  const addFolder = picker.getByRole('button', { name: 'Add this folder', ...exact });
  await expect(addFolder).toBeEnabled();
  clients.attempts.at(-1)!.send({ change: { case: 'saved', value: { ...second, state: RunnerState.OFFLINE } } });
  await expect(picker.getByRole('alert')).toHaveText('Remote computer is disconnected. Reconnect the machine to browse its folders.');
  await expect(addFolder).toBeDisabled();
  await picker.getByRole('button', { name: 'Cancel', ...exact }).click();
  await expect(page.getByLabel('Machine', exact)).toHaveValue('second');
  await page.getByLabel('Machine', exact).selectOption('first');
  await page.getByRole('button', { name: 'Add folder', ...exact }).click();
  await expect(picker.getByRole('button', { name: 'Open local-repo', ...exact })).toBeVisible();
  await picker.getByRole('button', { name: 'Cancel', ...exact }).click();
  await page.evaluate((machine) => window.lgtm.act.openDialog({ type: 'add-repository', machine }), first.id);
  const repositoryDialog = page.getByRole('dialog', { name: 'Add repository', ...exact });
  await repositoryDialog.getByRole('button', { name: 'Browse…', ...exact }).click();
  const browser = page.getByRole('dialog', { name: 'Browse…', ...exact });
  await expect(browser.getByRole('button', { name: 'Open local-repo', ...exact })).toBeVisible();
  await browser.getByRole('button', { name: 'Add this folder', ...exact }).click();
  await expect(browser).toHaveCount(0);
  await expect(repositoryDialog.getByLabel('Folder on First computer', exact)).toHaveValue('~/work');
  await expect(repositoryDialog.getByRole('button', { name: 'Browse…', ...exact })).toBeFocused();
 } finally { await server.stop(); await served.stop(); }
});

setupTest('folder navigation keeps keyboard focus and Escape closes the picker', async ({ page, studio }) => {
  await repositoryStep(page, studio);
  for (const action of ['child', 'up', 'breadcrumb']) {
   await page.getByRole('button', { name: 'Add folder', ...exact }).click();
   const picker = page.getByRole('dialog', { name: 'Add folder', ...exact });
   await expect(picker.getByRole('button', { name: 'Open atlas-web', ...exact })).toBeVisible();
   const control = action === 'child' ? picker.getByRole('button', { name: 'Open atlas-web', ...exact })
    : action === 'up' ? picker.getByRole('button', { name: 'Up', ...exact })
    : picker.getByRole('navigation', { name: 'Folder breadcrumbs', ...exact }).getByRole('button', { name: '/', ...exact });
   await control.focus();
   await page.keyboard.press('Enter');
   await expect(picker.getByLabel('Folder on Workstation', exact)).toBeFocused();
   await page.keyboard.press('Escape');
   await expect(picker).toHaveCount(0);
   await expect(page.getByRole('button', { name: 'Add folder', ...exact })).toBeFocused();
  }
});
