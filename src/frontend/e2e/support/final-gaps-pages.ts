import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService, type ProjectSchema } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import type { ConnectRouter } from '@connectrpc/connect';

const machine = { id: 'handover-machine', name: 'Project machine', state: ClientState.ONLINE };
const folder = { id: 'handover-folder', clientId: machine.id, resolvedPath: '/fixture/handover' };
export const repository = { id: 'handover-repo', name: 'Handover repository', mainBranch: 'main', folders: [folder] };
export const project = {
  id: 'handover-project', name: 'Handover project', repositoryId: repository.id, folderId: folder.id,
  clientId: machine.id, leadAgentId: 'handover-lead', branch: 'delivery', mergeTarget: 'main',
} satisfies MessageInitShape<typeof ProjectSchema>;
export const projectRoot = '/p/' + project.id;
export const repositoryRoot = '/r/' + repository.id;

const lead = {
  id: project.leadAgentId, name: 'Project lead', projectId: project.id, clientId: machine.id,
  role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n,
};

export function untilAborted(signal: AbortSignal) {
  return new Promise<void>((resolve) => {
    if (signal.aborted) resolve();
    else signal.addEventListener('abort', () => resolve(), { once: true });
  });
}

export function registerHandoverWorkspace(router: ConnectRouter, services: string[]) {
  router.rpc(SessionService.method.getServer, () => ({
    product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
    services: [ProjectService.typeName, AgentService.typeName, ...services],
  }));
  router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { clients: [machine] } } };
    await untilAborted(signal);
  });
  router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { repositories: [repository] } } };
    await untilAborted(signal);
  });
  router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { agents: [lead] } } };
    await untilAborted(signal);
  });
  router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { choices: [] } } };
    await untilAborted(signal);
  });
  router.rpc(AgentService.method.watchThread, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { threadRevision: 1n, items: [] } } };
    await untilAborted(signal);
  });
}
