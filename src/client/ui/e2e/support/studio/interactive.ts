import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, PermissionLevel, ThreadItemKind, type AgentSchema, type HarnessChoiceSchema } from '@lgtm/api/agents';
import { CheckoutKind, FileService, RepositorySetupRead } from '@lgtm/api/checkouts';
import { RunnerState } from '@lgtm/api/runners';
import { HarnessSettingsService, InteractiveSupport, RunMode, type HarnessSettingsSchema } from '@lgtm/api/harness_settings';
import { ProjectService } from '@lgtm/api/projects';
import { RequestService, type RequestSchema } from '@lgtm/api/requests';
import { TerminalService, TerminalState, type TerminalSchema } from '@lgtm/api/terminals';
import { WorkService, type TeamSchema } from '@lgtm/api/work';

/** Sample records for the interactive settings and terminal, with no program behind the terminal. */
export function interactiveSample() {
  const machine = { id: 'studio', name: 'Studio', state: RunnerState.ONLINE, harnessesScanned: true,
    harnesses: [{ harness: 'claude' }, { harness: 'codex' }] };
  const otherMachine = { ...machine, id: 'field', name: 'Field machine' };
  const folder = { id: 'interactive-folder', runnerId: machine.id, resolvedPath: '/fixture/interactive' };
  const repository = { id: 'interactive-repo', name: 'Interactive repository', mainBranch: 'main', folders: [folder] };
  const project = { id: 'interactive-project', name: 'Interactive project', runnerId: machine.id,
    repositoryId: repository.id, folderId: folder.id, leadAgentId: 'interactive-lead', branch: 'interactive-project' };
  const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id,
    harness: 'claude', role: AgentRole.PROJECT_LEAD, state: AgentState.WORKING, threadRevision: 1n,
    runMode: RunMode.ACP, modelId: 'sonnet', effortId: 'high', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW } satisfies MessageInitShape<typeof AgentSchema>;
  // A builder of the lead whose program waits at a dialog in its terminal, which the owner answers there (issue 1931).
  const dialogWorker = { id: 'interactive-builder', name: 'Builder 1', projectId: project.id, runnerId: machine.id,
    harness: 'claude', role: AgentRole.BUILDER, state: AgentState.WORKING, threadRevision: 1n, startedByAgentId: lead.id,
    teamId: lead.id, runMode: RunMode.INTERACTIVE, modelId: 'sonnet', effortId: 'high', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW,
    terminalDialog: 'Do you trust the files in this folder?\n❯ 1. Yes, proceed\n  2. No, exit',
    terminalDialogSince: timestampFromMs(Date.now() - 4 * 60_000) } satisfies MessageInitShape<typeof AgentSchema>;
  const ref = { place: { case: 'agentId', value: lead.id } } as const;
  const checkout = { ref, label: project.branch, kind: CheckoutKind.PROJECT, branch: project.branch,
    runnerId: machine.id, runnerName: machine.name, agentId: lead.id, online: true, projectId: project.id };
  const terminal = { id: 'sample-native', agentId: lead.id, name: lead.name, state: TerminalState.OPEN,
    runnerId: machine.id, folderLabel: project.branch, openedAt: timestampFromMs(Date.now()),
    place: { place: { case: 'projectId', value: project.id }, checkout: ref } } satisfies MessageInitShape<typeof TerminalSchema>;
  const description = { signedIn: true, models: [{ id: 'sonnet', label: 'Sonnet', efforts: [{ id: 'high', label: 'High' }] }] };
  const choices: MessageInitShape<typeof HarnessChoiceSchema>[] = [
    { id: 'studio-claude', runnerId: machine.id, harness: 'claude', interactiveSupport: InteractiveSupport.AVAILABLE, result: { case: 'description', value: description } },
    { id: 'field-claude', runnerId: otherMachine.id, harness: 'claude', interactiveSupport: InteractiveSupport.MACHINE_UNSUPPORTED, result: { case: 'description', value: description } },
    // The runner's profile of Codex offers no "Ask before every change" (issue 272).
    { id: 'studio-codex', runnerId: machine.id, harness: 'codex', interactiveSupport: InteractiveSupport.HARNESS_UNPROVEN, result: { case: 'description', value: {
      ...description, levels: [PermissionLevel.READ_ONLY, PermissionLevel.EDIT_WITHOUT_ASKING, PermissionLevel.AUTOMATIC_REVIEW, PermissionLevel.FULL_ACCESS] } } },
  ];
  const thread = [{ number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT,
    content: { case: 'text', value: 'The sample conversation is still here.' } }] as const;
  const settings = {
    harnesses: [
      { harness: 'claude', modelId: 'sonnet', effortId: 'high', runMode: RunMode.ACP, interactiveSupport: InteractiveSupport.AVAILABLE },
      { harness: 'codex', runMode: RunMode.ACP, interactiveSupport: InteractiveSupport.HARNESS_UNPROVEN },
      { harness: 'cursor', runMode: RunMode.INTERACTIVE, interactiveSupport: InteractiveSupport.NO_MACHINE },
    ],
  } satisfies MessageInitShape<typeof HarnessSettingsSchema>;
  const dialogTerminal = { ...terminal, id: 'sample-native-builder', agentId: dialogWorker.id, name: dialogWorker.name } satisfies MessageInitShape<typeof TerminalSchema>;
  return { machine, otherMachine, repository, project, lead, dialogWorker, dialogTerminal, checkout, terminal, choices, settings, thread };
}

