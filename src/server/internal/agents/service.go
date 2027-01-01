package agents

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// CommandLink provides command admission and machine presence for Agents.
type CommandLink interface {
	EnqueueCommand(context.Context, *store.Tx, string, *linkv1.Command, time.Duration) (string, error)
	ReplaceCommand(ctx context.Context, tx *store.Tx, machineID, id string, expiredOnly bool) error
	Presence(context.Context, machines.Querier, []string) (map[string]machines.Presence, error)
}

// ProjectLifecycle applies the Projects side of a lead's start and release.
type ProjectLifecycle interface {
	RecordLeadBranch(context.Context, *store.Tx, string, *string) error
	ReleaseLeadFolder(context.Context, *store.Tx, string, *string) error
}

// Limits sets command lifetimes and the sweep interval. Zero fields use the production defaults.
type Limits struct {
	Turn  time.Duration
	Stop  time.Duration
	Sweep time.Duration
	// Stall is how long a working worker may store no output in a turn before its lead hears of it.
	Stall time.Duration
	// WaitFirst is the delay before a permission handoff.
	WaitFirst time.Duration
	// Dialog is how long the terminal of an interactive agent must wait at a dialog without a break
	// before the dialog counts as a wait. Issue 1931.
	Dialog time.Duration
	// Idle is how long a lead or a worker is quiet before it gives its process back.
	Idle time.Duration
}

// Service owns lead, thread, and harness choice records.
type Service struct {
	// StartForLead starts a worker for a lead that did not ask for it, by the rules of its start_worker. It
	// returns why the start waits, or nothing.
	StartForLead func(ctx context.Context, tx *store.Tx, machineID, leadID string, request *linkv1.StartWorkerRequest) (waits string, err error)
	// DrawingsPending reports whether a list of drawings of one of the agents is queued. Such a list also
	// needs the machine of the project lead.
	DrawingsPending     func(ctx context.Context, tx *store.Tx, agentIDs []string) (bool, error)
	FinishPendingImport func(context.Context, *store.Tx, string) error
	CancelImportMap     func(context.Context, *store.Tx, string) error
	modelPolicy         *modelpolicy.Service
	LoadContextTarget   func(context.Context, *store.ReadTx, *webv1.Agent) error
	// Calls of the contract that no part answers yet answer unimplemented, until their items of sprints 6 and 7 land.
	lgtmv1connect.UnimplementedAgentServiceHandler
	store         *store.Store
	sessions      *auth.Sessions
	registry      *machines.Registry
	commands      CommandLink
	projects      ProjectLifecycle
	follower      *store.Follower
	watchShutdown context.Context
	limits        Limits
	// unreadable holds the agents whose saved record the agents watch could not read.
	unreadable sync.Map
	// started is when this server began to watch its machines.
	started time.Time
	// RecordSessionReport receives accepted turn outcomes and failures, including those of top-level agents.
	RecordSessionReport func(context.Context, *store.Tx, string, linkv1.TurnOutcome, string) error
	// Closings enforces the closing reports. Without it every session closes without one.
	Closings *settings.Closings
	// SeedRestoredSession saves the confirmed checkpoint under the new writer's key.
	SeedRestoredSession func(context.Context, *store.Tx, string, *linkv1.AgentStarted) error
	// workerChanges hears every change of a worker, for the lead's notices.
	workerChanges WorkerChangeFunc
	// LeadChanged hears each change of a project lead that no agent started, such as the lead of an import.
	LeadChanged WorkerChangeFunc
	// A board also tracks claims that must survive a stopped worker.
	WorkerBoard interface {
		RetireCompleted(context.Context, func(context.Context, *store.Tx, string, string, string) error) error
		RetireWorker(context.Context, *store.Tx, string) (bool, error)
		CloseLeads(context.Context, time.Time, func(context.Context, machines.Querier, board.DoneLead) (bool, error), func(context.Context, *store.Tx, board.DoneLead) error) error
		WorkerEvent(context.Context, *store.Tx, string, string, string, string, string, linkv1.PostKind) error
		AssignmentPost(context.Context, *store.Tx, string, *linkv1.PostRequest) (*linkv1.PostResult, error)
	}
	// Workflows holds the assignments of the agents. Each start gets the prompt, the tools and the
	// place in a run from it. Without it a start carries the shipped text of its role and no tools.
	Workflows *workflow.Service
	// Continued hands the waiting work of an agent to the start that continues it after a pause, a restart or
	// an idle release. A start after a stop or a crash receives none.
	Continued func(ctx context.Context, tx *store.Tx, agentID, from, to string) error
	// roles composes the role instructions of each start. Without it a start carries none.
	roles *roles.Library
	// accountUsage reads an account's usage for a worker's start. Without it nothing is excluded.
	accountUsage AccountUsageFunc
	// turnOpened hears each turn that becomes an agent's active turn. Without it nothing hears.
	turnOpened TurnOpenedFunc
	// openingSteps gives a project lead that opens a fresh session the steps of its project's
	// phase. Without it the lead hears its goal alone.
	openingSteps OpeningStepsFunc
	// requests holds the hooks of the Requests part. Without them no request closes here, no
	// worker waits, and a worker's default level is automatic review.
	requests RequestHooks
	// signIns holds the answers of the Sign-ins part. Without them no start carries a sign-in.
	// Stage 2, part 6.
	signIns SignInHooks
	// mapConsent reads the owner's consent for the map tools of a repository. Without it no start
	// offers the map tools.
	mapConsent MapConsentFunc
}

