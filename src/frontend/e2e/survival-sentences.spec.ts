// Item s1-surv-W1 of stage 1: the sentences of the two failure reasons and the two notes of full survival.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import {
  AgentFailureReason, AgentRole, AgentService, AgentState, ThreadItemKind, ThreadNoteKind,
  type AgentSchema, type ThreadItemSchema,
} from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Locator, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const machineRestarted = 'The machine restarted.';
const clientUpdated = 'The updated client could not keep the agent.';
const machine = { id: 'survival-machine', name: 'Survival machine', state: ClientState.ONLINE, agentLimit: 4 };
const folder = { id: 'survival-folder', clientId: machine.id, resolvedPath: '/fixture/survival' };
const repository = { id: 'survival-repository', name: 'Survival repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'survival-project', name: 'Survival project', goal: 'Keep working across a restart.',
  leadAgentId: 'survival-lead', repositoryId: repository.id, folderId: folder.id, clientId: machine.id,
};
const lead = {
  id: project.leadAgentId, name: 'Survival lead', role: AgentRole.PROJECT_LEAD, projectId: project.id,
  clientId: machine.id, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n,
  startedAt: timestampFromMs(Date.UTC(2026, 11, 1, 9)),
};
const worker = {
  ...lead, id: 'survival-worker', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id,
  task: 'Build the file view.', branch: 'lgtm/builder-1-5e2a91',
};

/** An agent that a restart ended after its start, as the server shows it before the automatic resume. */
const ended = (agent: typeof lead, reason: AgentFailureReason, threadRevision: bigint): Agent => ({
  ...agent, state: AgentState.FAILED, threadRevision, canResume: true, failure: { beforeStart: false, reason },
});
const text = (number: bigint, kind: ThreadItemKind, value: string): Item =>
  ({ number, turn: 1n, threadRevision: number, kind, content: { case: 'text', value } });
const note = (number: bigint, kind: ThreadNoteKind): Item =>
  ({ number, turn: 1n, threadRevision: number, kind: ThreadItemKind.NOTE, content: { case: 'note', value: { kind } } });

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function servePeer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { clients: [machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      for (const endpoint of [agents, thread]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, agents, thread };
}

type Peer = Awaited<ReturnType<typeof servePeer>>;
const survivalTest = test.extend<{ peer: Peer & { websiteOrigin: string } }>({
  peer: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const peer = await servePeer(web.origin);
      try {
        const allowed = new Set([web.origin, peer.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ ...peer, websiteOrigin: web.origin });
      } finally {
        await peer.close();
      }
    } finally {
      await web.stop();
    }
  },
});

let order = 700n;
function saveAgent(peer: Peer, agent: Agent) {
  peer.agents.attempts[0]!.send({ change: { case: 'saved', value: agent } });
}

/** The reason under the stopped composer, and the note in the thread, each as its own sentence. */
const reason = (conversation: Locator, sentence: string) => conversation.locator('.composer-state').getByText(sentence, exact);
const noteRow = (conversation: Locator, sentence: string) =>
  conversation.locator('.mc-note, .day').filter({ hasText: new RegExp(`^${sentence.replace(/\./g, '\\.')}`) });

async function threadOf(peer: Peer, agentId: string) {
  await expect.poll(() => peer.thread.calls.some(({ body }) => body.agentId === agentId), { message: `The thread watch of ${agentId}.` }).toBe(true);
  return peer.thread.attempts[peer.thread.calls.findIndex(({ body }) => body.agentId === agentId)]!;
}

survivalTest('a lead shows the sentences of a restart of the machine and of an updated client', async ({ page, peer }) => {
  await page.goto(`${peer.websiteOrigin}/#/p/${project.id}/end-result`);
  await expect.poll(() => peer.agents.attempts.length).toBe(1);
  const first = ended(lead, AgentFailureReason.MACHINE_RESTARTED, 2n);
  peer.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [first] } } });
  const toggle = page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
  await expect(toggle).toBeVisible();
  if (await toggle.getAttribute('aria-pressed') === 'false') await toggle.click();
  const column = page.getByRole('region', { name: lead.name, ...exact });
  await expect(column).toBeVisible();

  const watch = await threadOf(peer, lead.id);
  watch.send({ change: { case: 'all', value: { threadRevision: 2n, items: [
    text(1n, ThreadItemKind.USER, project.goal), note(2n, ThreadNoteKind.MACHINE_RESTARTED),
  ] } }, position: { value: order++ } });
  await expect(reason(column, machineRestarted)).toBeVisible();
  await expect(noteRow(column, machineRestarted)).toHaveCount(1);
  await expect(column.getByText('The agent errored.', exact), 'A known reason never falls back to the general sentence.').toHaveCount(0);

  saveAgent(peer, ended(lead, AgentFailureReason.CLIENT_UPDATED, 3n));
  watch.send({ change: { case: 'saved', value: note(3n, ThreadNoteKind.CLIENT_UPDATED) }, position: { value: order++ } });
  await expect(reason(column, clientUpdated)).toBeVisible();
  await expect(noteRow(column, clientUpdated)).toHaveCount(1);
  await expect(reason(column, machineRestarted)).toHaveCount(0);
});

survivalTest('a worker shows the sentences of an updated client and of a restart of the machine', async ({ page, peer }) => {
  await page.goto(`${peer.websiteOrigin}/#/p/${project.id}/conversation/${worker.id}`);
  await expect.poll(() => peer.agents.attempts.length).toBe(1);
  peer.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [lead, ended(worker, AgentFailureReason.CLIENT_UPDATED, 2n)] } } });
  const conversation = page.getByRole('region', { name: worker.name, ...exact });
  await expect(conversation).toBeVisible();

  const watch = await threadOf(peer, worker.id);
  watch.send({ change: { case: 'all', value: { threadRevision: 2n, items: [
    text(1n, ThreadItemKind.USER, worker.task), note(2n, ThreadNoteKind.CLIENT_UPDATED),
  ] } }, position: { value: order++ } });
  await expect(reason(conversation, clientUpdated)).toBeVisible();
  await expect(noteRow(conversation, clientUpdated)).toHaveCount(1);

  saveAgent(peer, ended(worker, AgentFailureReason.MACHINE_RESTARTED, 3n));
  watch.send({ change: { case: 'saved', value: note(3n, ThreadNoteKind.MACHINE_RESTARTED) }, position: { value: order++ } });
  await expect(reason(conversation, machineRestarted)).toBeVisible();
  await expect(noteRow(conversation, machineRestarted)).toHaveCount(1);
});
