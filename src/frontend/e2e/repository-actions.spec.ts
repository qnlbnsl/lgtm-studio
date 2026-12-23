import { WEB_CONTRACT } from '@lgtm/api/revision';
import { ActionService, RunState } from '@lgtm/api/actions';
import { CheckoutKind, FileKind, FileService } from '@lgtm/api/checkouts';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const repositoryId = 'action-repo';
const machine = { id: 'machine', name: 'Machine', state: RunnerState.ONLINE, hostsServer: true };
const folders = ['z-folder', 'a-folder'].map((id) => ({ id, runnerId: machine.id, resolvedPath: '/fixture/' + id }));
const path = '.github/workflows/check.yml';
const run = { id: 'repo-run', repositoryId, path, name: 'Repository check', state: RunState.PASSED, branch: 'main' };
const pending = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

test.use({ ignoreHTTPSErrors: true });
test('Repository Actions watches and starts repository runs and opens the workflow in its main checkout', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The desktop run covers the repository calls.');
  const web = await serveWebsite(website);
  const calls: [string, string, string][] = [];
  const opened: string[] = [];
  const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ActionService.typeName, FileService.typeName, ProjectService.typeName],
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [machine] } } };
      await pending(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [{ id: repositoryId, name: 'Test repository', mainBranch: 'main', folders }] } } };
      await pending(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [] } } };
      await pending(signal);
    });
    router.service(ActionService, {
      listActions: (request) => {
        calls.push(['list', request.repositoryId, request.projectId]);
        return { actions: [{ path, name: run.name, approved: true, workflowSha256: 'a'.repeat(64) }] };
      },
      watchActionRuns: async function* (request, { signal }) {
        calls.push(['watch', request.repositoryId, request.projectId]);
        yield { change: { case: 'all', value: { runs: [run] } } };
        await pending(signal);
      },
      runAction: (request, context) => {
        calls.push(['run', request.repositoryId, request.projectId]);
        expect(request.path).toBe(path);
        expect(context.requestHeader.get('Lgtm-Request-Key')).toBeTruthy();
        return { run: { ...run, id: 'new-repo-run', state: RunState.QUEUED } };
      },
    });
    router.service(FileService, {
      listCheckouts: () => ({ checkouts: folders.map(({ id }) => ({
        ref: { place: { case: 'folderId', value: id } }, kind: CheckoutKind.MAIN,
        label: id, runnerId: machine.id, branch: 'main', online: true, readOnly: true,
      })) }),
      listFolder: () => ({ entries: [] }),
      readFile: (request) => {
        expect(request.checkout?.place).toEqual({ case: 'folderId', value: 'a-folder' });
        expect(request.path).toBe(path);
        opened.push(request.path);
        const data = new TextEncoder().encode('name: Repository check');
        return { details: { size: BigInt(data.length), kind: FileKind.TEXT }, data };
      },
    });
  } });
  try {
    const allowed = new Set([web.origin, peer.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(`${web.origin}/#/r/${repositoryId}`);
    await page.getByRole('link', { name: 'Actions', exact: true }).click();
    await expect(page.getByRole('list', { name: 'Runs' }).getByRole('button')).toHaveText(/Repository check/);
    await page.getByRole('button', { name: 'Run an action' }).click();
    await page.getByRole('menuitem', { name: /Repository check/ }).click();
    await expect(page).toHaveURL(/\/actions\?run=new-repo-run$/);
    expect(calls).toEqual(expect.arrayContaining([['list', repositoryId, ''], ['watch', repositoryId, ''], ['run', repositoryId, '']]));
    await page.getByRole('complementary', { name: 'Workflows' }).getByRole('button', { name: /^Repository check/ }).click();
    await page.getByRole('link', { name: 'Open ' + path }).click();
    await expect(page).toHaveURL(/\/files\?checkout=f%3Aa-folder&f=/);
    await expect.poll(() => opened).toContain(path);
  } finally {
    await peer.stop();
    await web.stop();
  }
});
