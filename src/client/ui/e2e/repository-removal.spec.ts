import { Code, ConnectError } from '@connectrpc/connect';
import { AgentService } from '@lgtm/api/agents';
import { ProjectService } from '@lgtm/api/projects';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { SettingsService } from '@lgtm/api/settings';
import { expect, type Page } from '@playwright/test';
import { StudioServer, studioTest } from './support/studio/server';

const exact = { exact: true };

// The server removes the first repository and refuses each of the others with the reason.
const refusals = [
  ['preview', 'Preview checkout', 'A preview of the repository has not stopped.'],
  ['terminal', 'Terminal checkout', 'A terminal of the repository has not ended.'],
  ['action', 'Action checkout', 'An action run of the repository has not ended.'],
  ['test', 'Test checkout', 'A test run of the repository has not ended.'],
] as const;

function repositories() {
  const repository = (kind: string, name: string) => ({ id: 'removal-' + kind, name, mainBranch: 'main', tracked: true,
    folders: [{ id: `removal-${kind}-folder`, runnerId: 'studio', resolvedPath: '/work/removal-' + kind }] });
  const server: StudioServer = new StudioServer([ProjectService, AgentService, SettingsService])
    .set(RunnerService.method.watchRunners, [{ id: 'studio', name: 'Workstation', state: RunnerState.ONLINE, agentLimit: 4 }])
    .set(ProjectService.method.watchRepositories, [repository('none', 'Removable checkout'),
      ...refusals.map(([kind, name]) => repository(kind, name))])
    .set(SettingsService.method.watchServiceSettings, [{ settings: { revision: 1n, firstRunDone: true, phoneOfferDismissed: true } }])
    .answer(ProjectService.method.untrackRepository, ({ repositoryId }) => {
      const refusal = refusals.find(([kind]) => repositoryId === 'removal-' + kind);
      if (refusal) throw new ConnectError(refusal[2], Code.FailedPrecondition);
      server.remove(ProjectService.method.watchRepositories, repositoryId);
      return {};
    });
  server.signedIn = false;
  return server;
}

const removalTest = studioTest(repositories);
removalTest.use({ ignoreHTTPSErrors: true });

async function openSettings(page: Page, origin: string, id: string) {
  await page.goto(`${origin}/#/r/${id}`);
  await page.getByLabel('Password', exact).fill('browser fixture input');
  await page.getByRole('button', { name: 'Sign in', ...exact }).click();
  const views = page.getByRole('navigation', { name: 'Repository views', ...exact });
  await views.getByRole('link', { name: 'Settings', ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`#/r/${id}/settings$`));
}

const removeButton = (page: Page) => page.getByRole('button', { name: 'Remove repository', ...exact });
const confirmation = (page: Page, name: string) => page.getByRole('dialog', { name: `Remove ${name}?`, ...exact });

removalTest('repository removal can be cancelled and a confirmed removal returns to Home', async ({ page, studio }) => {
  const requests = () => studio.server.callsOf(ProjectService.method.untrackRepository)
    .map((call) => (call.request as { repositoryId: string }).repositoryId);
  await openSettings(page, studio.origin, 'removal-none');
  const dialog = confirmation(page, 'Removable checkout');
  await removeButton(page).click();
  await expect(dialog.locator('.dialog-body')).toHaveText(
    'The repository leaves LGTM Studio. If it has its own project, its agents stop and the project is archived. Its folders stay on their machines.',
  );
  await dialog.getByRole('button', { name: 'Cancel', ...exact }).click();
  await expect(dialog).toBeHidden();
  expect(requests()).toEqual([]);

  await removeButton(page).click();
  await dialog.getByRole('button', { name: 'Remove repository', ...exact }).click();
  await expect(page).toHaveURL(/#\/home$/);
  await expect(dialog).toBeHidden();
  await expect(page.getByText('Removed Removable checkout.', exact), 'The toast names the action that the owner pressed.').toBeVisible();
  expect(requests()).toEqual(['removal-none']);

  await page.goto(`${studio.origin}/#/r/removal-none`);
  await expect(page.getByText('This repository is not known', exact)).toBeVisible();
});

for (const [kind, name, sentence] of refusals) {
  removalTest(`repository removal shows the server refusal for ${kind}`, async ({ page, studio }) => {
    await openSettings(page, studio.origin, 'removal-' + kind);
    await removeButton(page).click();
    const dialog = confirmation(page, name);
    const remove = dialog.getByRole('button', { name: 'Remove repository', ...exact });
    await remove.click();
    const alert = dialog.getByRole('alert');
    await expect(alert).toBeVisible();
    await expect(alert).toHaveText(sentence);
    await expect(page).toHaveURL(new RegExp(`#/r/removal-${kind}/settings$`));
    await expect(remove).toBeEnabled();
    await dialog.getByRole('button', { name: 'Cancel', ...exact }).click();
    await expect(dialog).toBeHidden();
    await expect(removeButton(page)).toBeVisible();
  });
}
