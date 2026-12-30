package link

import (
	"context"
	"errors"
	"maps"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type CommandKind string

const (
	CommandLookAtFolder CommandKind = "look_at_folder"
	CommandStartAgent   CommandKind = "start_agent"
	CommandPrompt       CommandKind = "prompt"
	CommandSteer        CommandKind = "steer"
	CommandCancelTurn   CommandKind = "cancel_turn"
	CommandStopAgent    CommandKind = "stop_agent"
	// CommandCloseWhenIdle closes an interactive program at its next idle moment. The interactive
	// parity design, rule 4.
	CommandCloseWhenIdle   CommandKind = "close_when_idle"
	CommandDescribeHarness CommandKind = "describe_harness"
	CommandMakeRepository  CommandKind = "make_repository"
	// CommandAnswerRequest answers a request that an agent waits on. Stage 1, part 2.
	CommandAnswerRequest CommandKind = "answer_request"
	// CommandSetLevel sets the mode of a living session to a permission level. Stage 1, part 2.
	CommandSetLevel CommandKind = "set_level"
	// CommandCloneRepository clones a tracked repository. Stage 1, part 5.
	CommandCloneRepository CommandKind = "clone_repository"
	// CommandMergeBranch merges a project's branch into its merge target. Stage 1, part 5.
	CommandMergeBranch CommandKind = "merge_branch"
	// CommandPushBranch pushes the branch of a checked-out repository.
	CommandPushBranch CommandKind = "push_branch"
	// CommandReadBranchLog reads the latest commits of a branch. Stage 1, part 5.
	CommandReadBranchLog CommandKind = "read_branch_log"
	// CommandSetChoices changes the model and effort of a living session. Stage 2, part 8.
	CommandSetChoices CommandKind = "set_choices"
	// CommandCompact asks the harness to compact an idle agent's conversation as a turn. Stage 2,
	// part 8.
	CommandCompact CommandKind = "compact"
	// The four commands of test runs. Stage 2, part 11.
	CommandListTests      CommandKind = "list_tests"
	CommandRunTestPart    CommandKind = "run_test_part"
	CommandStopTestJob    CommandKind = "stop_test_job"
	CommandPackTestSource CommandKind = "pack_test_source"
	// The two commands of previews. Stage 2, part 9, sprint G.
	CommandRunPreview  CommandKind = "run_preview"
	CommandStopPreview CommandKind = "stop_preview"
	// The two commands of action runs. Stage 2, part 9, sprint F.
	CommandRunAction       CommandKind = "run_action"
	CommandCancelActionRun CommandKind = "cancel_action_run"
	// The commands of the guided first run of 2026-12-07: a scan of a named folder, a list of a
	// folder's child folders, and the machine's SSH signing key.
	CommandScanFolder     CommandKind = "scan_folder"
	CommandListChildren   CommandKind = "list_children"
	CommandMakeSigningKey CommandKind = "make_signing_key"
)

type ReportKind string

const (
	ReportFolderSeen    ReportKind = "folder_seen"
	ReportAgentTerminal ReportKind = "agent_terminal"
	// ReportAgentIdleClose is the keeper's answer to CloseWhenIdle. The interactive parity design.
	ReportAgentIdleClose   ReportKind = "agent_idle_close"
	ReportAgentStarted     ReportKind = "agent_started"
	ReportAgentStartFailed ReportKind = "agent_start_failed"
	ReportThreadOutput     ReportKind = "thread_output"
	ReportMessageDelivered ReportKind = "message_delivered"
	ReportTurnEnded        ReportKind = "turn_ended"
	ReportAgentEnded       ReportKind = "agent_ended"
	ReportHarnessDescribed ReportKind = "harness_described"
	ReportRepositoryMade   ReportKind = "repository_made"
	ReportHarnessesFound   ReportKind = "harnesses_found"
	// ReportAgentStartInstalling says that a start waits for a development tool, or no longer waits.
	ReportAgentStartInstalling ReportKind = "agent_start_installing"
	// ReportHarnessInstallOutput carries the output of an explicit installation.
	ReportHarnessInstallOutput ReportKind = "harness_install_output"
	// ReportAccountUsageObserved is a reading of an account's limits. Stage 1, part 4.
	ReportAccountUsageObserved ReportKind = "account_usage_observed"
	// ReportRequestAsked is a request that an agent waits on. Stage 1, part 2.
	ReportRequestAsked ReportKind = "request_asked"
	// ReportRequestClosed is a request that the adapter withdrew. Stage 1, part 2.
	ReportRequestClosed ReportKind = "request_closed"
	// ReportRepositoryCloned is the result of a clone. Stage 1, part 5.
	ReportRepositoryCloned ReportKind = "repository_cloned"
	// ReportBranchMerged is the result of a merge. Stage 1, part 5.
	ReportBranchMerged ReportKind = "branch_merged"
	// ReportBranchLogSeen is the result of a branch log. Stage 1, part 5.
	ReportBranchLogSeen ReportKind = "branch_log_seen"
	// ReportContextObserved is a reading of an agent's context window. Stage 2, part 8.
	ReportContextObserved ReportKind = "context_observed"
	// The reports of test runs. Stage 2, part 11. The Machines part stores ReportTestToolsFound
	// before a part's route sees it.
	ReportTestToolsFound   ReportKind = "test_tools_found"
	ReportTestsListed      ReportKind = "tests_listed"
	ReportTestResults      ReportKind = "test_results"
	ReportTestPartEnded    ReportKind = "test_part_ended"
	ReportTestSourcePacked ReportKind = "test_source_packed"
	// ReportSignInCode is the address and the one-time code of a device sign-in. Stage 2, part 6,
	// sprint B.
	ReportSignInCode ReportKind = "sign_in_code"
	// ReportPreviewObserved is a change of the state of a preview. Stage 2, part 9, sprint G.
	ReportPreviewObserved ReportKind = "preview_observed"
	// The plan, the change of a step and the end of an action run. Stage 2, part 9, sprint F.
	ReportActionRunStarted  ReportKind = "action_run_started"
	ReportActionStepChanged ReportKind = "action_step_changed"
	ReportActionRunEnded    ReportKind = "action_run_ended"
	// The paged reports of ScanFolder and ListChildren, and the report of MakeSigningKey. The
	// guided first run of 2026-12-07.
	ReportFolderScanned  ReportKind = "folder_scanned"
	ReportChildrenListed ReportKind = "children_listed"
	ReportSigningKeyMade ReportKind = "signing_key_made"
)

type SettlementOutcome string

const (
	OutcomeDone            SettlementOutcome = "done"
	OutcomeFailed          SettlementOutcome = "failed"
	OutcomeExpired         SettlementOutcome = "expired"
	OutcomeUnsupported     SettlementOutcome = "unsupported"
	OutcomeInterrupted     SettlementOutcome = "interrupted"
	OutcomeTimedOut        SettlementOutcome = "timed_out"
	OutcomeRemoved         SettlementOutcome = "removed"
	OutcomeHistoryRestored SettlementOutcome = "history_restored"
)

// Undelivered reports that the command ended before the machine acted on it, so that the same command can be
// sent again.
func (o SettlementOutcome) Undelivered() bool {
	return o == OutcomeExpired || o == OutcomeTimedOut || o == OutcomeInterrupted || o == OutcomeHistoryRestored
}

type Settlement struct {
	MachineID       string
	Command         *linkv1.Command
	Outcome         SettlementOutcome
	LastEventNumber *uint64
	PushBranch      *linkv1.PushBranchResult
	// PushInstallationID is the installation that issued the command's GitHub App token.
	PushInstallationID *int64
	// DeferForAgentStarts tells the owner to persist the effect until fresh inventory arrives.
	DeferForAgentStarts bool
	// RunnerTooOld tells that a failed command was never sent, because this runner would have done
	// something else.
	RunnerTooOld bool
}

type feedRefreshKey struct{}

// UseFeedRefresh reports whether owner hooks should coalesce their feed changes.
func UseFeedRefresh(ctx context.Context) bool {
	refresh, _ := ctx.Value(feedRefreshKey{}).(bool)
	return refresh
}

func withFeedRefresh(ctx context.Context) context.Context {
	return context.WithValue(ctx, feedRefreshKey{}, true)
}

type Admission struct {
	// The runner has acknowledged events beyond the database history.
	ServerRestored             bool
	MachineID, StreamID, RunID string
	FirstEventNumber           uint64
	Ready                      bool
}

type RunChange struct {
	MachineID, PreviousRunID, RunID string
	FirstEventNumber                uint64
}

type StartInstructionsHandler func(context.Context, *store.Tx, string, *linkv1.GetStartInstructionsRequest) (*linkv1.GetStartInstructionsResponse, error)
type CallToolHandler func(context.Context, *store.Tx, string, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error)

// GetSignInHandler hands the secret of a sign-in to an authenticated machine. Stage 2, part 6.
type GetSignInHandler func(context.Context, *store.Tx, string, *linkv1.GetSignInRequest) (*linkv1.GetSignInResponse, error)

// PutSignInHandler stores a sign-in that an authenticated machine read or renewed. Stage 2, part 6.
type PutSignInHandler func(context.Context, *store.Tx, string, *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error)

// PartHooks run inside the Link write with its context and transaction.
// An error aborts the write, and a later attempt may call the hook again.
// Hooks may write part records, record feed changes, and enqueue for the locked machine.
// Hooks must avoid nested writes, additional machine locks, runner waits and external work.
type PartHooks struct {
	CommandSettled map[CommandKind]func(context.Context, *store.Tx, Settlement) error
	ReportApplied  map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error
	StreamAdmitted func(context.Context, *store.Tx, Admission) error
	RunChanged     func(context.Context, *store.Tx, RunChange) error
	MachineRemoved func(context.Context, *store.Tx, string) error
	// StreamClosed runs in the write that ends the machine's current stream (issue 1931).
	StreamClosed func(context.Context, *store.Tx, string) error
	// AllowAgentStart is the single provider of cleanup readiness for a machine.
	AllowAgentStart    func(context.Context, *store.Tx, string) (bool, error)
	AgentStartsApplied func(context.Context, *store.Tx, string, *linkv1.AgentStarts) error
	// InventoryRole names the owner of AgentStartsApplied. The Agents callback runs first and the
	// Projects callback second, and a callback without a role makes the owner set incomplete.
	InventoryRole InventoryRole
	// Unary hooks receive the authenticated machine identifier after Link checks the start and run.
	GetStartInstructions StartInstructionsHandler
	CallTool             CallToolHandler
	// ReportObserved reads a report whose route another part owns. It runs before the owner's route,
	// in registration order, and sees only reports with a valid shape. Stage 1, part 4.
	ReportObserved map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error
	// PrepareAgentStart may set the account of an agent start before its command is stored, and
	// AgentStartEnqueued records it with the command's identifier. One part provides both.
	PrepareAgentStart  func(context.Context, *store.Tx, string, *linkv1.StartAgent) error
	AgentStartEnqueued func(context.Context, *store.Tx, string, string, *linkv1.StartAgent) error
	// GetSignIn and PutSignIn answer the two calls of sign-ins beside the stream. One part provides
	// both. Neither call's body is stored or logged. Stage 2, part 6.
	GetSignIn GetSignInHandler
	PutSignIn PutSignInHandler
	// TestSources answers the three calls of test sources beside the stream. One part provides it.
	// Stage 2, part 11.
	TestSources TestSources
	// StartFiles and StartSecrets answer GetStartFiles and GetStartSecrets beside the stream for a
	// current start. One part provides both. The reply of StartSecrets is never stored or logged.
	// The part also reads the repository file of AgentStarted through ReportObserved. Stage 2,
	// part 10.
	StartFiles   StartFilesHandler
	StartSecrets StartSecretsHandler
}

// StartFilesHandler returns one page of the agent files of a start. Stage 2, part 10.
type StartFilesHandler func(context.Context, *store.Tx, string, *linkv1.GetStartFilesRequest) (*linkv1.GetStartFilesResponse, error)

// StartSecretsHandler returns the secrets of the tool servers of a start. Stage 2, part 10.
type StartSecretsHandler func(context.Context, *store.Tx, string, *linkv1.GetStartSecretsRequest) (*linkv1.GetStartSecretsResponse, error)

// TestSources keeps the sources of test runs. Link authenticates the machine of the current stream
// and checks each message's shape; the part checks who may send or fetch a source. Stage 2, part 11.
type TestSources interface {
	// HasTestSource answers in Link's write, which holds the lock of the machine, whether the
	// server holds the tree of the header, and lets the header's owner use a held tree.
	HasTestSource(ctx context.Context, tx *store.Tx, machineID string, header *linkv1.TestSourceHeader) (bool, error)
	// StoreTestSource checks the header's owner, reads the data with next until it reports no
	// more, and stores the source when its byte count and digest match the header. It runs its own
	// writes, and it never holds the machine's lock.
	StoreTestSource(ctx context.Context, machineID string, header *linkv1.TestSourceHeader, next func() ([]byte, bool, error)) (bool, error)
	// SendTestSource checks that the machine holds an open job of a run of the tree, then sends the
	// header and the data in order.
	SendTestSource(ctx context.Context, machineID, jobID, treeID string, send func(*linkv1.GetTestSourceResponse) error) error
}

// InventoryRole names the part that owns an inventory callback.
type InventoryRole int

const (
	InventoryNone InventoryRole = iota
	InventoryAgents
	InventoryProjects
)

var (
	errDuplicatePartRoute = errors.New("A link part route is already registered.")
	errPartsSealed        = errors.New("The link part owners are already sealed.")
	errPartOwnerSet       = errors.New("The link part owners are incomplete or misassigned.")
	// errMissingPartOwner is internal; the stream answers it with its fixed unavailable response.
	errMissingPartOwner = errors.New("A required link part owner is not registered.")
)

// The Agents block owns these routes, the first inventory hook and the only cleanup provider.
var (
	agentsSettlements = []CommandKind{
		CommandStartAgent, CommandPrompt, CommandSteer, CommandCancelTurn, CommandStopAgent, CommandDescribeHarness,
	}
	agentsReports = []ReportKind{
		ReportAgentStarted, ReportAgentStartFailed, ReportThreadOutput, ReportMessageDelivered, ReportTurnEnded,
		ReportAgentEnded, ReportHarnessDescribed, ReportHarnessesFound,
	}
)

// The Projects block owns these routes and the second inventory hook. The clone, the merge and the
// branch log are the repository commands of stage 1, part 5.
var (
	projectsSettlements = []CommandKind{
		CommandMakeRepository, CommandLookAtFolder, CommandCloneRepository, CommandMergeBranch, CommandReadBranchLog,
	}
	projectsReports = []ReportKind{
		ReportRepositoryMade, ReportFolderSeen, ReportRepositoryCloned, ReportBranchMerged, ReportBranchLogSeen,
	}
)

// requiredSettlement names the new settlements whose absent owner fails the write even before the seal.
// The two commands of requests and levels need an owner, because only an owner enqueues them, and
// so do the three repository commands and the two commands of a conversation's extras.
func requiredSettlement(kind CommandKind) bool {
	switch kind {
	case CommandStartAgent, CommandPrompt, CommandSteer, CommandCancelTurn, CommandStopAgent, CommandDescribeHarness,
		CommandMakeRepository, CommandAnswerRequest, CommandSetLevel,
		CommandCloneRepository, CommandMergeBranch, CommandReadBranchLog,
		CommandSetChoices, CommandCompact:
		return true
	default:
		return false
	}
}

// requiredReport names the new ordinary reports whose absent owner fails the write even before the seal.
// A request without an owner fails the write, so that an agent never waits on a request that the
// server dropped. The reports of the three repository commands need an owner too.
func requiredReport(kind ReportKind) bool {
	switch kind {
	case ReportAgentStarted, ReportAgentStartFailed, ReportThreadOutput, ReportMessageDelivered, ReportTurnEnded, ReportAgentEnded,
		ReportHarnessDescribed, ReportRepositoryMade, ReportRequestAsked, ReportRequestClosed,
		ReportRepositoryCloned, ReportBranchMerged, ReportBranchLogSeen:
		return true
	default:
		return false
	}
}

// RegisterPart installs a part's routes and lifecycle hooks before Link workers start.
// A refused registration installs nothing, and every registration after the seal is refused.
func (s *State) RegisterPart(hooks PartHooks) error {
	if s.sealed {
		return errPartsSealed
	}
	if (hooks.GetStartInstructions != nil && s.getStartInstructions != nil) ||
		(hooks.CallTool != nil && s.callTool != nil) {
		return errDuplicatePartRoute
	}
	if (hooks.PrepareAgentStart == nil) != (hooks.AgentStartEnqueued == nil) {
		return errPartOwnerSet
	}
	for kind := range hooks.CommandSettled {
		if _, exists := s.commandSettled[kind]; exists {
			return errDuplicatePartRoute
		}
	}
	for kind := range hooks.ReportApplied {
		if _, exists := s.reportApplied[kind]; exists {
			return errDuplicatePartRoute
		}
	}
	if hooks.AllowAgentStart != nil {
		for _, registered := range s.lifecycleHooks {
			if registered.AllowAgentStart != nil {
				return errDuplicatePartRoute
			}
		}
	}
	if hooks.PrepareAgentStart != nil {
		for _, registered := range s.lifecycleHooks {
			if registered.PrepareAgentStart != nil {
				return errDuplicatePartRoute
			}
		}
	}
	if (hooks.GetSignIn == nil) != (hooks.PutSignIn == nil) {
		return errPartOwnerSet
	}
	if hooks.GetSignIn != nil {
		if get, _ := s.signInHandlers(); get != nil {
			return errDuplicatePartRoute
		}
	}
	if hooks.TestSources != nil && s.testSources() != nil {
		return errDuplicatePartRoute
	}
	if (hooks.StartFiles == nil) != (hooks.StartSecrets == nil) {
		return errPartOwnerSet
	}
	if files, _ := s.startFileHandlers(); hooks.StartFiles != nil && files != nil {
		return errDuplicatePartRoute
	}
	maps.Copy(s.commandSettled, hooks.CommandSettled)
	maps.Copy(s.reportApplied, hooks.ReportApplied)
	if hooks.GetStartInstructions != nil {
		s.getStartInstructions = hooks.GetStartInstructions
	}
	if hooks.CallTool != nil {
		s.callTool = hooks.CallTool
	}
	s.lifecycleHooks = append(s.lifecycleHooks, PartHooks{
		// The block keeps its own routes so that the seal can tell which part registered them.
		CommandSettled:     maps.Clone(hooks.CommandSettled),
		ReportApplied:      maps.Clone(hooks.ReportApplied),
		StreamAdmitted:     hooks.StreamAdmitted,
		RunChanged:         hooks.RunChanged,
		MachineRemoved:     hooks.MachineRemoved,
		StreamClosed:       hooks.StreamClosed,
		AllowAgentStart:    hooks.AllowAgentStart,
		AgentStartsApplied: hooks.AgentStartsApplied,
		InventoryRole:      hooks.InventoryRole,
		ReportObserved:     maps.Clone(hooks.ReportObserved),
		PrepareAgentStart:  hooks.PrepareAgentStart,
		AgentStartEnqueued: hooks.AgentStartEnqueued,
		GetSignIn:          hooks.GetSignIn,
		PutSignIn:          hooks.PutSignIn,
		TestSources:        hooks.TestSources,
		StartFiles:         hooks.StartFiles,
		StartSecrets:       hooks.StartSecrets,
	})
	return nil
}

// SealSprintFiveParts checks the complete ordered owner set and freezes registration.
// Composition calls it after registering Agents and Projects and before Link workers or traffic.
func (s *State) SealSprintFiveParts() error {
	if s.sealed {
		return errPartsSealed
	}
	agents, projects, ok := s.inventoryOwners()
	if !ok || agents.AllowAgentStart == nil || projects.AllowAgentStart != nil ||
		agents.RunChanged == nil || agents.StreamAdmitted == nil ||
		agents.MachineRemoved == nil || projects.MachineRemoved == nil ||
		!ownsRoutes(agents, agentsSettlements, agentsReports) ||
		!ownsRoutes(projects, projectsSettlements, projectsReports) {
		return errPartOwnerSet
	}
	s.sealed = true
	return nil
}

// inventoryOwners returns the Agents and the Projects inventory blocks. It reports false unless
// exactly these two blocks hold an inventory callback or a role, in that order, each with both.
func (s *State) inventoryOwners() (agents, projects PartHooks, ok bool) {
	var inventory []PartHooks
	for _, block := range s.lifecycleHooks {
		if block.AgentStartsApplied != nil || block.InventoryRole != InventoryNone {
			inventory = append(inventory, block)
		}
	}
	if len(inventory) != 2 {
		return PartHooks{}, PartHooks{}, false
	}
	agents, projects = inventory[0], inventory[1]
	if agents.InventoryRole != InventoryAgents || projects.InventoryRole != InventoryProjects ||
		agents.AgentStartsApplied == nil || projects.AgentStartsApplied == nil {
		return PartHooks{}, PartHooks{}, false
	}
	return agents, projects, true
}

// ownsRoutes reports whether one registered block holds every named route with a callback.
func ownsRoutes(block PartHooks, settlements []CommandKind, reports []ReportKind) bool {
	for _, kind := range settlements {
		if block.CommandSettled[kind] == nil {
			return false
		}
	}
	for _, kind := range reports {
		if block.ReportApplied[kind] == nil {
			return false
		}
	}
	return true
}

func (s *State) dispatchSettlement(ctx context.Context, tx *store.Tx, kind CommandKind, settlement Settlement) error {
	if hook := s.commandSettled[kind]; hook != nil {
		return hook(ctx, tx, settlement)
	}
	return nil
}

func (s *State) dispatchReport(ctx context.Context, tx *store.Tx, kind ReportKind, machineID string, event *linkv1.Event) error {
	for _, hooks := range s.lifecycleHooks {
		if observe := hooks.ReportObserved[kind]; observe != nil {
			if err := observe(ctx, tx, machineID, event); err != nil {
				return err
			}
		}
	}
	if hook := s.reportApplied[kind]; hook != nil {
		return hook(ctx, tx, machineID, event)
	}
	if requiredReport(kind) {
		return errMissingPartOwner
	}
	return nil
}

func (s *State) dispatchStreamClosed(ctx context.Context, tx *store.Tx, machineID string) error {
	for _, hooks := range s.lifecycleHooks {
		if hooks.StreamClosed != nil {
			if err := hooks.StreamClosed(ctx, tx, machineID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *State) dispatchAdmission(ctx context.Context, tx *store.Tx, admission Admission) error {
	for _, hooks := range s.lifecycleHooks {
		if hooks.StreamAdmitted != nil {
			if err := hooks.StreamAdmitted(ctx, tx, admission); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *State) dispatchRunChange(ctx context.Context, tx *store.Tx, change RunChange) error {
	for _, hooks := range s.lifecycleHooks {
		if hooks.RunChanged != nil {
			if err := hooks.RunChanged(ctx, tx, change); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *State) dispatchRemoval(ctx context.Context, tx *store.Tx, machineID string) error {
	for _, hooks := range s.lifecycleHooks {
		if hooks.MachineRemoved != nil {
			if err := hooks.MachineRemoved(ctx, tx, machineID); err != nil {
				return err
			}
		}
	}
	return nil
}

// dispatchAgentStarts calls the Agents inventory hook and then the Projects one.
// It refuses before the first hook unless both owners hold their roles in order, also before the seal.
func (s *State) dispatchAgentStarts(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStarts) error {
	agents, projects, ok := s.inventoryOwners()
	if !ok {
		return errMissingPartOwner
	}
	if err := agents.AgentStartsApplied(ctx, tx, machineID, report); err != nil {
		return err
	}
	return projects.AgentStartsApplied(ctx, tx, machineID, report)
}

// cleanupProvider returns the single registered cleanup readiness provider, or nil.
func (s *State) cleanupProvider() func(context.Context, *store.Tx, string) (bool, error) {
	for _, hooks := range s.lifecycleHooks {
		if hooks.AllowAgentStart != nil {
			return hooks.AllowAgentStart
		}
	}
	return nil
}

// PrepareAgentStart lets the registered part set the account of an agent start before the caller
// stores the command. Without such a part the start is unchanged.
func (s *State) PrepareAgentStart(ctx context.Context, tx *store.Tx, machineID string, start *linkv1.StartAgent) error {
	for _, hooks := range s.lifecycleHooks {
		if hooks.PrepareAgentStart != nil {
			return hooks.PrepareAgentStart(ctx, tx, machineID, start)
		}
	}
	return nil
}

// signInHandlers returns the registered handlers of GetSignIn and PutSignIn, or nil for both.
func (s *State) signInHandlers() (GetSignInHandler, PutSignInHandler) {
	for _, hooks := range s.lifecycleHooks {
		if hooks.GetSignIn != nil {
			return hooks.GetSignIn, hooks.PutSignIn
		}
	}
	return nil, nil
}

// startFileHandlers returns the registered answers of a start's files and secrets, or nil.
// Stage 2, part 10.
func (s *State) startFileHandlers() (StartFilesHandler, StartSecretsHandler) {
	for _, hooks := range s.lifecycleHooks {
		if hooks.StartFiles != nil {
			return hooks.StartFiles, hooks.StartSecrets
		}
	}
	return nil, nil
}

// testSources returns the registered keeper of test sources, or nil. Stage 2, part 11.
func (s *State) testSources() TestSources {
	for _, hooks := range s.lifecycleHooks {
		if hooks.TestSources != nil {
			return hooks.TestSources
		}
	}
	return nil
}

// AgentStartEnqueued tells the registered part the identifier of a stored agent start.
func (s *State) AgentStartEnqueued(ctx context.Context, tx *store.Tx, machineID, startID string, start *linkv1.StartAgent) error {
	for _, hooks := range s.lifecycleHooks {
		if hooks.AgentStartEnqueued != nil {
			return hooks.AgentStartEnqueued(ctx, tx, machineID, startID, start)
		}
	}
	return nil
}
