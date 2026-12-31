package workflow

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/projectfolder"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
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
	readOnly := start.GetPermissionLevel() == linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	if !a.ended() {
		if err := a.checkNow(ctx, q, sprintID, start.GetMapTools(), readOnly); err != nil {
			return "", err
		}
	}
	place := a.startedPlace()
	if only := place.ReadOnly(); only != "" && !readOnly {
		return "", notAssigned(only)
	}
	if _, private := projectfolder.FirstCommit(); !start.GetGlobalChat() && start.GetFirstCommit() != private {
		if err := place.checkReads(); err != nil {
			return "", err
		}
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
	prompt := a.launchPrompt()
	// A resume, and a project that got another workflow, know the step from the prompt.
	if step := Step(a.run.workflow, a.StepID); step != nil && !a.ended() {
		prompt += stepHeading(step)
	}
	return prompt, nil
}

// Paused built-in imports keep their assignments, tools, grants and step.
// Refresh the operating instructions for the changed Studio tools on resume.
// A saved owner or repository profile always retains its pinned instructions.
func (a *Assignment) launchPrompt() string {
	if a.profileScope == "shipped" && a.run.scope == "shipped" && a.run.workflowID == RepositoryImport {
		switch id := a.Profile.GetId(); id {
		case "import-lead", "import-team-lead", "import-builder", "import-reviewer":
			return shippedProfile(id).GetPrompt()
		}
	}
	return a.Profile.GetPrompt()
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

// FitLevel returns the level that an agent works at with its assignment: the level that it was given, or
// read-only when its profile or its place permits no more. It keeps the given level in that case, because
// the agents that this one starts can be allowed more than it is.
func FitLevel(ctx context.Context, tx *store.Tx, agentID string, level webv1.PermissionLevel) (webv1.PermissionLevel, error) {
	only, err := LevelCeiling(ctx, tx, agentID)
	if err != nil {
		return 0, err
	}
	var granted *int32
	err = tx.QueryRow(ctx, "SELECT granted_level FROM workflow_assignments WHERE agent_id = $1", agentID).Scan(&granted)
	if errors.Is(err, pgx.ErrNoRows) {
		return level, nil
	}
	if err != nil {
		return 0, err
	}
	if granted != nil {
		// Another workflow can give the agent a place that permits the whole level again.
		level = max(level, webv1.PermissionLevel(*granted))
	}
	granted = nil
	if only != "" && level > webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		granted, level = new(int32(level)), webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	}
	_, err = tx.Exec(ctx, "UPDATE workflow_assignments SET granted_level = $2 WHERE agent_id = $1", agentID, granted)
	return level, err
}

// LimitGrant lowers the level that an agent below its given level passes on, when the owner lowers it.
func LimitGrant(ctx context.Context, tx *store.Tx, agentID string, level webv1.PermissionLevel) error {
	_, err := tx.Exec(ctx, "UPDATE workflow_assignments SET granted_level = $2 WHERE agent_id = $1 AND granted_level > $2", agentID, int32(level))
	return err
}

// GivenLevel returns the level that an agent was given, which is above its own level when its profile or
// its place permits it only to read.
func GivenLevel(ctx context.Context, q Querier, agentID string, own webv1.PermissionLevel) (webv1.PermissionLevel, error) {
	var given *int32
	err := q.QueryRow(ctx, "SELECT granted_level FROM workflow_assignments WHERE agent_id = $1", agentID).Scan(&given)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && given == nil {
		return own, nil
	}
	if err != nil {
		return 0, err
	}
	return webv1.PermissionLevel(*given), nil
}

// PassedLevel is the level that the agent of the table alias passes on to the agents that it starts.
func PassedLevel(agent string) string {
	return "coalesce((SELECT w.granted_level FROM workflow_assignments w WHERE w.agent_id = " + agent + ".id), least(" +
		agent + ".permission_level, " + agent + ".requested_level))"
}

// OpeningStep returns the message of the step that an agent works on, or nil.
func OpeningStep(ctx context.Context, q RowsQuerier, agentID string) (*webv1.PhaseSteps, error) {
	a, err := ReadAssignment(ctx, q, agentID)
	if err != nil || a == nil || a.StepID == "" || a.Current() != nil || a.step.over {
		return nil, err
	}
	return openingStep(ctx, q, a.run, Step(a.run.workflow, a.StepID))
}

// openingStep is the message of a step for an agent that knows the goal already.
func openingStep(ctx context.Context, q RowsQuerier, r run, step *webv1.WorkflowStep) (*webv1.PhaseSteps, error) {
	above, err := asked(ctx, q, r, len(step.GetAfter()) == 0)
	return &webv1.PhaseSteps{PhaseName: step.GetName(), Text: strings.TrimSpace(stepHeading(step)) + above}, err
}

// Public returns the refusal of this part inside an error as the error of a website call, or nil.
func Public(err error) *connect.Error {
	var public *connect.Error
	if errors.As(ownRefusal(err), &public) {
		return public
	}
	return nil
}
