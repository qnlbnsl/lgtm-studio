package workflow

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// lookupTools are the tools that send each lookup of the architecture map. The dedicated agent and
// the agents of a team have tools of their own for the same lookup.
var lookupTools = map[linkv1.ArchitectureLookupKind][]string{
	linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW: {"architecture_overview"},
	linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND:     {"architecture_find", "map_find"},
	linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_SHOW:     {"architecture_show", "map_show"},
	linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_PATH:     {"architecture_path", "map_path"},
	linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FILES:    {"architecture_files"},
}

// ToolNames returns the tools that send a request. The architecture tools share one request, whose
// action names the tool. A request without a known action has none.
func ToolNames(req *linkv1.CallToolRequest) []string {
	if name := agentactions.UIListTool(req.GetOpenpencil()); name != "" {
		return []string{name}
	}
	if architecture := req.GetArchitecture(); architecture != nil {
		if lookup := architecture.GetLookup(); lookup != nil {
			return lookupTools[lookup.GetKind()]
		}
		if name := setField(architecture.ProtoReflect(), "action"); name != "" {
			return []string{"architecture_" + name}
		}
		return nil
	}
	if name := setField(req.ProtoReflect(), "tool"); name != "" {
		return []string{name}
	}
	return nil
}

func setField(m protoreflect.Message, oneof protoreflect.Name) string {
	field := m.WhichOneof(m.Descriptor().Oneofs().ByName(oneof))
	if field == nil {
		return ""
	}
	return string(field.Name())
}

// permit is the one rule for what an agent may use: its assignment and its attempt hold now, and its
// profile names the tool and has the tool's permission. It returns the first of the tools that the
// profile gives. Acts lists the exceptions.
func (a *Assignment) permit(tools ...string) (string, error) {
	closing := len(tools) == 1 && slices.Contains(closingTools, tools[0])
	if err := a.Acts(); err != nil && !(closing && a.ended()) {
		return "", err
	}
	for _, tool := range tools {
		if allows(a.Profile, tool) {
			return tool, nil
		}
	}
	for _, tool := range tools {
		if permission, known := agentactions.Of(tool); known && slices.Contains(a.Profile.GetTools(), tool) {
			return "", notAssigned("The profile " + a.Profile.GetName() + " has the tool " + tool + " and lacks its permission" + lacksPermission(a.Profile, permission, ""))
		}
	}
	if len(tools) == 0 {
		return "", notAssigned("The call names no tool that Studio knows.")
	}
	return "", notAssigned("The profile " + a.Profile.GetName() + " does not have the tool " + tools[0] + ".")
}

// Authorize checks one tool call against the caller's current assignment: the run is open, neither
// the workflow nor the profile is revoked, the caller's attempt is the one that works now, the profile
// has the tool and its permission, and the place of the workflow allows what the call does to another
// agent, a phase or a step. It holds the lock of the run until the end of the write. The caller's name
// and role are not read.
func Authorize(ctx context.Context, tx *store.Tx, req *linkv1.CallToolRequest) error {
	a, err := lockedAssignment(ctx, tx, req.GetAgentId())
	if err != nil {
		return err
	}
	tool, err := a.permit(ToolNames(req)...)
	if err != nil {
		return err
	}
	other := func(agentID string, allowed func(place string) error) error {
		b, err := ReadAssignment(ctx, tx, agentID)
		if err != nil {
			return err
		}
		if b == nil {
			return notAssigned("The agent that the call names has no current assignment in a workflow.")
		}
		if b.RunID != a.RunID {
			return notAssigned("The agent that the call names is not in this agent's run.")
		}
		return allowed(b.PlaceID)
	}
	starts := func(verb string) func(string) error {
		return func(place string) error {
			if a.Starts(place) {
				return nil
			}
			return notAssigned("The workflow does not let the agent " + a.PlaceID + " " + verb + " the agent " + place + ".")
		}
	}
	switch tool {
	case "stop_worker":
		return other(req.GetStopWorker().GetWorkerId(), starts("stop"))
	case "repair_checkout":
		if worker := req.GetRepairCheckout().GetWorkerId(); worker != "" && worker != a.AgentID {
			return other(worker, starts("repair the checkout of"))
		}
	case "answer_worker":
		var worker string
		err := tx.QueryRow(ctx, "SELECT agent_id FROM requests WHERE id = $1", req.GetAnswerWorker().GetRequestId()).Scan(&worker)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return other(worker, starts("answer"))
	case "read_worker":
		return other(req.GetReadWorker().GetWorkerId(), func(place string) error {
			if readsResults(a.place, place) {
				return nil
			}
			return notAssigned("The workflow does not let the agent " + a.PlaceID + " read the result of the agent " + place + ".")
		})
	case "assign_task":
		return other(req.GetAssignTask().GetWorkerId(), a.delegates)
	case "move_sprint":
		return a.approvesPhase(ctx, tx, "SELECT phase_id FROM sprints WHERE id = $1", req.GetMoveSprint().GetSprintId())
	case "move_project":
		return a.approvesPhase(ctx, tx, "SELECT phase_id FROM project_stages WHERE project_id = $1", a.run.projectID)
	}
	return nil
}

// BrowserPermit says whether the agent's current assignment gives it the browser tab.
func BrowserPermit(ctx context.Context, tx *store.ReadTx, agentID string) (bool, error) {
	a, err := ReadAssignment(ctx, tx, agentID)
	if err != nil {
		return false, err
	}
	_, refused := a.permit("browser_tab")
	return refused == nil, nil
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
