package roles

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/changes"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Migrations provides the embedded schema of the role instructions to the store.
// Its table refers to the agents table, so the store applies it after the Agents part.
func Migrations() store.Migrations {
	files, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "roles", Files: files}
}

// Save stores the instructions as those of the agent's start, in the write that stores the start.
// It replaces the instructions of the agent's earlier start. The instructions may carry the
// guardrail text after the role's text (stage 2, part 10, rule 17).
func (i Instructions) Save(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) error {
	if _, ok := fileName(i.Role); (!ok && i.Role != webv1.AgentRole_AGENT_ROLE_EXPLORER) || startID == "" || len(i.Text) > MaxComposedBytes {
		return errInvalidComposition
	}
	_, err := tx.Exec(ctx, `
INSERT INTO role_instructions (agent_id, machine_id, start_id, role, text, sprint_id, role_text)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (agent_id) DO UPDATE
SET machine_id = EXCLUDED.machine_id, start_id = EXCLUDED.start_id, role = EXCLUDED.role, text = EXCLUDED.text, sprint_id = EXCLUDED.sprint_id, role_text = EXCLUDED.role_text`,
		agentID, machineID, startID, int32(i.Role), i.Text, i.Sprint, i.RoleText)
	return err
}

// SprintStart names a start whose role text a sprint may keep.
type SprintStart struct {
	ProjectID string
	Role      webv1.AgentRole
	// AgentID is the agent that starts again, or empty for a new one.
	AgentID string
	// TaskID is the task that the start receives, or empty.
	TaskID string
	// SprintID is the sprint of the assignment, or empty.
	SprintID string
}

// SprintOf returns the sprint whose role text the agent's latest start carries, or empty.
func SprintOf(ctx context.Context, tx *store.Tx, agentID string) (string, error) {
	var sprint string
	err := tx.QueryRow(ctx, "SELECT sprint_id FROM role_instructions WHERE agent_id = $1", agentID).Scan(&sprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return sprint, err
}

// RoleOf returns the role of the agent's latest stored instructions, or false when none exist.
func RoleOf(ctx context.Context, tx *store.Tx, agentID string) (webv1.AgentRole, bool, error) {
	var role int32
	err := tx.QueryRow(ctx, "SELECT role FROM role_instructions WHERE agent_id = $1", agentID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return webv1.AgentRole_AGENT_ROLE_UNSPECIFIED, false, nil
	}
	if err != nil {
		return webv1.AgentRole_AGENT_ROLE_UNSPECIFIED, false, err
	}
	return webv1.AgentRole(role), true, nil
}

// GetStartInstructions answers the call beside the stream for the Link part. Link has checked
// the token, the machine, and that the start is the agent's current one, and it checks the
// returned text against the hash of the start's command.
func GetStartInstructions(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.GetStartInstructionsRequest) (*linkv1.GetStartInstructionsResponse, error) {
	var text string
	err := tx.QueryRow(ctx, `
SELECT text FROM role_instructions
WHERE agent_id = $1 AND start_id = $2 AND machine_id = $3`, req.GetAgentId(), req.GetStartId(), machineID).Scan(&text)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("The start has no stored role instructions."))
	}
	if err != nil {
		return nil, err
	}
	return &linkv1.GetStartInstructionsResponse{Text: text}, changes.Received(ctx, tx, req.GetStartId())
}