// composeStart composes the instructions of a start, and with the part of agent files the plan
// of the start's guardrail text and agent files, and puts their hashes into the start (rules 17,
// 18 and 21 of part 10). Without role instructions a start carries none of them.
func (s *Service) composeStart(ctx context.Context, tx *store.Tx, role webv1.AgentRole, name, projectID, harness string, start *linkv1.StartAgent, sprintID string) (roles.Instructions, roles.StartPlan, error) {
	prompt, err := s.equip(ctx, tx, start, sprintID)
	// Only an explorer that holds a part of a discovery reports it (composeWorkerStart).
	start.Tools = slices.DeleteFunc(start.Tools, func(tool string) bool { return tool == "submit_discovery_report" })
	if err != nil || s.roles == nil {
		return roles.Instructions{}, nil, err
	}
	return s.roles.ComposeStart(ctx, tx, role, name, projectID, harness, start, prompt)
}

// equip gives a start the tools of its agent's assignment, and returns the pinned prompt.
func (s *Service) equip(ctx context.Context, tx *store.Tx, start *linkv1.StartAgent, sprintID string) (string, error) {
	if s.Workflows == nil {
		return "", nil
	}
	prompt, err := workflow.Equip(ctx, tx, start, sprintID)
	if err == nil {
		err = s.Workflows.KeepPlace(ctx, tx, start.GetAgentId())
	}
	return prompt, workflowRefusal(err)
}

// workflowRefusal gives a refusal of the Workflow part to the calling lead.
func workflowRefusal(err error) error {
	var refusal *workflow.Refusal
	if errors.As(err, &refusal) {
		return &WorkerRefusal{Kind: refusal.Kind, Sentence: refusal.Sentence, Passes: refusal.Passes}
	}
	return err
}

// Explorers and import test writers get instructions specific to their assignments.
func (s *Service) composeWorkerStart(ctx context.Context, tx *store.Tx, role webv1.AgentRole, name, projectID, harness string, start *linkv1.StartAgent, part, sprintID string) (roles.Instructions, roles.StartPlan, error) {
	if s.roles != nil && (part != "" || role == webv1.AgentRole_AGENT_ROLE_TEST_WRITER) {
		var importing bool
		if err := tx.QueryRow(ctx, "SELECT import_request_id IS NOT NULL FROM projects WHERE id=$1", projectID).Scan(&importing); err != nil {
			return roles.Instructions{}, nil, err
		}
		// The scope of an explorer follows the prompt of its profile. A test writer has the prompt alone.
		if importing && (part != "" || s.Workflows == nil) {
			prompt, err := s.equip(ctx, tx, start, sprintID)
			if err != nil {
				return roles.Instructions{}, nil, err
			}
			if part != "" && len(start.Tools) > 0 {
				// The explorer that holds a part has the tool that hands in its report.
				start.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER
			}
			return s.roles.ComposeImportWorker(ctx, tx, role, name, projectID, harness, start, part, prompt)
		}
	}
	return s.composeStart(ctx, tx, role, name, projectID, harness, start, sprintID)
}

