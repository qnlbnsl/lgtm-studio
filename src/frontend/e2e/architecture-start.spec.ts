// Architecture opens on demand (decision of 2026-12-15): no analysis starts at import, on another page, or without a
// person who asks for it on the Architecture page. These checks count the calls and the jobs to prove it, and then
// follow one deliberate job from Start to a saved graph, through a reload, a second Start, a cancel and a failure.
//
// The website is the real build, and the server is the sample workspace of the mock server (see
// support/architecture-site.ts). A job stands still until the check moves it with `site.control.advance()`.
import { ArchitectureFailureKind as FailureKind, ArchitectureJobState as JobState } from '@lgtm/api/architecture';
import { expect, type Page } from '@playwright/test';
import { architectureSample as sample, architectureTest as test, shot, type ArchitectureSite } from './support/architecture-site';

const exact = { exact: true };
const arch = (page: Page) => page.locator('section.arch');
const startPanel = (page: Page) => page.getByRole('form', { name: 'Draw the Architecture of this repository', ...exact });
const runningPanel = (page: Page) => page.getByRole('region', { name: 'Analysing the repository', ...exact });

/** Chooses the one checkout of the repository on the start panel, and waits for its estimate. */
async function chooseCheckout(page: Page) {
  await startPanel(page).getByRole('radio', { name: /^main · main/ }).check();
  await expect(startPanel(page).getByLabel('Estimate', exact)).toBeVisible();
}

/** Sends one Start call as another window of the same person would, with its own request key. */
async function startAgain(page: Page, site: ArchitectureSite, repositoryId: string) {
  return page.evaluate(async ({ server, repositoryId }) => {
    const reply = await fetch(server + '/lgtm.v1.ArchitectureService/StartArchitectureAnalysis', {
      method: 'POST', credentials: 'include',
      headers: { 'Content-Type': 'application/json', 'Lgtm-Request-Key': crypto.randomUUID().replaceAll('-', '') },
      body: JSON.stringify({ repositoryId, checkout: { folderId: 'folder-' + repositoryId } }),
    });
    return { status: reply.status, body: await reply.json() as { alreadyRunning?: boolean; job?: { id: string } } };
  }, { server: site.server, repositoryId });
}

