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
	CommandLookAtFolder    CommandKind = "look_at_folder"
	CommandStartAgent      CommandKind = "start_agent"
	CommandPrompt          CommandKind = "prompt"
	CommandCancelTurn      CommandKind = "cancel_turn"
	CommandStopAgent       CommandKind = "stop_agent"
	CommandDescribeHarness CommandKind = "describe_harness"
	CommandMakeRepository  CommandKind = "make_repository"
)

type ReportKind string

const (
	ReportFolderSeen       ReportKind = "folder_seen"
	ReportAgentStarted     ReportKind = "agent_started"
	ReportAgentStartFailed ReportKind = "agent_start_failed"
	ReportThreadOutput     ReportKind = "thread_output"
	ReportTurnEnded        ReportKind = "turn_ended"
	ReportAgentEnded       ReportKind = "agent_ended"
	ReportHarnessDescribed ReportKind = "harness_described"
	ReportRepositoryMade   ReportKind = "repository_made"
	ReportHarnessesFound   ReportKind = "harnesses_found"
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

type Settlement struct {
	MachineID       string
	Command         *linkv1.Command
	Outcome         SettlementOutcome
	LastEventNumber *uint64
	// DeferForAgentStarts tells the owner to persist the effect until fresh inventory arrives.
	DeferForAgentStarts bool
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
	MachineID, StreamID, RunID string
	FirstEventNumber           uint64
	Ready                      bool
}

type RunChange struct {
	MachineID, PreviousRunID, RunID string
	FirstEventNumber                uint64
}

// PartHooks run inside the Link write with its context and transaction.
// An error aborts the write, and a later attempt may call the hook again.
// Hooks may write part records, record feed changes, and enqueue for the locked machine.
// Hooks must avoid nested writes, additional machine locks, client waits and external work.
type PartHooks struct {
	CommandSettled map[CommandKind]func(context.Context, *store.Tx, Settlement) error
	ReportApplied  map[ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error
	StreamAdmitted func(context.Context, *store.Tx, Admission) error
	RunChanged     func(context.Context, *store.Tx, RunChange) error
	MachineRemoved func(context.Context, *store.Tx, string) error
	// AllowAgentStart is the single provider of cleanup readiness for a machine.
	AllowAgentStart    func(context.Context, *store.Tx, string) (bool, error)
	AgentStartsApplied func(context.Context, *store.Tx, string, *linkv1.AgentStarts) error
}

var errDuplicatePartRoute = errors.New("A link part route is already registered.")

// RegisterPart installs a part's routes and lifecycle hooks before Link workers start.
func (s *State) RegisterPart(hooks PartHooks) error {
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
	maps.Copy(s.commandSettled, hooks.CommandSettled)
	maps.Copy(s.reportApplied, hooks.ReportApplied)
	s.lifecycleHooks = append(s.lifecycleHooks, PartHooks{
		StreamAdmitted:     hooks.StreamAdmitted,
		RunChanged:         hooks.RunChanged,
		MachineRemoved:     hooks.MachineRemoved,
		AllowAgentStart:    hooks.AllowAgentStart,
		AgentStartsApplied: hooks.AgentStartsApplied,
	})
	return nil
}

func (s *State) dispatchSettlement(ctx context.Context, tx *store.Tx, kind CommandKind, settlement Settlement) error {
	if hook := s.commandSettled[kind]; hook != nil {
		return hook(ctx, tx, settlement)
	}
	return nil
}

func (s *State) dispatchReport(ctx context.Context, tx *store.Tx, kind ReportKind, machineID string, event *linkv1.Event) error {
	if hook := s.reportApplied[kind]; hook != nil {
		return hook(ctx, tx, machineID, event)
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

// dispatchAgentStarts calls the accepted inventory hooks in registration order.
func (s *State) dispatchAgentStarts(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.AgentStarts) error {
	for _, hooks := range s.lifecycleHooks {
		if hooks.AgentStartsApplied != nil {
			if err := hooks.AgentStartsApplied(ctx, tx, machineID, report); err != nil {
				return err
			}
		}
	}
	return nil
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
