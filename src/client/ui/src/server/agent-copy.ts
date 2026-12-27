import { Code, ConnectError } from '@connectrpc/connect';
import { AgentFailureReason, AgentState, ThreadNoteKind, ToolStatus, type Agent } from '@lgtm/api/agents';
import { t } from '../texts';

/** The account a failed agent can sign in to again. */
export function refusedAgentSignIn(agent: Pick<Agent, 'state' | 'failure' | 'signInId'> | undefined): string | undefined {
  return agent?.state === AgentState.FAILED && agent.failure?.reason === AgentFailureReason.SIGNED_OUT ? agent.signInId : undefined;
}

// The sentences of full survival, part 1 of stage 1. An agent shows one of the two reasons while it waits for its
// automatic resume, and for good when that resume was refused. The screens add these entries to their own maps.
export const survivalFailureText: Partial<Record<AgentFailureReason, string>> = {
  [AgentFailureReason.MACHINE_RESTARTED]: t('survival.agent_failure.machine_restarted'),
  [AgentFailureReason.RUNNER_UPDATED]: t('survival.agent_failure.runner_updated'),
};

/** The notes of a turn that a restart of the machine cut, or of an agent that an updated runner could not keep. */
export const survivalNoteText: Partial<Record<ThreadNoteKind, string>> = {
  [ThreadNoteKind.MACHINE_RESTARTED]: t('survival.thread_note.machine_restarted'),
  [ThreadNoteKind.RUNNER_UPDATED]: t('survival.thread_note.runner_updated'),
};

// The sentence of every note kind of the contract. The full record makes the type check name a kind that the
// contract adds, and a kind that a newer server sends before this page knows it shows the neutral sentence.
// A note with no kind holds nothing to say, so it draws no row.
const unknownNote = t('mission.lead_note_text.unknown');
const noteText: Record<ThreadNoteKind, string | undefined> = {
  [ThreadNoteKind.UNSPECIFIED]: undefined,
  [ThreadNoteKind.CANCELLED]: t('mission.lead_note_text.cancelled'),
  [ThreadNoteKind.REFUSED]: t('mission.lead_note_text.refused'),
  [ThreadNoteKind.NO_USAGE_LEFT]: t('mission.lead_note_text.no_usage_left'),
  [ThreadNoteKind.SIGNED_OUT]: t('mission.lead_note_text.signed_out'),
  [ThreadNoteKind.TURN_FAILED]: t('mission.lead_note_text.turn_failed'),
  [ThreadNoteKind.PERMISSION_REFUSED]: t('mission.lead_note_text.permission_refused'),
  [ThreadNoteKind.AGENT_STOPPED]: t('mission.lead_note_text.agent_stopped'),
  [ThreadNoteKind.AGENT_STOPPED_DURING_TURN]: t('mission.lead_note_text.agent_stopped_during_turn'),
  [ThreadNoteKind.MESSAGE_NOT_DELIVERED]: t('mission.lead_note_text.message_not_delivered'),
  [ThreadNoteKind.CANCELLATION_NOT_DELIVERED]: t('mission.lead_note_text.cancellation_not_delivered'),
  [ThreadNoteKind.OUTPUT_MISSING]: t('mission.lead_note_text.output_missing'),
  [ThreadNoteKind.RUNNER_RESTARTED]: t('mission.lead_note_text.runner_restarted'),
  [ThreadNoteKind.HISTORY_RESTORED]: t('mission.lead_note_text.history_restored'),
  [ThreadNoteKind.CANCELLATION_UNCONFIRMED]: t('mission.lead_note_text.cancellation_unconfirmed'),
  [ThreadNoteKind.AGENT_FAILED]: t('mission.lead_note_text.agent_failed'),
  [ThreadNoteKind.AGENT_RESUMED]: t('mission.lead_note_text.agent_resumed'),
  [ThreadNoteKind.MACHINE_RESTARTED]: survivalNoteText[ThreadNoteKind.MACHINE_RESTARTED]!,
  [ThreadNoteKind.RUNNER_UPDATED]: survivalNoteText[ThreadNoteKind.RUNNER_UPDATED]!,
  [ThreadNoteKind.LEVEL_CHANGED]: t('mission.lead_note_text.level_changed'),
  [ThreadNoteKind.LEVEL_NOT_LOWERED]: t('mission.lead_note_text.level_not_lowered'),
  [ThreadNoteKind.LEVEL_NOT_RAISED]: t('mission.lead_note_text.level_not_raised'),
  [ThreadNoteKind.MODE_SET_BACK]: t('mission.lead_note_text.mode_set_back'),
  // The kinds of stage 2 show the neutral sentence until their screens are built.
  [ThreadNoteKind.SIGN_IN_RENEWED]: unknownNote,
  [ThreadNoteKind.SIGN_IN_REMOVED]: t('mission.lead_note_text.sign_in_removed'),
  [ThreadNoteKind.SIGN_IN_NOT_CHECKED]: t('mission.lead_note_text.sign_in_not_checked'),
  [ThreadNoteKind.PROJECT_CHAT_CHANGES]: t('mission.lead_note_text.project_chat_changes'),
  // The extras of a conversation, stage 2, part 8. A change of choices names its labels, see threadNote.
  [ThreadNoteKind.CHOICES_CHANGED]: t('mission.lead_note_text.choices_changed_without_labels'),
  [ThreadNoteKind.CHOICES_NOT_CHANGED]: t('mission.lead_note_text.choices_not_changed'),
  [ThreadNoteKind.COMPACTION_REQUESTED]: t('mission.lead_note_text.compaction_requested'),
  [ThreadNoteKind.COMPACTED]: t('mission.lead_note_text.compacted'),
  [ThreadNoteKind.COMPACTION_FAILED]: t('mission.lead_note_text.compaction_failed'),
  [ThreadNoteKind.SETUP_RENEWED]: t('agent_files.setup_renewed_note'),
};
/** The sentence of a note in a thread. A kind that this page does not know has a fixed neutral sentence. */
export const threadNoteText = (kind: ThreadNoteKind): string | undefined =>
  kind === ThreadNoteKind.UNSPECIFIED ? undefined : (noteText as Partial<Record<number, string>>)[kind] ?? unknownNote;

