// The approval of an import and its deliverables.
//
// - The Extras step names the size of the selected work and starts the import.
// - The header of the Import center, the project tree and the tab name what waits for the owner, and lead to it.
// - The Deliverables tab holds the written requirements, their approval and later their state. The earlier address
//   of the end result opens it.
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentService, AgentState } from '@lgtm/api/agents';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing, ImportStatus, ProjectService } from '@lgtm/api/projects';
import { RequestService, RequestState } from '@lgtm/api/requests';
import { SprintLane, TaskState, WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { goTo, openStudio, studioTest, type StudioSite } from './support/studio/server';
import { importWorkspace } from './support/studio/import-projects';

const exact = { exact: true };
const id = 'importlgtm', root = '/p/' + id;
// Pictures are written only when LGTM_IMPORT_SCREENSHOTS names a folder, so an ordinary run leaves no files.
const shots = process.env.LGTM_IMPORT_SCREENSHOTS;
const shoot = async (page: Page, name: string) => { if (shots) await page.screenshot({ path: `${shots}/${name}.png` }); };

// The specs give the approval its effect.
const test = studioTest(() => importWorkspace().answer(WorkService.method.agreeEndResult, () => ({})));
test.use({ ignoreHTTPSErrors: true, ...(shots && { colorScheme: 'dark', viewport: { width: 1440, height: 900 } }) });
test.beforeEach(({}, info) => { test.skip(info.project.name !== 'desktop', 'The Import center is designed for a laptop.'); });

const statements = [
  { number: 1, text: 'The guide in .lgtm/repository.md describes apps/web, services/api and the shared packages.\n- It names the entry point and the commands of each product.' },
  { number: 2, text: 'The website in apps/web is in OpenPencil with sample data.\n- [design-edit:design/studio.fig] The drawing holds each screen and state.\n- [screens:38] Each screen opens in the preview.\n- [components:linked] Each component links to its source.' },
  { number: 3, text: 'The component library in packages/ui is in OpenPencil.\n- [design-edit:design/studio.fig] Each component has a master with its variants.' },
  { number: 4, text: 'The tests of apps/web and services/api are matched to their suites.' },
];
const reason = 'Statement 5 includes the user interface of services/examples, which Extras do not hold.';
const example = { number: 5, text: 'The sample pages in services/examples are in OpenPencil.\n- [screens:3] Each page opens in the preview.', outsideExtras: true };
const written = { goal: '', revision: 2, statements, nextSteps: 'The teams of the website and of the library work side by side.' };

function saveExtras(studio: StudioSite, ready: boolean) {
  const cell = (component: string, part: ImportPart) => ({ component, part, timing: Timing.NOW });
  studio.server.change(ProjectService.method.watchProjects, id, { importScopeReady: ready, settings: { importExtras: { suites: ['web'], cells: [
    cell('apps/web', ImportPart.INTERFACE), cell('packages/ui', ImportPart.INTERFACE), cell('apps/web', ImportPart.TESTS), cell('services/api', ImportPart.TESTS),
  ] } } });
}
const stage = (studio: StudioSite, phaseId: string, endResult: object) =>
  studio.server.save(WorkService.method.watchProjectStages, { id, phaseId, endResult } as { id: string });
const lead = (studio: StudioSite, state: AgentState) => studio.server.change(AgentService.method.watchAgents, id + '-lead', { state });

async function open(page: Page, studio: StudioSite, path: string) {
  await openStudio(page, studio);
  await page.evaluate(() => { window.lgtm.store.state.expanded['repo:lgtm'] = true; });
  await goTo(page, root + path);
}
const status = (page: Page) => page.locator('.ic-status');
const tree = (page: Page) => page.locator('.tree-row.project[aria-current="page"] .state');
const tab = (page: Page) => page.getByRole('navigation', { name: 'Project views', ...exact }).getByRole('link', { name: /^Deliverables/ });

test('Extras names the size of the selected work, and the save starts the import', async ({ page, studio }) => {
  await open(page, studio, '/center/extras');
  await expect(status(page)).toHaveText('Waiting for your decision · Extras');
  await expect(tree(page)).toHaveText('Choosing extras');
  const foot = page.locator('.ex-foot');
  // 38 screens of the website with 14 of the library, and the tests of four components.
  const count = (name: string) => foot.getByRole('row').filter({ has: page.getByRole('rowheader', { name, ...exact }) }).getByRole('cell').first();
  await expect(count('Screens')).toHaveText('52');
  await expect(count('Tests')).toHaveText('543');
  await page.getByRole('radio', { name: 'Skip for User interface of packages/ui', ...exact }).check();
  await expect(count('Screens')).toHaveText('38');
  await expect(count('Tests')).toHaveText('543');
  await expect(foot).toContainText('Estimated time');
  await page.getByRole('radio', { name: 'Now for User interface of packages/ui', ...exact }).check();
  await shoot(page, '1-extras-before-saving');
  await expect(page.getByRole('button', { name: 'Skip all extras', ...exact })).toBeVisible();
  await page.getByRole('button', { name: 'Save and start import', ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/center/import$`));
  expect(studio.server.callsOf(RequestService.method.finishImportExtras)).toHaveLength(1);
  expect(studio.server.callsOf(WorkService.method.agreeEndResult)).toHaveLength(0);
});

test('the save opens the progress with the lead before the deliverables are written', async ({ page, studio }) => {
  studio.server.answer(RequestService.method.finishImportExtras, ({ extras }) => {
    saveExtras(studio, false);
    return { extras };
  });
  lead(studio, AgentState.WORKING);
  await open(page, studio, '/center/extras');
  await expect(page.locator('.mc-talk')).toHaveCount(0);
  await page.getByRole('button', { name: 'Save and start import', ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/center/import$`));
  await expect(page.locator('.mc-talk')).toBeVisible();
  await expect(page.locator('.ic-progress')).toContainText('Import requirements saved. Preparing deliverables');
  await shoot(page, 'progress-1-before-deliverables');
  await expect(page.locator('.pl-head').getByRole('button', { name: 'Review deliverables', ...exact })).toHaveCount(0);
  saveExtras(studio, true);
  await expect(page.locator('.pl-head')).toContainText('The requirements are ready for approval.');
  await expect(page.locator('.pl-head').getByRole('button', { name: 'Review deliverables', ...exact })).toBeEnabled();
  saveExtras(studio, false);
  // The import opens on the same page later, and the saved choices are closed.
  await goTo(page, root + '/center');
  await expect(page.locator('.ic-progress')).toBeVisible();
  await goTo(page, root + '/center/extras');
  await expect(page.locator('.ex-foot')).toContainText('Import requirements saved');
  await expect(page.locator('.ex-table input:enabled, .ex-table .ex-all:enabled, .ex-table .ex-set:enabled')).toHaveCount(0);
});

test('the lead writes the requirements while nothing waits for the owner', async ({ page, studio }) => {
  saveExtras(studio, false);
  lead(studio, AgentState.WORKING);
  await open(page, studio, '/center/extras');
  await expect(status(page)).toHaveText('Import in progress');
  await expect(status(page).getByRole('link')).toHaveCount(0);
  await expect(tree(page)).toHaveText('Import in progress');
  await expect(tab(page)).toHaveText('Deliverables');
  await expect(page.locator('.ex-foot')).toContainText('Import requirements saved. Preparing deliverables');
  await shoot(page, '2-lead-writes-requirements');
  const review = page.locator('.ex-foot').getByRole('button', { name: 'Review deliverables', ...exact });
  await expect(review).toHaveCount(0);
  await tab(page).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/deliverables$`));
  // A draft offers no approval before the lead has confirmed it.
  stage(studio, 'define', { ...written, revision: 1 });
  const view = page.getByRole('complementary', { name: 'Import requirements', ...exact });
  await expect(view.locator('.mc-st')).toHaveCount(4);
  await expect(view.getByText('The import lead is preparing the requirements.', exact)).toBeVisible();
  await expect(view.getByRole('button', { name: 'Approve requirements and start import' })).toHaveCount(0);
});

test('the review buttons follow readiness, and the chat of the Import lead shows none', async ({ page, studio }) => {
  saveExtras(studio, false);
  await open(page, studio, '/center/extras');
  await page.getByRole('button', { name: 'Import lead', ...exact }).click();
  const talk = page.locator('.mc-talk');
  const review = (selector: string) => page.locator(selector).getByRole('button', { name: 'Review deliverables', ...exact });
  await expect(talk).toBeVisible();
  await expect(review('.mc-talk')).toHaveCount(0);
  await expect(review('.ex-foot')).toHaveCount(0);
  saveExtras(studio, true);
  await expect(review('.ex-foot')).toBeEnabled();
  await expect(review('.mc-talk')).toHaveCount(0);
  saveExtras(studio, false);
  await expect(review('.mc-talk')).toHaveCount(0);
  await expect(review('.ex-foot')).toHaveCount(0);
  saveExtras(studio, true);
  await review('.ex-foot').click();
  await expect(page).toHaveURL(new RegExp(`#${root}/deliverables$`));

  await goTo(page, root + '/conversation/' + id + '-s1');
  await expect(page.getByText('Explorer 1', exact).first()).toBeVisible();
  await goTo(page, root + '/center/discover');
  await expect(page.locator('.dc-next .primary')).toHaveText('Review deliverables');
  await review('.dc-next').click();
  await expect(page).toHaveURL(new RegExp(`#${root}/deliverables$`));
  stage(studio, 'import', { ...written, agreed: true, agreedRevision: 2 });
  await goTo(page, root + '/center');
  await expect(review('.pl-head')).toHaveClass(/primary/);
  await expect(review('.mc-talk')).toHaveCount(0);
  // Refused previews take the confirmation back during the work. Approved deliverables stay open.
  saveExtras(studio, false);
  await expect(review('.pl-head')).toHaveClass(/primary/);
  await expect(review('.mc-talk')).toHaveCount(0);
  await review('.pl-head').click();
  await expect(page).toHaveURL(new RegExp(`#${root}/deliverables$`));
});

test('requirements outside Extras wait in Deliverables, and every place leads there', async ({ page, studio }) => {
  saveExtras(studio, true);
  stage(studio, 'define', { ...written, statements: [...statements, example], approvalReasons: [reason] });
  studio.server.answer(WorkService.method.agreeEndResult, ({ revision }) => {
    const endResult = { ...written, statements: [...statements, example], agreed: true, agreedRevision: revision, agreedAt: timestampFromMs(Date.now()) };
    stage(studio, 'import', endResult);
    return { stage: { id, phaseId: 'import', endResult } } as object;
  });
  await open(page, studio, '/center/extras');
  await expect(status(page)).toHaveText('Waiting for your approval');
  await expect(tree(page)).toHaveText('Waiting for you');
  await expect(tab(page)).toHaveText(/Deliverables\s*1/);
  await expect(page.locator('.ex-foot').getByRole('button', { name: 'Review deliverables', ...exact })).toHaveClass(/primary/);
  await shoot(page, '3-waits-for-decision');
  await status(page).getByRole('link', { name: 'Waiting for your approval', ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/deliverables$`));
  await expect(tab(page)).toHaveAttribute('aria-current', 'page');
  const view = page.getByRole('complementary', { name: 'Import requirements', ...exact });
  await expect(view.getByRole('region', { name: 'Outside the saved Extras', ...exact }).getByRole('listitem')).toHaveText([reason]);
  await expect(view.locator('.mc-st')).toHaveCount(5);
  // The lead wrote that statement beyond the choice, so the owner did not request it.
  await expect(view.locator('.mc-origin')).toHaveText([...Array(4).fill('Requested by you'), 'Outside the saved Extras']);
  await shoot(page, '4-deliverables-before-the-start');
  // The earlier address keeps working, with its query.
  await goTo(page, root + '/end-result?proposal=7');
  await expect(page).toHaveURL(new RegExp(`#${root}/deliverables\\?proposal=7$`));
  await expect(tab(page)).toHaveAttribute('aria-current', 'page');
  await view.getByRole('button', { name: 'Approve requirements and start import', ...exact }).click();
  await expect.poll(() => studio.server.callsOf(WorkService.method.agreeEndResult).map(call => call.request)).toMatchObject([{ projectId: id, revision: 2 }]);
  await expect(page.getByRole('complementary', { name: 'Import deliverables', ...exact })).toBeVisible();
  await expect(tab(page)).toHaveText('Deliverables');
});

test('Deliverables shows the state, the tasks and the evidence of each deliverable', async ({ page, studio }) => {
  saveExtras(studio, true);
  stage(studio, 'import', { ...written, agreed: true, agreedRevision: 2, agreedAt: timestampFromMs(Date.now()), agreedByExtras: true });
  const sprint = (number: number, name: string, phaseId: string, lane: SprintLane, outputs: object[] = []) =>
    studio.server.save(WorkService.method.watchSprints, { id: 'deliverable-' + number, projectId: id, number, name, goal: name, phaseId, lane, statements: [number],
      label: 'LS-A04-' + number, projectCode: 'A04', repositoryLetters: 'LS', taskCounts: {}, outputs } as { id: string });
  sprint(1, 'Repository guide', 'done', SprintLane.DONE, [{ phaseId: 'verify', text: 'The guide names the entry point of each product.' }]);
  sprint(2, 'Website screens', 'execute', SprintLane.IN_PROGRESS);
  sprint(3, 'Component library', 'verify', SprintLane.REVIEW);
  for (const n of [1, 2, 3, 4, 5]) studio.server.save(WorkService.method.watchTasks, { id: 'screens-' + n, projectId: id, sprintId: 'deliverable-2', number: n, title: 'Screens ' + n,
    state: n < 3 ? TaskState.DONE : TaskState.QUEUED, label: 'LS-A04-T' + n } as { id: string });
  await open(page, studio, '/deliverables');
  const view = page.getByRole('complementary', { name: 'Import deliverables', ...exact });
  await expect(view.locator('.mc-st-state')).toHaveText(['Holds', 'Being built', 'In review', 'Not started']);
  await expect(view.locator('.mc-doc-head')).toContainText('approved by Extras at');
  await expect(view.locator('.mc-st').nth(1)).toContainText('2 of 5 tasks done.');
  await view.getByRole('button', { name: 'Evidence', ...exact }).click();
  await expect(view.locator('.mc-st').first()).toContainText('The guide names the entry point of each product.');
  await expect(view.getByRole('button', { name: 'Reopen', ...exact })).toBeVisible();
  await expect(view.getByRole('button', { name: 'Approve requirements and start import' })).toHaveCount(0);
  await expect(tab(page)).toHaveText('Deliverables');
  await shoot(page, '5-deliverables-during-the-work');
});

test('a question of the lead leads from the header to Questions', async ({ page, studio }) => {
  saveExtras(studio, false);
  const question = { id: 'q-previews', agentId: id + '-lead', projectId: id, runnerId: 'studio', state: RequestState.OPEN, askedAt: timestampFromMs(Date.now() - 60_000),
    body: { case: 'question' as const, value: { message: 'May Studio start the website?', questions: [{ header: 'Previews', text: 'May Studio start the website?', options: [{ label: 'Yes' }, { label: 'No' }] }] } } };
  studio.server.save(RequestService.method.watchRequests, question);
  await open(page, studio, '/center/extras');
  await expect(status(page)).toHaveText('Waiting for your answer');
  await expect(tree(page)).toHaveText('Waiting for you');
  await expect(tab(page)).toHaveText('Deliverables');
  await status(page).getByRole('link').click();
  await expect(page).toHaveURL(new RegExp(`#${root}/questions/q-previews$`));
});

test('every other decision of the owner has its place in the header', async ({ page, studio }) => {
  const discovery = (state: string) => ['products', 'architecture'].map(part => ({ part, state: part === 'products' ? 'reported' : state }));
  studio.server.change(ProjectService.method.watchProjects, id, { importDiscoverySettled: false, importFinalized: false, importDiscovery: discovery('partial') });
  await open(page, studio, '/center');
  await expect(status(page).getByRole('link', { name: 'Waiting for your decision · Discover', ...exact })).toHaveAttribute('href', `#${root}/center/discover`);
  await expect(tree(page)).toHaveText('Waiting for you');
  // The map runs again, so nothing waits for the owner.
  studio.server.change(ProjectService.method.watchProjects, id, { importDiscovery: discovery('working') });
  await expect(status(page)).toHaveText('Import in progress');
  await expect(tree(page)).toHaveText('Discovering');

  // A proposal waits, and then a review that spent its rounds.
  studio.server.change(ProjectService.method.watchProjects, id, { importDiscoverySettled: true, importFinalized: true, importDiscovery: discovery('mapped') });
  saveExtras(studio, true);
  const proposal = { number: 6, text: 'Add a search to the guide.', proposed: true, pending: true };
  stage(studio, 'define', { ...written, statements: [...statements, proposal], approvalReasons: ['Statement 6 is a proposal.'] });
  await expect(status(page).getByRole('link', { name: 'Waiting for your decision', ...exact })).toHaveAttribute('href', `#${root}/deliverables?proposal=6`);
  stage(studio, 'import', { ...written, agreed: true, agreedRevision: 2 });
  await expect(status(page)).toHaveText('Import in progress');
  studio.server.save(WorkService.method.watchSprints, { id: 'paused', projectId: id, number: 1, name: 'Repository guide', goal: 'Guide', phaseId: 'paused', lane: SprintLane.IN_PROGRESS,
    statements: [1], label: 'LS-A04-1', projectCode: 'A04', repositoryLetters: 'LS', taskCounts: {} } as { id: string });
  await expect(status(page).getByRole('link', { name: 'Waiting for your decision', ...exact })).toHaveAttribute('href', `#${root}/deliverables`);
  await expect(tab(page)).toHaveText(/Deliverables\s*1/);
});

test('reopened requirements wait for the approval of their revision', async ({ page, studio }) => {
  saveExtras(studio, true);
  // Extras approved revision 2. The owner reopened it, and the lead wrote revision 3.
  stage(studio, 'import', { ...written, revision: 3, agreed: false });
  await open(page, studio, '/deliverables');
  await expect(tree(page)).toHaveText('Waiting for you');
  await expect(tab(page)).toHaveText(/Deliverables\s*1/);
  const view = page.getByRole('complementary', { name: 'Import requirements', ...exact });
  await expect(view.getByText('The import lead is preparing the requirements.', exact)).toHaveCount(0);
  await shoot(page, '6-reopened-requirements');
  await view.getByRole('button', { name: 'Approve revised requirements', ...exact }).click();
  await expect.poll(() => studio.server.callsOf(WorkService.method.agreeEndResult).map(call => call.request)).toMatchObject([{ projectId: id, revision: 3 }]);
  await goTo(page, root + '/center');
  await expect(status(page).getByRole('link', { name: 'Waiting for your approval', ...exact })).toHaveAttribute('href', `#${root}/deliverables`);
});

test('a proposal waits for the owner only after the lead confirmed the draft', async ({ page, studio }) => {
  saveExtras(studio, false);
  const proposal = { number: 6, text: 'Add a search to the guide.', proposed: true, pending: true };
  stage(studio, 'define', { ...written, statements: [...statements, proposal], approvalReasons: ['Statement 6 is a proposal.'] });
  await open(page, studio, '/center/extras');
  await expect(status(page)).toHaveText('Import in progress');
  await expect(tree(page)).toHaveText('Import in progress');
  await expect(tab(page)).toHaveText('Deliverables');
  saveExtras(studio, true);
  await expect(status(page)).toHaveText('Waiting for your decision');
  await expect(tree(page)).toHaveText('Waiting for you');
  await expect(tab(page)).toHaveText(/Deliverables\s*1/);
  // Another choice about refused previews takes the confirmation back. A proposal during the work still waits.
  saveExtras(studio, false);
  stage(studio, 'import', { ...written, revision: 3, statements: [...statements, proposal], agreed: true, agreedRevision: 2, agreedByExtras: true });
  await expect(status(page).getByRole('link', { name: 'Waiting for your decision', ...exact })).toHaveAttribute('href', `#${root}/deliverables?proposal=6`);
  await expect(tree(page)).toHaveText('Waiting for you');
  await expect(tab(page)).toHaveText(/Deliverables\s*1/);
});

test('an import that ends takes no decision about its deliverables', async ({ page, studio }) => {
  saveExtras(studio, true);
  const change = (value: object) => studio.server.change(ProjectService.method.watchProjects, id, value);
  const view = page.getByRole('complementary', { name: /^Import (requirements|deliverables)$/ });
  const actions = view.getByRole('button', { name: /^(Approve|Reopen|Retry|Keep on|Push and|Allow one)/ });
  const proposal = { number: 6, text: 'Add a search to the guide.', proposed: true, pending: true };
  change({ importEndRequested: true });
  stage(studio, 'define', { ...written, statements: [...statements, proposal], approvalReasons: ['Statement 6 is a proposal.'] });
  await open(page, studio, '/deliverables');
  await expect(view.getByText('Waiting for the import report', exact)).toBeVisible();
  await expect(view.getByText('The import lead is preparing the requirements.', exact)).toHaveCount(0);
  await expect(view.getByRole('radio')).toHaveCount(0);
  await expect(view.getByText('needs your decision')).toHaveCount(0);
  await expect(view.locator('.mc-st')).toHaveCount(5);
  await expect(actions).toHaveCount(0);
  await expect(tab(page)).toHaveText('Deliverables');
  await shoot(page, '7-import-ends');
  // The report ended the import before its work.
  change({ importEndRequested: false, importStatus: ImportStatus.PARTIAL });
  await expect(view.getByText('Waiting for the import report', exact)).toHaveCount(0);
  await expect(view.getByText('The import lead is preparing the requirements.', exact)).toHaveCount(0);
  await expect(actions).toHaveCount(0);
  // An import that stopped during its work or its delivery offers no action either.
  stage(studio, 'import', { ...written, agreed: true, agreedRevision: 2 });
  await expect(view.locator('.mc-doc-foot')).toContainText('Agreed');
  await expect(actions).toHaveCount(0);
  stage(studio, 'delivery', { ...written, agreed: true, agreedRevision: 2 });
  await expect(view.getByText('Imported locally', exact)).toBeVisible();
  await expect(actions).toHaveCount(0);
  change({ importStatus: ImportStatus.IN_PROGRESS });
  // The requirements stay agreed after the work, so the delivery offers no reopening.
  await expect(actions).toHaveText(['Keep on branch', 'Push and open pull request']);
});

test('a local merge that did not finish waits for the owner', async ({ page, studio }) => {
  saveExtras(studio, true);
  studio.server.change(ProjectService.method.watchProjects, id, { localImportBase: 'main' });
  stage(studio, 'delivery', { ...written, agreed: true, agreedRevision: 2, agreedByExtras: true });
  await open(page, studio, '/center/import');
  await expect(status(page)).toHaveText('Waiting for your decision');
  await expect(tab(page)).toHaveText(/Deliverables\s*1/);
  await status(page).getByRole('link').click();
  await expect(page).toHaveURL(new RegExp(`#${root}/deliverables$`));
  await expect(page.getByRole('button', { name: 'Retry local merge', ...exact })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Reopen', ...exact })).toHaveCount(0);
  await shoot(page, '8-local-merge-pending');
});

test('a measured import keeps its percentage in the tree and marks what waits', async ({ page, studio }) => {
  // The owner skipped all extras, so the five guide tasks, the candidate review and delivery measure the import.
  studio.server.change(ProjectService.method.watchProjects, id, { importScopeReady: true, settings: { importExtras: { suites: [], cells: [] } } });
  stage(studio, 'import', { ...written, statements: statements.slice(0, 1), agreed: true, agreedRevision: 2, agreedByExtras: true });
  const sprint = { id: 'guide', projectId: id, number: 1, name: 'Repository guide', goal: 'Guide', phaseId: 'execute', lane: SprintLane.IN_PROGRESS,
    statements: [1], label: 'LS-A04-1', projectCode: 'A04', repositoryLetters: 'LS', taskCounts: { done: 3, queued: 2 } };
  studio.server.save(WorkService.method.watchSprints, sprint as { id: string });
  await open(page, studio, '/center/import');
  await expect(tree(page)).toHaveText('43%');
  await expect(tree(page).getByRole('img')).toHaveCount(0);
  studio.server.save(WorkService.method.watchSprints, { ...sprint, phaseId: 'paused' } as { id: string });
  await expect(tree(page).getByRole('img', { name: 'Waiting for your decision', ...exact })).toBeVisible();
  await expect(tree(page)).toHaveText('43%');
  await shoot(page, '9-percentage-and-wait');
});