// saveStartSetup stores the instructions and the agent files of a start with the start, after its
// command. It replaces those of the agent's earlier start.
func (s *Service) saveStartSetup(ctx context.Context, tx *store.Tx, instructions roles.Instructions, plan roles.StartPlan, machineID, agentID, startID string) error {
	if s.roles == nil {
		return nil
	}
	return roles.SaveStart(ctx, tx, instructions, plan, machineID, agentID, startID)
}

// RenewSetup starts a living agent again at its next idle moment, on its saved conversation, so
// that it gets the agent files of a composition made then (part 10, rules 38f to 38h). It takes the
// renewal after a turn of part 6, rule 21: an idle agent's start ends at once, and a working or
// starting agent's when its turn ends. It runs in the caller's write.
func (s *Service) RenewSetup(ctx context.Context, tx *store.Tx, agentID string) error {
	agents, err := livingAgent(ctx, tx, agentID)
	if err != nil || len(agents) == 0 {
		return err
	}
	locked, err := s.lockAgentMachines(ctx, tx, agents)
	if err != nil {
		return err
	}
	agent := agents[0]
	if _, err := tx.Exec(ctx, `
UPDATE agents SET sign_in_renewal = 'waiting' WHERE id = $1 AND sign_in_renewal IS NULL`, agent.ID); err != nil {
		return err
	}
	if _, ok := locked[agent.MachineID]; !ok {
		return nil
	}
	return s.renewWhenIdle(ctx, tx, agent.MachineID, agent.ID)
}

// livingAgent reads the agent when it is living and has a start.
func livingAgent(ctx context.Context, tx *store.Tx, agentID string) ([]signInAgent, error) {
	rows, err := tx.Query(ctx, `
SELECT id, machine_id, start_id, state FROM agents
WHERE id = $1 AND state NOT IN ('failed', 'stopped') AND start_id IS NOT NULL`, agentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[signInAgent])
}

// setupRenewed reports whether "Restart changed agents" asked for the renewal that ends now, and
// forgets the mark.
func (s *Service) setupRenewed(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	return s.roles.SetupRenewed(ctx, tx, agentID)
}

// SignInChoice is a sign-in that a start may receive. Stage 2, part 6.
type SignInChoice struct {
	ID, Name string
	// Revision is the revision of the sign-in's secret, which the start records (rule 21).
	Revision int64
}

// SignInUsageFunc reads the usage account of a sign-in as a machine sees it (rule 48). accountID is
// the identifier that the machine reported for the sign-in, and it is empty while unknown.
type SignInUsageFunc func(ctx context.Context, tx *store.Tx, machineID, harness, signInID string) (accountID string, limits selection.Usage, found bool, err error)

// StartStanding is what is known about the sign-ins that a start could use on a machine. SignInID and
// Harness name the one that a reason speaks about.
type StartStanding struct {
	SignInID, Harness string
	// Refused says why none of them can start an agent. It is empty while one can be tried.
	Refused string
	// Gone is true for a named sign-in that was removed or turned off, and that no answer brings back.
	Gone bool
	// Waits says which answer the machine still owes about one of them.
	Waits string
}

