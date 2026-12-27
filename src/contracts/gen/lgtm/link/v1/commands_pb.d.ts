// Commands from the server to a machine.
//
// The life of a command:
// - The server stores a command before it sends it, with its id, attempt 1 and its expiry.
//   The expiry never changes. The server stores each higher attempt before it sends it.
// - The server sends a pending command on each ready current stream of its machine, with the
//   next attempt number, until it holds a result. It sends a command other than SetState at most
//   until 23 hours after expires_at, and never later.
// - The server's hourly sweep settles a pending command without a result as timed_out no earlier than
//   24 hours after expires_at. The effect is unknown. SetState stays pending until it has a
//   result, whatever its expires_at.
// - The server stages the first eligible result above its committed event mark and excludes
//   that command from resends and sweeps. A result already covered by the mark settles in its
//   result write. An eligible result is accepted once, whether it is staged or settled.
// - In the event write that reaches the watermark, the server applies or consumes the event,
//   advances the mark, then settles the staged result. A valid folder report in the same write
//   wins over command settlement.
// - Removal ends pending results and commands as removed, including SetState.
// - A pending command counts as handed over from the server's durable decision to send any
//   attempt on any stream, committed before transport send. Preparing an attempt alone does not
//   count as handoff. A later preparation preserves the earlier handoff.
// - At reset a waiting result settles with its own outcome. A pending handed-over command
//   without a result ends as history_restored and is never sent again. SetState stays eligible
//   under its standing rules. Untouched commands stay queued in their order.
// - At reset an open folder look without its report fails only if its command was handed over
//   or its waiting result is settled. A waiting website call receives an error. The result
//   keeps its recorded outcome. A look resolved by its applied report stays resolved.
//   An untouched look and its open operation stay pending and are sent.
// - The server ignores late results for commands settled as history_restored.
//
// Settlement of Sprint 5 work:
// - When admission raises the mark or resets history, defer domain effects for newly settled
//   StartAgent, Prompt, CancelTurn and MakeRepository. Keep the actual ledger outcome in the
//   admitting write. Retained reports apply first. RunChanged owns the prior live run's
//   failure and turn note. Pending effects survive a lost Welcome and stream replacement.
// - The next accepted fresh AgentStarts is the evidence cutoff. After reconciling liveness,
//   apply each deferred effect once before opening the start gate. Coalesce a pending history
//   note of the same kind on the exact turn. Record the effects in the existing agent, thread
//   and folder-operation records. The machine bell still lists only scan and restart.
// - For a lost or known done start without applied evidence, if still starting at the repair
//   cutoff, fail it before start with AGENT_FAILURE_REASON_HISTORY_RESTORED, close the initial
//   turn with THREAD_NOTE_KIND_AGENT_FAILED and request cleanup. Keep the project and
//   reservation. Preserve a start already applied and any final state.
// - An ordinary covered done start still lacking its report fails with OTHER and keeps the
//   hold pending cleanup. Use HISTORY_RESTORED only for an unresolved repair cutoff.
// - For a still-active start with no applied report, failed yields OTHER, expired or
//   unsupported yields start not delivered, and interrupted yields start interrupted.
//   Preserve the eight-minute timeout failure and its requested stop.
// - A machine-wide watermark proves neither a particular report nor a turn end. A failed,
//   expired or unsupported prompt leaves the active lead idle with
//   THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED. A timed-out prompt fails the lead with machine did
//   not answer and requests a stop. A failed, expired, unsupported or timed-out cancellation
//   leaves a note and keeps the same turn active. An interrupted prompt or cancellation
//   leaves the run-change callback in charge.
//
// Receipt and expiry rules:
// - A command that arrives twice runs once. A machine answers every attempt of a command it
//   started with the result it recorded, until 24 hours after expires_at by its own clock. The
//   hour between the server's last attempt and that time is the margin for the two clocks.
// - At most once holds while the machine's clock runs ahead of the server's by less than one hour
//   minus the time from the server's send of an attempt to the machine's lookup of its record. A
//   machine beyond that may answer COMMAND_OUTCOME_EXPIRED for a command it ran, and one more
//   than a day fast may run a command again after its record was removed. Wave 1 accepts that
//   limit.
// - The server's clock decides expiry, and Welcome.server_time gives it. A command starts only
//   before expires_at. A machine that has not started a command answers COMMAND_OUTCOME_EXPIRED
//   when it cannot establish that it starts before expires_at. The promise that no command starts
//   late holds while the server's clock runs without a jump after Welcome.server_time was read.
// - A recorded result comes before every rule of expiry: an attempt that finds one gets it.
// - A machine answers every SetState with COMMAND_OUTCOME_DONE, whatever its expires_at, once it
//   has applied the state or found that its revision is not higher than the one it holds.
//   It retains the standing command's result under its standing rules beyond ordinary expiry.

