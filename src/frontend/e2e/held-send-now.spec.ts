import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentRole, AgentService, AgentState, ThreadItemKind } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

test('the idle composer submits two Send now messages while waiting for usage', async ({ page, website }) => {
  const machine = { id: 'usage-machine', name: 'Test machine', state: RunnerState.ONLINE };
  const folder = { id: 'usage-folder', runnerId: machine.id, resolvedPath: '/fixture/usage' };
  const repository = { id: 'usage-repository', name: 'Test repository', mainBranch: 'main', folders: [folder] };
  const project = {
    id: 'usage-project', name: 'Test project', goal: 'Check the held composer.',
    leadAgentId: 'usage-lead', runnerId: machine.id, repositoryId: repository.id, folderId: folder.id,
  };
  const lead = {
    id: project.leadAgentId, name: 'Test lead', role: AgentRole.PROJECT_LEAD, harness: 'claude',
    projectId: project.id, runnerId: machine.id, state: AgentState.IDLE, threadRevision: 1n,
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
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(web.origin + '/#/p/' + project.id + '/end-result');
    await expect.poll(() => [clients, repositories, projects, agents].map((watch) => watch.attempts.length))
      .toEqual([1, 1, 1, 1]);
    clients.attempts[0]!.send({ change: { case: 'all', value: { runners: [machine] } } });
    repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
    projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
    const agentWatch = agents.attempts[0]!;
    agentWatch.send({ change: { case: 'all', value: { agents: [lead] } } });
    const toggle = page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
    if (await toggle.getAttribute('aria-pressed') === 'false') await toggle.click();
    await expect.poll(() => thread.attempts.length).toBe(1);
    const threadWatch = thread.attempts[0]!;
    const userItem = (number: bigint, text: string) => ({
      number, turn: number, threadRevision: number, kind: ThreadItemKind.USER, content: { case: 'text' as const, value: text },
    });
    threadWatch.send({
      change: { case: 'all', value: { threadRevision: 1n, items: [userItem(1n, project.goal)] } },
      position: { value: 10n },
    });

    const region = page.getByRole('region', { name: lead.name, exact: true });
    const box = region.getByRole('textbox', { name: 'Message', exact: true });
    const ordinary = region.getByRole('button', { name: 'Send', exact: true });
    const sendNow = region.getByRole('button', { name: 'Send now', exact: true });
    const stopReply = region.getByRole('button', { name: 'Stop this reply', exact: true });
    await expect(ordinary).toBeDisabled();
    await expect(sendNow).toBeHidden();

    const messages = ['An older queued message.', 'First priority message.', 'Second priority message.'];
    for (const [index, message] of messages.entries()) {
      const number = BigInt(index + 2);
      await box.fill(message);
      const button = index === 0 ? ordinary : sendNow;
      await expect(button).toBeEnabled();
      await expect(stopReply).toBeHidden();
      await button.click();
      await expect.poll(() => send.calls.length).toBe(index + 1);
      const call = send.calls[index]!;
      expect(call.body).toMatchObject({ agentId: lead.id, text: message, sendNow: index > 0 });
      call.reply({ turn: number, item: number });
      threadWatch.send({ change: { case: 'saved', value: userItem(number, message) }, position: { value: number + 9n } });
      const heldLead = { ...lead, threadRevision: number, hasUsageHeldMessages: true };
      agentWatch.send({ change: { case: 'saved', value: heldLead }, position: { value: number + 9n } });
      await expect(box).toHaveValue('');
    }
    expect(new Set(send.calls.map((call) => call.requestKey)).size).toBe(3);
    expect(cancel.calls).toHaveLength(0);

    agentWatch.send({ change: { case: 'saved', value: { ...lead, state: AgentState.WORKING, activeTurn: 3n, threadRevision: 4n } },
      position: { value: 14n },
    });
    await expect(stopReply).toBeEnabled();
  } finally {
    await Promise.all([peer.stop(), web.stop()]);
  }
});
