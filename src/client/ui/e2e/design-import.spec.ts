import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentService } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { DesignFileSchema, DesignGroup, MockupService } from '@lgtm/api/mockups';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const repositoryId = 'drawing-repository';
const machine = { id: 'drawing-machine', name: 'Drawing machine', state: RunnerState.ONLINE };
const repository = {
  id: repositoryId, name: 'Drawing repository', mainBranch: 'main',
  folders: [{ id: 'drawing-folder', runnerId: machine.id, resolvedPath: '/fixture/drawing' }],
};
const url = 'https://127.0.0.1:18443/imported-flow';
const commit = 'a'.repeat(40);
const imported = {
  exists: true, path: 'design/archive.fig', commit,
  flows: [{ screen: 'Inbox', state: 'Empty', path: 'flows/inbox-empty.html' }],
  values: [{ name: 'Accent', group: DesignGroup.PALETTE, designValue: '#123456' }],
} satisfies MessageInitShape<typeof DesignFileSchema>;

test.use({ ignoreHTTPSErrors: true });

const untilAbort = (signal: AbortSignal) => new Promise<void>((resolve) => {
  if (signal.aborted) resolve();
  else signal.addEventListener('abort', () => resolve(), { once: true });
});

test('an existing design can be imported and its flow opens from repository Previews', async ({ page, website }) => {
  const web = await serveWebsite(website);
  let importedFile = false;
  let notifyImport = () => {};
  const requests: unknown[] = [];
  const server = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, MockupService.typeName],
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [machine] } } };
      await untilAbort(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repository] } } };
      await untilAbort(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [] } } };
      await untilAbort(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [] } } };
      await untilAbort(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [] } } };
      await untilAbort(signal);
    });
    router.rpc(MockupService.method.watchMockups, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { states: [] } } };
      await untilAbort(signal);
    });
    router.rpc(MockupService.method.watchDesignFile, async function* (_, { signal }) {
      const changed = new Promise<void>((resolve) => { notifyImport = resolve; });
      yield { change: { case: 'all', value: { files: [importedFile ? imported : { exists: false }] } } };
      if (!importedFile) {
        await Promise.race([changed, untilAbort(signal)]);
        if (!signal.aborted) yield { change: { case: 'saved', value: imported } };
      }
    });
    router.rpc(MockupService.method.createDesignFile, (request, ctx) => {
      requests.push({ repositoryId: request.repositoryId, importExisting: request.importExisting, key: ctx.requestHeader.get('Lgtm-Request-Key') });
      importedFile = request.importExisting;
      if (importedFile) notifyImport();
      return {};
    });
    router.rpc(MockupService.method.openDesignEditor, () => ({ frame: { id: 'editor', url: 'https://127.0.0.1:18443/editor' } }));
    router.rpc(MockupService.method.openDesignFlowFrame, (request) => {
      requests.push({ repositoryId: request.repositoryId, commit: request.commit, screen: request.screen, state: request.state, path: request.path });
      return { frame: { id: 'imported-flow', url } };
    });
    router.rpc(MockupService.method.releaseMockFrame, () => ({}));
  } });
  try {
    await page.route('https://127.0.0.1:18443/editor', (route) => route.fulfill({ contentType: 'text/html', body: '<h1>Editor</h1>' }));
    await page.route(url, (route) => route.fulfill({ contentType: 'text/html', body: '<h1>Imported inbox</h1>' }));
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
    await page.goto(`${web.origin}/#/r/${repositoryId}/design/file`);
    await page.getByRole('button', { name: 'Import existing design file', exact: true }).click();
    await page.locator('summary').filter({ hasText: 'Design details' }).click();
    await expect(page.getByText(imported.path, { exact: true })).toBeVisible();
    expect(requests[0]).toEqual({ repositoryId, importExisting: true, key: expect.stringMatching(/^[0-9a-f]{32}$/) });
    await page.getByRole('navigation', { name: 'Design views' }).getByRole('link', { name: 'Previews', exact: true }).click();
    await page.getByRole('button', { name: 'Inbox / Empty', exact: true }).click();
    await expect(page.frameLocator('iframe[title="Inbox / Empty"]').getByRole('heading', { name: 'Imported inbox' })).toBeVisible();
    expect(requests[1]).toEqual({ repositoryId, commit, ...imported.flows[0] });
  } finally {
    await server.stop();
    await web.stop();
  }
});
import type { MessageInitShape } from '@bufbuild/protobuf';
