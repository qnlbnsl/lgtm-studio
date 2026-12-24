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

// Code generated by protoc-gen-go. DO NOT EDIT.
// versions:
// 	protoc-gen-go v1.36.12
// 	protoc        (unknown)
// source: lgtm/link/v1/commands.proto

package linkv1

import (
	protoreflect "google.golang.org/protobuf/reflect/protoreflect"
	protoimpl "google.golang.org/protobuf/runtime/protoimpl"
	timestamppb "google.golang.org/protobuf/types/known/timestamppb"
	reflect "reflect"
	sync "sync"
	unsafe "unsafe"
)

const (
	// Verify that this generated code is sufficiently up-to-date.
	_ = protoimpl.EnforceVersion(20 - protoimpl.MinVersion)
	// Verify that runtime/protoimpl is sufficiently up-to-date.
	_ = protoimpl.EnforceVersion(protoimpl.MaxVersion - 20)
)

// CommandOutcome is how one command ended.
// Expired and unsupported are runner declines, and a wrong clock can cause a decline after the
// command ran. The timed_out, removed and history_restored outcomes are recorded only on the
// server. The server writes and reads them in its command ledger.
type CommandOutcome int32

const (
	CommandOutcome_COMMAND_OUTCOME_UNSPECIFIED CommandOutcome = 0
	// The machine reached the completion that the command specifies.
	CommandOutcome_COMMAND_OUTCOME_DONE CommandOutcome = 1
	// The machine could not finish the command as specified.
	CommandOutcome_COMMAND_OUTCOME_FAILED CommandOutcome = 2
	// The machine could not establish that a new attempt would start before expiry, and it
	// declines the attempt.
	CommandOutcome_COMMAND_OUTCOME_EXPIRED CommandOutcome = 3
	// The machine declines an action it does not know.
	CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED CommandOutcome = 4
	// The machine started the command and stopped before it recorded how the command ended, so the
	// effect is unknown. The machine does not run it again, and a new action needs a new command.
	CommandOutcome_COMMAND_OUTCOME_INTERRUPTED CommandOutcome = 5
)

// Enum value maps for CommandOutcome.
var (
	CommandOutcome_name = map[int32]string{
		0: "COMMAND_OUTCOME_UNSPECIFIED",
		1: "COMMAND_OUTCOME_DONE",
		2: "COMMAND_OUTCOME_FAILED",
		3: "COMMAND_OUTCOME_EXPIRED",
		4: "COMMAND_OUTCOME_UNSUPPORTED",
		5: "COMMAND_OUTCOME_INTERRUPTED",
	}
	CommandOutcome_value = map[string]int32{
		"COMMAND_OUTCOME_UNSPECIFIED": 0,
		"COMMAND_OUTCOME_DONE":        1,
		"COMMAND_OUTCOME_FAILED":      2,
		"COMMAND_OUTCOME_EXPIRED":     3,
		"COMMAND_OUTCOME_UNSUPPORTED": 4,
		"COMMAND_OUTCOME_INTERRUPTED": 5,
	}
)

func (x CommandOutcome) Enum() *CommandOutcome {
	p := new(CommandOutcome)
	*p = x
	return p
}

func (x CommandOutcome) String() string {
	return protoimpl.X.EnumStringOf(x.Descriptor(), protoreflect.EnumNumber(x))
}

func (CommandOutcome) Descriptor() protoreflect.EnumDescriptor {
	return file_lgtm_link_v1_commands_proto_enumTypes[0].Descriptor()
}

func (CommandOutcome) Type() protoreflect.EnumType {
	return &file_lgtm_link_v1_commands_proto_enumTypes[0]
}

func (x CommandOutcome) Number() protoreflect.EnumNumber {
	return protoreflect.EnumNumber(x)
}

// Deprecated: Use CommandOutcome.Descriptor instead.
func (CommandOutcome) EnumDescriptor() ([]byte, []int) {
	return file_lgtm_link_v1_commands_proto_rawDescGZIP(), []int{0}
}

// Approval is whether the owner let the machine work.
type Approval int32

const (
	Approval_APPROVAL_UNSPECIFIED Approval = 0
	// The machine joined, and the owner has not approved it. It receives no work.
	Approval_APPROVAL_WAITING Approval = 1
	// The owner approved the machine.
	Approval_APPROVAL_APPROVED Approval = 2
	// The owner removed the machine. The server may send this on the current stream before it
	// ends it, and nothing waits for its delivery. A machine treats it as APPROVAL_WAITING, answers
	// COMMAND_OUTCOME_DONE, keeps its stream and does not stop, because only the refusal after a
	// verified Challenge proves a removal. See
	// LinkService.Open.
	Approval_APPROVAL_REMOVED Approval = 3
)

// Enum value maps for Approval.
var (
	Approval_name = map[int32]string{
		0: "APPROVAL_UNSPECIFIED",
		1: "APPROVAL_WAITING",
		2: "APPROVAL_APPROVED",
		3: "APPROVAL_REMOVED",
	}
	Approval_value = map[string]int32{
		"APPROVAL_UNSPECIFIED": 0,
		"APPROVAL_WAITING":     1,
		"APPROVAL_APPROVED":    2,
		"APPROVAL_REMOVED":     3,
	}
)

func (x Approval) Enum() *Approval {
	p := new(Approval)
	*p = x
	return p
}

func (x Approval) String() string {
	return protoimpl.X.EnumStringOf(x.Descriptor(), protoreflect.EnumNumber(x))
}

func (Approval) Descriptor() protoreflect.EnumDescriptor {
	return file_lgtm_link_v1_commands_proto_enumTypes[1].Descriptor()
}

func (Approval) Type() protoreflect.EnumType {
	return &file_lgtm_link_v1_commands_proto_enumTypes[1]
}

func (x Approval) Number() protoreflect.EnumNumber {
	return protoreflect.EnumNumber(x)
}

// Deprecated: Use Approval.Descriptor instead.
func (Approval) EnumDescriptor() ([]byte, []int) {
	return file_lgtm_link_v1_commands_proto_rawDescGZIP(), []int{1}
}

