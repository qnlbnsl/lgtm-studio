import { WEB_CONTRACT } from '@lgtm/api/revision';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { BrowserService } from '@lgtm/api/browser';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

function browserCalls() {
  const clients = controlledAgentWatch(RunnerService.method.watchRunners);
  const open = controlledAgentUnary(BrowserService.method.openBrowser);
  const poll = controlledAgentUnary(BrowserService.method.pollBrowser);
  const answer = controlledAgentUnary(BrowserService.method.answerBrowser);
  const closed: string[] = [];
  return { open, poll, answer, closed, clients };
}

type Probe = {
  calls: { action: string; value: unknown }[];
  deny?: boolean;
};

async function chat(page: Page, website: string, exercise: (controls: ReturnType<typeof browserCalls>) => Promise<void>) {
  const web = await serveWebsite(website);
  const repos = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const { open, poll, answer, closed, clients } = browserCalls();
  const peer = await serveAgentServer({
    pageOrigin: web.origin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, BrowserService.typeName],
      }));
      for (const watch of [clients, repos, projects, agents, thread, open, poll, answer]) watch.register(router);
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      router.rpc(BrowserService.method.closeBrowser, ({ token }) => { closed.push(token); return {}; });
    },
  });
  try {
    await page.addInitScript(origin => {
      localStorage.setItem('lgtm:server', origin);
      let address = '', agentId = '', tabId = '';
      const probe: Probe = { calls: [] };
      Object.assign(window, { probe, studioBrowserAgent: { async command(action: string, value: string | Record<string, unknown>) {
        probe.calls.push({ action, value });
        if (action === 'connect') address = String(value);
        if (action === 'disconnect') address = '';
        if (action === 'grant' && typeof value === 'object') {
          if (probe.deny) return { error: 'Access declined.' };
          agentId = String(value.agentId);
          tabId = String(value.tabId);
          return { lease: 'local-only' };
        }
        if (action === 'revoke' && (!value || typeof value === 'object' && value.lease === 'local-only')) agentId = tabId = '';
        if (action === 'run' && typeof value === 'object') {
          return (value.action as { action: string }).action === 'read' ? { result: 'Selected page' } : { error: 'private detail' };
        }
        const tabs = [{ id: 'studio', title: 'Preview', url: 'https://preview.test/' }];
        if (address) tabs.push({ id: 'chrome:2', title: 'Test site', url: 'https://example.test/' });
        return { tabs, address, agentId, tabId };
      } } });
    }, peer.origin);
    await page.goto(web.origin + '/#/settings?section=chrome');
    await expect.poll(() => [clients, repos, projects, agents].every(row => row.attempts.length)).toBe(true);
    clients.attempts[0]!.send({ change: { case: 'all', value: { runners: [{ id: 'client', name: 'Machine', state: RunnerState.ONLINE }] } } });
    repos.attempts[0]!.send({ change: { case: 'all', value: { repositories: [{
      id: 'repo', name: 'Demo', mainBranch: 'main', folders: [{ id: 'folder', runnerId: 'client', resolvedPath: '/fixture' }],
    }] } } });
    projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [{
      id: 'demo', name: 'Demo', runnerId: 'client', repositoryId: 'repo', folderId: 'folder', leadAgentId: 'lead',
    }] } } });
    agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [{
      id: 'lead', projectId: 'demo', name: 'Demo lead', role: AgentRole.PROJECT_LEAD, runnerId: 'client',
      harness: 'claude', state: AgentState.IDLE, holdsFolder: true, threadRevision: 1n,
    }] } } });
    await page.getByRole('button', { name: 'Connect Chrome', exact: true }).click();
    await expect(page.getByRole('button', { name: 'Disconnect Chrome' })).toBeVisible();
    expect(open.calls).toHaveLength(0);
    await page.evaluate(() => { location.hash = '/p/demo/end-result'; });
    const toggle = page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
    await expect(toggle).toBeVisible();
    if (await toggle.getAttribute('aria-pressed') === 'false') await toggle.click();
    await expect.poll(() => thread.attempts.length).toBe(1);
    thread.attempts[0]!.send({ change: { case: 'all', value: { threadRevision: 1n, items: [] } }, position: { value: 1n } });
    await page.getByRole('button', { name: 'Browser', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Share a tab with Demo lead' });
    await expect(dialog.getByRole('radio')).toHaveCount(2);
    await expect(dialog.getByRole('button', { name: 'Enable browser tool' })).toBeDisabled();
    expect(open.calls).toHaveLength(0);
    expect(await commands(page, 'grant')).toEqual([]);
    await exercise({ open, poll, answer, closed, clients });
  } finally { await Promise.all([peer.stop(), web.stop()]); }
}

function commands(page: Page, action: string) {
  return page.evaluate(action => (window as Window & { probe: Probe }).probe.calls.filter(call => call.action === action).map(call => call.value), action);
}

