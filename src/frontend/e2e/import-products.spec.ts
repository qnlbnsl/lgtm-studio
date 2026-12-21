// The Products step of the Import center: the cards, the map and the answer to the Import lead's products question.
//
// The server is the sample architecture workspace of the mock server, with the project, the agents and the requests of an
// import project laid over it. The step is reached through the step list, so these tests need the shell of the Import center.
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ArchitectureCorrectionKind, ArchitectureService } from '@lgtm/api/architecture';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { RequestAnswerer, RequestOutcome, RequestService, RequestState, type RequestSchema } from '@lgtm/api/requests';
import { expect, test } from '@playwright/test';
import { Code, ConnectError, createClient, createRouterTransport } from '@connectrpc/connect';
import { architectureSample, architectureWorkspace } from '../../mock-server/src/architecture-workspace';
import { controlledAgentUnary, serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test as siteTest } from './support/repository-server';
import { productsOf, skipsProducts } from '../src/screens/import-center/products-logic';
import type { Project, Request, State } from '../src/types';
import { cardHoldsPath } from '../src/screens/import-center/products-paths';

siteTest.use({ ignoreHTTPSErrors: true });

const repo = architectureSample.saved;
const project = {
  id: 'import-work', name: 'Import Dockside', repositoryId: repo.id, folderId: 'folder-' + repo.id, clientId: architectureSample.client.id,
  leadAgentId: 'import-lead', kind: ProjectKind.IMPORT, importRequestId: 'owner-proposal', branch: 'import-dockside',
};
const lead = {
  id: project.leadAgentId, projectId: project.id, clientId: project.clientId, role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE,
  harness: 'claude', name: 'Import lead', threadRevision: 0n,
};
const products = [
  { label: 'Storefront', description: 'The website and its server.', componentPaths: ['web/src', 'server/http'] },
  { label: 'Batch worker', description: 'The jobs that read through the server.', componentPaths: ['worker', 'server/http'] },
  { label: 'Old importer', description: 'Kept for reference.', componentPaths: ['legacy/importer'] },
];
const ask = (id: string, options: typeof products) => ({
  id, agentId: lead.id, projectId: project.id, clientId: project.clientId, turn: 1n, threadItem: 1n,
  state: RequestState.OPEN, askedAt: timestampFromMs(Date.now()),
  body: { case: 'question', value: { importChoice: 'products', suggestedOptions: [0, 1], questions: [{ header: 'Products', text: 'Three products were found.', multiple: true, ownText: true, options }] } },
}) satisfies MessageInitShape<typeof RequestSchema>;
const question = ask('products-question', products);
const close = (r: typeof question, answers: { options: number[]; text?: string }[]) => ({
  ...r, state: RequestState.CLOSED, outcome: RequestOutcome.ANSWERED, closedAt: timestampFromMs(Date.now()),
  answer: { by: RequestAnswerer.OWNER, answer: { case: 'answers', value: { answers } } },
}) satisfies MessageInitShape<typeof RequestSchema>;

test('a card of the map holds a path when it is the path or lies above or below it', () => {
  expect(cardHoldsPath('web', 'web/src')).toBe(true);
  expect(cardHoldsPath('web/src/ui', 'web/src')).toBe(true);
  expect(cardHoldsPath('webhooks', 'web/src')).toBe(false);
  expect(cardHoldsPath('', 'web/src')).toBe(false);
});

