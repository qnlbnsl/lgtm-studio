import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { BrowserService } from '@lgtm/api/browser';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { controlledAgentUnary, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

for (const repo of [false, true]) for (const automatic of [false, true]) {
  test(`the ${repo ? 'repository agent' : 'project lead'} can ${automatic ? 'request' : 'share'} a native browser tab in a narrow window`, async ({ page, website }, info) => {
    const width = info.project.name === 'phone' ? 390 : 1024;
    await page.setViewportSize({ width, height: 840 });
    const web = await serveWebsite(website);
    const open = controlledAgentUnary(BrowserService.method.openBrowser);
    const poll = controlledAgentUnary(BrowserService.method.pollBrowser);
    const closed: string[] = [];
    const listen = controlledAgentUnary(BrowserService.method.listenBrowser);
    const answer = controlledAgentUnary(BrowserService.method.answerBrowser);
    const peer = await serveAgentServer({
      pageOrigin: web.origin,
      routes(router) {
        router.rpc(SessionService.method.getServer, () => ({
          product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
          services: [ProjectService.typeName, AgentService.typeName, BrowserService.typeName],
        }));
        function untilClosed(signal: AbortSignal) {
          if (!signal.aborted) return new Promise<void>(resolve => signal.addEventListener('abort', () => resolve(), { once: true }));
        }
        router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { clients: [{ id: 'client', name: 'Machine', state: ClientState.ONLINE }] } } };
          await untilClosed(signal);
        });
        router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { repositories: [{
            id: 'repo', name: 'Demo', mainBranch: 'main', folders: [{ id: 'folder', clientId: 'client', resolvedPath: '/fixture' }],
          }] } } };
          await untilClosed(signal);
        });
        router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { projects: [{
            id: 'demo', name: 'Demo', clientId: 'client', repositoryId: 'repo', folderId: 'folder', leadAgentId: 'lead',
            kind: repo ? ProjectKind.REPOSITORY : ProjectKind.WORK,
          }] } } };
          await untilClosed(signal);
        });
        router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { agents: [{
            id: 'lead', projectId: 'demo', name: 'Lead', clientId: 'client',
            role: repo ? AgentRole.REPOSITORY_AGENT : AgentRole.PROJECT_LEAD,
            harness: 'claude', state: AgentState.IDLE, holdsFolder: true, threadRevision: 1n,
          }] } } };
          await untilClosed(signal);
        });
        router.rpc(AgentService.method.watchThread, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { threadRevision: 1n, items: [] } }, position: { value: 1n } };
          await untilClosed(signal);
        });
        router.rpc(AgentService.method.watchHarnessChoices, async function* () {
          yield { change: { case: 'all', value: { choices: [] } } };
        });
        open.register(router);
        listen.register(router);
        answer.register(router);
        poll.register(router);
        router.rpc(BrowserService.method.closeBrowser, ({ token }) => { closed.push(token); return {}; });
      },
    });
    try {
      await page.addInitScript(({ origin, automatic }) => {
        localStorage.setItem('lgtm:server', origin);
        let receive = (_state: unknown) => {};
        let shared = false;
        let loaded = false;
        const tab = { id: 'studio', title: 'Checkout', url: 'http://localhost:5173/' };
        const update = () => receive({ tabs: [{ id: 1, title: tab.title }], active: 1, sharing: shared, url: tab.url });
        Object.assign(window, {
          studioBrowser: {
            listen(fn: typeof receive) { receive = fn; return () => {}; },
            command(name: string, value: unknown) {
              if (name === 'start' && loaded) update();
              if (name === 'open') { loaded = true; update(); }
              if (name === 'close') loaded = false;
              if (name === 'bounds') document.documentElement.dataset.guest = value ? 'shown' : 'hidden';
            },
          },
          studioBrowserAgent: { canOpen: automatic, async command(action: string) {
            if (action === 'open') { shared = loaded = true; update(); return { lease: 'lead-tab' }; }
            if (action === 'run') return { result: 'Shared site content' };
            if (action === 'grant') { shared = true; update(); return { lease: 'lease' }; }
            if (action === 'revoke') { shared = false; update(); }
            return { tabs: loaded ? [tab] : [], agentId: shared ? 'lead' : '', tabId: shared ? 'studio' : '' };
          } },
        });
      }, { origin: peer.origin, automatic });
      if (automatic) {
        const route = repo ? '/r/repo' : '/p/demo';
        await page.goto(web.origin + '/#' + route + '/center');
        await page.getByRole('button', { name: /^Show the conversation/ }).click();
        await expect.poll(() => listen.calls.length).toBe(1);
        expect(listen.calls[0]!.body.agentId).toBe('lead');
        listen.calls[0]!.reply({ token: 'auto' });
        await expect.poll(() => poll.calls.length).toBe(1);
        poll.calls[0]!.reply({ requestId: 'show', command: { action: 'open', url: 'http://localhost:5173/' } });
        await expect(page).toHaveURL(new RegExp(route + '/design/browser'));
        await expect(page.locator('html')).toHaveAttribute('data-guest', 'shown');
        await expect.poll(() => answer.calls.length).toBe(1);
        expect(answer.calls[0]!.body.error).toBe('');
        answer.calls[0]!.reply({});
        await expect.poll(() => poll.calls.length).toBe(2);
        poll.calls[1]!.reply({ requestId: 'content', command: { action: 'read' } });
        await expect.poll(() => answer.calls.length).toBe(2);
        expect(answer.calls[1]!.body.result).toBe('Shared site content');
        answer.calls[1]!.reply({});
        await page.evaluate(() => { location.hash = '/home'; });
        await expect.poll(() => closed).toEqual(['auto']);
        return;
      }
      await page.goto(web.origin + '/#' + (repo ? '/r/repo/design' : '/p/demo/design/browser'));
      const address = page.getByRole('textbox', { name: 'Website address' });
      await address.fill('localhost:5173');
      await address.press('Enter');
      const guest = page.locator('html');
      await expect(guest).toHaveAttribute('data-guest', 'shown');
      await page.getByRole('button', { name: /^Show the conversation/ }).click();
      await page.getByRole('button', { name: 'Browser', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await dialog.getByRole('radio', { name: /Checkout/ }).check();
      await dialog.getByRole('button', { name: 'Enable browser tool' }).click();
      await expect.poll(() => open.calls.length).toBe(1);
      open.calls[0]!.reply({ token: 'token' });
      await expect.poll(() => poll.calls.length).toBe(1);
      await expect(guest).toHaveAttribute('data-guest', 'shown');
      await expect(address).toHaveValue('http://localhost:5173/');
      const browser = await page.locator('.bw-host').boundingBox();
      const chat = await page.locator('.mc-talk').boundingBox();
      expect(browser!.width).toBeGreaterThan(200);
      expect(browser!.height).toBeGreaterThan(80);
      expect(browser!.x >= chat!.x + chat!.width || browser!.y + browser!.height <= chat!.y).toBe(true);
      await page.getByRole('button', { name: /^Hide the conversation/ }).click();
      await expect.poll(() => closed).toEqual(['token']);
      await expect(address).toHaveValue('http://localhost:5173/');
    } finally { await Promise.all([peer.stop(), web.stop()]); }
  });
}
