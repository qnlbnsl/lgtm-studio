import { Code, ConnectError } from '@connectrpc/connect';
import { AgentFailureReason, ThreadNoteKind } from '@lgtm/api/agents';
import { t } from '../texts';

// The sentences of full survival, part 1 of stage 1. An agent shows one of the two reasons while it waits for its
// automatic resume, and for good when that resume was refused. The screens add these entries to their own maps.
export const survivalFailureText: Partial<Record<AgentFailureReason, string>> = {
  [AgentFailureReason.MACHINE_RESTARTED]: t('survival.agent_failure.machine_restarted'),
  [AgentFailureReason.CLIENT_UPDATED]: t('survival.agent_failure.client_updated'),
};

/** The notes of a turn that a restart of the machine cut, or of an agent that an updated client could not keep. */
export const survivalNoteText: Partial<Record<ThreadNoteKind, string>> = {
  [ThreadNoteKind.MACHINE_RESTARTED]: t('survival.thread_note.machine_restarted'),
  [ThreadNoteKind.CLIENT_UPDATED]: t('survival.thread_note.client_updated'),
};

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
    'The path is not a folder.', 'The folder is not a Git repository.', 'The folder does not belong to the selected repository.',
    'The repository has no usable folder on this machine.', 'The folder cannot be read.', 'The folder path cannot be used.',
    'The machine could not initialize the repository.', 'This harness cannot start a lead yet.',
    'The selected agent choice is not available on this machine.', 'The agent is already answering.', 'The agent is starting.',
    'The agent is stopping.', 'The agent has ended.', 'Earlier messages have not reached the agent yet.',
    // The refusals of ResumeAgent, from sprint 6.
    'The machine was removed.', 'The agent has not ended.', "The agent's earlier start is still being cleaned up.",
    'Another agent holds the folder.', 'The harness is not signed in on the machine.',
  ],
  [Code.AlreadyExists]: [
    'The folder is already saved for another repository.', 'A lead already holds this folder.',
    'That repository name already exists on the machine.', 'That request key was already used for a different request.',
  ],
  [Code.ResourceExhausted]: ['The machine has reached its agent limit.'],
  [Code.DeadlineExceeded]: [
    'The machine did not answer the folder request.', 'The machine did not take the folder command.',
    'The outcome of the folder request is unknown.',
  ],
};

/** Shows only a contract sentence under its own code, or the existing generic feedback. */
export function agentActionFailure(error: unknown): string {
  if (error instanceof ConnectError) {
    const { code, rawMessage } = error;
    if (agentRefusals[code]?.includes(rawMessage)) return rawMessage;
    if (code === Code.DeadlineExceeded || code === Code.Unavailable || (code === Code.Unknown && error.cause instanceof TypeError)) {
      return noAnswer;
    }
    return refused;
  }
  return noAnswer;
}

/** True when the failure leaves the outcome open, so the same request may be sent again under its key. */
export function agentActionUnresolved(error: unknown): boolean {
  const text = agentActionFailure(error);
  return text === noAnswer ||
    (error instanceof ConnectError && error.code === Code.DeadlineExceeded && text !== refused && text !== notTaken);
}