// Command is one thing the server asks a machine to do.
type Command struct {
	state protoimpl.MessageState `protogen:"open.v1"`
	// A version 7 UUID that the server makes. It names the command on every attempt.
	Id string `protobuf:"bytes,1,opt,name=id,proto3" json:"id,omitempty"`
	// 1 for the first send. It grows by one each time the server sends the same command again,
	// and it never wraps.
	Attempt uint32 `protobuf:"varint,2,opt,name=attempt,proto3" json:"attempt,omitempty"`
	// The time after which the command does not start. The same on every attempt.
	ExpiresAt *timestamppb.Timestamp `protobuf:"bytes,3,opt,name=expires_at,json=expiresAt,proto3" json:"expires_at,omitempty"`
	// What the machine does.
	//
	// Types that are valid to be assigned to Action:
	//
	//	*Command_ScanHarnesses
	//	*Command_SetState
	//	*Command_Restart
	//	*Command_LookAtFolder
	//	*Command_StartAgent
	//	*Command_Prompt
	//	*Command_CancelTurn
	//	*Command_StopAgent
	//	*Command_DescribeHarness
	//	*Command_MakeRepository
	//	*Command_Steer
	//	*Command_AnswerRequest
	//	*Command_SetLevel
	//	*Command_CloneRepository
	//	*Command_MergeBranch
	//	*Command_ReadBranchLog
	//	*Command_BeginSignIn
	//	*Command_CancelSignIn
	//	*Command_SignInInput
	//	*Command_SetChoices
	//	*Command_Compact
	//	*Command_RunAction
	//	*Command_CancelActionRun
	//	*Command_RunPreview
	//	*Command_StopPreview
	//	*Command_FileLabels
	//	*Command_ListTests
	//	*Command_RunTestPart
	//	*Command_StopTestJob
	//	*Command_PackTestSource
	//	*Command_DeleteSignInCredentials
	//	*Command_PushBranch
	//	*Command_PushCheckout
	//	*Command_CloseWhenIdle
	//	*Command_ScanFolder
	//	*Command_ListChildren
	//	*Command_MakeSigningKey
	Action        isCommand_Action `protobuf_oneof:"action"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *Command) Reset() {
	*x = Command{}
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[0]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *Command) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*Command) ProtoMessage() {}

func (x *Command) ProtoReflect() protoreflect.Message {
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[0]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use Command.ProtoReflect.Descriptor instead.
func (*Command) Descriptor() ([]byte, []int) {
	return file_lgtm_link_v1_commands_proto_rawDescGZIP(), []int{0}
}

func (x *Command) GetId() string {
	if x != nil {
		return x.Id
	}
	return ""
}

func (x *Command) GetAttempt() uint32 {
	if x != nil {
		return x.Attempt
	}
	return 0
}

func (x *Command) GetExpiresAt() *timestamppb.Timestamp {
	if x != nil {
		return x.ExpiresAt
	}
	return nil
}

func (x *Command) GetAction() isCommand_Action {
	if x != nil {
		return x.Action
	}
	return nil
}

func (x *Command) GetScanHarnesses() *ScanHarnesses {
	if x != nil {
		if x, ok := x.Action.(*Command_ScanHarnesses); ok {
			return x.ScanHarnesses
		}
	}
	return nil
}

func (x *Command) GetSetState() *SetState {
	if x != nil {
		if x, ok := x.Action.(*Command_SetState); ok {
			return x.SetState
		}
	}
	return nil
}

func (x *Command) GetRestart() *Restart {
	if x != nil {
		if x, ok := x.Action.(*Command_Restart); ok {
			return x.Restart
		}
	}
	return nil
}

func (x *Command) GetLookAtFolder() *LookAtFolder {
	if x != nil {
		if x, ok := x.Action.(*Command_LookAtFolder); ok {
			return x.LookAtFolder
		}
	}
	return nil
}

func (x *Command) GetStartAgent() *StartAgent {
	if x != nil {
		if x, ok := x.Action.(*Command_StartAgent); ok {
			return x.StartAgent
		}
	}
	return nil
}

func (x *Command) GetPrompt() *Prompt {
	if x != nil {
		if x, ok := x.Action.(*Command_Prompt); ok {
			return x.Prompt
		}
	}
	return nil
}

func (x *Command) GetCancelTurn() *CancelTurn {
	if x != nil {
		if x, ok := x.Action.(*Command_CancelTurn); ok {
			return x.CancelTurn
		}
	}
	return nil
}

func (x *Command) GetStopAgent() *StopAgent {
	if x != nil {
		if x, ok := x.Action.(*Command_StopAgent); ok {
			return x.StopAgent
		}
	}
	return nil
}

func (x *Command) GetDescribeHarness() *DescribeHarness {
	if x != nil {
		if x, ok := x.Action.(*Command_DescribeHarness); ok {
			return x.DescribeHarness
		}
	}
	return nil
}

func (x *Command) GetMakeRepository() *MakeRepository {
	if x != nil {
		if x, ok := x.Action.(*Command_MakeRepository); ok {
			return x.MakeRepository
		}
	}
	return nil
}

func (x *Command) GetSteer() *Steer {
	if x != nil {
		if x, ok := x.Action.(*Command_Steer); ok {
			return x.Steer
		}
	}
	return nil
}

func (x *Command) GetAnswerRequest() *AnswerRequest {
	if x != nil {
		if x, ok := x.Action.(*Command_AnswerRequest); ok {
			return x.AnswerRequest
		}
	}
	return nil
}

func (x *Command) GetSetLevel() *SetLevel {
	if x != nil {
		if x, ok := x.Action.(*Command_SetLevel); ok {
			return x.SetLevel
		}
	}
	return nil
}

func (x *Command) GetCloneRepository() *CloneRepository {
	if x != nil {
		if x, ok := x.Action.(*Command_CloneRepository); ok {
			return x.CloneRepository
		}
	}
	return nil
}

func (x *Command) GetMergeBranch() *MergeBranch {
	if x != nil {
		if x, ok := x.Action.(*Command_MergeBranch); ok {
			return x.MergeBranch
		}
	}
	return nil
}

func (x *Command) GetReadBranchLog() *ReadBranchLog {
	if x != nil {
		if x, ok := x.Action.(*Command_ReadBranchLog); ok {
			return x.ReadBranchLog
		}
	}
	return nil
}

func (x *Command) GetBeginSignIn() *BeginSignIn {
	if x != nil {
		if x, ok := x.Action.(*Command_BeginSignIn); ok {
			return x.BeginSignIn
		}
	}
	return nil
}

func (x *Command) GetCancelSignIn() *CancelSignIn {
	if x != nil {
		if x, ok := x.Action.(*Command_CancelSignIn); ok {
			return x.CancelSignIn
		}
	}
	return nil
}

func (x *Command) GetSignInInput() *SignInInput {
	if x != nil {
		if x, ok := x.Action.(*Command_SignInInput); ok {
			return x.SignInInput
		}
	}
	return nil
}

func (x *Command) GetSetChoices() *SetChoices {
	if x != nil {
		if x, ok := x.Action.(*Command_SetChoices); ok {
			return x.SetChoices
		}
	}
	return nil
}

func (x *Command) GetCompact() *Compact {
	if x != nil {
		if x, ok := x.Action.(*Command_Compact); ok {
			return x.Compact
		}
	}
	return nil
}

func (x *Command) GetRunAction() *RunAction {
	if x != nil {
		if x, ok := x.Action.(*Command_RunAction); ok {
			return x.RunAction
		}
	}
	return nil
}

func (x *Command) GetCancelActionRun() *CancelActionRun {
	if x != nil {
		if x, ok := x.Action.(*Command_CancelActionRun); ok {
			return x.CancelActionRun
		}
	}
	return nil
}

func (x *Command) GetRunPreview() *RunPreview {
	if x != nil {
		if x, ok := x.Action.(*Command_RunPreview); ok {
			return x.RunPreview
		}
	}
	return nil
}

func (x *Command) GetStopPreview() *StopPreviewCommand {
	if x != nil {
		if x, ok := x.Action.(*Command_StopPreview); ok {
			return x.StopPreview
		}
	}
	return nil
}

func (x *Command) GetFileLabels() *FileLabels {
	if x != nil {
		if x, ok := x.Action.(*Command_FileLabels); ok {
			return x.FileLabels
		}
	}
	return nil
}

func (x *Command) GetListTests() *ListTests {
	if x != nil {
		if x, ok := x.Action.(*Command_ListTests); ok {
			return x.ListTests
		}
	}
	return nil
}

func (x *Command) GetRunTestPart() *RunTestPart {
	if x != nil {
		if x, ok := x.Action.(*Command_RunTestPart); ok {
			return x.RunTestPart
		}
	}
	return nil
}

func (x *Command) GetStopTestJob() *StopTestJob {
	if x != nil {
		if x, ok := x.Action.(*Command_StopTestJob); ok {
			return x.StopTestJob
		}
	}
	return nil
}

func (x *Command) GetPackTestSource() *PackTestSource {
	if x != nil {
		if x, ok := x.Action.(*Command_PackTestSource); ok {
			return x.PackTestSource
		}
	}
	return nil
}

func (x *Command) GetDeleteSignInCredentials() *DeleteSignInCredentials {
	if x != nil {
		if x, ok := x.Action.(*Command_DeleteSignInCredentials); ok {
			return x.DeleteSignInCredentials
		}
	}
	return nil
}

func (x *Command) GetPushBranch() *PushBranch {
	if x != nil {
		if x, ok := x.Action.(*Command_PushBranch); ok {
			return x.PushBranch
		}
	}
	return nil
}

func (x *Command) GetPushCheckout() *PushCheckout {
	if x != nil {
		if x, ok := x.Action.(*Command_PushCheckout); ok {
			return x.PushCheckout
		}
	}
	return nil
}

func (x *Command) GetCloseWhenIdle() *CloseWhenIdle {
	if x != nil {
		if x, ok := x.Action.(*Command_CloseWhenIdle); ok {
			return x.CloseWhenIdle
		}
	}
	return nil
}

func (x *Command) GetScanFolder() *ScanFolder {
	if x != nil {
		if x, ok := x.Action.(*Command_ScanFolder); ok {
			return x.ScanFolder
		}
	}
	return nil
}

func (x *Command) GetListChildren() *ListChildren {
	if x != nil {
		if x, ok := x.Action.(*Command_ListChildren); ok {
			return x.ListChildren
		}
	}
	return nil
}

func (x *Command) GetMakeSigningKey() *MakeSigningKey {
	if x != nil {
		if x, ok := x.Action.(*Command_MakeSigningKey); ok {
			return x.MakeSigningKey
		}
	}
	return nil
}

type isCommand_Action interface {
	isCommand_Action()
}

type Command_ScanHarnesses struct {
	// Look for installed harnesses again.
	ScanHarnesses *ScanHarnesses `protobuf:"bytes,10,opt,name=scan_harnesses,json=scanHarnesses,proto3,oneof"`
}

type Command_SetState struct {
	// The owner approved, renamed or removed the machine.
	SetState *SetState `protobuf:"bytes,11,opt,name=set_state,json=setState,proto3,oneof"`
}

type Command_Restart struct {
	// End the runner program, so that the service of its user starts it again.
	Restart *Restart `protobuf:"bytes,12,opt,name=restart,proto3,oneof"`
}

type Command_LookAtFolder struct {
	// Read local facts about a folder.
	LookAtFolder *LookAtFolder `protobuf:"bytes,13,opt,name=look_at_folder,json=lookAtFolder,proto3,oneof"`
}

type Command_StartAgent struct {
	// Start a lead in the saved checkout and deliver its goal.
	StartAgent *StartAgent `protobuf:"bytes,16,opt,name=start_agent,json=startAgent,proto3,oneof"`
}

type Command_Prompt struct {
	// Deliver the next message to the lead.
	Prompt *Prompt `protobuf:"bytes,17,opt,name=prompt,proto3,oneof"`
}

type Command_CancelTurn struct {
	// Cancel the named turn.
	CancelTurn *CancelTurn `protobuf:"bytes,18,opt,name=cancel_turn,json=cancelTurn,proto3,oneof"`
}

type Command_StopAgent struct {
	// Refuse later execution of the start and confirm cleanup.
	StopAgent *StopAgent `protobuf:"bytes,19,opt,name=stop_agent,json=stopAgent,proto3,oneof"`
}

type Command_DescribeHarness struct {
	// Report the harness choices on the machine.
	DescribeHarness *DescribeHarness `protobuf:"bytes,20,opt,name=describe_harness,json=describeHarness,proto3,oneof"`
}

type Command_MakeRepository struct {
	// Make an empty repository under the configured root.
	MakeRepository *MakeRepository `protobuf:"bytes,21,opt,name=make_repository,json=makeRepository,proto3,oneof"`
}

type Command_Steer struct {
	// Put a message into the running turn of a working agent. Revision 4.
	Steer *Steer `protobuf:"bytes,24,opt,name=steer,proto3,oneof"`
}

type Command_AnswerRequest struct {
	// Answer a request that an agent waits on. Stage 1.
	AnswerRequest *AnswerRequest `protobuf:"bytes,40,opt,name=answer_request,json=answerRequest,proto3,oneof"`
}

type Command_SetLevel struct {
	// Set the mode of a living session to a new level. Stage 1.
	SetLevel *SetLevel `protobuf:"bytes,41,opt,name=set_level,json=setLevel,proto3,oneof"`
}

type Command_CloneRepository struct {
	// Clone a tracked repository into the repository folder. Stage 1.
	CloneRepository *CloneRepository `protobuf:"bytes,42,opt,name=clone_repository,json=cloneRepository,proto3,oneof"`
}

type Command_MergeBranch struct {
	// Merge a project's branch into its merge target. Stage 1.
	MergeBranch *MergeBranch `protobuf:"bytes,43,opt,name=merge_branch,json=mergeBranch,proto3,oneof"`
}

type Command_ReadBranchLog struct {
	// Read the latest commits of a branch. Stage 1.
	ReadBranchLog *ReadBranchLog `protobuf:"bytes,44,opt,name=read_branch_log,json=readBranchLog,proto3,oneof"`
}

type Command_BeginSignIn struct {
	// Start a sign-in attempt of a harness. Stage 2, part 6.
	BeginSignIn *BeginSignIn `protobuf:"bytes,45,opt,name=begin_sign_in,json=beginSignIn,proto3,oneof"`
}

type Command_CancelSignIn struct {
	// End a waiting sign-in attempt. Stage 2, part 6.
	CancelSignIn *CancelSignIn `protobuf:"bytes,46,opt,name=cancel_sign_in,json=cancelSignIn,proto3,oneof"`
}

type Command_SignInInput struct {
	// Send the owner's keys to the sign-in program of an attempt. Stage 2, part 6.
	SignInInput *SignInInput `protobuf:"bytes,47,opt,name=sign_in_input,json=signInInput,proto3,oneof"`
}

type Command_SetChoices struct {
	// Change the model and the effort of a living session. Stage 2, part 8.
	SetChoices *SetChoices `protobuf:"bytes,48,opt,name=set_choices,json=setChoices,proto3,oneof"`
}

type Command_Compact struct {
	// Compact the conversation of an idle agent. Stage 2, part 8.
	Compact *Compact `protobuf:"bytes,49,opt,name=compact,proto3,oneof"`
}

type Command_RunAction struct {
	// Start one action file of a checkout. Stage 2, part 9.
	RunAction *RunAction `protobuf:"bytes,50,opt,name=run_action,json=runAction,proto3,oneof"`
}

type Command_CancelActionRun struct {
	// Stop an action run. Stage 2, part 9.
	CancelActionRun *CancelActionRun `protobuf:"bytes,51,opt,name=cancel_action_run,json=cancelActionRun,proto3,oneof"`
}

type Command_RunPreview struct {
	// Start a preview. Stage 2, part 9.
	RunPreview *RunPreview `protobuf:"bytes,52,opt,name=run_preview,json=runPreview,proto3,oneof"`
}

type Command_StopPreview struct {
	// Stop a preview. Stage 2, part 9.
	StopPreview *StopPreviewCommand `protobuf:"bytes,53,opt,name=stop_preview,json=stopPreview,proto3,oneof"`
}

type Command_FileLabels struct {
	// Send every label of a repository's files. Stage 2, part 9.
	FileLabels *FileLabels `protobuf:"bytes,54,opt,name=file_labels,json=fileLabels,proto3,oneof"`
}

type Command_ListTests struct {
	// List the items of a test suite. Stage 2, part 11.
	ListTests *ListTests `protobuf:"bytes,55,opt,name=list_tests,json=listTests,proto3,oneof"`
}

type Command_RunTestPart struct {
	// Run one part of a test suite. Stage 2, part 11.
	RunTestPart *RunTestPart `protobuf:"bytes,56,opt,name=run_test_part,json=runTestPart,proto3,oneof"`
}

type Command_StopTestJob struct {
	// Stop a test job. Stage 2, part 11.
	StopTestJob *StopTestJob `protobuf:"bytes,57,opt,name=stop_test_job,json=stopTestJob,proto3,oneof"`
}

type Command_PackTestSource struct {
	// Pack the source of a checkout for a test run. Stage 2, part 11.
	PackTestSource *PackTestSource `protobuf:"bytes,58,opt,name=pack_test_source,json=packTestSource,proto3,oneof"`
}

type Command_DeleteSignInCredentials struct {
	// Delete cached credentials of a cloud sign-in. Stage 2, part 6.
	DeleteSignInCredentials *DeleteSignInCredentials `protobuf:"bytes,59,opt,name=delete_sign_in_credentials,json=deleteSignInCredentials,proto3,oneof"`
}

type Command_PushBranch struct {
	// Push a local branch to the repository's remote. Stage 2, part 9.
	PushBranch *PushBranch `protobuf:"bytes,60,opt,name=push_branch,json=pushBranch,proto3,oneof"`
}

type Command_PushCheckout struct {
	// Publish a worktree to its configured upstream with an accepted source head.
	PushCheckout *PushCheckout `protobuf:"bytes,61,opt,name=push_checkout,json=pushCheckout,proto3,oneof"`
}

type Command_CloseWhenIdle struct {
	// Close an interactive program at its next idle moment. The interactive parity design.
	CloseWhenIdle *CloseWhenIdle `protobuf:"bytes,62,opt,name=close_when_idle,json=closeWhenIdle,proto3,oneof"`
}

type Command_ScanFolder struct {
	// Look for Git repositories in a folder that the person named. The guided first run.
	ScanFolder *ScanFolder `protobuf:"bytes,63,opt,name=scan_folder,json=scanFolder,proto3,oneof"`
}

type Command_ListChildren struct {
	// List the child folders of a folder. The guided first run.
	ListChildren *ListChildren `protobuf:"bytes,64,opt,name=list_children,json=listChildren,proto3,oneof"`
}

type Command_MakeSigningKey struct {
	// Make or read the machine's SSH signing key. The guided first run.
	MakeSigningKey *MakeSigningKey `protobuf:"bytes,65,opt,name=make_signing_key,json=makeSigningKey,proto3,oneof"`
}

func (*Command_ScanHarnesses) isCommand_Action() {}

func (*Command_SetState) isCommand_Action() {}

func (*Command_Restart) isCommand_Action() {}

func (*Command_LookAtFolder) isCommand_Action() {}

func (*Command_StartAgent) isCommand_Action() {}

func (*Command_Prompt) isCommand_Action() {}

func (*Command_CancelTurn) isCommand_Action() {}

func (*Command_StopAgent) isCommand_Action() {}

func (*Command_DescribeHarness) isCommand_Action() {}

func (*Command_MakeRepository) isCommand_Action() {}

func (*Command_Steer) isCommand_Action() {}

func (*Command_AnswerRequest) isCommand_Action() {}

func (*Command_SetLevel) isCommand_Action() {}

func (*Command_CloneRepository) isCommand_Action() {}

func (*Command_MergeBranch) isCommand_Action() {}

func (*Command_ReadBranchLog) isCommand_Action() {}

func (*Command_BeginSignIn) isCommand_Action() {}

func (*Command_CancelSignIn) isCommand_Action() {}

func (*Command_SignInInput) isCommand_Action() {}

func (*Command_SetChoices) isCommand_Action() {}

func (*Command_Compact) isCommand_Action() {}

func (*Command_RunAction) isCommand_Action() {}

func (*Command_CancelActionRun) isCommand_Action() {}

func (*Command_RunPreview) isCommand_Action() {}

func (*Command_StopPreview) isCommand_Action() {}

func (*Command_FileLabels) isCommand_Action() {}

func (*Command_ListTests) isCommand_Action() {}

func (*Command_RunTestPart) isCommand_Action() {}

func (*Command_StopTestJob) isCommand_Action() {}

func (*Command_PackTestSource) isCommand_Action() {}

func (*Command_DeleteSignInCredentials) isCommand_Action() {}

func (*Command_PushBranch) isCommand_Action() {}

func (*Command_PushCheckout) isCommand_Action() {}

func (*Command_CloseWhenIdle) isCommand_Action() {}

func (*Command_ScanFolder) isCommand_Action() {}

func (*Command_ListChildren) isCommand_Action() {}

func (*Command_MakeSigningKey) isCommand_Action() {}

// CommandResult answers one attempt of a command.
//
//   - The machine sends a result under the newest attempt it received for that command. A command
//     that is still running when a newer attempt arrives sends its result under the newer attempt.
//   - A machine that receives a command it holds a final receipt for sends the recorded result
//     under the new attempt, also after expires_at, and does not run the command again.
//   - The server accepts a result only from the current stream of the command's machine, and only
//     for the attempt it sent last. It ignores a copy of a result it already stored, a result for
//     an older attempt and a result for a later attempt.
//   - The server stores COMMAND_OUTCOME_UNSPECIFIED, and an outcome it does not know, as
//     COMMAND_OUTCOME_FAILED.
//   - The first result captures the durable event high-water from 0 through 2^63 - 1, including
//     an adopted mark. An empty retained queue can have a nonzero high-water.
//     SetState, scans, restarts and declines all retain the first watermark.
//     A replay sends the same watermark on the current attempt.
//   - An interrupted result uses the last durable number of the process that started the command,
//     even across multiple restarts. The runner saves that boundary before another process appends.
//   - Positively identified revision 1 receipts use zero. A revision 2 receipt with empty history
//     and high-water zero may use zero. Missing or damaged revision 2 metadata is a local fault.
type CommandResult struct {
	state protoimpl.MessageState `protogen:"open.v1"`
	// The id of the command this result answers.
	CommandId string `protobuf:"bytes,1,opt,name=command_id,json=commandId,proto3" json:"command_id,omitempty"`
	// The attempt this result answers.
	Attempt uint32 `protobuf:"varint,2,opt,name=attempt,proto3" json:"attempt,omitempty"`
	// How the command ended. The server writes the text that the website shows from it.
	Outcome CommandOutcome `protobuf:"varint,3,opt,name=outcome,proto3,enum=lgtm.link.v1.CommandOutcome" json:"outcome,omitempty"`
	// The durable event high-water when the runner first recorded this result, including an
	// adopted mark. A repeated result keeps the recorded watermark.
	LastEventNumber uint64 `protobuf:"varint,5,opt,name=last_event_number,json=lastEventNumber,proto3" json:"last_event_number,omitempty"`
	// The details of a finished PushBranch. A repeated result keeps these details.
	PushBranch    *PushBranchResult `protobuf:"bytes,6,opt,name=push_branch,json=pushBranch,proto3" json:"push_branch,omitempty"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *CommandResult) Reset() {
	*x = CommandResult{}
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[1]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *CommandResult) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*CommandResult) ProtoMessage() {}