// @generated by protoc-gen-es v2.17.0 with parameter "target=js+dts,import_extension=js"
// @generated from file lgtm/link/v1/commands.proto (package lgtm.link.v1, syntax proto3)
/* eslint-disable */

import type { GenEnum, GenFile, GenMessage } from "@bufbuild/protobuf/codegenv2";
import type { Message } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import type { CloneRepository, ListChildren, LookAtFolder, MakeRepository, MakeSigningKey, MergeBranch, PushBranch, PushBranchResult, PushCheckout, ReadBranchLog, ScanFolder } from "./folders_pb.js";
import type { CancelTurn, CloseWhenIdle, Compact, DescribeHarness, Prompt, SetChoices, StartAgent, Steer, StopAgent } from "./agents_pb.js";
import type { AnswerRequest, SetLevel } from "./requests_pb.js";
import type { BeginSignIn, CancelSignIn, DeleteSignInCredentials, SignInInput } from "./signins_pb.js";
import type { CancelActionRun, RunAction } from "./actions_pb.js";
import type { RunPreview, StopPreviewCommand } from "./previews_pb.js";
import type { FileLabels } from "./labels_pb.js";
import type { ListTests, PackTestSource, RunTestPart, StopTestJob } from "./tests_pb.js";

/**
 * Describes the file lgtm/link/v1/commands.proto.
 */
export declare const file_lgtm_link_v1_commands: GenFile;

/**
 * Command is one thing the server asks a machine to do.
 *
 * @generated from message lgtm.link.v1.Command
 */
