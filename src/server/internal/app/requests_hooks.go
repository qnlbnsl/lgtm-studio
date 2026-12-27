package app

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// registerRequestHooks installs the Requests part, stage 1, part 2. The Agents part calls it at the
// end of a turn and of a start, when the inventory adopts a kept start, for the stall sweep and
// for a worker's default level. The Link part routes the two request reports and the settlement of
// AnswerRequest to it, and tells it of a removed machine.
func registerRequestHooks(state *link.State, service *requests.Service, agentService *agents.Service) error {
	agentService.RegisterRequestHooks(agents.RequestHooks{
		AskOwner:         service.AskOwner,
		CloseRecovery:    service.CloseRecovery,
		TurnEnded:        service.TurnEnded,
		StartEnded:       service.StartEnded,
		StartAdopted:     service.StartAdopted,
		Waiting:          service.Waiting,
		AutomaticRefusal: service.AutomaticRefusal,
		WorkerLevel:      service.WorkerLevel,
		Waits:            service.Waits,
	})
	return state.RegisterPart(link.PartHooks{
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportRequestAsked:  service.ApplyRequestAsked,
			link.ReportRequestClosed: service.ApplyRequestClosed,
		},
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandAnswerRequest: service.SettleAnswer,
		},
		MachineRemoved: service.RemoveMachine,
	})
}
