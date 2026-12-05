import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentState, PermissionLevel, ThreadItemKind, type AgentSchema, type HarnessChoiceSchema } from '@lgtm/api/agents';
import { CheckoutKind } from '@lgtm/api/checkouts';
import { ClientState } from '@lgtm/api/clients';
import { InteractiveSupport, RunMode, type HarnessSettingsSchema } from '@lgtm/api/harness_settings';
import { TerminalState, type TerminalSchema } from '@lgtm/api/terminals';

/** Sample records for the interactive settings and terminal, with no program behind the terminal. */
export function interactiveSample() {
  const machine = { id: 'studio', name: 'Studio', state: ClientState.ONLINE, harnessesScanned: true,
    harnesses: [{ harness: 'claude' }, { harness: 'codex' }] };
  const otherMachine = { ...machine, id: 'field', name: 'Field machine' };
  const folder = { id: 'interactive-folder', clientId: machine.id, resolvedPath: '/fixture/interactive' };
  const repository = { id: 'interactive-repo', name: 'Interactive repository', mainBranch: 'main', folders: [folder] };
  const project = { id: 'interactive-project', name: 'Interactive project', clientId: machine.id,
    repositoryId: repository.id, folderId: folder.id, leadAgentId: 'interactive-lead', branch: 'interactive-project' };
  const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, clientId: machine.id,
    harness: 'claude', role: AgentRole.PROJECT_LEAD, state: AgentState.WORKING, threadRevision: 1n,
    runMode: RunMode.ACP, modelId: 'sonnet', effortId: 'high', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW } satisfies MessageInitShape<typeof AgentSchema>;
  // A builder of the lead whose program waits at a dialog in its terminal, which the owner answers there (issue 1931).
  const dialogWorker = { id: 'interactive-builder', name: 'Builder 1', projectId: project.id, clientId: machine.id,
    harness: 'claude', role: AgentRole.BUILDER, state: AgentState.WORKING, threadRevision: 1n, startedByAgentId: lead.id,
    teamId: lead.id, runMode: RunMode.INTERACTIVE, modelId: 'sonnet', effortId: 'high', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW,
    terminalDialog: 'Do you trust the files in this folder?\n❯ 1. Yes, proceed\n  2. No, exit',
    terminalDialogSince: timestampFromMs(Date.now() - 4 * 60_000) } satisfies MessageInitShape<typeof AgentSchema>;
  const ref = { place: { case: 'agentId', value: lead.id } } as const;
  const checkout = { ref, label: project.branch, kind: CheckoutKind.PROJECT, branch: project.branch,
    clientId: machine.id, clientName: machine.name, agentId: lead.id, online: true, projectId: project.id };
  const terminal = { id: 'sample-native', agentId: lead.id, name: lead.name, state: TerminalState.OPEN,
    clientId: machine.id, folderLabel: project.branch, openedAt: timestampFromMs(Date.now()),
    place: { place: { case: 'projectId', value: project.id }, checkout: ref } } satisfies MessageInitShape<typeof TerminalSchema>;
  const description = { signedIn: true, models: [{ id: 'sonnet', label: 'Sonnet', efforts: [{ id: 'high', label: 'High' }] }] };
  const choices: MessageInitShape<typeof HarnessChoiceSchema>[] = [
    { id: 'studio-claude', clientId: machine.id, harness: 'claude', interactiveSupport: InteractiveSupport.AVAILABLE, result: { case: 'description', value: description } },
    { id: 'field-claude', clientId: otherMachine.id, harness: 'claude', interactiveSupport: InteractiveSupport.MACHINE_UNSUPPORTED, result: { case: 'description', value: description } },
    { id: 'studio-codex', clientId: machine.id, harness: 'codex', interactiveSupport: InteractiveSupport.HARNESS_UNPROVEN, result: { case: 'description', value: description } },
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
