// The Products step of the Import center: the cards, the map and the answer to the Import lead's products question.
//
// The server is the sample architecture workspace of the mock server, with the project, the agents and the requests of an
// import project laid over it. The step is reached through the step list, so these tests need the shell of the Import center.
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { RequestAnswerer, RequestOutcome, RequestService, RequestState, type RequestSchema } from '@lgtm/api/requests';
import { expect, test } from '@playwright/test';
import { Code, ConnectError } from '@connectrpc/connect';
import { architectureSample, architectureWorkspace } from '../../mock-server/src/architecture-workspace';
import { controlledAgentUnary, serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test as siteTest } from './support/repository-server';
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
  { label: 'Batch worker', description: 'The jobs that read through the server.', componentPaths: ['worker/jobs', 'server/http'] },
  { label: 'Old importer', description: 'Kept for reference.', componentPaths: ['legacy/importer'] },
];
const ask = (id: string, options: typeof products) => ({
  id, agentId: lead.id, projectId: project.id, clientId: project.clientId, turn: 1n, threadItem: 1n,
  state: RequestState.OPEN, askedAt: timestampFromMs(Date.now()),
  body: { case: 'question', value: { importChoice: 'products', suggestedOptions: [0, 1], questions: [{ header: 'Products', multiple: true, options }] } },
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
async function open(page: import('@playwright/test').Page, website: Parameters<typeof serveWebsite>[0], feed: (signal: AbortSignal) => AsyncGenerator<unknown[]>, use: (ctx: { step: import('@playwright/test').Locator; answer: ReturnType<typeof controlledAgentUnary<typeof RequestService.method.answerRequest.input, typeof RequestService.method.answerRequest.output>> }) => Promise<void>) {
  const web = await serveWebsite(website);
  const answer = controlledAgentUnary(RequestService.method.answerRequest);
  const workspace = architectureWorkspace({ stepMs: 0 });
  const own = new Set<unknown>([ProjectService.method.watchProjects, AgentService.method.watchAgents, RequestService.method.watchRequests, RequestService.method.answerRequest]);
  try {
    const server = await serveAgentServer({
      pageOrigin: web.origin, tls: true,
      routes(router) {
        const rpc = router.rpc.bind(router);
        workspace.routes(Object.assign(Object.create(router), { rpc: (method: unknown, handler: unknown) => { if (!own.has(method)) (rpc as (m: unknown, h: unknown) => void)(method, handler); return router; } }));
        answer.register(router);
        router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) { yield { change: { case: 'all', value: { projects: [project] } } }; await untilAborted(signal); });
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
      await use({ step: page.getByRole('region', { name: 'Products' }), answer });
    } finally { await server.stop(); }
  } finally { await web.stop(); }
}

const once = (...lists: unknown[][]) => async function* () { for (const l of lists) yield l; };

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
    const marked = map.getByRole('button', { name: /named in the answer/ });
    const before = await marked.count();
    await step.getByRole('checkbox', { name: /Old importer/ }).click();
    await step.getByRole('checkbox', { name: /Storefront/ }).click();
    await expect(step.getByRole('button', { name: 'Continue with 2 products' })).toBeEnabled();
    expect(before).toBeGreaterThan(0);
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
    await page.getByRole('button', { name: /Products$/ }).click();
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
    await expect(page.getByRole('button', { name: /Products$/ })).toBeVisible();
  });
});

siteTest('a drafted pick does not carry over to another question', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
  let swap!: () => void;
  const swapped = new Promise<void>((done) => { swap = done; });
  const second = ask('products-question-2', products);
  await open(page, website, async function* () { yield [question]; await swapped; yield [close(question, [{ options: [0] }]), second]; }, async ({ step }) => {
    await step.getByRole('checkbox', { name: /Old importer/ }).click();
    await expect(step.getByRole('checkbox', { name: /Old importer/ })).toBeChecked();
    swap();
    await expect(step.getByRole('checkbox', { name: /Old importer/ })).not.toBeChecked();
    await expect(step.getByRole('checkbox', { name: /Batch worker/ })).toBeChecked();
  });
});

siteTest('a repository with one product skips the step once it is answered', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
  const one = close(ask('products-one', products.slice(0, 1)), [{ options: [0] }]);
  await open(page, website, once([one]), async ({ step }) => {
    await expect(step.getByRole('checkbox')).toHaveCount(1);
    await expect(step.getByRole('checkbox')).toBeDisabled();
  });
  // The shell leaves the step out through `skipsProducts`; that wiring is checked with the shell of the Import center.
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
    await step.getByRole('checkbox', { name: /SDK samples/ }).click();
    await step.getByRole('button', { name: /Continue with/ }).click();
    await page.getByRole('button', { name: /Products$/ }).click();
    await expect(step.getByRole('checkbox', { name: /SDK samples/ })).toBeChecked();
    await expect(step.getByRole('checkbox', { name: /SDK samples/ })).toBeDisabled();
  } finally { await web.stop(); }
});
