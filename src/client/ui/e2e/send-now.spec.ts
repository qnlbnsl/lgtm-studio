import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentRole, AgentService, AgentState, ThreadItemKind } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

test('the working composer sends an override in a single request and Enter sends ordinarily', async ({ page, website }) => {
  const machine = { id: 'now-machine', name: 'Test machine', state: RunnerState.ONLINE };
  const folder = { id: 'now-folder', runnerId: machine.id, resolvedPath: '/fixture/now' };
  const repository = { id: 'now-repository', name: 'Test repository', mainBranch: 'main', folders: [folder] };
  const project = {
    id: 'now-project', name: 'Test project', goal: 'Check the composer.',
    leadAgentId: 'now-lead', runnerId: machine.id, repositoryId: repository.id, folderId: folder.id,
  };
  const lead = {
    id: project.leadAgentId, name: 'Test lead', role: AgentRole.PROJECT_LEAD, harness: 'claude',
    projectId: project.id, runnerId: machine.id, state: AgentState.WORKING, threadRevision: 1n, activeTurn: 1n,
  };

  const clients = controlledAgentWatch(RunnerService.method.watchRunners);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const send = controlledAgentUnary(AgentService.method.sendMessage);
  const cancel = controlledAgentUnary(AgentService.method.cancelReply);
  const web = await serveWebsite(website);
  const peer = await serveAgentServer({
    pageOrigin: web.origin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      for (const endpoint of [clients, repositories, projects, agents, thread, send, cancel]) endpoint.register(router);
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
    },
  });

  try {
    const allowed = new Set([web.origin, peer.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    await page.goto(web.origin);
    await page.evaluate((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(web.origin + '/?visit=1#/p/' + project.id + '/end-result');
    await expect.poll(() => [clients, repositories, projects, agents].map((watch) => watch.attempts.length)).toEqual([1, 1, 1, 1]);
    clients.attempts[0]!.send({ change: { case: 'all', value: { runners: [machine] } } });
    repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
    projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
    agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [lead] } } });
    const toggle = page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
    if (await toggle.getAttribute('aria-pressed') === 'false') await toggle.click();
    await expect.poll(() => thread.attempts.length).toBe(1);
    thread.attempts[0]!.send({
      change: { case: 'all', value: { threadRevision: 1n, items: [{
        number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.USER, content: { case: 'text', value: project.goal },
      }] } },
      position: { value: 10n },
    });

    const region = page.getByRole('region', { name: lead.name, exact: true });
    const box = region.getByRole('textbox', { name: 'Message', exact: true });
    const ordinarySend = region.getByRole('button', { name: 'Send', exact: true });
    const sendNow = region.getByRole('button', { name: 'Send now', exact: true });
    await expect(ordinarySend).toBeDisabled();
    await expect(sendNow).toBeDisabled();
    await box.fill('Keep going.');
    await expect(ordinarySend).toBeEnabled();
    await expect(sendNow).toBeEnabled();
    await box.press('Enter');
    await expect.poll(() => send.calls.length).toBe(1);
    expect(send.calls[0]!.body).toMatchObject({ agentId: lead.id, text: 'Keep going.', sendNow: false });
    send.calls[0]!.reply({ turn: 1n, item: 2n });
    await expect(box).toHaveValue('');

    await box.fill('Change direction.');
    await sendNow.click();
    await expect.poll(() => send.calls.length).toBe(2);
    expect(send.calls[1]!.body).toMatchObject({ agentId: lead.id, text: 'Change direction.', sendNow: true });
    expect(send.calls[1]!.requestKey).toBeTruthy();
    expect(cancel.calls).toHaveLength(0);
    send.calls[1]!.reply({ turn: 1n, item: 3n });
    await expect(box).toHaveValue('');

    thread.attempts[0]!.send({
      change: { case: 'saved', value: {
        number: 3n, turn: 3n, threadRevision: 3n, kind: ThreadItemKind.USER,
        content: { case: 'text', value: 'Change direction.' },
      } },
      position: { value: 11n },
    });
    agents.attempts[0]!.send({ change: { case: 'saved', value: { ...lead, state: AgentState.IDLE, threadRevision: 3n, activeTurn: undefined } } });
    await expect(sendNow).toBeHidden();
  } finally {
    await Promise.all([peer.stop(), web.stop()]);
  }
});