/** Serves the sample architecture with the import project, and the requests that `feed` yields one list after another. */
async function open(page: import('@playwright/test').Page, website: Parameters<typeof serveWebsite>[0], feed: (signal: AbortSignal) => AsyncGenerator<MessageInitShape<typeof RequestSchema>[]>, use: (ctx: { workspace: ReturnType<typeof architectureWorkspace>; refresh: () => void; step: import('@playwright/test').Locator; answer: ReturnType<typeof controlledAgentUnary<typeof RequestService.method.answerRequest.input, typeof RequestService.method.answerRequest.output>> }) => Promise<void>) {
  const answer = controlledAgentUnary(RequestService.method.answerRequest);
  const workspace = architectureWorkspace({ stepMs: 0 });
  const api = createClient(ArchitectureService, createRouterTransport(workspace.routes));
  const { job } = await api.startArchitectureAnalysis({
    repositoryId: repo.id, checkout: { place: { case: 'folderId', value: project.folderId } },
  }, { headers: { 'Lgtm-Request-Key': 'import-products-scan' } });
  workspace.control.advance(20);
  const importing = { ...project, importDiscovery: [{ part: 'architecture', state: 'mapped', jobId: job!.id }] };
  const web = await serveWebsite(website);
  const own = new Set<unknown>([ProjectService.method.watchProjects, AgentService.method.watchAgents, RequestService.method.watchRequests, RequestService.method.answerRequest]);
  try {
    const server = await serveAgentServer({
      pageOrigin: web.origin, tls: true,
      routes(router) {
        const rpc = router.rpc.bind(router);
        workspace.routes(Object.assign(Object.create(router), { rpc: (method: unknown, handler: unknown) => { if (!own.has(method)) (rpc as (m: unknown, h: unknown) => void)(method, handler); return router; } }));
        answer.register(router);
        router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) { yield { change: { case: 'all', value: { projects: [importing] } } }; await untilAborted(signal); });
        router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) { yield { change: { case: 'all', value: { agents: [lead] } } }; await untilAborted(signal); });
        router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
          for await (const requests of feed(signal)) yield { change: { case: 'all', value: { requests } } };
          await untilAborted(signal);
        });
      },
    });
    try {
      const allowed = new Set([web.origin, server.origin]);
      await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((origin) => { localStorage.setItem('lgtm:server', origin); localStorage.setItem('lgtm-mock:panelOpen', 'false'); }, server.origin);
      await page.goto(web.origin + '/#/p/' + project.id + '/center');
      await page.getByRole('button', { name: /Products$/ }).click();
      await use({ workspace, refresh: () => workspace.control.saveSample(repo.id), step: page.getByRole('region', { name: 'Products' }), answer });
    } finally { await server.stop(); }
  } finally { await web.stop(); }
}

const once = (...lists: MessageInitShape<typeof RequestSchema>[][]) => async function* () { for (const l of lists) yield l; };

siteTest('nine products share one checklist and one saved answer', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
  const options = Array.from({ length: 9 }, (_, i) => ({
    label: 'Product ' + (i + 1), description: 'An active product.', componentPaths: ['clients/product-' + i],
  }));
  const all = options.map((_, i) => i);
  const request = ask('nine-products', options);
  request.body.value.questions[0]!.text = 'Nine products were found.';
  request.body.value.suggestedOptions = all;
  let closeIt!: () => void;
  const closed = new Promise<void>((done) => { closeIt = done; });
  await open(page, website, async function* () {
    yield [request];
    await closed;
    yield [close(request, [{ options: all }])];
  }, async ({ step, answer }) => {
    const ninth = step.getByRole('checkbox', { name: /Product 9/ });
    await expect(step.getByRole('checkbox')).toHaveCount(9);
    await expect(ninth).toBeChecked();
    await step.getByRole('button', { name: 'Continue with 9 products' }).click();
    await expect.poll(() => answer.calls.length).toBe(1);
    expect(answer.calls[0]!.body.answer).toMatchObject({ case: 'answers', value: { answers: [{ options: all }] } });
    answer.calls[0]!.reply({});
    closeIt();
    await expect(page.getByRole('button', { name: /Extras$/ })).toHaveAttribute('aria-current', 'step');
    await page.locator('.ic-steps .done').getByRole('button', { name: /Products$/ }).click();
    await expect(ninth).toBeChecked();
    await expect(ninth).toBeDisabled();
  });
});

