package workflow

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ToolName returns the name of the tool that a request calls.
func ToolName(req *linkv1.CallToolRequest) string {
	m := req.ProtoReflect()
	field := m.WhichOneof(m.Descriptor().Oneofs().ByName("tool"))
	if field == nil {
		return ""
	}
	return string(field.Name())
}

// Authorize checks one tool call against the caller's current assignment: the run is open, neither
// the workflow nor the profile is revoked, the profile has the tool and its permission, and the
// place of the workflow allows what the call does to another agent, a phase or a step. The caller's
// name and role are not read.
func Authorize(ctx context.Context, tx RowsQuerier, req *linkv1.CallToolRequest) error {
	a, err := ReadAssignment(ctx, tx, req.GetAgentId())
	if err != nil {
		return err
	}
	tool := ToolName(req)
	permission, known := agentactions.Of(tool)
	if err := a.Current(); err != nil {
		// An agent can still leave its handoff and its report after its run ended.
		if a == nil || a.revoked != "" || permission != agentactions.SessionRecord {
			return err
		}
	}
	if architecture := req.GetArchitecture(); architecture != nil {
		if a.Has(agentactions.MapPlan) || a.Has(agentactions.MapRead) && architecture.GetLookup() != nil {
			return nil
		}
		return notAssigned("The profile " + a.Profile.GetName() + " has no permission for the architecture map.")
	}
	if !known || !allows(a.Profile, tool) {
		if known && slices.Contains(a.Profile.GetTools(), tool) {
			return notAssigned("The profile " + a.Profile.GetName() + " has the tool " + tool + " and lacks its permission " + permission + ". The owner can add it to the profile.")
		}
		return notAssigned("The profile " + a.Profile.GetName() + " does not have the tool " + tool + ".")
	}
	if a.RunID == "" {
		return nil
	}
	other := func(agentID string, allowed []string, verb string) error {
		b, err := ReadAssignment(ctx, tx, agentID)
		if err != nil {
			return err
		}
		// An unknown agent keeps the refusal of the tool itself.
		if b == nil || b.RunID == a.RunID && slices.Contains(allowed, b.PlaceID) {
			return nil
		}
		return notAssigned("The workflow does not let the agent " + a.PlaceID + " " + verb + " the agent " + b.PlaceID + ".")
	}
	switch tool {
	case "stop_worker":
		return other(req.GetStopWorker().GetWorkerId(), a.place.GetStarts(), "stop")
	case "answer_worker":
		var worker string
		err := tx.QueryRow(ctx, "SELECT agent_id FROM requests WHERE id = $1", req.GetAnswerWorker().GetRequestId()).Scan(&worker)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return other(worker, a.place.GetStarts(), "answer")
	case "read_worker":
		return other(req.GetReadWorker().GetWorkerId(), a.place.GetResultsFrom(), "read the result of")
	case "assign_task":
		return other(req.GetAssignTask().GetWorkerId(), a.place.GetDelegatesTo(), "give a task to")
	case "move_sprint":
		return a.approvesPhase(ctx, tx, "SELECT phase_id FROM sprints WHERE id = $1", req.GetMoveSprint().GetSprintId())
	case "move_project":
		return a.approvesPhase(ctx, tx, "SELECT phase_id FROM project_stages WHERE project_id = $1", a.run.projectID)
	}
	return nil
}

// BrowserPermit says whether the agent's current assignment has the permission of the browser tab.
func BrowserPermit(ctx context.Context, tx *store.ReadTx, agentID string) (bool, error) {
	a, err := ReadAssignment(ctx, tx, agentID)
	if err != nil || a.Current() != nil {
		return false, err
	}
	return a.Has(agentactions.BrowserUse), nil
}

// approvesPhase checks that the place may move work out of the phase that a record is in.
func (a *Assignment) approvesPhase(ctx context.Context, q Querier, query, id string) error {
	var phase string
	err := q.QueryRow(ctx, query, id).Scan(&phase)
	if errors.Is(err, pgx.ErrNoRows) {
		// The tool refuses the unknown record itself.
		return nil
	}
	if err != nil {
		return err
	}
	if !slices.Contains(a.place.GetApproves(), phase) {
		return notAssigned("The workflow does not let the agent " + a.PlaceID + " approve the step " + phaseName(a.run.workflow, phase) + ".")
	}
	return nil
}

// RefuseTool is Authorize for a caller that sends the refusal itself.
func RefuseTool(ctx context.Context, tx *store.Tx, req *linkv1.CallToolRequest) (*linkv1.ToolRefusal, error) {
	err := Authorize(ctx, tx, req)
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return &linkv1.ToolRefusal{Kind: refusal.Kind, Sentence: refusal.Sentence}, nil
	}
	return nil, err
}