// SignInHooks are the answers of the Sign-ins part that each start, description and report needs.
// The app wires them in, so that this package does not import that part. Stage 2, part 6.
type SignInHooks struct {
	// Held reports whether the server holds a sign-in of the harness. A harness of which it holds
	// none starts without a sign-in.
	Held func(ctx context.Context, q machines.Querier, harness string) (bool, error)
	// Usable returns the sign-in when it belongs to the harness, is enabled and can be used on the
	// machine.
	Usable func(ctx context.Context, q machines.Querier, machineID, harness, id string) (SignInChoice, bool, error)
	// Preferred returns the preferred sign-in of the harness on the machine (rule 8).
	Preferred func(ctx context.Context, q machines.Querier, machineID, harness string) (SignInChoice, bool, error)
	// Candidates returns the enabled sign-ins of the harness that can be used on the machine, in
	// the order of the harness (rule 43).
	Candidates func(ctx context.Context, q machines.Querier, machineID, harness string) ([]SignInChoice, error)
	// Name returns the name of a sign-in, and false when it no longer exists.
	Name func(ctx context.Context, q machines.Querier, id string) (string, bool, error)
	// Outcome records "Works" or "Refused" for the sign-in on the machine, with the account that
	// the harness reported (rules 39, 40 and 69).
	Outcome func(ctx context.Context, tx *store.Tx, machineID, id string, works bool, account *string) error
	// RecheckRegistry handles a failed identity probe for the exact sign-in used by a start.
	// A registry account must never fall back to the machine's preferred account.
	RecheckRegistry func(ctx context.Context, tx *store.Tx, commands CommandLink, machineID, id string, revision int64) (bool, error)
	// Standing returns the outcome of the sign-in's current secret on the machine, as the state of
	// sign_in_machines, and the revision that a replacement of the secret raises.
	Standing func(ctx context.Context, q machines.Querier, machineID, id string) (string, int64, error)
	// CheckSecret asks the machine to check a sign-in whose current secret it has not checked yet. It
	// reports whether it asked.
	CheckSecret func(ctx context.Context, tx *store.Tx, commands CommandLink, machineID, id string) (bool, error)
	// StartStanding returns what is known about the sign-in for a new agent on the machine, or without
	// one, about every enabled sign-in of the harness.
	StartStanding func(ctx context.Context, q machines.Querier, machineID, harness, id string) (StartStanding, error)
	// Usage reads the usage account of a sign-in as the machine sees it. Nil excludes nothing.
	Usage SignInUsageFunc
}

// SetSignIns installs the answers of the Sign-ins part before the service starts serving.
func (s *Service) SetSignIns(hooks SignInHooks) {
	s.signIns = hooks
}

// signInsHeld reports whether the Sign-ins part is installed.
func (s *Service) signInsHeld() bool {
	return s.signIns.Held != nil
}

// NewService creates the Agents service for one server with an optional set of limits.
func NewService(db *store.Store, sessions *auth.Sessions, registry *machines.Registry, commands CommandLink, projects ProjectLifecycle, follower *store.Follower, shutdown context.Context, limits ...Limits) *Service {
	var configured Limits
	if len(limits) != 0 {
		configured = limits[0]
	}
	configured.Turn = cmp.Or(configured.Turn, turnCommandTTL)
	configured.Stop = cmp.Or(configured.Stop, stopCommandTTL)
	configured.Sweep = cmp.Or(configured.Sweep, agentSweepInterval)
	configured.Stall = cmp.Or(configured.Stall, workerStallAfter)
	configured.WaitFirst = cmp.Or(configured.WaitFirst, waitNoticeFirst)

	configured.Dialog = cmp.Or(configured.Dialog, terminalDialogWait)
	configured.Idle = cmp.Or(configured.Idle, agentIdleAfter)
	return &Service{
		store: db, sessions: sessions, registry: registry, commands: commands,
		projects: projects, follower: follower, watchShutdown: shutdown, limits: configured, started: time.Now(),
	}
}

func (s *Service) SetModelPolicy(p *modelpolicy.Service) {
	s.modelPolicy = p
	if p != nil {
		p.SetAppliedNote(s.appliedModelNote)
	}
}
func (s *Service) ModelPolicyEnabled() bool { return s.modelPolicy != nil }