siteTest('the products step marks the map, refuses once, retries, and turns read-only when the question closes', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
  let closeIt!: () => void;
  const closed = new Promise<void>((done) => { closeIt = done; });
  await open(page, website, async function* () { yield [question]; await closed; yield [close(question, [{ options: [0] }])]; }, async ({ step, answer }) => {
    const storefront = step.getByRole('checkbox', { name: /Storefront/ });
    await expect(step.getByRole('checkbox')).toHaveCount(3);
    await expect(storefront).toBeChecked();
    await expect(step.getByRole('checkbox', { name: /Old importer/ })).not.toBeChecked();
    await expect(step.getByText('Shared · 2')).toBeVisible();
    await expect(step.getByText('Counted once')).toBeVisible();
    const map = step.getByRole('region', { name: 'Map of the repository' });
    await expect(map).toBeVisible();
    const card = (id: string) => map.locator(`[data-id="a:${id}"]`);
    await expect(card('web')).toHaveAttribute('data-mark', 'answer');
    await expect(card('server')).toHaveAttribute('data-mark', 'answer');
    await expect(card('worker')).toHaveAttribute('data-mark', 'answer');
    await expect(card('legacy')).toHaveClass(/quiet/);
    await expect(map.locator('.archb-link-line').first()).toBeAttached();
    await expect(map.locator('.archb-link-hit, button[data-link]')).toHaveCount(0);
    await step.getByText('Storefront', { exact: true }).click();
    await expect(card('web')).toHaveClass(/quiet/);
    await expect(card('server')).toHaveAttribute('data-mark', 'answer');
    await step.getByText('Batch worker', { exact: true }).click();
    await expect(map.locator('.archb-card:not(.quiet)')).toHaveCount(0);
    await expect(card('server')).toHaveClass(/quiet/);
    await expect(step.getByRole('button', { name: /Continue with/ })).toBeDisabled();
    await step.getByText('Batch worker', { exact: true }).click();
    await step.getByText('Old importer', { exact: true }).click();
    await expect(card('legacy')).toHaveAttribute('data-mark', 'answer');
    await expect(card('web')).toHaveClass(/quiet/);
    await expect(step.getByRole('button', { name: 'Continue with 2 products' })).toBeEnabled();
    await page.screenshot({ path: info.outputPath('products-open.png') });
    await step.getByRole('button', { name: 'Continue with 2 products' }).click();
    await expect.poll(() => answer.calls.length).toBe(1);
    expect(answer.calls[0]!.body.requestId).toBe(question.id);
    expect(answer.calls[0]!.body.answer).toMatchObject({ case: 'answers', value: { answers: [{ options: [1, 2] }] } });
    answer.calls[0]!.refuse(new ConnectError('The request was refused.', Code.FailedPrecondition));
    await expect(step.getByRole('button', { name: 'Continue with 2 products' })).toBeEnabled();
    await expect(step.getByRole('checkbox', { name: /Old importer/ })).toBeChecked();
    await step.getByRole('button', { name: 'Continue with 2 products' }).click();
    await expect.poll(() => answer.calls.length).toBe(2);
    answer.calls[1]!.reply({});
    closeIt();
    // A saved answer moves the import on, and the step stays open to read through its button.
    await expect(storefront).toBeHidden();
    await expect(page.getByRole('button', { name: /Extras$/ })).toHaveAttribute('aria-current', 'step');
    await page.locator('.ic-steps .done').getByRole('button', { name: /Products$/ }).click();
    // The server's record wins over the pick: only the first product stays chosen, and it cannot change.
    await expect(storefront).toBeChecked();
    await expect(storefront).toBeDisabled();
    await expect(step.getByRole('checkbox', { name: /Old importer/ })).not.toBeChecked();
    await expect(step.getByRole('button', { name: 'Continue with 1 product' })).toBeEnabled();
  });
});