test('another page and an unopened Architecture tab start no analysis and make no Architecture call', async ({ page, site }) => {
  const repository = sample.fresh.id;
  // Home, the command center, the Files page, the board and the settings each open without one call of Architecture.
  // The Design view with the tab unopened is checked in previews-map.spec.ts, where the server offers a second
  // Design page. On this sample server Architecture is the only Design page, so the Design view opens it.
  await page.goto(site.origin + '/');
  await expect(page).toHaveURL(/#\/home$/);
  await expect.poll(() => site.allCalls()).toContain('ProjectService/WatchRepositories');
  await page.waitForTimeout(400);
  for (const path of ['', 'files', 'board', 'settings']) {
    await page.goto(site.other(repository, path));
    await expect(page.locator('nav.tabrow')).toBeVisible();
    await page.waitForTimeout(400);
  }
  // The repository that already holds a graph is not read either.
  await page.goto(site.other(sample.saved.id, 'files'));
  await expect(page.locator('nav.tabrow')).toBeVisible();
  await page.waitForTimeout(600);
  expect(site.calls()).toEqual([]);
  expect(site.control.calls).toEqual([]);
  expect(site.control.jobs()).toEqual([]);
  // The page did talk to the server, so the count is not empty by accident.
  expect(site.allCalls()).toContain('ProjectService/WatchRepositories');
});

test('opening the tab makes only the watch call, and the start panel says what the analysis reads and costs', async ({ page, site }, info) => {
  const repository = sample.fresh.id;
  await page.goto(site.page(repository));
  await expect(startPanel(page)).toBeVisible();
  await expect(arch(page)).toHaveAttribute('data-phase', 'start');
  await expect(startPanel(page)).toContainText('Nothing has started.');
  await expect(startPanel(page)).toContainText('It runs no code of the repository.');
  await page.waitForTimeout(600);
  expect(site.calls()).toEqual(['WatchArchitecture']);
  expect(site.control.calls).toEqual([{ method: 'WatchArchitecture', repositoryId: repository }]);
  // Start is not possible before a checkout is chosen.
  await expect(startPanel(page).getByRole('button', { name: /^Start the (analysis|scan)$/ })).toBeDisabled();
  await expect(startPanel(page)).toContainText('Choose a checkout first.');

  // Choosing the checkout measures it. The measurement reads no content and starts nothing.
  await chooseCheckout(page);
  const estimate = startPanel(page).getByLabel('Estimate', exact);
  await expect(estimate).toContainText('592 files');
  await expect(estimate).toContainText(/\d+ to \d+ seconds/);
  await expect(estimate).toContainText(/\d+K to \d+K tokens/);
  await expect(startPanel(page).getByRole('combobox', { name: 'Account' })).toHaveValue(sample.account.signInId);
  await expect(startPanel(page).getByRole('button', { name: 'Start the analysis', ...exact })).toBeEnabled();
  await shot(page, info, 'start-panel');
  // Without the agent, the panel promises no tokens.
  await startPanel(page).getByRole('radio', { name: /^Draw from the scan alone/ }).check();
  await expect(estimate).toContainText('No agent, no tokens');
  await expect(startPanel(page).getByRole('button', { name: 'Start the scan', ...exact })).toBeEnabled();
  expect(site.calls()).toEqual(['WatchArchitecture', 'EstimateArchitectureAnalysis']);
  expect(site.control.jobs()).toEqual([]);
});

test('a deliberate start shows progress, survives a reload on the same job, and cannot be started twice', async ({ page, site }, info) => {
  const repository = sample.fresh.id;
  await page.goto(site.page(repository));
  await chooseCheckout(page);
  await startPanel(page).getByRole('button', { name: 'Start the analysis', ...exact }).click();

  await expect(runningPanel(page)).toBeVisible();
  await expect(arch(page)).toHaveAttribute('data-phase', 'running');
  await expect(runningPanel(page)).toContainText('The client is reading the checkout');
  expect(site.control.jobs()).toHaveLength(1);
  const job = site.control.jobs()[0]!;
  expect(job).toMatchObject({ repositoryId: repository, useAgent: true, refresh: false, harness: sample.account.harness, signInId: sample.account.signInId });
  // The page has no Start while the job runs.
  await expect(page.getByRole('button', { name: /^Start the (analysis|scan)$/ })).toHaveCount(0);

  site.control.advance(3);
  const bar = runningPanel(page).getByRole('progressbar', { name: 'Files read', ...exact });
  await expect(bar).toHaveAttribute('aria-valuemax', '592');
  await expect(bar).toHaveAttribute('aria-valuetext', /^\d+ of 592 files$/);
  await expect(runningPanel(page)).toContainText('You can leave this page.');
  await shot(page, info, 'running-job');

  // A reload returns to the same job. It sends no Start.
  await page.reload();
  await expect(runningPanel(page)).toBeVisible();
  await expect(runningPanel(page).getByRole('progressbar', { name: 'Files read', ...exact })).toHaveAttribute('aria-valuetext', /^\d+ of 592 files$/);
  expect(site.control.jobs()).toHaveLength(1);
  expect(site.calls().filter((method) => method === 'StartArchitectureAnalysis')).toHaveLength(1);

  // A Start from another window finds the job that runs, and starts nothing.
  const second = await startAgain(page, site, repository);
  expect(second.status).toBe(200);
  expect(second.body.alreadyRunning).toBe(true);
  expect(second.body.job?.id).toBe(job.id);
  expect(site.control.jobs()).toHaveLength(1);

  // The agent step shows the tokens and their price so far.
  site.control.advance(6);
  await expect(runningPanel(page)).toContainText('The agent is naming the parts');
  await expect(runningPanel(page)).toContainText(/\d+K tokens, about <?\$/);
  // The job ends, and the page shows the graph that it saved.
  site.control.advance(20);
  await expect(arch(page)).toHaveAttribute('data-phase', 'graph');
  await expect(arch(page).getByRole('heading', { name: 'Dockside', level: 2 })).toBeVisible();
  await expect(page.locator('.archb-card[data-id="a:web"]')).toBeVisible();
  expect(site.control.jobs()).toHaveLength(1);
  expect(site.control.state(repository).job).toMatchObject({ id: job.id, state: JobState.SUCCEEDED });
});

test('a running analysis can be cancelled, and nothing is saved from it', async ({ page, site }) => {
  const repository = sample.fresh.id;
  await page.goto(site.page(repository));
  await chooseCheckout(page);
  await startPanel(page).getByRole('radio', { name: /^Draw from the scan alone/ }).check();
  await startPanel(page).getByRole('button', { name: 'Start the scan', ...exact }).click();
  await expect(runningPanel(page)).toBeVisible();
  site.control.advance(2);
  await expect(runningPanel(page).getByRole('progressbar', { name: 'Files read', ...exact })).toHaveAttribute('aria-valuetext', /^\d+ of 592 files$/);
  await runningPanel(page).getByRole('button', { name: 'Cancel', ...exact }).click();

  const ended = page.getByRole('region', { name: 'The analysis was cancelled', ...exact });
  await expect(ended).toBeVisible();
  await expect(ended).toContainText('You cancelled this analysis. Nothing was saved from it.');
  await expect(arch(page)).toHaveAttribute('data-phase', 'ended');
  expect(site.control.state(repository).job?.state).toBe(JobState.CANCELLED);
  // The cancelled job never continues.
  site.control.advance(20);
  await page.waitForTimeout(300);
  expect(site.control.state(repository).graph).toBeUndefined();
  await expect(ended.getByRole('button', { name: 'Retry', ...exact })).toBeEnabled();
  // A reload shows the same end, and starts nothing.
  await page.reload();
  await expect(page.getByRole('region', { name: 'The analysis was cancelled', ...exact })).toBeVisible();
  expect(site.control.jobs()).toHaveLength(1);
});

test('a failed analysis says why, and Retry starts one new job that succeeds', async ({ page, site }) => {
  const repository = sample.fresh.id;
  site.control.failNext(FailureKind.AGENT);
  await page.goto(site.page(repository));
  await chooseCheckout(page);
  await startPanel(page).getByRole('button', { name: 'Start the analysis', ...exact }).click();
  await expect(runningPanel(page)).toBeVisible();
  site.control.advance(20);

  const failed = page.getByRole('region', { name: 'The analysis failed', ...exact });
  await expect(failed).toBeVisible();
  await expect(failed.getByRole('alert')).toContainText('The Architecture agent did not finish its answer.');
  await expect(failed).toContainText('Retry uses the same checkout and the same account.');
  expect(site.control.state(repository).job).toMatchObject({ state: JobState.FAILED, failure: FailureKind.AGENT });
  expect(site.control.state(repository).graph).toBeUndefined();
  // The choices can be changed before the retry.
  await failed.getByRole('button', { name: 'Change the choices', ...exact }).click();
  await expect(startPanel(page)).toBeVisible();
  await failed.getByRole('button', { name: 'Change the choices', ...exact }).click();
  await expect(startPanel(page)).toHaveCount(0);

  await failed.getByRole('button', { name: 'Retry', ...exact }).click();
  await expect(runningPanel(page)).toBeVisible();
  expect(site.control.jobs()).toHaveLength(2);
  expect(site.control.jobs()[1]).toMatchObject({ useAgent: true, signInId: sample.account.signInId });
  site.control.advance(20);
  await expect(arch(page)).toHaveAttribute('data-phase', 'graph');
  await expect(page.locator('.archb-card[data-id="a:server"]')).toBeVisible();
  expect(site.control.jobs()).toHaveLength(2);
});

test('two repositories do not see the graph of each other', async ({ page, site }) => {
  // One repository has a graph. The other two show the start panel.
  await page.goto(site.page(sample.saved.id));
  await expect(arch(page).getByRole('heading', { name: 'Dockside', level: 2 })).toBeVisible();
  const saved = site.control.state(sample.saved.id).graph!.id;
  await page.goto(site.page(sample.small.id));
  await expect(startPanel(page)).toBeVisible();

  // A scan of the small repository draws the small repository.
  await chooseCheckout(page);
  await startPanel(page).getByRole('radio', { name: /^Draw from the scan alone/ }).check();
  await startPanel(page).getByRole('button', { name: 'Start the scan', ...exact }).click();
  await expect(runningPanel(page)).toBeVisible();
  site.control.advance(20);
  await expect(arch(page).getByRole('heading', { name: 'Fieldnotes', level: 2 })).toBeVisible();
  await expect(page.locator('.archb-card[data-id="a:cli"]')).toBeVisible();
  await expect(page.locator('.archb-card[data-id="a:web"]')).toHaveCount(0);
  // The scan alone says that no agent reviewed the boundaries.
  await expect(arch(page)).toContainText('The boundaries follow the folders, and no agent reviewed them.');

  // The first repository still holds its own graph, and the third still has none.
  expect(site.control.state(sample.saved.id).graph!.id).toBe(saved);
  expect(site.control.state(sample.small.id).graph!.id).not.toBe(saved);
  await page.goto(site.page(sample.saved.id));
  await expect(page.locator('.archb-card[data-id="a:web"]')).toBeVisible();
  await expect(page.locator('.archb-card[data-id="a:cli"]')).toHaveCount(0);
  await page.goto(site.page(sample.fresh.id));
  await expect(startPanel(page)).toBeVisible();
  // The graph of one repository cannot be read under the name of another.
  const status = await page.evaluate(async ({ server, repositoryId, graphId }) => (await fetch(server + '/lgtm.v1.ArchitectureService/GetArchitectureGraph', {
    method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ repositoryId, graphId }),
  })).status, { server: site.server, repositoryId: sample.small.id, graphId: saved });
  expect(status).toBe(404);
  expect(site.control.jobs()).toHaveLength(1);
});
