package teams

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func readImportExtras(ctx context.Context, tx *store.Tx, machine string, req *link.CallToolRequest) (*link.CallToolResponse, error) {
	var raw string
	result := &link.ReadImportExtrasResult{}
	err := tx.QueryRow(ctx, `SELECT p.import_extras,p.import_tests_as_you_go,p.import_screens_as_you_go FROM agents a JOIN projects p ON p.id=a.project_id
 WHERE a.id=$1 AND a.machine_id=$2 AND a.start_id=$3 AND a.run_id=$4 AND a.role='lead' AND a.state='working'
 AND p.lead_agent_id=a.id AND p.kind='import' AND NOT p.deleted AND NOT p.archived`, req.AgentId, machine, req.StartId, req.RunId).Scan(&raw, &result.TestsAsYouGo, &result.ScreensAsYouGo)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &agents.WorkerRefusal{Kind: link.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD, Sentence: "Only the active project lead can read its import scope."}
	}
	if err != nil {
		return nil, err
	}
	result.Extras, err = importscope.DecodeExtras(raw)
	if err != nil {
		return nil, err
	}
	return &link.CallToolResponse{Result: &link.CallToolResponse_ReadImportExtras{ReadImportExtras: result}}, nil
}