func (x *CommandResult) ProtoReflect() protoreflect.Message {
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[1]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use CommandResult.ProtoReflect.Descriptor instead.
func (*CommandResult) Descriptor() ([]byte, []int) {
	return file_lgtm_link_v1_commands_proto_rawDescGZIP(), []int{1}
}

func (x *CommandResult) GetCommandId() string {
	if x != nil {
		return x.CommandId
	}
	return ""
}

func (x *CommandResult) GetAttempt() uint32 {
	if x != nil {
		return x.Attempt
	}
	return 0
}

func (x *CommandResult) GetOutcome() CommandOutcome {
	if x != nil {
		return x.Outcome
	}
	return CommandOutcome_COMMAND_OUTCOME_UNSPECIFIED
}

func (x *CommandResult) GetLastEventNumber() uint64 {
	if x != nil {
		return x.LastEventNumber
	}
	return 0
}

func (x *CommandResult) GetPushBranch() *PushBranchResult {
	if x != nil {
		return x.PushBranch
	}
	return nil
}

// ScanHarnesses asks the machine to look for installed harnesses again. The machine answers
// COMMAND_OUTCOME_DONE only after its HarnessesFound event is on disk, and
// COMMAND_OUTCOME_FAILED when its buffer refused the event.
type ScanHarnesses struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *ScanHarnesses) Reset() {
	*x = ScanHarnesses{}
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[2]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *ScanHarnesses) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*ScanHarnesses) ProtoMessage() {}

