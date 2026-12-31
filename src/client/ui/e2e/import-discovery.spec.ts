// The discovery of an import settles before its choices.
//
// - A part that waits or runs offers nothing. One that ended without a result says why, and offers a restart and a skip.
// - The later steps open when the server reports the discovery as settled.
// - The products checklist takes a selection or none, and one that closed without an answer opens again.
import { AgentService, AgentState } from '@lgtm/api/agents';
import { ArchitectureService, ImportDiscoveryDecision } from '@lgtm/api/architecture';
import { ProjectService } from '@lgtm/api/projects';
import { RequestAnswerer, RequestOutcome, RequestService, RequestState } from '@lgtm/api/requests';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { Code, ConnectError } from '@connectrpc/connect';
import { expect, type Locator, type Page } from '@playwright/test';
import { goTo, openStudio, studioTest } from './support/studio/server';
import { billingProducts, importWorkspace, productsQuestion } from './support/studio/import-projects';

const shots = process.env.LGTM_IMPORT_SCREENSHOTS;
const shoot = async (page: Page, name: string) => { if (shots) await page.screenshot({ path: `${shots}/${name}.png` }); };
const wizard = studioTest(importWorkspace);
wizard.use({ ignoreHTTPSErrors: true });

const id = 'importbilling';
const step = (page: Page, name: string) => page.getByRole('list', { name: 'Import steps', exact: true })
  .getByRole('button', { name: new RegExp('^\\d?\\s*' + name) });
const inside = async (page: Page, part: Locator) => {
  const box = (await part.boundingBox())!;
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(page.viewportSize()!.width);
};
type Part = { part: string; state: string; detail?: string; waived?: boolean; workerId?: string; jobId?: string };
const settledPart = (p: Part) => !!p.waived || p.state === 'reused' || p.state === (p.part === 'architecture' ? 'mapped' : 'reported');

for (const width of [1440, 900]) wizard(`each part that ended without a result is restarted or skipped at ${width} pixels`, async ({ page, studio }, info) => {
  wizard.skip(info.project.name !== 'desktop', 'The case sets its own widths.');
  await page.setViewportSize({ width, height: 900 });
  const { server } = studio;
  let parts: Part[] = [
    { part: 'products', state: 'reported', detail: 'Found 2 products', workerId: 'importbilling-s1' },
    { part: 'dependencies', state: 'working', workerId: 'importbilling-s2' },
    { part: 'interface', state: 'blocked', detail: 'The import lead ended its turn before it started this explorer.' },
    { part: 'tests', state: 'failed', detail: 'The explorer errored before its report. Its process ended.', workerId: 'importbilling-s3' },
    { part: 'architecture', state: 'partial', detail: 'The account offers no permission level for the Architecture agent.' },
  ];
  const save = (next: Part[]) => {
    parts = next;
    server.change(ProjectService.method.watchProjects, id, { importDiscovery: parts, importDiscoverySettled: parts.every(settledPart), importFinalized: parts.every(settledPart) });
  };
  save(parts);
  server.set(ArchitectureService.method.watchArchitecture, []);
  let refuse = true;
  server.answer(ArchitectureService.method.decideImportDiscovery, ({ part, decision }) => {
    if (refuse) { refuse = false; throw new ConnectError('The runner is offline.', Code.Unavailable); }
    save(parts.map((p) => p.part !== part ? p : decision === ImportDiscoveryDecision.GO_ON ? { ...p, waived: true } : { ...p, state: 'pending', detail: '' }));
    return {};
  });
  await openStudio(page, studio);
  await goTo(page, `/p/${id}/center`);
  const open = page.getByRole('group', { name: 'Needs attention', exact: true });
  const part = (name: string) => page.locator(`.dc-panel [data-part="${name}"]`);
  const progress = page.getByRole('region', { name: 'Progress', exact: true });
  await expect(open).toHaveCount(3);
  await expect(progress.getByRole('listitem')).toHaveCount(6);
  await expect(progress).toContainText('1 of 6 done');
  await expect(part('tests').getByRole('link')).toHaveAttribute('href', '#/p/importbilling/conversation/importbilling-s3');
  await expect(part('dependencies')).toContainText('Working');
  await expect(part('dependencies').getByRole('button')).toHaveCount(0);
  for (const name of ['interface', 'tests', 'architecture'])
    await expect(part(name).getByRole('button')).toHaveText(['Restart', 'Skip']);
  await expect(page.getByRole('heading', { name: 'The map of billing-api is incomplete' })).toBeVisible();
  await expect(part('interface')).toContainText('before it started this explorer');
  await expect(part('tests')).toContainText('Its process ended.');
  for (const later of ['Products', 'Extras', 'Import']) await expect(step(page, later)).toBeDisabled();
  for (const button of await open.getByRole('button').all()) await inside(page, button);
  await shoot(page, `discover-open-${width}`);

  // A refusal stays beside its part.
  await part('architecture').getByRole('button', { name: 'Restart' }).click();
  await expect(part('architecture').getByRole('alert')).toHaveText('The runner is offline.');
  await shoot(page, `discover-refused-${width}`);
  await part('architecture').getByRole('button', { name: 'Restart' }).click();
  await expect(progress.locator('[data-part="architecture"]')).toContainText('Waiting');
  await expect(part('architecture').getByRole('button')).toHaveCount(0);
  // The decision names the run that the owner saw.
  save(parts.map((p) => p.part === 'dependencies' ? { ...p, state: 'interrupted', detail: 'The explorer gives no output.' } : p));
  await part('dependencies').getByRole('button', { name: 'Restart' }).click();
  await expect(progress.locator('[data-part="dependencies"]')).toContainText('Waiting');
  expect(server.callsOf(ArchitectureService.method.decideImportDiscovery).at(-1)!.request).toMatchObject({ part: 'dependencies', attempt: 'importbilling-s2' });
  save(parts.map((p) => p.part === 'architecture' ? { ...p, state: 'mapped' } : p.part === 'dependencies' ? { ...p, state: 'reported' } : p));
  // A question that was asked before the discovery settled opens no step.
  server.save(RequestService.method.watchRequests, productsQuestion(id, billingProducts));
  await expect(page.getByRole('heading', { name: 'Discovery ended for billing-api' })).toBeVisible();
  await expect(step(page, 'Products')).toBeDisabled();

  await part('tests').getByRole('button', { name: 'Skip' }).click();
  await expect(part('tests')).toContainText('Skipped');
  await expect(part('tests').getByRole('button')).toHaveText(['Restart']);
  await expect(step(page, 'Products')).toBeDisabled();
  await part('interface').getByRole('button', { name: 'Skip' }).click();
  await expect(open).toHaveCount(0);
  await expect(step(page, 'Products')).toHaveAttribute('aria-current', 'step');
  await step(page, 'Discover').click();
  await shoot(page, `discover-without-${width}`);
  await expect(page.getByRole('button', { name: 'Choose products', exact: true })).toBeVisible();
});

