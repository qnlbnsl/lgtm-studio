package workflow

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/projectfolder"
)

// Equip gives a start what its agent's assignment pinned: the tools that the start really offers, and
// the instructions, which it returns. It is the check before every dispatch, of a first start and of a
// resume, and it compares the agent's step with exactly this offer. An assignment that is revoked, or
// whose step needs an action that the offer lacks, refuses the start. An agent whose step or run ended
// starts again for a conversation, and keeps only the closing tools.
func Equip(ctx context.Context, q RowsQuerier, start *linkv1.StartAgent, sprintID string) (string, error) {
	a, err := ReadAssignment(ctx, q, start.GetAgentId())
	if err != nil {
		return "", err
	}
	if !a.ended() {
		if err := a.checkNow(ctx, q, sprintID, start.GetMapTools()); err != nil {
			return "", err
		}
	}
	place := a.startedPlace()
	if only := place.ReadOnly(); only != "" && start.GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		return "", notAssigned(only)
	}
	if _, private := projectfolder.FirstCommit(); !place.reads() && !start.GetGlobalChat() && start.GetFirstCommit() != private {
		return "", notAssigned("The profile " + a.Profile.GetName() + " lacks the permission " + agentactions.RepositoryRead +
			", so its agent gets no folder with the repository's files. The owner can add the permission to the profile.")
	}
	start.Tools = a.Tools(start.GetMapTools())
	if start.GlobalChat && a.Profile.GetId() == ProfileStarterChat {
		if len(start.Tools) != 1 || start.Tools[0] != "propose_starter" {
			return "", notAssigned("The starter conversation needs only the file proposal tool.")
		}
		start.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_STARTER
	}
	start.MapTools = slices.ContainsFunc(start.Tools, func(tool string) bool {
		permission, _ := agentactions.Of(tool)
		return permission == agentactions.MapRead
	})
	prompt := a.Profile.GetPrompt()
	// A resume, and a project that got another workflow, know the step from the prompt.
	if step := Step(a.run.workflow, a.StepID); step != nil && !a.ended() {
		prompt += stepHeading(step)
	}
	return prompt, nil
}

// stepHeading names a step after a profile's prompt. ProfileProblems and stepProblems bound both, so
// that the whole text always fits into a start.
func stepHeading(step *webv1.WorkflowStep) string {
	return "\n\nYour step is " + step.GetName() + ".\n\n" + step.GetInstructions()
}

// startedPlace returns the place of an agent that has an assignment.
func (a *Assignment) startedPlace() *StartedPlace {
	if a == nil || a.RunID == "" {
		p := &StartedPlace{}
		if a != nil {
			p.Profile = a.Profile
		}
		return p
	}
	return startedPlace(a.run.workflow, a.PlaceID, a.Profile)
}

// LevelCeiling returns why an agent works only at the read-only level, or an empty text. A change of a
// running agent's level asks it, also when the owner makes the change.
func LevelCeiling(ctx context.Context, q RowsQuerier, agentID string) (string, error) {
	a, err := ReadAssignment(ctx, q, agentID)
	if err != nil || a == nil {
		return "", err
	}
	return a.startedPlace().ReadOnly(), nil
}

// OpeningStep returns the message of the step that an agent works on, or nil.
func OpeningStep(ctx context.Context, q RowsQuerier, agentID string) (*webv1.PhaseSteps, error) {
	a, err := ReadAssignment(ctx, q, agentID)
	if err != nil || a == nil || a.StepID == "" || a.Current() != nil || a.step.over {
		return nil, err
	}
	step := Step(a.run.workflow, a.StepID)
	return &webv1.PhaseSteps{PhaseName: step.GetName(), Text: strings.TrimSpace(stepHeading(step))}, nil
}

// Public returns the refusal of this part inside an error as the error of a website call, or nil.
func Public(err error) *connect.Error {
	var public *connect.Error
	if errors.As(ownRefusal(err), &public) {
		return public
	}
	return nil
}