export declare type Command = Message<"lgtm.link.v1.Command"> & {
  /**
   * A version 7 UUID that the server makes. It names the command on every attempt.
   *
   * @generated from field: string id = 1;
   */
  id: string;

  /**
   * 1 for the first send. It grows by one each time the server sends the same command again,
   * and it never wraps.
   *
   * @generated from field: uint32 attempt = 2;
   */
  attempt: number;

  /**
   * The time after which the command does not start. The same on every attempt.
   *
   * @generated from field: google.protobuf.Timestamp expires_at = 3;
   */
  expiresAt?: Timestamp | undefined;

  /**
   * What the machine does.
   *
   * @generated from oneof lgtm.link.v1.Command.action
   */
  action: {
    /**
     * Look for installed harnesses again.
     *
     * @generated from field: lgtm.link.v1.ScanHarnesses scan_harnesses = 10;
     */
    value: ScanHarnesses;
    case: "scanHarnesses";
  } | {
    /**
     * The owner approved, renamed or removed the machine.
     *
     * @generated from field: lgtm.link.v1.SetState set_state = 11;
     */
    value: SetState;
    case: "setState";
  } | {
    /**
     * End the runner program, so that the service of its user starts it again.
     *
     * @generated from field: lgtm.link.v1.Restart restart = 12;
     */
    value: Restart;
    case: "restart";
  } | {
    /**
     * Read local facts about a folder.
     *
     * @generated from field: lgtm.link.v1.LookAtFolder look_at_folder = 13;
     */
    value: LookAtFolder;
    case: "lookAtFolder";
  } | {
    /**
     * Start a lead in the saved checkout and deliver its goal.
     *
     * @generated from field: lgtm.link.v1.StartAgent start_agent = 16;
     */
    value: StartAgent;
    case: "startAgent";
  } | {
    /**
     * Deliver the next message to the lead.
     *
     * @generated from field: lgtm.link.v1.Prompt prompt = 17;
     */
    value: Prompt;
    case: "prompt";
  } | {
    /**
     * Cancel the named turn.
     *
     * @generated from field: lgtm.link.v1.CancelTurn cancel_turn = 18;
     */
    value: CancelTurn;
    case: "cancelTurn";
  } | {
    /**
     * Refuse later execution of the start and confirm cleanup.
     *
     * @generated from field: lgtm.link.v1.StopAgent stop_agent = 19;
     */
    value: StopAgent;
    case: "stopAgent";
  } | {
    /**
     * Report the harness choices on the machine.
     *
     * @generated from field: lgtm.link.v1.DescribeHarness describe_harness = 20;
     */
    value: DescribeHarness;
    case: "describeHarness";
  } | {
    /**
     * Make an empty repository under the configured root.
     *
     * @generated from field: lgtm.link.v1.MakeRepository make_repository = 21;
     */
    value: MakeRepository;
    case: "makeRepository";
  } | {
    /**
     * Put a message into the running turn of a working agent. Revision 4.
     *
     * @generated from field: lgtm.link.v1.Steer steer = 24;
     */
    value: Steer;
    case: "steer";
  } | {
    /**
     * Answer a request that an agent waits on. Stage 1.
     *
     * @generated from field: lgtm.link.v1.AnswerRequest answer_request = 40;
     */
    value: AnswerRequest;
    case: "answerRequest";
  } | {
    /**
     * Set the mode of a living session to a new level. Stage 1.
     *
     * @generated from field: lgtm.link.v1.SetLevel set_level = 41;
     */
    value: SetLevel;
    case: "setLevel";
  } | {
    /**
     * Clone a tracked repository into the repository folder. Stage 1.
     *
     * @generated from field: lgtm.link.v1.CloneRepository clone_repository = 42;
     */
    value: CloneRepository;
    case: "cloneRepository";
  } | {
    /**
     * Merge a project's branch into its merge target. Stage 1.
     *
     * @generated from field: lgtm.link.v1.MergeBranch merge_branch = 43;
     */
    value: MergeBranch;
    case: "mergeBranch";
  } | {
    /**
     * Read the latest commits of a branch. Stage 1.
     *
     * @generated from field: lgtm.link.v1.ReadBranchLog read_branch_log = 44;
     */
    value: ReadBranchLog;
    case: "readBranchLog";
  } | {
    /**
     * Start a sign-in attempt of a harness. Stage 2, part 6.
     *
     * @generated from field: lgtm.link.v1.BeginSignIn begin_sign_in = 45;
     */
    value: BeginSignIn;
    case: "beginSignIn";
  } | {
    /**
     * End a waiting sign-in attempt. Stage 2, part 6.
     *
     * @generated from field: lgtm.link.v1.CancelSignIn cancel_sign_in = 46;
     */
    value: CancelSignIn;
    case: "cancelSignIn";
  } | {
    /**
     * Send the owner's keys to the sign-in program of an attempt. Stage 2, part 6.
     *
     * @generated from field: lgtm.link.v1.SignInInput sign_in_input = 47;
     */
    value: SignInInput;
    case: "signInInput";
  } | {
    /**
     * Change the model and the effort of a living session. Stage 2, part 8.
     *
     * @generated from field: lgtm.link.v1.SetChoices set_choices = 48;
     */
    value: SetChoices;
    case: "setChoices";
  } | {
    /**
     * Compact the conversation of an idle agent. Stage 2, part 8.
     *
     * @generated from field: lgtm.link.v1.Compact compact = 49;
     */
    value: Compact;
    case: "compact";
  } | {
    /**
     * Start one action file of a checkout. Stage 2, part 9.
     *
     * @generated from field: lgtm.link.v1.RunAction run_action = 50;
     */
    value: RunAction;
    case: "runAction";
  } | {
    /**
     * Stop an action run. Stage 2, part 9.
     *
     * @generated from field: lgtm.link.v1.CancelActionRun cancel_action_run = 51;
     */
    value: CancelActionRun;
    case: "cancelActionRun";
  } | {
    /**
     * Start a preview. Stage 2, part 9.
     *
     * @generated from field: lgtm.link.v1.RunPreview run_preview = 52;
     */
    value: RunPreview;
    case: "runPreview";
  } | {
    /**
     * Stop a preview. Stage 2, part 9.
     *
     * @generated from field: lgtm.link.v1.StopPreviewCommand stop_preview = 53;
     */
    value: StopPreviewCommand;
    case: "stopPreview";
  } | {
    /**
     * Send every label of a repository's files. Stage 2, part 9.
     *
     * @generated from field: lgtm.link.v1.FileLabels file_labels = 54;
     */
    value: FileLabels;
    case: "fileLabels";
  } | {
    /**
     * List the items of a test suite. Stage 2, part 11.
     *
     * @generated from field: lgtm.link.v1.ListTests list_tests = 55;
     */
    value: ListTests;
    case: "listTests";
  } | {
    /**
     * Run one part of a test suite. Stage 2, part 11.
     *
     * @generated from field: lgtm.link.v1.RunTestPart run_test_part = 56;
     */
    value: RunTestPart;
    case: "runTestPart";
  } | {
    /**
     * Stop a test job. Stage 2, part 11.
     *
     * @generated from field: lgtm.link.v1.StopTestJob stop_test_job = 57;
     */
    value: StopTestJob;
    case: "stopTestJob";
  } | {
    /**
     * Pack the source of a checkout for a test run. Stage 2, part 11.
     *
     * @generated from field: lgtm.link.v1.PackTestSource pack_test_source = 58;
     */
    value: PackTestSource;
    case: "packTestSource";
  } | {
    /**
     * Delete cached credentials of a cloud sign-in. Stage 2, part 6.
     *
     * @generated from field: lgtm.link.v1.DeleteSignInCredentials delete_sign_in_credentials = 59;
     */
    value: DeleteSignInCredentials;
    case: "deleteSignInCredentials";
  } | {
    /**
     * Push a local branch to the repository's remote. Stage 2, part 9.
     *
     * @generated from field: lgtm.link.v1.PushBranch push_branch = 60;
     */
    value: PushBranch;
    case: "pushBranch";
  } | {
    /**
     * Publish a worktree to its configured upstream with an accepted source head.
     *
     * @generated from field: lgtm.link.v1.PushCheckout push_checkout = 61;
     */
    value: PushCheckout;
    case: "pushCheckout";
  } | {
    /**
     * Close an interactive program at its next idle moment. The interactive parity design.
     *
     * @generated from field: lgtm.link.v1.CloseWhenIdle close_when_idle = 62;
     */
    value: CloseWhenIdle;
    case: "closeWhenIdle";
  } | {
    /**
     * Look for Git repositories in a folder that the person named. The guided first run.
     *
     * @generated from field: lgtm.link.v1.ScanFolder scan_folder = 63;
     */
    value: ScanFolder;
    case: "scanFolder";
  } | {
    /**
     * List the child folders of a folder. The guided first run.
     *
     * @generated from field: lgtm.link.v1.ListChildren list_children = 64;
     */
    value: ListChildren;
    case: "listChildren";
  } | {
    /**
     * Make or read the machine's SSH signing key. The guided first run.
     *
     * @generated from field: lgtm.link.v1.MakeSigningKey make_signing_key = 65;
     */
    value: MakeSigningKey;
    case: "makeSigningKey";
  } | { case: undefined; value?: undefined };
};

