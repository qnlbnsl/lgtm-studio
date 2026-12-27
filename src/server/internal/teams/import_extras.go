package teams

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func readImportExtras(ctx context.Context, tx *store.Tx, machine string, req *link.CallToolRequest) (*link.CallToolResponse, error) {
	var raw, inventory, head, project string
	var data []byte
	result := &link.ReadImportExtrasResult{}
	err := tx.QueryRow(ctx, `SELECT p.id,p.import_session,p.import_extras_inventory,coalesce(p.import_start_commit,''),p.import_extras,
 EXISTS (SELECT 1 FROM import_options o WHERE o.project_id=p.id AND o.test_definition<>'')
 FROM agents a JOIN projects p ON p.id=a.project_id
 WHERE a.id=$1 AND a.machine_id=$2 AND a.start_id=$3 AND a.run_id=$4 AND a.role='lead' AND a.state='working'
 AND p.lead_agent_id=a.id AND p.kind='import' AND NOT p.deleted AND NOT p.archived`, req.AgentId, machine, req.StartId, req.RunId).Scan(&project, &data, &inventory, &head, &raw, &result.TestingCandidate)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &agents.WorkerRefusal{Kind: link.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD, Sentence: "Only the active project lead can read its import scope."}
	}
	if err != nil {
		return nil, err
	}
	result.PreviewFailure, err = previews.ImportFailure(ctx, tx, project)
	if err != nil {
		return nil, err
	}
	if len(data) > 0 {
		session := new(link.ImportSession)
		if err := proto.Unmarshal(data, session); err != nil {
			return nil, err
		}
		result.Remaining = session.Remaining
	}
	result.Inventory = importscope.PinnedInventory(inventory, head)
	if result.Extras, err = importscope.DecodeExtras(raw); err != nil {
		return nil, err
	}
	if err = importscope.ResolveAgents(ctx, tx, project, result.Extras); err != nil {
		return nil, err
	}
	response := &link.CallToolResponse{Result: &link.CallToolResponse_ReadImportExtras{ReadImportExtras: result}}
	// A bounded scan plus estimates and the saved cells can exceed one
	// tool reply. Keep the path mapping before Finish and the decision after.
	if result.Inventory != nil && proto.Size(response) > 64<<10 {
		result.Inventory.Estimates = nil
		if result.Extras != nil && proto.Size(response) > 64<<10 {
			result.Inventory = nil
		}
	}
	return response, nil
}
