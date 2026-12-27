package teams

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The grants of a project in the lead's tools, and the tool ask_owner. Stage 2, part 9, sprint I.
//
// "Lead may plan" covers plan_sprint and the start of a team lead, and "Lead may start work" the
// start of every other worker. A grant that the project does not allow refuses the tool with
// GRANT_DENIED. A grant that the project asks for, and that the owner has not given, refuses it
// with GRANT_NEEDED, and the lead asks with ask_owner and the grant.

// Asker stores the question of ask_owner. The Requests part implements it.
type Asker interface {
	AskOwner(ctx context.Context, tx *store.Tx, machineID, agentID string, req *linkv1.AskOwnerRequest) (*linkv1.AskOwnerResult, error)
}

// LeadGrantReader reads one grant of a project. The application wires it to the Projects part.
type LeadGrantReader func(ctx context.Context, q machines.Querier, projectID string, kind webv1.LeadGrantKind) (projects.LeadGrantState, error)

// SetRequests installs the Requests part, which answers ask_owner. Call it once, before the
// server serves. Without it, ask_owner answers that the Requests part is not installed.
func (p *Part) SetRequests(asks Asker) {
	parts := p.parts()
	parts.asks = asks
	p.workers = parts
}

// SetLeadGrants installs the reader of a project's grants. Call it once, before the server serves.
// Without it, every lead may plan and start work.
func (p *Part) SetLeadGrants(read LeadGrantReader) {
	parts := p.parts()
	parts.grants = read
	p.workers = parts
}

var errRequestsMissing = errors.New("The Requests part is not installed.")

// askOwner answers ask_owner of any working agent with tools.
func (p *Part) askOwner(ctx context.Context, tx *store.Tx, machineID, callerID string, req *linkv1.AskOwnerRequest) (*linkv1.CallToolResponse, error) {
	asks := p.parts().asks
	if asks == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errRequestsMissing)
	}
	if _, err := agents.CheckToolAgent(ctx, tx, machineID, callerID); err != nil {
		return nil, err
	}
	result, err := asks.AskOwner(ctx, tx, machineID, callerID, req)
	if err != nil {
		return nil, err
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_AskOwner{AskOwner: result}}, nil
}

// grantNames names a grant for the lead, as ask_owner takes it.
var grantNames = map[webv1.LeadGrantKind]string{
	webv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN:       "plan",
	webv1.LeadGrantKind_LEAD_GRANT_KIND_START_WORK: "start work",
}

// checkLeadGrant refuses a lead's tool that a grant of its project does not let it use now.
func (p *Part) checkLeadGrant(ctx context.Context, tx *store.Tx, leadID string, kind webv1.LeadGrantKind) error {
	read := p.parts().grants
	if read == nil {
		return nil
	}
	var projectID string
	if err := tx.QueryRow(ctx, "SELECT project_id FROM agents WHERE id = $1", leadID).Scan(&projectID); err != nil {
		return err
	}
	state, err := read(ctx, tx, projectID, kind)
	if err != nil || state.Allows() {
		return err
	}
	if state.Setting == webv1.LeadGrantSetting_LEAD_GRANT_SETTING_DENIED {
		return &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GRANT_DENIED,
			Sentence: "The owner's grant to " + grantNames[kind] + " is off for this project. The workflow is not what refuses. The owner can change the grant in the project's settings."}
	}
	var importTeam bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE id=$1 AND import_request_id IS NOT NULL AND lead_agent_id<>$2)", projectID, leadID).Scan(&importTeam); err != nil {
		return err
	}
	if importTeam {
		return &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GRANT_NEEDED, Sentence: "Post the missing grant to your import lead with a reply needed. Only that lead can request the grant to " + grantNames[kind] + "."}
	}
	return &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GRANT_NEEDED,
		Sentence: "The owner must grant this first, whatever the workflow allows. Ask with ask_owner and the grant to " + grantNames[kind] + "."}
}

// startGrant returns the owner's grant that a start needs besides the workflow. The start of an agent
// that starts others makes a team, and needs the grant to plan. Every other start needs the grant to
// start work. The kind comes from the place in the workflow, for every profile alike.
func startGrant(request *linkv1.StartWorkerRequest) webv1.LeadGrantKind {
	if request.GetRole() == linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD {
		return webv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN
	}
	return webv1.LeadGrantKind_LEAD_GRANT_KIND_START_WORK
}