/**
 * Describes the message lgtm.link.v1.Command.
 * Use `create(CommandSchema)` to create a new message.
 */
export declare const CommandSchema: GenMessage<Command>;

/**
 * CommandResult answers one attempt of a command.
 *
 * - The machine sends a result under the newest attempt it received for that command. A command
 *   that is still running when a newer attempt arrives sends its result under the newer attempt.
 * - A machine that receives a command it holds a final receipt for sends the recorded result
 *   under the new attempt, also after expires_at, and does not run the command again.
 * - The server accepts a result only from the current stream of the command's machine, and only
 *   for the attempt it sent last. It ignores a copy of a result it already stored, a result for
 *   an older attempt and a result for a later attempt.
 * - The server stores COMMAND_OUTCOME_UNSPECIFIED, and an outcome it does not know, as
 *   COMMAND_OUTCOME_FAILED.
 * - The first result captures the durable event high-water from 0 through 2^63 - 1, including
 *   an adopted mark. An empty retained queue can have a nonzero high-water.
 *   SetState, scans, restarts and declines all retain the first watermark.
 *   A replay sends the same watermark on the current attempt.
 * - An interrupted result uses the last durable number of the process that started the command,
 *   even across multiple restarts. The runner saves that boundary before another process appends.
 * - Positively identified revision 1 receipts use zero. A revision 2 receipt with empty history
 *   and high-water zero may use zero. Missing or damaged revision 2 metadata is a local fault.
 *
 * @generated from message lgtm.link.v1.CommandResult
 */