/** The services through which the sample shows its agents and their terminals. */
export const interactiveServices = [ProjectService.typeName, AgentService.typeName, HarnessSettingsService.typeName, TerminalService.typeName,
  FileService.typeName, WorkService.typeName, RequestService.typeName];

const untilAborted = (signal: AbortSignal) => new Promise<void>((resolve) => {
  if (signal.aborted) resolve(); else signal.addEventListener('abort', () => resolve(), { once: true });
});

/**
 * Serves the sample's repository, project, lead and builder at its dialog, with their terminals and the empty records of
 * work and requests that the pages of a project read (issue 1931). A caller that controls the agents watch itself passes
 * `agents: false`.
 */
export function registerInteractiveSample(router: ConnectRouter, sample = interactiveSample(),
  { agents = true, requests = [], teams = [] }: {
    agents?: boolean; requests?: MessageInitShape<typeof RequestSchema>[]; teams?: MessageInitShape<typeof TeamSchema>[];
  } = {}): void {
  const { repository, project, lead, dialogWorker } = sample;
  router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { repositories: [repository] } } };
    await untilAborted(signal);
  });
  router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { projects: [project] } } };
    await untilAborted(signal);
  });
  if (agents) {
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [lead, dialogWorker] } } };
      await untilAborted(signal);
    });
  }
  router.rpc(TerminalService.method.watchTerminals, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { terminals: [sample.terminal, sample.dialogTerminal] } } };
    await untilAborted(signal);
  });
  router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { choices: sample.choices } } };
    await untilAborted(signal);
  });
  router.rpc(AgentService.method.watchThread, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { threadRevision: 1n, items: [...sample.thread] } } };
    await untilAborted(signal);
  });
  router.rpc(FileService.method.listCheckouts, () => ({ checkouts: [sample.checkout] }));
  router.rpc(FileService.method.repositorySetup, ({ checkout, action }) => {
    if (action) throw new ConnectError('The interactive sample cannot change repository setup.', Code.Unimplemented);
    if (checkout?.place.value !== project.folderId) throw new ConnectError('Unknown sample checkout.', Code.NotFound);
    const head = 'a'.repeat(40);
    const summary = 'Interactive repository guide.';
    return { state: 'ready', commit: head, summary,
      inventory: { head, branch: repository.mainBranch, setupRead: RepositorySetupRead.VALID, summary } };
  });
  router.rpc(WorkService.method.getWorkflow, () => ({}));
  router.rpc(WorkService.method.watchTeams, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { teams: [{ id: lead.id, projectId: project.id, name: project.name, leadAgentId: lead.id }, ...teams] } } };
    await untilAborted(signal);
  });
  for (const [method, field] of [[WorkService.method.watchSprints, 'sprints'], [WorkService.method.watchTasks, 'tasks'],
    [WorkService.method.watchChannels, 'channels'], [WorkService.method.watchPosts, 'posts']] as const) {
    router.rpc(method, async function* (_: unknown, { signal }: { signal: AbortSignal }) {
      yield { change: { case: 'all', value: { [field]: [] } } };
      await untilAborted(signal);
    } as never);
  }
  router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { requests } } };
    await untilAborted(signal);
  });
  router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { settings: [{ leadLevel: PermissionLevel.AUTOMATIC_REVIEW, workerLevel: PermissionLevel.AUTOMATIC_REVIEW, rulesAnswer: true }] } } };
    await untilAborted(signal);
  });
  router.rpc(HarnessSettingsService.method.watchHarnessSettings, async function* (_, { signal }) {
    yield { change: { case: 'all', value: { settings: [sample.settings] } } };
    await untilAborted(signal);
  });
}