test('sharing requires a tab choice and a separate grant, and stopping cancels the poll', async ({ page, website }) => {
  await chat(page, website, async ({ open, poll, answer, closed }) => {
    await page.getByRole('radio', { name: /Chrome · Test site/ }).check();
    await page.getByRole('button', { name: 'Enable browser tool' }).click();
    await expect.poll(() => open.calls.length).toBe(1);
    expect(await commands(page, 'grant')).toEqual([{ tabId: 'chrome:2', agentId: 'lead', agentName: 'Demo lead' }]);
    expect(open.calls[0]!.body.agentId).toBe('lead');
    open.calls[0]!.reply({ token: 'server-only' });
    await expect.poll(() => poll.calls.length).toBe(1);
    expect(poll.calls[0]!.body.token).toBe('server-only');
    poll.calls[0]!.reply({});
    await expect.poll(() => poll.calls.length).toBe(2);
    poll.calls[1]!.reply({ requestId: 'read', command: { action: 'read' } });
    await expect.poll(() => answer.calls.length).toBe(1);
    expect(await commands(page, 'run')).toEqual([{ lease: 'local-only', agentId: 'lead',
      action: { action: 'read', selector: '', url: '', text: '', delta: 0 } }]);
    expect(answer.calls[0]!.body).toMatchObject({ token: 'server-only', requestId: 'read', result: 'Selected page', error: '' });
    answer.calls[0]!.reply({});
    await expect.poll(() => poll.calls.length).toBe(3);
    poll.calls[2]!.reply({ requestId: 'click', command: { action: 'click', selector: 'body > :nth-child(1)' } });
    await expect.poll(() => answer.calls.length).toBe(2);
    expect(answer.calls[1]!.body).toMatchObject({ requestId: 'click', result: '', error: 'The browser action failed.' });
    answer.calls[1]!.reply({});
    await expect.poll(() => poll.calls.length).toBe(4);
    await page.getByRole('button', { name: 'Stop sharing' }).click();
    await expect.poll(() => closed).toEqual(['server-only']);
    expect(await commands(page, 'revoke')).toEqual([{ lease: 'local-only' }]);
    await expect.poll(() => poll.calls[3]!.aborted).toBe(true);
    await page.evaluate(() => { location.hash = '/settings?section=chrome'; });
    await page.getByRole('button', { name: 'Disconnect Chrome' }).click();
    await expect(page.getByRole('button', { name: 'Connect Chrome', exact: true })).toBeVisible();
    expect(poll.calls).toHaveLength(4);
  });
});

test('closing chat releases a delayed grant before polling', async ({ page, website }) => {
  await chat(page, website, async ({ open, poll, closed }) => {
    await page.getByRole('radio', { name: /Studio · Preview/ }).check();
    await page.getByRole('button', { name: 'Enable browser tool' }).click();
    await expect.poll(() => open.calls.length).toBe(1);
    await page.evaluate(() => { location.hash = '/settings?section=chrome'; });
    await expect.poll(() => commands(page, 'revoke')).toEqual([{ lease: 'local-only' }]);
    open.calls[0]!.reply({ token: 'late' });
    await expect.poll(() => closed).toEqual(['late']);
    expect(poll.calls).toHaveLength(0);
  });
});

test('denying desktop confirmation keeps the server disconnected', async ({ page, website }) => {
  await chat(page, website, async ({ open }) => {
    await page.evaluate(() => { (window as Window & { probe: Probe }).probe.deny = true; });
    await page.getByRole('radio', { name: /Studio · Preview/ }).check();
    await page.getByRole('button', { name: 'Enable browser tool' }).click();
    await expect(page.getByText('Access declined.')).toBeVisible();
    expect(open.calls).toHaveLength(0);
  });
});

for (const cause of ['desktop revocation', 'server failure', 'machine disconnect']) {
  test(cause + ' ends sharing without reopening the tool', async ({ page, website }) => {
    await chat(page, website, async ({ open, poll, closed, clients }) => {
      await page.getByRole('radio', { name: /Studio · Preview/ }).check();
      await page.getByRole('button', { name: 'Enable browser tool' }).click();
      await expect.poll(() => open.calls.length).toBe(1);
      open.calls[0]!.reply({ token: 'active' });
      await expect.poll(() => poll.calls.length).toBe(1);
      if (cause === 'desktop revocation') {
        await page.evaluate(() => window.studioBrowserAgent!.command('revoke'));
      } else if (cause === 'machine disconnect') {
        clients.attempts[0]!.send({ change: { case: 'saved', value: { id: 'client', state: RunnerState.OFFLINE } } });
      } else {
        poll.calls[0]!.refuse(new ConnectError('Expired.', Code.PermissionDenied));
      }
      await expect.poll(() => closed).toEqual(['active']);
      if (cause === 'machine disconnect') {
        await expect(page.getByRole('button', { name: 'Browser', exact: true })).toHaveCount(0);
        clients.attempts[0]!.send({ change: { case: 'saved', value: { id: 'client', state: RunnerState.ONLINE } } });
      }
      await expect(page.getByRole('button', { name: 'Browser', exact: true })).toBeVisible();
      expect((await commands(page, 'revoke')).at(-1)).toEqual({ lease: 'local-only' });
      expect(poll.calls).toHaveLength(1);
      expect(open.calls).toHaveLength(1);
    });
  });
}