export declare type CommandResult = Message<"lgtm.link.v1.CommandResult"> & {
  /**
   * The id of the command this result answers.
   *
   * @generated from field: string command_id = 1;
   */
  commandId: string;

  /**
   * The attempt this result answers.
   *
   * @generated from field: uint32 attempt = 2;
   */
  attempt: number;

  /**
   * How the command ended. The server writes the text that the website shows from it.
   *
   * @generated from field: lgtm.link.v1.CommandOutcome outcome = 3;
   */
  outcome: CommandOutcome;

  /**
   * The durable event high-water when the runner first recorded this result, including an
   * adopted mark. A repeated result keeps the recorded watermark.
   *
   * @generated from field: uint64 last_event_number = 5;
   */
  lastEventNumber: bigint;

  /**
   * The details of a finished PushBranch. A repeated result keeps these details.
   *
   * @generated from field: lgtm.link.v1.PushBranchResult push_branch = 6;
   */
  pushBranch?: PushBranchResult | undefined;
};

/**
 * Describes the message lgtm.link.v1.CommandResult.
 * Use `create(CommandResultSchema)` to create a new message.
 */
export declare const CommandResultSchema: GenMessage<CommandResult>;

/**
 * ScanHarnesses asks the machine to look for installed harnesses again. The machine answers
 * COMMAND_OUTCOME_DONE only after its HarnessesFound event is on disk, and
 * COMMAND_OUTCOME_FAILED when its buffer refused the event.
 *
 * @generated from message lgtm.link.v1.ScanHarnesses
 */
export declare type ScanHarnesses = Message<"lgtm.link.v1.ScanHarnesses"> & {
};

/**
 * Describes the message lgtm.link.v1.ScanHarnesses.
 * Use `create(ScanHarnessesSchema)` to create a new message.
 */
export declare const ScanHarnessesSchema: GenMessage<ScanHarnesses>;

/**
 * Restart asks the machine to end its runner program, so that the service of its user starts it
 * again. COMMAND_OUTCOME_DONE means that the machine accepted the restart and recorded that before
 * it answered. The machine's next stream then comes from the new program.
 *
 * @generated from message lgtm.link.v1.Restart
 */
export declare type Restart = Message<"lgtm.link.v1.Restart"> & {
};

/**
 * Describes the message lgtm.link.v1.Restart.
 * Use `create(RestartSchema)` to create a new message.
 */
export declare const RestartSchema: GenMessage<Restart>;

/**
 * SetState gives the machine its new standing.
 *
 * @generated from message lgtm.link.v1.SetState
 */
export declare type SetState = Message<"lgtm.link.v1.SetState"> & {
  /**
   * The new standing.
   *
   * @generated from field: lgtm.link.v1.MachineState state = 1;
   */
  state?: MachineState | undefined;
};

/**
 * Describes the message lgtm.link.v1.SetState.
 * Use `create(SetStateSchema)` to create a new message.
 */
export declare const SetStateSchema: GenMessage<SetState>;

/**
 * MachineState is the standing the owner gave a machine.
 *
 * A machine applies a state only when its revision is higher than the revision it applied last.
 * A state with the same revision and the same content changes nothing. A state with the same
 * revision and other content is a fault of the server: the machine keeps the state it holds and
 * logs one sentence. The machine applies Welcome.state before any command of the same stream.
 *
 * @generated from message lgtm.link.v1.MachineState
 */