siteTest('a question that closed with text only shows the text and moves on', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
  await open(page, website, once([close(question, [{ options: [], text: 'Only the storefront' }])]), async ({ step }) => {
    await expect(step.getByText('Saved answer: Only the storefront')).toBeVisible();
    await expect(step.getByRole('checkbox', { name: /Storefront/ })).not.toBeChecked();
    await step.getByRole('button', { name: /Continue with/ }).click();
    await expect(step).toBeHidden();
    await expect(page.getByRole('button', { name: /Extras$/ })).toHaveAttribute('aria-current', 'step');
    await expect(page.locator('.ic-steps .done').getByRole('button', { name: /Products$/ })).toBeEnabled();
  });
});

siteTest('a drafted pick does not carry over to another question', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
  let swap!: () => void;
  const swapped = new Promise<void>((done) => { swap = done; });
  const second = ask('products-question-2', products);
  await open(page, website, async function* () { yield [question]; await swapped; yield [close(question, [{ options: [0] }]), second]; }, async ({ step, answer }) => {
    await step.getByText('Old importer', { exact: true }).click();
    await expect(step.getByRole('checkbox', { name: /Old importer/ })).toBeChecked();
    await step.getByRole('button', { name: /Continue with/ }).click();
    await expect.poll(() => answer.calls.length).toBe(1);
    answer.calls[0]!.refuse(new ConnectError('The request was refused.', Code.FailedPrecondition));
    await expect(step.getByRole('alert')).toBeVisible();
    swap();
    await expect(step.getByRole('checkbox', { name: /Old importer/ })).not.toBeChecked();
    await expect(step.getByRole('checkbox', { name: /Batch worker/ })).toBeChecked();
    await expect(step.getByRole('alert')).toHaveCount(0);
  });
});

test('only a settled single product on this project skips Products without a question', () => {
  const part = { part: 'products', state: 'reported', detail: 'One product', workerId: '', jobId: '' };
  const current = { id: project.id, importDiscovery: [part] } as Project;
  const state = { requests: [] as Request[] } as State;
  expect(skipsProducts(state, current)).toBe(false);
  const settled = { ...current, importDiscovery: [{ ...part, singleProduct: true }] };
  expect(skipsProducts(state, settled)).toBe(true);
  expect(skipsProducts(state, { ...current, importDiscovery: [{ ...part, part: 'tests', singleProduct: true }] })).toBe(false);
  const asked: Request = {
    id: 'choice', project: current.id, agent: lead.id, kind: 'question', status: 'open', title: 'Products', createdAt: 1,
    importChoice: 'products', options: [{ id: 'site', label: 'Site, desktop', paths: ['site'] }, { id: 'worker', label: 'Worker', paths: ['worker'] }],
  };
  state.requests = [{ ...asked, project: 'elsewhere' }];
  expect(skipsProducts(state, settled)).toBe(true);
  state.requests = [asked];
  expect(skipsProducts(state, current)).toBe(false);
  expect(skipsProducts(state, settled)).toBe(false);
  state.requests = [{ ...asked, status: 'answered', answer: 'Site, desktop', answerOptionIds: ['site'] }];
  expect(skipsProducts(state, current)).toBe(false);
  expect(productsOf(state, current)?.recorded).toEqual([0]);
});

siteTest('an unrelated graph refresh keeps the import map inside Website and preserves the picks', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
  await open(page, website, once([question]), async ({ step, refresh }) => {
    const map = step.getByRole('region', { name: 'Map of the repository' });
    await step.getByText('Old importer', { exact: true }).click();
    await map.locator('[data-card="a:web"]').press('Enter');
    await expect(map.locator('[data-id="a:web.api"]')).toHaveAttribute('data-mark', 'answer');
    refresh();
    await expect(step.getByRole('checkbox', { name: 'Old importer' })).toBeChecked();
    await expect(map.locator('[data-id="a:web.api"]')).toHaveAttribute('data-mark', 'answer');
    await expect(map.locator('[data-id="a:legacy"]')).toHaveCount(0);
  });
});

