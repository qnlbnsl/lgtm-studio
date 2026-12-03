package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var _ projects.AgentLifecycle = (*Service)(nil)

var errLeadStartBinding = store.NewDomainError("The lead's start could not be bound.")

// CountHeldLeads counts a machine's live leads and final leads still holding a folder.
// The caller holds the machine row lock.
func (s *Service) CountHeldLeads(ctx context.Context, tx *store.Tx, machineID string) (uint32, error) {
	var count uint32
	err := tx.QueryRow(ctx, `
SELECT count(*) FROM agents WHERE machine_id = $1
    AND (state NOT IN ('failed', 'stopped') OR holds_folder)`, machineID).Scan(&count)
	return count, err
}

// CreateLead saves a starting lead and its first user item under the caller's machine lock. It
// chooses the lead's sign-in: the one that lead.SignInId names, or the preferred sign-in of the
// harness on the machine (rule 42). It sets lead.SignInId to the chosen sign-in, and lead.ModelId
// to the sign-in's model for new agents when the lead names no model (rule 11), so that the caller's
// start carries both. Stage 2, part 6.
func (s *Service) CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string) error {
	description, err := requireLeadChoice(ctx, tx, lead)
	if err != nil {
		return err
	}
	signIn, err := s.chooseLeadSignIn(ctx, tx, lead.GetClientId(), lead.GetHarness(), lead.SignInId)
	if err != nil {
		return err
	}
	lead.SignInId = startSignInID(signIn)
	lead.ModelId = signInModel(lead.GetHarness(), description, signIn, lead.ModelId, lead.EffortId)
	var signInRevision *int64
	if signIn != nil {
		signInRevision = &signIn.Revision
	}
	const firstTurn, firstRevision int64 = 1, 1
	_, err = tx.Exec(ctx, `
INSERT INTO agents (
    id, project_id, machine_id, name, harness, model_id, effort_id, permission_level,
    state, holds_folder, last_turn, last_item_number, thread_revision, state_thread_revision, branch,
    sign_in_id, sign_in_revision
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'starting', true, $9, $9, $10, $10, $11, $12, $13)`,
		lead.GetId(), lead.GetProjectId(), lead.GetClientId(), lead.GetName(), lead.GetHarness(),
		lead.ModelId, lead.EffortId, int32(lead.GetPermissionLevel()), firstTurn, firstRevision, lead.Branch,
		lead.SignInId, signInRevision)
	if err != nil {
		return err
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: lead.GetId(), Change: store.Saved}); err != nil {
		return err
	}
	return insertUserItem(ctx, tx, lead.GetId(), firstTurn, firstRevision, goal)
}

// BindLeadStart saves the start command identifier in the same write that created the lead.
func (s *Service) BindLeadStart(ctx context.Context, tx *store.Tx, agentID, startID string) error {
	tag, err := tx.Exec(ctx, `
UPDATE agents SET start_id = $2
WHERE id = $1 AND (start_id IS NULL OR start_id = $2)`, agentID, startID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errLeadStartBinding
	}
	return nil
}

// requireLeadChoice checks the lead's choice against the machine's latest description of its
// harness, and returns that description.
func requireLeadChoice(ctx context.Context, tx *store.Tx, lead *webv1.Agent) (*webv1.HarnessDescription, error) {
	if !leadHarness(lead.GetHarness()) {
		return nil, projects.ErrLeadChoiceUnavailable
	}
	description, err := readLeadHarnessDescription(ctx, tx, lead.GetClientId(), lead.GetHarness())
	if err != nil {
		return nil, err
	}
	if !supportsLeadSelection(lead.GetHarness(), description, lead.GetModelId(), lead.GetEffortId()) {
		return nil, projects.ErrLeadChoiceUnavailable
	}
	return description, nil
}

func readLeadHarnessDescription(ctx context.Context, q machines.Querier, machineID, harness string) (*webv1.HarnessDescription, error) {
	var data []byte
	err := q.QueryRow(ctx, `
SELECT result FROM harness_choices WHERE machine_id = $1 AND harness = $2 AND present`,
		machineID, harness).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var choice webv1.HarnessChoice
	if err := proto.Unmarshal(data, &choice); err != nil {
		return nil, nil
	}
	return choice.GetDescription(), nil
}
