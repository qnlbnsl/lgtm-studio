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
import { architectureSample, architectureWorkspace } from '../../mock-server/src/architecture-workspace';
import { controlledAgentUnary, serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test as siteTest } from './support/repository-server';
import { cardHoldsPath, pathsOf } from '../src/screens/import-center/products-paths';

siteTest.use({ ignoreHTTPSErrors: true });

const repo = architectureSample.saved;
const project = {
  id: 'import-work', name: 'Import Dockside', repositoryId: repo.id, folderId: 'folder-' + repo.id, clientId: architectureSample.client.id,
  leadAgentId: 'import-lead', kind: ProjectKind.WORK, importRequestId: 'owner-proposal', branch: 'import-dockside',
};
const lead = {
  id: project.leadAgentId, projectId: project.id, clientId: project.clientId, role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE,
  harness: 'claude', name: 'Import lead', threadRevision: 0n,
};
const products = [
  { label: 'Storefront', description: 'The website in `web/src` and its server in `server/http`.' },
  { label: 'Batch worker', description: 'The jobs in `worker/jobs` that read through `server/http`.' },
  { label: 'Old importer', description: 'Kept for reference in `legacy/importer`.' },
];
const question = {
  id: 'products-question', agentId: lead.id, projectId: project.id, clientId: project.clientId, turn: 1n, threadItem: 1n,
  state: RequestState.OPEN, askedAt: timestampFromMs(Date.now()),
  body: { case: 'question', value: { importChoice: 'products', suggestedOptions: [0, 1], questions: [{ header: 'Which products should Studio import?', multiple: true, options: products }] } },
} satisfies MessageInitShape<typeof RequestSchema>;
const answered = {
  ...question, state: RequestState.CLOSED, outcome: RequestOutcome.ANSWERED, closedAt: timestampFromMs(Date.now()),
  answer: { by: RequestAnswerer.OWNER, answer: { case: 'answers', value: { answers: [{ options: [0] }] } } },
} satisfies MessageInitShape<typeof RequestSchema>;

test('a path is found in a reason, and a web address and a bare word are not', () => {
  expect(pathsOf('The website in `web/src` and ./server/http/, see https://example.com/a/b and the word web.')).toEqual(['web/src', 'server/http']);
  expect(pathsOf('Nothing is named here.')).toEqual([]);
});

test('a card of the map holds a path when it is the path or lies above or below it', () => {
  expect(cardHoldsPath('web', 'web/src')).toBe(true);
  expect(cardHoldsPath('web/src/ui', 'web/src')).toBe(true);
  expect(cardHoldsPath('webhooks', 'web/src')).toBe(false);
  expect(cardHoldsPath('', 'web/src')).toBe(false);
});

for (const mode of ['open', 'answered'] as const) {
  siteTest(`the products step ${mode === 'open' ? 'answers the products question and marks the map' : 'shows the owner\'s answer read-only'}`, async ({ page, website }, info) => {
    test.skip(info.project.name !== 'desktop', 'The Import center is built for the laptop.');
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
          router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
            yield { change: { case: 'all', value: { projects: [project] } } };
            await untilAborted(signal);
          });
          router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
            yield { change: { case: 'all', value: { agents: [lead] } } };
            await untilAborted(signal);
          });
          router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
            yield { change: { case: 'all', value: { requests: [mode === 'open' ? question : answered] } } };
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
        const step = page.getByRole('region', { name: 'Products' });
        await expect(step.getByRole('checkbox')).toHaveCount(3);
        if (mode === 'answered') {
          await expect(step.getByRole('checkbox', { name: /Storefront/ })).toBeChecked();
          await expect(step.getByRole('checkbox', { name: /Storefront/ })).toBeDisabled();
          await expect(step.getByRole('checkbox', { name: /Batch worker/ })).not.toBeChecked();
          await expect(step.getByRole('button', { name: 'Continue with 1 product' })).toBeEnabled();
          return;
        }
        await expect(step.getByRole('checkbox', { name: /Storefront/ })).toBeChecked();
        await expect(step.getByRole('checkbox', { name: /Batch worker/ })).toBeChecked();
        await expect(step.getByRole('checkbox', { name: /Old importer/ })).not.toBeChecked();
        // The server is shared by two products, so one of the two rows says that it is counted once.
        await expect(step.getByText('Shared · 2')).toBeVisible();
        await expect(step.getByText('Counted once')).toBeVisible();
        await expect(step.getByRole('button', { name: 'Continue with 2 products' })).toBeEnabled();
        const map = step.getByRole('region', { name: 'Map of the repository' });
        await expect(map).toBeVisible();
        await page.screenshot({ path: info.outputPath('products-' + mode + '.png') });
        await step.getByRole('checkbox', { name: /Old importer/ }).click();
        await step.getByRole('checkbox', { name: /Batch worker/ }).click();
        await expect(step.getByRole('button', { name: 'Continue with 2 products' })).toBeEnabled();
        await step.getByRole('checkbox', { name: /Storefront/ }).click();
        await step.getByRole('checkbox', { name: /Old importer/ }).click();
        await expect(step.getByRole('button', { name: /Continue with/ })).toBeDisabled();
        await step.getByRole('checkbox', { name: /Batch worker/ }).click();
        await step.getByRole('checkbox', { name: /Storefront/ }).click();
        await step.getByRole('button', { name: 'Continue with 2 products' }).click();
        await expect.poll(() => answer.calls.length).toBe(1);
        expect(answer.calls[0]!.body.requestId).toBe(question.id);
        expect(answer.calls[0]!.body.answer).toMatchObject({ case: 'answers', value: { answers: [{ options: [0, 1] }] } });
      } finally { await server.stop(); }
    } finally { await web.stop(); }
  });
}