siteTest('another tab can correct the same saved graph while Products is open or away', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
  const main = 'web/src/main.tsx';
  const inventory = ask('move', [{ ...products[0]!, componentPaths: [main] }, ...products.slice(1)]);
  await open(page, website, once([inventory]), async ({ step, workspace }) => {
    const api = createClient(ArchitectureService, createRouterTransport(workspace.routes));
    const move = async (toItemId: string, id = '') => (await api.saveArchitectureCorrection({
      repositoryId: repo.id, correction: { id, kind: ArchitectureCorrectionKind.MOVE, itemId: 'f:' + main, toItemId },
    }, { headers: { 'Lgtm-Request-Key': 'move-' + (id || 'new') + '-' + toItemId.slice(2) } })).correction!;
    const card = (id: string) => step.locator(`[data-id="a:${id}"]`);
    await expect(card('web')).toHaveAttribute('data-mark', 'answer');
    const saved = await move('a:ops');
    await expect(card('ops')).toHaveAttribute('data-mark', 'answer');
    await expect(card('web')).toHaveClass(/quiet/);
    // Replacing the same correction keeps both graph identifier and correction count unchanged.
    await move('a:legacy', saved.id);
    await expect(card('legacy')).toHaveAttribute('data-mark', 'answer');
    await expect(card('ops')).toHaveClass(/quiet/);
    const center = page.url();
    await page.goto(center.split('#')[0] + '#/p/' + project.id + '/questions/' + inventory.id);
    await expect(page.locator('article.qd')).toBeVisible();
    await move('a:ops', saved.id);
    await page.goto(center);
    await page.getByRole('button', { name: /Products$/ }).click();
    await expect(card('ops')).toHaveAttribute('data-mark', 'answer');
    await expect(card('legacy')).toHaveClass(/quiet/);
  });
});

siteTest('an answer saved in Questions advances Products before the watch closes it', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
  await open(page, website, once([question]), async ({ step, answer }) => {
    await expect(step.getByRole('checkbox')).toHaveCount(3);
    const center = page.url();
    await page.goto(center.split('#')[0] + '#/p/' + project.id + '/questions/' + question.id);
    const doc = page.locator('article.qd');
    await doc.getByRole('checkbox', { name: /Storefront/ }).uncheck();
    await doc.getByRole('checkbox', { name: /Batch worker/ }).uncheck();
    await doc.getByRole('checkbox', { name: /Old importer/ }).check();
    await doc.getByRole('button', { name: 'Send answer' }).click();
    await expect.poll(() => answer.calls.length).toBe(1);
    await page.goto(center);
    await page.getByRole('button', { name: /Products$/ }).click();
    const proceed = step.getByRole('button', { name: /Continue with/ });
    await expect(proceed).toBeDisabled();
    expect(answer.calls[0]!.body.answer).toMatchObject({ case: 'answers', value: { answers: [{ options: [2] }] } });
    answer.calls[0]!.reply({ request: close(question, [{ options: [2] }]) });
    await expect(proceed).toBeEnabled();
    await expect(proceed).toHaveText('Continue with 1 product');
    await expect(step.getByRole('checkbox', { checked: true })).toHaveCount(1);
    await expect(step.getByRole('checkbox', { name: /Old importer/ })).toBeChecked();
    await expect(step.getByRole('checkbox', { name: /Old importer/ })).toBeDisabled();
    await expect(step.locator('[data-id="a:legacy"]')).toHaveAttribute('data-mark', 'answer');
    await expect(step.locator('[data-id="a:web"]')).toHaveClass(/quiet/);
    await proceed.click();
    await expect(page.getByRole('button', { name: /Extras$/ })).toHaveAttribute('aria-current', 'step');
    expect(answer.calls).toHaveLength(1);
  });
});

