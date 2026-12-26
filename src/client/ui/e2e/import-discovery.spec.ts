// The discovery of an import settles before its choices.
//
// - Each part without a result says why, and offers another try and the way on without it.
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

for (const width of [1440, 900]) wizard(`each part without a result ends by another try or by going on at ${width} pixels`, async ({ page, studio }, info) => {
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
    server.change(ProjectService.method.watchProjects, id, { importDiscovery: parts, importDiscoverySettled: parts.every(settledPart) });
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
  const open = page.getByRole('region', { name: 'Without a result', exact: true });
  const part = (name: string) => page.locator(`.dc-panel [data-part="${name}"]`);
  // Every part without its result offers both ways on, also an explorer that runs and says nothing.
  await expect(open.locator('[data-part]')).toHaveCount(4);
  for (const name of ['dependencies', 'interface', 'tests', 'architecture'])
    await expect(part(name).getByRole('button')).toHaveText(['Try again', 'Go on without it']);
  await expect(page.getByRole('heading', { name: 'The map of billing-api is incomplete' })).toBeVisible();
  await expect(part('interface')).toContainText('before it started this explorer');
  await expect(part('tests')).toContainText('Its process ended.');
  for (const later of ['Products', 'Extras', 'Import']) await expect(step(page, later)).toBeDisabled();
  for (const button of await open.getByRole('button').all()) await inside(page, button);
  await shoot(page, `discover-open-${width}`);

  // A refusal stays beside its part.
  await part('architecture').getByRole('button', { name: 'Try again' }).click();
  await expect(part('architecture').getByRole('alert')).toHaveText('The runner is offline.');
  await shoot(page, `discover-refused-${width}`);
  await part('architecture').getByRole('button', { name: 'Try again' }).click();
  // A map that waits for its turn stays open to the owner too.
  await expect(part('architecture')).toContainText('Waiting');
  await expect(part('architecture').getByRole('button')).toHaveText(['Try again', 'Go on without it']);
  // The decision names the run that the owner saw.
  await part('dependencies').getByRole('button', { name: 'Try again' }).click();
  await expect(part('dependencies')).toContainText('Waiting');
  expect(server.callsOf(ArchitectureService.method.decideImportDiscovery).at(-1)!.request).toMatchObject({ part: 'dependencies', attempt: 'importbilling-s2' });
  save(parts.map((p) => p.part === 'architecture' ? { ...p, state: 'mapped' } : p.part === 'dependencies' ? { ...p, state: 'reported' } : p));
  // A question that was asked before the discovery settled opens no step.
  server.save(RequestService.method.watchRequests, productsQuestion(id, billingProducts));
  await expect(page.getByRole('heading', { name: 'Discovery ended for billing-api' })).toBeVisible();
  await expect(step(page, 'Products')).toBeDisabled();

  await part('tests').getByRole('button', { name: 'Go on without it' }).click();
  await expect(part('tests')).toContainText('The import goes on without it.');
  await expect(part('tests').getByRole('button')).toHaveText(['Try again']);
  await expect(step(page, 'Products')).toBeDisabled();
  await part('interface').getByRole('button', { name: 'Go on without it' }).click();
  await expect(open).toHaveCount(0);
  await expect(step(page, 'Products')).toHaveAttribute('aria-current', 'step');
  await step(page, 'Discover').click();
  await shoot(page, `discover-without-${width}`);
  await expect(page.getByRole('button', { name: 'Choose products', exact: true })).toBeVisible();
});

for (const width of [1440, 900]) wizard(`a discovery that runs or hangs leaves both ways on open at ${width} pixels`, async ({ page, studio }, info) => {
  wizard.skip(info.project.name !== 'desktop', 'The case sets its own widths.');
  await page.setViewportSize({ width, height: 900 });
  const { server } = studio;
  await openStudio(page, studio);
  await goTo(page, `/p/${id}/center`);
  const working = page.locator('.dc-panel [data-part="dependencies"]');
  const both = async () => expect(working.getByRole('button')).toHaveText(['Try again', 'Go on without it']);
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