func (x *ScanHarnesses) ProtoReflect() protoreflect.Message {
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[2]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use ScanHarnesses.ProtoReflect.Descriptor instead.
func (*ScanHarnesses) Descriptor() ([]byte, []int) {
	return file_lgtm_link_v1_commands_proto_rawDescGZIP(), []int{2}
}

// Restart asks the machine to end its runner program, so that the service of its user starts it
// again. COMMAND_OUTCOME_DONE means that the machine accepted the restart and recorded that before
// it answered. The machine's next stream then comes from the new program.
type Restart struct {
	state         protoimpl.MessageState `protogen:"open.v1"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *Restart) Reset() {
	*x = Restart{}
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[3]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *Restart) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*Restart) ProtoMessage() {}

func (x *Restart) ProtoReflect() protoreflect.Message {
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[3]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use Restart.ProtoReflect.Descriptor instead.
func (*Restart) Descriptor() ([]byte, []int) {
	return file_lgtm_link_v1_commands_proto_rawDescGZIP(), []int{3}
}

// SetState gives the machine its new standing.
type SetState struct {
	state protoimpl.MessageState `protogen:"open.v1"`
	// The new standing.
	State         *MachineState `protobuf:"bytes,1,opt,name=state,proto3" json:"state,omitempty"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *SetState) Reset() {
	*x = SetState{}
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[4]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *SetState) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*SetState) ProtoMessage() {}