for (const width of [1440, 900]) wizard(`a part that runs offers nothing and one that stalls offers both ways on at ${width} pixels`, async ({ page, studio }, info) => {
  wizard.skip(info.project.name !== 'desktop', 'The case sets its own widths.');
  await page.setViewportSize({ width, height: 900 });
  const { server } = studio;
  await openStudio(page, studio);
  await goTo(page, `/p/${id}/center`);
  const working = page.locator('.dc-panel [data-part="dependencies"]');
  const both = async () => expect(working.getByRole('button')).toHaveText(['Restart', 'Skip']);
  const none = async () => { await expect(working).toContainText('Working'); await expect(working.getByRole('button')).toHaveCount(0); };
  await none();
  await shoot(page, `discover-working-${width}`);
  server.change(RunnerService.method.watchRunners, 'buildbox', { state: RunnerState.OFFLINE });
  await none();
  server.change(RunnerService.method.watchRunners, 'buildbox', { state: RunnerState.ONLINE });
  server.change(ProjectService.method.watchProjects, id, { importDiscovery: [
    { part: 'products', state: 'pending' },
    { part: 'dependencies', state: 'interrupted', detail: 'The explorer gives no output.', workerId: 'importbilling-s2' },
    { part: 'interface', state: 'reported', workerId: 'importbilling-s3' },
    { part: 'tests', state: 'working', workerId: 'importbilling-s4' },
    { part: 'architecture', state: 'working', jobId: 'job-importbilling' },
  ] });
  await both();
  await inside(page, working.getByRole('button').last());
  await shoot(page, `discover-running-${width}`);
  server.change(RunnerService.method.watchRunners, 'buildbox', { state: RunnerState.OFFLINE });
  await both();
  server.change(RunnerService.method.watchRunners, 'buildbox', { state: RunnerState.ONLINE });
  server.change(AgentService.method.watchAgents, id + '-lead', { state: AgentState.STOPPED });
  await both();
});

