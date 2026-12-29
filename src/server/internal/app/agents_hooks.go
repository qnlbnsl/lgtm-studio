package app

import (
	"context"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/signins"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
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

// registerAgentHooks installs the Agents block: the typed reports and command settlements,
// the first inventory hook, the only cleanup provider, and the run, admission and removal hooks.
func registerAgentHooks(state *link.State, service *agents.Service, edit func(*link.PartHooks)) error {
	settle := service.SettleCommand
	hooks := link.PartHooks{
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportAgentTerminal: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				// The wait at a dialog is measured by the time at which the keeper observed it (issue 1931).
				var observed time.Time
				if at := event.GetHappenedAt(); at != nil && at.IsValid() {
					observed = at.AsTime()
				}
				return service.ApplyAgentTerminalObserved(ctx, tx, machineID, event.GetAgentTerminal(), observed)
			},
			link.ReportAgentIdleClose: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyAgentIdleClose(ctx, tx, machineID, event.GetAgentIdleClose())
			},
			link.ReportAgentStartInstalling: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyAgentStartInstalling(ctx, tx, machineID, event.GetAgentStartInstalling())
			},
			link.ReportAgentStarted: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				if err := service.ApplyAgentStarted(ctx, tx, machineID, event.GetAgentStarted()); err != nil {
					return err
				}
				// A change of model and effort that waited while the agent started goes out once it is
				// idle. Stage 2, part 8.
				return service.SendHeldChoices(ctx, tx, machineID, event.GetAgentStarted().GetAgentId())
			},
			link.ReportAgentStartFailed: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyAgentStartFailed(ctx, tx, machineID, event.GetAgentStartFailed())
			},
			link.ReportThreadOutput: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyThreadOutput(ctx, tx, machineID, event.GetThreadOutput())
			},
			link.ReportTurnEnded: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				report, err := agents.ResolveTerminalTurnEnded(ctx, tx, machineID, event.GetTurnEnded())
				if err != nil || report == nil {
					return err
				}
				// A change of model and effort that waited for the turn's end goes out before any
				// command of the next turn. Stage 2, part 8.
				if err := service.SendChoicesAtTurnEnd(ctx, tx, machineID, report); err != nil {
					return err
				}
				return service.ApplyTurnEnded(ctx, tx, machineID, report)
			},
			link.ReportAgentEnded: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyAgentEnded(ctx, tx, machineID, event.GetAgentEnded())
			},
			link.ReportHarnessDescribed: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyHarnessDescribed(ctx, tx, machineID, event.GetHarnessDescribed())
			},
			link.ReportHarnessInstallOutput: harnesssettings.ApplyInstallOutput,
			link.ReportHarnessesFound: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyHarnessesFound(ctx, tx, machineID, event.GetHarnessesFound())
			},
			link.ReportMessageDelivered: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return service.ApplyMessageDelivered(ctx, tx, machineID, event.GetMessageDelivered())
			},
			// The reading of an agent's context window, stage 2, part 8.
			link.ReportContextObserved: service.ApplyContextObserved,
		},
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandStartAgent:    settle,
			link.CommandPrompt:        settlePrompt(service),
			link.CommandSteer:         settle,
			link.CommandCancelTurn:    settle,
			link.CommandStopAgent:     settle,
			link.CommandCloseWhenIdle: service.SettleCloseWhenIdle,
			// A settled check also starts the agents that waited for it (issue 2577).
			link.CommandDescribeHarness: func(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
				if err := harnesssettings.SettleInstall(ctx, tx, settlement); err != nil {
					return err
				}
				return service.SettleDescription(ctx, tx, settlement)
			},
			// The level of a living agent, stage 1, part 2.
			link.CommandSetLevel: service.SettleLevel,
			// The model and effort of a living agent and a compaction by hand, stage 2, part 8.
			link.CommandSetChoices: service.SettleChoices,
			link.CommandCompact:    service.SettleCompact,
		},
		StreamAdmitted: service.StreamAdmitted,
		StreamClosed:   service.TerminalStreamClosed,
		RunChanged:     service.RunChanged,
		MachineRemoved: func(ctx context.Context, tx *store.Tx, machineID string) error {
			if err := service.RemoveMachine(ctx, tx, machineID); err != nil {
				return err
			}
			return harnesssettings.RecordCapabilityChange(tx)
		},
		AllowAgentStart:    service.AllowAgentStart,
		AgentStartsApplied: service.AgentStartsApplied,
		InventoryRole:      link.InventoryAgents,
	}
	if edit != nil {
		edit(&hooks)
	}
	return state.RegisterPart(hooks)
}

// settlePrompt settles a Prompt, and then sends a change of model and effort that waited for the
// turn when a Prompt that did not reach the agent left it idle. Stage 2, part 8.
func settlePrompt(service *agents.Service) func(context.Context, *store.Tx, link.Settlement) error {
	return func(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
		if err := service.SettleCommand(ctx, tx, settlement); err != nil {
			return err
		}
		return service.SendHeldChoices(ctx, tx, settlement.MachineID, settlement.Command.GetPrompt().GetAgentId())
	}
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
				report, err := agents.ResolveTerminalTurnEnded(ctx, tx, machineID, event.GetTurnEnded())
				if err != nil || report == nil {
					return err
				}
				return service.ApplyTurnEnded(ctx, tx, machineID, report)
			},
		},
		PrepareAgentStart:  service.PrepareAgentStart,
		AgentStartEnqueued: service.AgentStartEnqueued,
		MachineRemoved:     service.RemoveMachine,
	})
}

// connectSignIns joins the Sign-ins part and the Agents part, stage 2, part 6. Each start,
// resume and description of a harness with sign-ins of the server receives one, a worker's choice
// reads the usage of each sign-in's account, the removal of a sign-in stops its agents, a changed
// secret reaches each living agent after its turn, and a machine may fetch the sign-in of an agent's
// current start.
func connectSignIns(signIns *signins.Service, agentService *agents.Service) {
	agentService.SetSignIns(signins.AgentHooks(func(ctx context.Context, tx *store.Tx, machineID, _, signInID string) (string, selection.Usage, bool, error) {
		account, accountID, found, err := usage.ReadSignInAccount(ctx, tx, machineID, signInID)
		if !found {
			return accountID, nil, false, err
		}
		return accountID, account, true, err
	}))
	signIns.ConnectAgents(agentService)
}