func (x *SetState) ProtoReflect() protoreflect.Message {
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[4]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use SetState.ProtoReflect.Descriptor instead.
func (*SetState) Descriptor() ([]byte, []int) {
	return file_lgtm_link_v1_commands_proto_rawDescGZIP(), []int{4}
}

func (x *SetState) GetState() *MachineState {
	if x != nil {
		return x.State
	}
	return nil
}

// MachineState is the standing the owner gave a machine.
//
// A machine applies a state only when its revision is higher than the revision it applied last.
// A state with the same revision and the same content changes nothing. A state with the same
// revision and other content is a fault of the server: the machine keeps the state it holds and
// logs one sentence. The machine applies Welcome.state before any command of the same stream.
type MachineState struct {
	state protoimpl.MessageState `protogen:"open.v1"`
	// A machine treats APPROVAL_UNSPECIFIED and a value it does not know as APPROVAL_WAITING.
	Approval Approval `protobuf:"varint,1,opt,name=approval,proto3,enum=lgtm.link.v1.Approval" json:"approval,omitempty"`
	// The name the owner gave the machine. Empty while it waits for approval.
	Name string `protobuf:"bytes,2,opt,name=name,proto3" json:"name,omitempty"`
	// 1 for the first standing of a machine id. It grows with each change, and it never wraps.
	Revision uint64 `protobuf:"varint,3,opt,name=revision,proto3" json:"revision,omitempty"`
	// The limit of agents that the owner set, 1 to 8,192. Absent when the owner set none, and then the
	// machine's own limit applies. Stage 2, part 9.
	AgentLimit *uint32 `protobuf:"varint,4,opt,name=agent_limit,json=agentLimit,proto3,oneof" json:"agent_limit,omitempty"`
	// True when the machine runs agents. Stage 2, part 11.
	RunsAgents bool `protobuf:"varint,5,opt,name=runs_agents,json=runsAgents,proto3" json:"runs_agents,omitempty"`
	// True when the machine runs tests. Stage 2, part 11.
	RunsTests bool `protobuf:"varint,6,opt,name=runs_tests,json=runsTests,proto3" json:"runs_tests,omitempty"`
	// Allows sharing registered websites. Launching commands also requires Agents.
	RunsPreviews bool `protobuf:"varint,120,opt,name=runs_previews,json=runsPreviews,proto3" json:"runs_previews,omitempty"`
	// The number of test jobs at a time. 0 means the number of processors. Stage 2, part 11.
	TestSlots     uint32 `protobuf:"varint,7,opt,name=test_slots,json=testSlots,proto3" json:"test_slots,omitempty"`
	unknownFields protoimpl.UnknownFields
	sizeCache     protoimpl.SizeCache
}

func (x *MachineState) Reset() {
	*x = MachineState{}
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[5]
	ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
	ms.StoreMessageInfo(mi)
}

func (x *MachineState) String() string {
	return protoimpl.X.MessageStringOf(x)
}

func (*MachineState) ProtoMessage() {}

func (x *MachineState) ProtoReflect() protoreflect.Message {
	mi := &file_lgtm_link_v1_commands_proto_msgTypes[5]
	if x != nil {
		ms := protoimpl.X.MessageStateOf(protoimpl.Pointer(x))
		if ms.LoadMessageInfo() == nil {
			ms.StoreMessageInfo(mi)
		}
		return ms
	}
	return mi.MessageOf(x)
}

// Deprecated: Use MachineState.ProtoReflect.Descriptor instead.
func (*MachineState) Descriptor() ([]byte, []int) {
	return file_lgtm_link_v1_commands_proto_rawDescGZIP(), []int{5}
}

func (x *MachineState) GetApproval() Approval {
	if x != nil {
		return x.Approval
	}
	return Approval_APPROVAL_UNSPECIFIED
}

func (x *MachineState) GetName() string {
	if x != nil {
		return x.Name
	}
	return ""
}

func (x *MachineState) GetRevision() uint64 {
	if x != nil {
		return x.Revision
	}
	return 0
}

func (x *MachineState) GetAgentLimit() uint32 {
	if x != nil && x.AgentLimit != nil {
		return *x.AgentLimit
	}
	return 0
}

func (x *MachineState) GetRunsAgents() bool {
	if x != nil {
		return x.RunsAgents
	}
	return false
}

func (x *MachineState) GetRunsTests() bool {
	if x != nil {
		return x.RunsTests
	}
	return false
}

func (x *MachineState) GetRunsPreviews() bool {
	if x != nil {
		return x.RunsPreviews
	}
	return false
}

func (x *MachineState) GetTestSlots() uint32 {
	if x != nil {
		return x.TestSlots
	}
	return 0
}

var File_lgtm_link_v1_commands_proto protoreflect.FileDescriptor

const file_lgtm_link_v1_commands_proto_rawDesc = "" +
	"\n" +
	"\x1blgtm/link/v1/commands.proto\x12\flgtm.link.v1\x1a\x1fgoogle/protobuf/timestamp.proto\x1a\x1algtm/link/v1/actions.proto\x1a\x19lgtm/link/v1/agents.proto\x1a\x1algtm/link/v1/folders.proto\x1a\x19lgtm/link/v1/labels.proto\x1a\x1blgtm/link/v1/previews.proto\x1a\x1blgtm/link/v1/requests.proto\x1a\x1algtm/link/v1/signins.proto\x1a\x18lgtm/link/v1/tests.proto\"\xdd\x13\n" +
	"\aCommand\x12\x0e\n" +
	"\x02id\x18\x01 \x01(\tR\x02id\x12\x18\n" +
	"\aattempt\x18\x02 \x01(\rR\aattempt\x129\n" +
	"\n" +
	"expires_at\x18\x03 \x01(\v2\x1a.google.protobuf.TimestampR\texpiresAt\x12D\n" +
	"\x0escan_harnesses\x18\n" +
	" \x01(\v2\x1b.lgtm.link.v1.ScanHarnessesH\x00R\rscanHarnesses\x125\n" +
	"\tset_state\x18\v \x01(\v2\x16.lgtm.link.v1.SetStateH\x00R\bsetState\x121\n" +
	"\arestart\x18\f \x01(\v2\x15.lgtm.link.v1.RestartH\x00R\arestart\x12B\n" +
	"\x0elook_at_folder\x18\r \x01(\v2\x1a.lgtm.link.v1.LookAtFolderH\x00R\flookAtFolder\x12;\n" +
	"\vstart_agent\x18\x10 \x01(\v2\x18.lgtm.link.v1.StartAgentH\x00R\n" +
	"startAgent\x12.\n" +
	"\x06prompt\x18\x11 \x01(\v2\x14.lgtm.link.v1.PromptH\x00R\x06prompt\x12;\n" +
	"\vcancel_turn\x18\x12 \x01(\v2\x18.lgtm.link.v1.CancelTurnH\x00R\n" +
	"cancelTurn\x128\n" +
	"\n" +
	"stop_agent\x18\x13 \x01(\v2\x17.lgtm.link.v1.StopAgentH\x00R\tstopAgent\x12J\n" +
	"\x10describe_harness\x18\x14 \x01(\v2\x1d.lgtm.link.v1.DescribeHarnessH\x00R\x0fdescribeHarness\x12G\n" +
	"\x0fmake_repository\x18\x15 \x01(\v2\x1c.lgtm.link.v1.MakeRepositoryH\x00R\x0emakeRepository\x12+\n" +
	"\x05steer\x18\x18 \x01(\v2\x13.lgtm.link.v1.SteerH\x00R\x05steer\x12D\n" +
	"\x0eanswer_request\x18( \x01(\v2\x1b.lgtm.link.v1.AnswerRequestH\x00R\ranswerRequest\x125\n" +
	"\tset_level\x18) \x01(\v2\x16.lgtm.link.v1.SetLevelH\x00R\bsetLevel\x12J\n" +
	"\x10clone_repository\x18* \x01(\v2\x1d.lgtm.link.v1.CloneRepositoryH\x00R\x0fcloneRepository\x12>\n" +
	"\fmerge_branch\x18+ \x01(\v2\x19.lgtm.link.v1.MergeBranchH\x00R\vmergeBranch\x12E\n" +
	"\x0fread_branch_log\x18, \x01(\v2\x1b.lgtm.link.v1.ReadBranchLogH\x00R\rreadBranchLog\x12?\n" +
	"\rbegin_sign_in\x18- \x01(\v2\x19.lgtm.link.v1.BeginSignInH\x00R\vbeginSignIn\x12B\n" +
	"\x0ecancel_sign_in\x18. \x01(\v2\x1a.lgtm.link.v1.CancelSignInH\x00R\fcancelSignIn\x12?\n" +
	"\rsign_in_input\x18/ \x01(\v2\x19.lgtm.link.v1.SignInInputH\x00R\vsignInInput\x12;\n" +
	"\vset_choices\x180 \x01(\v2\x18.lgtm.link.v1.SetChoicesH\x00R\n" +
	"setChoices\x121\n" +
	"\acompact\x181 \x01(\v2\x15.lgtm.link.v1.CompactH\x00R\acompact\x128\n" +
	"\n" +
	"run_action\x182 \x01(\v2\x17.lgtm.link.v1.RunActionH\x00R\trunAction\x12K\n" +
	"\x11cancel_action_run\x183 \x01(\v2\x1d.lgtm.link.v1.CancelActionRunH\x00R\x0fcancelActionRun\x12;\n" +
	"\vrun_preview\x184 \x01(\v2\x18.lgtm.link.v1.RunPreviewH\x00R\n" +
	"runPreview\x12E\n" +
	"\fstop_preview\x185 \x01(\v2 .lgtm.link.v1.StopPreviewCommandH\x00R\vstopPreview\x12;\n" +
	"\vfile_labels\x186 \x01(\v2\x18.lgtm.link.v1.FileLabelsH\x00R\n" +
	"fileLabels\x128\n" +
	"\n" +
	"list_tests\x187 \x01(\v2\x17.lgtm.link.v1.ListTestsH\x00R\tlistTests\x12?\n" +
	"\rrun_test_part\x188 \x01(\v2\x19.lgtm.link.v1.RunTestPartH\x00R\vrunTestPart\x12?\n" +
	"\rstop_test_job\x189 \x01(\v2\x19.lgtm.link.v1.StopTestJobH\x00R\vstopTestJob\x12H\n" +
	"\x10pack_test_source\x18: \x01(\v2\x1c.lgtm.link.v1.PackTestSourceH\x00R\x0epackTestSource\x12d\n" +
	"\x1adelete_sign_in_credentials\x18; \x01(\v2%.lgtm.link.v1.DeleteSignInCredentialsH\x00R\x17deleteSignInCredentials\x12;\n" +
	"\vpush_branch\x18< \x01(\v2\x18.lgtm.link.v1.PushBranchH\x00R\n" +
	"pushBranch\x12A\n" +
	"\rpush_checkout\x18= \x01(\v2\x1a.lgtm.link.v1.PushCheckoutH\x00R\fpushCheckout\x12E\n" +
	"\x0fclose_when_idle\x18> \x01(\v2\x1b.lgtm.link.v1.CloseWhenIdleH\x00R\rcloseWhenIdle\x12;\n" +
	"\vscan_folder\x18? \x01(\v2\x18.lgtm.link.v1.ScanFolderH\x00R\n" +
	"scanFolder\x12A\n" +
	"\rlist_children\x18@ \x01(\v2\x1a.lgtm.link.v1.ListChildrenH\x00R\flistChildren\x12H\n" +
	"\x10make_signing_key\x18A \x01(\v2\x1c.lgtm.link.v1.MakeSigningKeyH\x00R\x0emakeSigningKeyB\b\n" +
	"\x06action\"\xfc\x01\n" +
	"\rCommandResult\x12\x1d\n" +
	"\n" +
	"command_id\x18\x01 \x01(\tR\tcommandId\x12\x18\n" +
	"\aattempt\x18\x02 \x01(\rR\aattempt\x126\n" +
	"\aoutcome\x18\x03 \x01(\x0e2\x1c.lgtm.link.v1.CommandOutcomeR\aoutcome\x12*\n" +
	"\x11last_event_number\x18\x05 \x01(\x04R\x0flastEventNumber\x12?\n" +
	"\vpush_branch\x18\x06 \x01(\v2\x1e.lgtm.link.v1.PushBranchResultR\n" +
	"pushBranchJ\x04\b\x04\x10\x05R\amessage\"\x0f\n" +
	"\rScanHarnesses\"\t\n" +
	"\aRestart\"<\n" +
	"\bSetState\x120\n" +
	"\x05state\x18\x01 \x01(\v2\x1a.lgtm.link.v1.MachineStateR\x05state\"\xac\x02\n" +
	"\fMachineState\x122\n" +
	"\bapproval\x18\x01 \x01(\x0e2\x16.lgtm.link.v1.ApprovalR\bapproval\x12\x12\n" +
	"\x04name\x18\x02 \x01(\tR\x04name\x12\x1a\n" +
	"\brevision\x18\x03 \x01(\x04R\brevision\x12$\n" +
	"\vagent_limit\x18\x04 \x01(\rH\x00R\n" +
	"agentLimit\x88\x01\x01\x12\x1f\n" +
	"\vruns_agents\x18\x05 \x01(\bR\n" +
	"runsAgents\x12\x1d\n" +
	"\n" +
	"runs_tests\x18\x06 \x01(\bR\trunsTests\x12#\n" +
	"\rruns_previews\x18x \x01(\bR\frunsPreviews\x12\x1d\n" +
	"\n" +
	"test_slots\x18\a \x01(\rR\ttestSlotsB\x0e\n" +
	"\f_agent_limit*\xc6\x01\n" +
	"\x0eCommandOutcome\x12\x1f\n" +
	"\x1bCOMMAND_OUTCOME_UNSPECIFIED\x10\x00\x12\x18\n" +
	"\x14COMMAND_OUTCOME_DONE\x10\x01\x12\x1a\n" +
	"\x16COMMAND_OUTCOME_FAILED\x10\x02\x12\x1b\n" +
	"\x17COMMAND_OUTCOME_EXPIRED\x10\x03\x12\x1f\n" +
	"\x1bCOMMAND_OUTCOME_UNSUPPORTED\x10\x04\x12\x1f\n" +
	"\x1bCOMMAND_OUTCOME_INTERRUPTED\x10\x05*g\n" +
	"\bApproval\x12\x18\n" +
	"\x14APPROVAL_UNSPECIFIED\x10\x00\x12\x14\n" +
	"\x10APPROVAL_WAITING\x10\x01\x12\x15\n" +
	"\x11APPROVAL_APPROVED\x10\x02\x12\x14\n" +
	"\x10APPROVAL_REMOVED\x10\x03BIZGgithub.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1;linkv1b\x06proto3"

var (
	file_lgtm_link_v1_commands_proto_rawDescOnce sync.Once
	file_lgtm_link_v1_commands_proto_rawDescData []byte
)

func file_lgtm_link_v1_commands_proto_rawDescGZIP() []byte {
	file_lgtm_link_v1_commands_proto_rawDescOnce.Do(func() {
		file_lgtm_link_v1_commands_proto_rawDescData = protoimpl.X.CompressGZIP(unsafe.Slice(unsafe.StringData(file_lgtm_link_v1_commands_proto_rawDesc), len(file_lgtm_link_v1_commands_proto_rawDesc)))
	})
	return file_lgtm_link_v1_commands_proto_rawDescData
}

var file_lgtm_link_v1_commands_proto_enumTypes = make([]protoimpl.EnumInfo, 2)
var file_lgtm_link_v1_commands_proto_msgTypes = make([]protoimpl.MessageInfo, 6)
var file_lgtm_link_v1_commands_proto_goTypes = []any{
	(CommandOutcome)(0),             // 0: lgtm.link.v1.CommandOutcome
	(Approval)(0),                   // 1: lgtm.link.v1.Approval
	(*Command)(nil),                 // 2: lgtm.link.v1.Command
	(*CommandResult)(nil),           // 3: lgtm.link.v1.CommandResult
	(*ScanHarnesses)(nil),           // 4: lgtm.link.v1.ScanHarnesses
	(*Restart)(nil),                 // 5: lgtm.link.v1.Restart
	(*SetState)(nil),                // 6: lgtm.link.v1.SetState
	(*MachineState)(nil),            // 7: lgtm.link.v1.MachineState
	(*timestamppb.Timestamp)(nil),   // 8: google.protobuf.Timestamp
	(*LookAtFolder)(nil),            // 9: lgtm.link.v1.LookAtFolder
	(*StartAgent)(nil),              // 10: lgtm.link.v1.StartAgent
	(*Prompt)(nil),                  // 11: lgtm.link.v1.Prompt
	(*CancelTurn)(nil),              // 12: lgtm.link.v1.CancelTurn
	(*StopAgent)(nil),               // 13: lgtm.link.v1.StopAgent
	(*DescribeHarness)(nil),         // 14: lgtm.link.v1.DescribeHarness
	(*MakeRepository)(nil),          // 15: lgtm.link.v1.MakeRepository
	(*Steer)(nil),                   // 16: lgtm.link.v1.Steer
	(*AnswerRequest)(nil),           // 17: lgtm.link.v1.AnswerRequest
	(*SetLevel)(nil),                // 18: lgtm.link.v1.SetLevel
	(*CloneRepository)(nil),         // 19: lgtm.link.v1.CloneRepository
	(*MergeBranch)(nil),             // 20: lgtm.link.v1.MergeBranch
	(*ReadBranchLog)(nil),           // 21: lgtm.link.v1.ReadBranchLog
	(*BeginSignIn)(nil),             // 22: lgtm.link.v1.BeginSignIn
	(*CancelSignIn)(nil),            // 23: lgtm.link.v1.CancelSignIn
	(*SignInInput)(nil),             // 24: lgtm.link.v1.SignInInput
	(*SetChoices)(nil),              // 25: lgtm.link.v1.SetChoices
	(*Compact)(nil),                 // 26: lgtm.link.v1.Compact
	(*RunAction)(nil),               // 27: lgtm.link.v1.RunAction
	(*CancelActionRun)(nil),         // 28: lgtm.link.v1.CancelActionRun
	(*RunPreview)(nil),              // 29: lgtm.link.v1.RunPreview
	(*StopPreviewCommand)(nil),      // 30: lgtm.link.v1.StopPreviewCommand
	(*FileLabels)(nil),              // 31: lgtm.link.v1.FileLabels
	(*ListTests)(nil),               // 32: lgtm.link.v1.ListTests
	(*RunTestPart)(nil),             // 33: lgtm.link.v1.RunTestPart
	(*StopTestJob)(nil),             // 34: lgtm.link.v1.StopTestJob
	(*PackTestSource)(nil),          // 35: lgtm.link.v1.PackTestSource
	(*DeleteSignInCredentials)(nil), // 36: lgtm.link.v1.DeleteSignInCredentials
	(*PushBranch)(nil),              // 37: lgtm.link.v1.PushBranch
	(*PushCheckout)(nil),            // 38: lgtm.link.v1.PushCheckout
	(*CloseWhenIdle)(nil),           // 39: lgtm.link.v1.CloseWhenIdle
	(*ScanFolder)(nil),              // 40: lgtm.link.v1.ScanFolder
	(*ListChildren)(nil),            // 41: lgtm.link.v1.ListChildren
	(*MakeSigningKey)(nil),          // 42: lgtm.link.v1.MakeSigningKey
	(*PushBranchResult)(nil),        // 43: lgtm.link.v1.PushBranchResult
}
var file_lgtm_link_v1_commands_proto_depIdxs = []int32{
	8,  // 0: lgtm.link.v1.Command.expires_at:type_name -> google.protobuf.Timestamp
	4,  // 1: lgtm.link.v1.Command.scan_harnesses:type_name -> lgtm.link.v1.ScanHarnesses
	6,  // 2: lgtm.link.v1.Command.set_state:type_name -> lgtm.link.v1.SetState
	5,  // 3: lgtm.link.v1.Command.restart:type_name -> lgtm.link.v1.Restart
	9,  // 4: lgtm.link.v1.Command.look_at_folder:type_name -> lgtm.link.v1.LookAtFolder
	10, // 5: lgtm.link.v1.Command.start_agent:type_name -> lgtm.link.v1.StartAgent
	11, // 6: lgtm.link.v1.Command.prompt:type_name -> lgtm.link.v1.Prompt
	12, // 7: lgtm.link.v1.Command.cancel_turn:type_name -> lgtm.link.v1.CancelTurn
	13, // 8: lgtm.link.v1.Command.stop_agent:type_name -> lgtm.link.v1.StopAgent
	14, // 9: lgtm.link.v1.Command.describe_harness:type_name -> lgtm.link.v1.DescribeHarness
	15, // 10: lgtm.link.v1.Command.make_repository:type_name -> lgtm.link.v1.MakeRepository
	16, // 11: lgtm.link.v1.Command.steer:type_name -> lgtm.link.v1.Steer
	17, // 12: lgtm.link.v1.Command.answer_request:type_name -> lgtm.link.v1.AnswerRequest
	18, // 13: lgtm.link.v1.Command.set_level:type_name -> lgtm.link.v1.SetLevel
	19, // 14: lgtm.link.v1.Command.clone_repository:type_name -> lgtm.link.v1.CloneRepository
	20, // 15: lgtm.link.v1.Command.merge_branch:type_name -> lgtm.link.v1.MergeBranch
	21, // 16: lgtm.link.v1.Command.read_branch_log:type_name -> lgtm.link.v1.ReadBranchLog
	22, // 17: lgtm.link.v1.Command.begin_sign_in:type_name -> lgtm.link.v1.BeginSignIn
	23, // 18: lgtm.link.v1.Command.cancel_sign_in:type_name -> lgtm.link.v1.CancelSignIn
	24, // 19: lgtm.link.v1.Command.sign_in_input:type_name -> lgtm.link.v1.SignInInput
	25, // 20: lgtm.link.v1.Command.set_choices:type_name -> lgtm.link.v1.SetChoices
	26, // 21: lgtm.link.v1.Command.compact:type_name -> lgtm.link.v1.Compact
	27, // 22: lgtm.link.v1.Command.run_action:type_name -> lgtm.link.v1.RunAction
	28, // 23: lgtm.link.v1.Command.cancel_action_run:type_name -> lgtm.link.v1.CancelActionRun
	29, // 24: lgtm.link.v1.Command.run_preview:type_name -> lgtm.link.v1.RunPreview
	30, // 25: lgtm.link.v1.Command.stop_preview:type_name -> lgtm.link.v1.StopPreviewCommand
	31, // 26: lgtm.link.v1.Command.file_labels:type_name -> lgtm.link.v1.FileLabels
	32, // 27: lgtm.link.v1.Command.list_tests:type_name -> lgtm.link.v1.ListTests
	33, // 28: lgtm.link.v1.Command.run_test_part:type_name -> lgtm.link.v1.RunTestPart
	34, // 29: lgtm.link.v1.Command.stop_test_job:type_name -> lgtm.link.v1.StopTestJob
	35, // 30: lgtm.link.v1.Command.pack_test_source:type_name -> lgtm.link.v1.PackTestSource
	36, // 31: lgtm.link.v1.Command.delete_sign_in_credentials:type_name -> lgtm.link.v1.DeleteSignInCredentials
	37, // 32: lgtm.link.v1.Command.push_branch:type_name -> lgtm.link.v1.PushBranch
	38, // 33: lgtm.link.v1.Command.push_checkout:type_name -> lgtm.link.v1.PushCheckout
	39, // 34: lgtm.link.v1.Command.close_when_idle:type_name -> lgtm.link.v1.CloseWhenIdle
	40, // 35: lgtm.link.v1.Command.scan_folder:type_name -> lgtm.link.v1.ScanFolder
	41, // 36: lgtm.link.v1.Command.list_children:type_name -> lgtm.link.v1.ListChildren
	42, // 37: lgtm.link.v1.Command.make_signing_key:type_name -> lgtm.link.v1.MakeSigningKey
	0,  // 38: lgtm.link.v1.CommandResult.outcome:type_name -> lgtm.link.v1.CommandOutcome
	43, // 39: lgtm.link.v1.CommandResult.push_branch:type_name -> lgtm.link.v1.PushBranchResult
	7,  // 40: lgtm.link.v1.SetState.state:type_name -> lgtm.link.v1.MachineState
	1,  // 41: lgtm.link.v1.MachineState.approval:type_name -> lgtm.link.v1.Approval
	42, // [42:42] is the sub-list for method output_type
	42, // [42:42] is the sub-list for method input_type
	42, // [42:42] is the sub-list for extension type_name
	42, // [42:42] is the sub-list for extension extendee
	0,  // [0:42] is the sub-list for field type_name
}

func init() { file_lgtm_link_v1_commands_proto_init() }
func file_lgtm_link_v1_commands_proto_init() {
	if File_lgtm_link_v1_commands_proto != nil {
		return
	}
	file_lgtm_link_v1_actions_proto_init()
	file_lgtm_link_v1_agents_proto_init()
	file_lgtm_link_v1_folders_proto_init()
	file_lgtm_link_v1_labels_proto_init()
	file_lgtm_link_v1_previews_proto_init()
	file_lgtm_link_v1_requests_proto_init()
	file_lgtm_link_v1_signins_proto_init()
	file_lgtm_link_v1_tests_proto_init()
	file_lgtm_link_v1_commands_proto_msgTypes[0].OneofWrappers = []any{
		(*Command_ScanHarnesses)(nil),
		(*Command_SetState)(nil),
		(*Command_Restart)(nil),
		(*Command_LookAtFolder)(nil),
		(*Command_StartAgent)(nil),
		(*Command_Prompt)(nil),
		(*Command_CancelTurn)(nil),
		(*Command_StopAgent)(nil),
		(*Command_DescribeHarness)(nil),
		(*Command_MakeRepository)(nil),
		(*Command_Steer)(nil),
		(*Command_AnswerRequest)(nil),
		(*Command_SetLevel)(nil),
		(*Command_CloneRepository)(nil),
		(*Command_MergeBranch)(nil),
		(*Command_ReadBranchLog)(nil),
		(*Command_BeginSignIn)(nil),
		(*Command_CancelSignIn)(nil),
		(*Command_SignInInput)(nil),
		(*Command_SetChoices)(nil),
		(*Command_Compact)(nil),
		(*Command_RunAction)(nil),
		(*Command_CancelActionRun)(nil),
		(*Command_RunPreview)(nil),
		(*Command_StopPreview)(nil),
		(*Command_FileLabels)(nil),
		(*Command_ListTests)(nil),
		(*Command_RunTestPart)(nil),
		(*Command_StopTestJob)(nil),
		(*Command_PackTestSource)(nil),
		(*Command_DeleteSignInCredentials)(nil),
		(*Command_PushBranch)(nil),
		(*Command_PushCheckout)(nil),
		(*Command_CloseWhenIdle)(nil),
		(*Command_ScanFolder)(nil),
		(*Command_ListChildren)(nil),
		(*Command_MakeSigningKey)(nil),
	}
	file_lgtm_link_v1_commands_proto_msgTypes[5].OneofWrappers = []any{}
	type x struct{}
	out := protoimpl.TypeBuilder{
		File: protoimpl.DescBuilder{
			GoPackagePath: reflect.TypeOf(x{}).PkgPath(),
			RawDescriptor: unsafe.Slice(unsafe.StringData(file_lgtm_link_v1_commands_proto_rawDesc), len(file_lgtm_link_v1_commands_proto_rawDesc)),
			NumEnums:      2,
			NumMessages:   6,
			NumExtensions: 0,
			NumServices:   0,
		},
		GoTypes:           file_lgtm_link_v1_commands_proto_goTypes,
		DependencyIndexes: file_lgtm_link_v1_commands_proto_depIdxs,
		EnumInfos:         file_lgtm_link_v1_commands_proto_enumTypes,
		MessageInfos:      file_lgtm_link_v1_commands_proto_msgTypes,
	}.Build()
	File_lgtm_link_v1_commands_proto = out.File
	file_lgtm_link_v1_commands_proto_goTypes = nil
	file_lgtm_link_v1_commands_proto_depIdxs = nil
}