export declare type MachineState = Message<"lgtm.link.v1.MachineState"> & {
  /**
   * A machine treats APPROVAL_UNSPECIFIED and a value it does not know as APPROVAL_WAITING.
   *
   * @generated from field: lgtm.link.v1.Approval approval = 1;
   */
  approval: Approval;

  /**
   * The name the owner gave the machine. Empty while it waits for approval.
   *
   * @generated from field: string name = 2;
   */
  name: string;

  /**
   * 1 for the first standing of a machine id. It grows with each change, and it never wraps.
   *
   * @generated from field: uint64 revision = 3;
   */
  revision: bigint;

  /**
   * The limit of agents that the owner set, 1 to 8,192. Absent when the owner set none, and then the
   * machine's own limit applies. Stage 2, part 9.
   *
   * @generated from field: optional uint32 agent_limit = 4;
   */
  agentLimit?: number | undefined;

  /**
   * True when the machine runs agents. Stage 2, part 11.
   *
   * @generated from field: bool runs_agents = 5;
   */
  runsAgents: boolean;

  /**
   * True when the machine runs tests. Stage 2, part 11.
   *
   * @generated from field: bool runs_tests = 6;
   */
  runsTests: boolean;

  /**
   * Allows sharing registered websites. Launching commands also requires Agents.
   *
   * @generated from field: bool runs_previews = 120;
   */
  runsPreviews: boolean;

  /**
   * The number of test jobs at a time. 0 means the number of processors. Stage 2, part 11.
   *
   * @generated from field: uint32 test_slots = 7;
   */
  testSlots: number;
};

/**
 * Describes the message lgtm.link.v1.MachineState.
 * Use `create(MachineStateSchema)` to create a new message.
 */
export declare const MachineStateSchema: GenMessage<MachineState>;

/**
 * CommandOutcome is how one command ended.
 * Expired and unsupported are runner declines, and a wrong clock can cause a decline after the
 * command ran. The timed_out, removed and history_restored outcomes are recorded only on the
 * server. The server writes and reads them in its command ledger.
 *
 * @generated from enum lgtm.link.v1.CommandOutcome
 */
export enum CommandOutcome {
  /**
   * @generated from enum value: COMMAND_OUTCOME_UNSPECIFIED = 0;
   */
  UNSPECIFIED = 0,

  /**
   * The machine reached the completion that the command specifies.
   *
   * @generated from enum value: COMMAND_OUTCOME_DONE = 1;
   */
  DONE = 1,

  /**
   * The machine could not finish the command as specified.
   *
   * @generated from enum value: COMMAND_OUTCOME_FAILED = 2;
   */
  FAILED = 2,

  /**
   * The machine could not establish that a new attempt would start before expiry, and it
   * declines the attempt.
   *
   * @generated from enum value: COMMAND_OUTCOME_EXPIRED = 3;
   */
  EXPIRED = 3,

  /**
   * The machine declines an action it does not know.
   *
   * @generated from enum value: COMMAND_OUTCOME_UNSUPPORTED = 4;
   */
  UNSUPPORTED = 4,

  /**
   * The machine started the command and stopped before it recorded how the command ended, so the
   * effect is unknown. The machine does not run it again, and a new action needs a new command.
   *
   * @generated from enum value: COMMAND_OUTCOME_INTERRUPTED = 5;
   */
  INTERRUPTED = 5,
}

/**
 * Describes the enum lgtm.link.v1.CommandOutcome.
 */
export declare const CommandOutcomeSchema: GenEnum<CommandOutcome>;

/**
 * Approval is whether the owner let the machine work.
 *
 * @generated from enum lgtm.link.v1.Approval
 */
export enum Approval {
  /**
   * @generated from enum value: APPROVAL_UNSPECIFIED = 0;
   */
  UNSPECIFIED = 0,

  /**
   * The machine joined, and the owner has not approved it. It receives no work.
   *
   * @generated from enum value: APPROVAL_WAITING = 1;
   */
  WAITING = 1,

  /**
   * The owner approved the machine.
   *
   * @generated from enum value: APPROVAL_APPROVED = 2;
   */
  APPROVED = 2,

  /**
   * The owner removed the machine. The server may send this on the current stream before it
   * ends it, and nothing waits for its delivery. A machine treats it as APPROVAL_WAITING, answers
   * COMMAND_OUTCOME_DONE, keeps its stream and does not stop, because only the refusal after a
   * verified Challenge proves a removal. See
   * LinkService.Open.
   *
   * @generated from enum value: APPROVAL_REMOVED = 3;
   */
  REMOVED = 3,
}

/**
 * Describes the enum lgtm.link.v1.Approval.
 */
export declare const ApprovalSchema: GenEnum<Approval>;