/**
 * The sentence of a note and the subject shown beside it. The note of changed choices holds the labels of the model
 * and the effort as its subject, and its sentence names them.
 */
export function threadNote(kind: ThreadNoteKind, subject: string | undefined): { text: string; subject?: string } | undefined {
  if (kind === ThreadNoteKind.CHOICES_CHANGED && subject) return { text: t('mission.lead_note_text.choices_changed', { labels: subject }) };
  const text = threadNoteText(kind);
  return text === undefined ? undefined : { text, ...(subject && { subject }) };
}

// A tool call with no status shows no word, as before; a status that a newer contract adds shows the neutral word.
const unknownStatus = t('mission.lead_tool_status.unknown');
const toolStatusText: Record<ToolStatus, string | undefined> = {
  [ToolStatus.UNSPECIFIED]: undefined,
  [ToolStatus.PENDING]: t('mission.lead_tool_status.pending'),
  [ToolStatus.IN_PROGRESS]: t('mission.lead_tool_status.in_progress'),
  [ToolStatus.COMPLETED]: t('mission.lead_tool_status.completed'),
  [ToolStatus.FAILED]: t('mission.lead_tool_status.failed'),
};
/** The word of a tool call's status. A status that this page does not know has a fixed neutral word. */
export const threadToolStatus = (status: ToolStatus): string | undefined =>
  status === ToolStatus.UNSPECIFIED ? undefined : (toolStatusText as Partial<Record<number, string>>)[status] ?? unknownStatus;

const refused = t('server.agent_copy.refused');
const noAnswer = t('server.agent_copy.no_answer');
// The server stores this settlement and replays it under the same key, so a retry needs a new key.
const notTaken = 'The machine did not take the folder command.';