for (const width of [1440, 900]) wizard(`the products checklist takes none and opens again at ${width} pixels`, async ({ page, studio }, info) => {
  wizard.skip(info.project.name !== 'desktop', 'The case sets its own widths.');
  await page.setViewportSize({ width, height: 900 });
  const { server } = studio;
  const question = productsQuestion('importatlas', billingProducts);
  const closed = { ...question, state: RequestState.CLOSED, outcome: RequestOutcome.CANCELLED, closedAt: question.askedAt };
  server.save(RequestService.method.watchRequests, closed);
  server.change(ProjectService.method.watchProjects, 'importatlas', { importChoices: [{ kind: 'products', answered: false }] });
  server.answer(RequestService.method.reopenImportChoice, () => {
    server.save(RequestService.method.watchRequests, question);
    return { request: question };
  });
  server.answer(RequestService.method.answerRequest, ({ requestId, answer }) => {
    const record = { ...question, id: requestId, state: RequestState.CLOSED, outcome: RequestOutcome.ANSWERED, closedAt: question.askedAt,
      answer: { by: RequestAnswerer.OWNER, answer } };
    server.save(RequestService.method.watchRequests, record as { id: string });
    return { request: record as never };
  });
  await openStudio(page, studio);
  await goTo(page, '/p/importatlas/center');
  await expect(step(page, 'Products')).toHaveAttribute('aria-current', 'step');
  await expect(page.getByText('The checklist closed without an answer.')).toBeVisible();
  await shoot(page, `products-closed-${width}`);
  await page.getByRole('button', { name: 'Open the checklist again' }).click();
  await expect(page.getByRole('checkbox', { name: /Billing API/ })).toBeVisible();
  // The same question in Questions needs a selection too, and a text alone sends nothing.
  await goTo(page, '/p/importatlas/questions');
  const form = page.locator('.srq-form').first();
  await expect(form.getByRole('button', { name: 'None of these' })).toBeVisible();
  for (const box of await form.getByRole('checkbox').all()) await box.uncheck();
  await form.getByRole('textbox').fill('Only the API.');
  await expect(form.getByRole('button', { name: 'Send' })).toBeDisabled();
  await shoot(page, `products-question-${width}`);
  await goTo(page, '/p/importatlas/center/products');
  const none = page.getByRole('button', { name: 'None of these', exact: true });
  await inside(page, none);
  await shoot(page, `products-none-${width}`);
  await none.click();
  await expect(step(page, 'Extras')).toHaveAttribute('aria-current', 'step');
  const sent = server.callsOf(RequestService.method.answerRequest).at(-1)!.request as { answer?: unknown };
  expect(sent.answer).toMatchObject({ case: 'answers', value: { answers: [{ options: [], none: true }] } });
  await step(page, 'Products').click();
  await expect(page.getByText('None of these products belongs to the import.')).toBeVisible();
  await shoot(page, `products-none-chosen-${width}`);
});

wizard('Finalize keeps Discover open until the lead completes its draft', async ({ page, studio }) => {
  const { server } = studio;
  const parts = ['products', 'dependencies', 'interface', 'tests'].map((part, i) => ({ part, state: 'reported', workerId: 'importbilling-s' + (i + 1), singleProduct: part === 'products' }));
  server.change(ProjectService.method.watchProjects, id, { importDiscoverySettled: true, importFinalized: false,
    importDiscovery: [...parts, { part: 'architecture', state: 'mapped', jobId: 'job-importbilling' }] });
  await openStudio(page, studio);
  await goTo(page, `/p/${id}/center`);
  const progress = page.getByRole('region', { name: 'Progress', exact: true });
  const finalize = page.locator('.dc-panel [data-part="finalize"]');
  await expect(progress).toContainText('5 of 6 done');
  await expect(finalize).toContainText('Working');
  await expect(finalize.getByRole('link')).toHaveAttribute('href', '#/p/importbilling/conversation/importbilling-lead');
  await expect(page.getByRole('heading', { name: 'billing-api is mapped', exact: true })).toBeVisible();
  await expect(page.getByText('Basic import complete')).toHaveCount(0);
  await expect(step(page, 'Extras')).toBeDisabled();
  await shoot(page, 'discover-finalize');

  server.change(ProjectService.method.watchProjects, id, { importFinalized: true });
  await expect(step(page, 'Extras')).toHaveAttribute('aria-current', 'step');
  await step(page, 'Discover').click();
  await expect(progress).toContainText('6 of 6 done');
  await expect(finalize).toContainText('Done');
});
