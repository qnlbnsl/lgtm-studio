package teams

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Link authenticates this start. Resolve the assignment afresh on every call,
// including a retry. No Git paths or branch names come from the caller.
func checkoutAssignment(ctx context.Context, tx *store.Tx, machine string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	id := req.GetRepairCheckout().GetWorkerId()
	if id == "" {
		id = req.AgentId
	}
	var folder string
	var roots []string
	g := &linkv1.CheckoutRecovery{}
	err := tx.QueryRow(ctx, `
SELECT a.id,a.branch,a.worktree_path,f.id,f.resolved_path,f.root_commits
FROM agents l JOIN projects p ON p.id=l.project_id
JOIN agents a ON a.project_id=p.id AND a.machine_id=l.machine_id
JOIN repository_folders f ON f.id=coalesce(a.checkout_folder_id,p.folder_id)
 AND f.repository_id=p.repository_id AND f.machine_id=a.machine_id
WHERE l.id=$1 AND l.machine_id=$2 AND l.start_id=$3 AND l.state='working'
 AND l.permission_level>$4 AND l.chat_id IS NULL AND a.chat_id IS NULL
 AND ((l.role='lead' AND p.lead_agent_id=l.id) OR l.role='team_lead')
 AND NOT p.archived AND NOT p.deleted AND p.kind IS DISTINCT FROM 'repository'
 AND a.id=$5 AND (a.id=l.id OR a.started_by_agent_id=l.id)
 AND a.branch IS NOT NULL AND a.worktree_path IS NOT NULL`,
		req.AgentId, machine, req.StartId, int32(webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY), id).Scan(
		&g.AgentId, &g.Branch, &g.WorktreePath, &folder, &g.RepositoryPath, &roots)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: "Only a writable lead can repair its own managed checkout or a direct worker's checkout on this machine. For a shared checkout, use the lead that owns it."}
	}
	if err != nil {
		return nil, err
	}
	g.RepositoryTarget = foldertarget.Attached(folder, roots)
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RepairCheckout{RepairCheckout: &linkv1.RepairCheckoutResult{Assignment: g}}}, nil
}