siteTest('late success cannot advance a replacement question', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
  let swap!: () => void;
  const swapped = new Promise<void>((done) => { swap = done; });
  const second = ask('replacement', [{ ...products[0]!, label: 'New storefront' }, ...products.slice(1)]);
  await open(page, website, async function* () { yield [question]; await swapped; yield [second]; }, async ({ step, answer }) => {
    await step.getByRole('button', { name: /Continue with/ }).click();
    await expect.poll(() => answer.calls.length).toBe(1);
    swap();
    await expect(step.getByRole('checkbox', { name: /New storefront/ })).toBeEnabled();
    const accepted = page.waitForResponse((r) => r.url().endsWith('/AnswerRequest'));
    answer.calls[0]!.reply({ request: close(question, [{ options: [0, 1] }]) });
    await (await accepted).finished();
    await step.getByText('New storefront', { exact: true }).click();
    await expect(step.getByRole('checkbox', { name: /New storefront/ })).not.toBeChecked();
    await expect(step.getByRole('alert')).toHaveCount(0);
  });
});

siteTest('sample mode keeps the products, the answer and the map on the sample project', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
  const web = await serveWebsite(website);
  try {
    await page.addInitScript(() => { localStorage.setItem('lgtm-mock:panelOpen', 'false'); sessionStorage.setItem('lgtm:welcome-passed', '1'); });
    await page.goto(web.origin + '/#/p/importatlas/center');
    await page.getByRole('button', { name: 'Use sample data' }).click();
    await page.getByRole('button', { name: /Products$/ }).click();
    const step = page.getByRole('region', { name: 'Products' });
    await expect(step.getByRole('heading', { name: 'Products available for import' })).toBeVisible();
    await expect(step.getByRole('checkbox')).toHaveCount(3);
    await expect(step.getByRole('region', { name: 'Map of the repository' })).toBeVisible();
    await expect(step.locator('.icp-role')).toHaveCount(5);
    await expect(step.getByText('Example apps', { exact: true })).toBeVisible();
    await step.getByText('SDK samples', { exact: true }).click();
    await step.getByRole('button', { name: /Continue with/ }).click();
    await page.getByRole('button', { name: /Products$/ }).click();
    await expect(step.getByRole('checkbox', { name: /SDK samples/ })).toBeChecked();
    await expect(step.getByRole('checkbox', { name: /SDK samples/ })).toBeDisabled();
    await page.goto(web.origin + '/#/p/importlgtm/center');
    await page.getByRole('button', { name: /Products$/ }).click();
    await expect(step.getByRole('checkbox')).toHaveCount(4);
    await expect(step.locator('.icp-role')).toHaveCount(8);
    await expect(step.getByText('Agent runner', { exact: true })).toBeVisible();
    await expect(step.getByRole('checkbox', { checked: true })).toHaveCount(3);
    await expect(step.getByRole('region', { name: 'Map of the repository' }).locator('.archb-card.marked').first()).toBeVisible();
  } finally { await web.stop(); }
});

for (const ownText of ['', 'Public examples only.']) {
  siteTest(`sample Questions keeps reverse-order picks ${ownText ? 'with' : 'without'} the owner’s words`, async ({ page, website }, info) => {
    test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
    const web = await serveWebsite(website);
    try {
      await page.addInitScript(() => { localStorage.setItem('lgtm-mock:panelOpen', 'false'); sessionStorage.setItem('lgtm:welcome-passed', '1'); });
      await page.goto(web.origin + '/#/p/importatlas/questions/q-import-products');
      await page.getByRole('button', { name: 'Use sample data' }).click();
      const doc = page.locator('article.qd');
      await doc.getByRole('checkbox', { name: /API reference/ }).check();
      await doc.getByRole('checkbox', { name: /SDK samples/ }).check();
      if (ownText) await doc.getByRole('textbox').fill(ownText);
      await doc.getByRole('button', { name: 'Send answer' }).click();
      await expect(doc.getByRole('checkbox', { checked: true, disabled: true })).toHaveCount(2);
      await expect(doc.locator('.qd-choices li:has(.qd-tick) b')).toHaveText(ownText ? [ownText] : []);
      await expect(doc.getByText(/API reference, SDK samples/)).toHaveCount(0);
    } finally { await web.stop(); }
  });
}
