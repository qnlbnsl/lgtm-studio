package app

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
)

// agentAppSeams lets tests observe the composition of the Agents part.
// Nil callbacks leave startup and shutdown on their ordinary path.
type agentAppSeams struct {
	// beforeAgentHooks runs immediately before the Agents registration, and its error refuses startup.
	beforeAgentHooks func(*link.State) error
	// afterAgentSweep runs inside the sweep worker after the sweep returns and before the worker completes.
	afterAgentSweep func(*store.Store)
}

type agentAppSeamsKey struct{}

// withAgentAppSeams returns a startup context that carries the composition seams.
func withAgentAppSeams(ctx context.Context, seams agentAppSeams) context.Context {
	return context.WithValue(ctx, agentAppSeamsKey{}, seams)
}

// agentAppSeamsFrom reads the composition seams from the startup context, or returns none.
func agentAppSeamsFrom(ctx context.Context) agentAppSeams {
	seams, _ := ctx.Value(agentAppSeamsKey{}).(agentAppSeams)
	return seams
}

// registerAgentHooks installs the Agents block: eight typed reports, seven settlements,
// the first inventory hook, the only cleanup provider, and the run, admission and removal hooks.
func registerAgentHooks(state *link.State, service *agents.Service, edit func(*link.PartHooks)) error {
	settle := service.SettleCommand
	hooks := link.PartHooks{
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportAgentStarted: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyAgentStarted(ctx, tx, machineID, event.GetAgentStarted())
			},
			link.ReportAgentStartFailed: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyAgentStartFailed(ctx, tx, machineID, event.GetAgentStartFailed())
			},
			link.ReportThreadOutput: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyThreadOutput(ctx, tx, machineID, event.GetThreadOutput())
			},
			link.ReportTurnEnded: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyTurnEnded(ctx, tx, machineID, event.GetTurnEnded())
			},
			link.ReportAgentEnded: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyAgentEnded(ctx, tx, machineID, event.GetAgentEnded())
			},
			link.ReportHarnessDescribed: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyHarnessDescribed(ctx, tx, machineID, event.GetHarnessDescribed())
			},
			link.ReportHarnessesFound: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyHarnessesFound(ctx, tx, machineID, event.GetHarnessesFound())
			},
			link.ReportMessageDelivered: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyMessageDelivered(ctx, tx, machineID, event.GetMessageDelivered())
			},
		},
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandStartAgent:      settle,
			link.CommandPrompt:          settle,
			link.CommandSteer:           settle,
			link.CommandCancelTurn:      settle,
			link.CommandStopAgent:       settle,
			link.CommandDescribeHarness: settle,
			// The level of a living agent, stage 1, part 2.
			link.CommandSetLevel: service.SettleLevel,
		},
		StreamAdmitted:     service.StreamAdmitted,
		RunChanged:         service.RunChanged,
		MachineRemoved:     service.RemoveMachine,
		AllowAgentStart:    service.AllowAgentStart,
		AgentStartsApplied: service.AgentStartsApplied,
		InventoryRole:      link.InventoryAgents,
	}
	if edit != nil {
		edit(&hooks)
	}
	return state.RegisterPart(hooks)
}

// registerUsageHooks installs the Usage block: the route of account readings, observers of the
// description, harness and turn-end reports that Agents owns, the account binding of agent starts,
// and the removal of a machine's account rows.
func registerUsageHooks(state *link.State, service *usage.Service) error {
	return state.RegisterPart(link.PartHooks{
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportAccountUsageObserved: service.ApplyAccountUsageObserved,
		},
		ReportObserved: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportHarnessDescribed: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyHarnessDescribed(ctx, tx, machineID, event.GetHarnessDescribed())
			},
			link.ReportHarnessesFound: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyHarnessesFound(ctx, tx, machineID, event.GetHarnessesFound())
			},
			link.ReportTurnEnded: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyTurnEnded(ctx, tx, machineID, event.GetTurnEnded())
			},
		},
		PrepareAgentStart:  service.PrepareAgentStart,
		AgentStartEnqueued: service.AgentStartEnqueued,
		MachineRemoved:     service.RemoveMachine,
	})
}
