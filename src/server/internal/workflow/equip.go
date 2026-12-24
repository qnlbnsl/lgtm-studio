package workflow

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// Equip gives a start what its agent's assignment pinned: the exact tools, and the prompt, which it
// returns. It is the check before every dispatch, of a first start and of a resume. An assignment
// that is revoked or whose step lacks an action refuses the start. An agent whose run ended starts
// again for a conversation, and keeps only the tools that record its session.
func Equip(ctx context.Context, q RowsQuerier, start *linkv1.StartAgent, sprintID string) (string, error) {
	a, err := ReadAssignment(ctx, q, start.GetAgentId())
	if err != nil {
		return "", err
	}
	ended := a != nil && a.RunID != "" && a.run.state != "open" && a.revoked == ""
	if !ended {
		if err := a.CheckNow(ctx, q, sprintID); err != nil {
			return "", err
		}
	}
	if !a.Has(agentactions.RepositoryWrite) && start.GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		return "", notAssigned("The profile " + a.Profile.GetName() + " lacks the permission " + agentactions.RepositoryWrite +
			", so its agent starts only at the read-only level. The owner can add the permission to the profile.")
	}
	start.Tools = slices.DeleteFunc(a.Tools(), func(tool string) bool {
		permission, _ := agentactions.Of(tool)
		return ended && permission != agentactions.SessionRecord ||
			!start.GetMapTools() && permission == agentactions.MapRead
	})
	start.MapTools = start.GetMapTools() && a.Has(agentactions.MapRead) && !ended
	prompt := a.Profile.GetPrompt()
	// A resume, and a project that got another workflow, know the step from the prompt.
	if step := Step(a.run.workflow, a.StepID); step != nil && !ended {
		prompt = cutText(prompt+"\n\nYour step is "+step.GetName()+".\n\n"+step.GetInstructions(), roles.MaxInstructionsBytes-1024)
	}
	return prompt, nil
}

// WritesNothing reports whether the profile of an agent lacks the permission to change files.
func (a *Assignment) WritesNothing() bool { return !a.Has(agentactions.RepositoryWrite) }

// OpeningStep returns the message of the step that an agent works on, or nil.
func OpeningStep(ctx context.Context, q RowsQuerier, agentID string) (*webv1.PhaseSteps, error) {
	a, err := ReadAssignment(ctx, q, agentID)
	if err != nil || a == nil || a.StepID == "" || a.Current() != nil {
		return nil, err
	}
	step := Step(a.run.workflow, a.StepID)
	return &webv1.PhaseSteps{PhaseName: step.GetName(), Text: "Your step is " + step.GetName() + ".\n\n" + step.GetInstructions()}, nil
}

// Public returns the refusal of this part inside an error as the error of a website call, or nil.
func Public(err error) *connect.Error {
	var public *connect.Error
	if errors.As(ownRefusal(err), &public) {
		return public
	}
	return nil
}
