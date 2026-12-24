package workflow

import (
	"slices"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// KindOf returns what the agent of a place is in the records of the server: the project's lead for the
// first place, the lead of a team for a place that starts others, and otherwise the work that the place
// states. It chooses the list of models, the kind of board task and the team that the agent belongs to.
// The profile's label is not read, and the kind grants nothing: Authorize decides every call.
func KindOf(w *webv1.Workflow, id string) webv1.AgentRole {
	place := Place(w, id)
	switch {
	case place == nil:
		return webv1.AgentRole_AGENT_ROLE_UNSPECIFIED
	case place == w.GetAgents()[0]:
		return webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD
	}
	return kindOfWorker(place)
}

// kindOfWorker is KindOf for an agent beside the project's lead. A later step, or another attempt, of
// the first place starts such an agent.
func kindOfWorker(place *webv1.WorkflowAgent) webv1.AgentRole {
	if len(place.GetStarts()) > 0 {
		return webv1.AgentRole_AGENT_ROLE_TEAM_LEAD
	}
	switch place.GetWork() {
	case webv1.AgentWork_AGENT_WORK_TESTS:
		return webv1.AgentRole_AGENT_ROLE_TEST_WRITER
	case webv1.AgentWork_AGENT_WORK_REVIEW:
		return webv1.AgentRole_AGENT_ROLE_REVIEWER
	case webv1.AgentWork_AGENT_WORK_EXPLORE:
		return webv1.AgentRole_AGENT_ROLE_EXPLORER
	}
	return webv1.AgentRole_AGENT_ROLE_BUILDER
}

// StartedPlace is the place of an agent that is about to start.
type StartedPlace struct {
	ID      string
	Kind    webv1.AgentRole
	Folder  webv1.AgentFolder
	Area    webv1.ModelWorkArea
	Profile *webv1.AgentProfile
}

func startedPlace(w *webv1.Workflow, id string, profile *webv1.AgentProfile) *StartedPlace {
	place := Place(w, id)
	return &StartedPlace{ID: id, Kind: kindOfWorker(place), Folder: place.GetFolder(), Area: place.GetWorkArea(), Profile: profile}
}

// ReadOnly returns why the agents of a place start only at the read-only level, or an empty text.
func (p *StartedPlace) ReadOnly() string {
	switch {
	case p == nil:
		return ""
	case p.Folder == webv1.AgentFolder_AGENT_FOLDER_LEAD_READ_ONLY:
		return "The workflow gives the agent " + p.ID + " its lead's checkout at the read-only level."
	case !slices.Contains(p.Profile.GetPermissions(), agentactions.RepositoryWrite):
		return "The profile " + p.Profile.GetName() + " lacks the permission " + agentactions.RepositoryWrite + ", so its agents start only at the read-only level."
	}
	return ""
}