// The contract pairs each public sentence of the agent actions with its Connect code.
// Sign-in and watch-lag replies cause transitions elsewhere, so they have no sentence here.
const agentRefusals: Partial<Record<Code, readonly string[]>> = {
  [Code.InvalidArgument]: [
    'The request body is invalid.', 'The repository name is invalid.', 'The machine, repository, or folder path is invalid.',
    'The goal or message is invalid.', 'The identifier, turn, or agent choice is invalid.', 'The request key is invalid.',
  ],
  [Code.Unavailable]: ['The machine is not connected.', 'The machine is checking its running agents.'],
  [Code.NotFound]: [
    'The turn was not found.', 'The machine was removed.', 'The machine was not found.', 'The agent was not found.',
    'The project was not found.', 'The repository was not found.', 'The tool call was not found.',
  ],
  [Code.FailedPrecondition]: [
    'Nothing exists at this path.', 'The path is not a folder.', 'The folder is not a Git repository.', 'The folder does not belong to the selected repository.',
    'The repository has no usable folder on this machine.', 'The folder cannot be read.', 'The folder path cannot be used.',
    'The machine could not initialize the repository.', 'This harness cannot start a lead yet.',
    'The selected agent choice is not available on this machine.', 'The agent is already answering.', 'The agent is starting.',
    'The agent is stopping.', 'The agent has ended.', 'Earlier messages have not reached the agent yet.',
    // The refusals of ResumeAgent, from sprint 6.
    'The machine was removed.', 'The agent has not ended.', "The agent's earlier start is still being cleaned up.",
    'Another agent holds the folder.', 'The harness is not signed in on the machine.',
    'Interactive is not available on this machine.', 'The agent changed.', 'The owner does not hold the agent.',
    'The machine has reached its agent limit.',
  ],
  [Code.AlreadyExists]: [
    'The folder is already saved for another repository.', 'A lead already holds this folder.',
    'That repository name already exists on the machine.', 'That request key was already used for a different request.',
  ],
  [Code.ResourceExhausted]: ['The machine has reached its agent limit.'],
  // SetAgentChoices with a sign-in, until the starts of part 6 record one (s2-signin-server-starts).
  [Code.Unimplemented]: ['The sign-in of an agent cannot be changed yet.'],
  [Code.DeadlineExceeded]: [
    'The machine did not answer the folder request.', 'The machine did not take the folder command.',
    'The outcome of the folder request is unknown.',
  ],
};

/** The server's sentence for a permission level that the harness does not offer. */
const levelNotOffered = 'This harness does not offer that permission level.';

/** Shows only a contract sentence under its own code, or the existing generic feedback. */
export function agentActionFailure(error: unknown): string {
  if (error instanceof ConnectError) {
    const { code, rawMessage } = error;
    if (agentRefusals[code]?.includes(rawMessage)) return rawMessage;
    // A start or a change at a level that the harness does not offer (issue 272).
    if (code === Code.FailedPrecondition && rawMessage === levelNotOffered) return t('server.agent_copy.level_not_offered');
    if (code === Code.FailedPrecondition && rawMessage.startsWith('Isolation unavailable on ')) return rawMessage;
    if (code === Code.DeadlineExceeded || code === Code.Unavailable || (code === Code.Unknown && error.cause instanceof TypeError)) {
      return noAnswer;
    }
    return refused;
  }
  return noAnswer;
}

/** The server names what a new project lacks, such as the step, the profile, the action and the remedy. */
export function projectCreationFailure(error: unknown): string {
  const named = error instanceof ConnectError && error.code === Code.FailedPrecondition && error.rawMessage;
  const text = agentActionFailure(error);
  return named && text === refused ? named : text;
}

/** True when the failure leaves the outcome open, so the same request may be sent again under its key. */
export function agentActionUnresolved(error: unknown): boolean {
  const text = agentActionFailure(error);
  return text === noAnswer ||
    (error instanceof ConnectError && error.code === Code.DeadlineExceeded && text !== refused && text !== notTaken);
}
