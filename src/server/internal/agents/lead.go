package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

var _ projects.AgentLifecycle = (*Service)(nil)

var errLeadStartBinding = store.NewDomainError("The lead's start could not be bound.")

// CountHeldLeads counts a machine's live leads and final leads still holding a folder. The lead of a
// project whose first start waits for a place holds none.
// The caller holds the machine row lock.
func (s *Service) CountHeldLeads(ctx context.Context, tx *store.Tx, machineID string) (uint32, error) {
	var count uint32
	err := tx.QueryRow(ctx, `
SELECT count(*) FROM agents WHERE machine_id = $1
    AND (state NOT IN ('failed', 'stopped') AND start_id IS NOT NULL OR holds_folder)`, machineID).Scan(&count)
	return count, err
}

type leadChoiceSelected struct{}

// WithSelectedLeadChoice marks a context where the repository agent already supplies one
// registry candidate, at its requested complexity.
func WithSelectedLeadChoice(ctx context.Context) context.Context {
	return context.WithValue(ctx, leadChoiceSelected{}, true)
}

// CreateLead saves a starting lead and its first user item under the caller's machine lock. The
// item holds the goal, and the steps of the phase that the lead hears after it, when there are any,
// apart from the goal (issue 1967).
// It returns the selected model, effort and sign-in in lead. The lead runs in lead.RunMode when
// it is set, and otherwise in the saved run mode of the harness (rule 7 of the interactive parity
// design). The interactive mode needs a machine that proves it (rule 8).
func (s *Service) CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string, steps *webv1.PhaseSteps) error {
	c := conversation{role: "lead"}
	c.ownerSignIn, c.ownerDefault = projects.OwnerHarnessDefault(ctx)
	return s.createConversation(ctx, tx, lead, goal, steps, c)
}

type conversation struct {
	role                    string
	chatID, opening, parent *string
	ownerDefault            bool
	// ownerSignIn is the account that the owner picked for a lead with ownerDefault.
	ownerSignIn string
}

// A chat shares start validation and accounting with a lead. It has its own
// identity from the first insert, so the unique project lead never changes.
func (s *Service) createConversation(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string, steps *webv1.PhaseSteps, c conversation) error {
	var err error
	var signInRevision *int64
	var ownerModel, ownerEffort *string
	var mode webv1.RunMode
	if c.ownerDefault {
		ownerModel, ownerEffort = lead.ModelId, lead.EffortId
	}
	if projects.LeadHasNoModelYet(ctx) {
		// RefreshWaitingLead chooses the model, the account and the run mode when the machine has answered.
		mode, signInRevision = modeACP, new(int64)
	} else if c.ownerDefault {
		account, err := s.chooseLeadSignIn(ctx, tx, lead.RunnerId, lead.Harness, lead.SignInId)
		if err != nil {
			return err
		}
		if account == nil || account.ID != lead.GetSignInId() || account.Revision <= 0 {
			return projects.ErrLeadSignInUnavailable
		}
		description, err := readOwnerHarnessDescription(ctx, tx, lead.RunnerId, lead.Harness, account.ID)
		if err != nil {
			return err
		}
		// ownerModel keeps the name that the owner chose. Only the start carries the account's name.
		lead.ModelId = s.offeredModel(lead.Harness, description, lead.ModelId)
		if !supportsLeadSelection(lead.Harness, description, lead.GetModelId(), lead.GetEffortId()) {
			return s.leadUnavailable(ctx, tx, lead.RunnerId, lead.Harness, account.ID, description, nil, false)
		}
		if !selection.LevelsOf(description).Offers(lead.PermissionLevel) {
			return selection.ErrLevelNotOffered
		}
		mode = modeACP
		signInRevision = &account.Revision
	} else if s.modelPolicy != nil {
		r := lead.GetModelSelection().GetRequested()
		if r.GetSelection() == nil {
			return projects.ErrLeadChoiceUnavailable
		}
		mode = modeACP
		if r.Placement.RunMode == "interactive" {
			mode = modeInteractive
		}
		if lead.SignInId != nil {
			revision := int64(r.Placement.CredentialRevision)
			signInRevision = &revision
		}
	} else {
		if !leadHarness(lead.GetHarness()) {
			return projects.ErrLeadChoiceUnavailable
		}
		signIn, err := s.chooseLeadSignIn(ctx, tx, lead.GetRunnerId(), lead.GetHarness(), lead.SignInId)
		if err != nil {
			return err
		}
		if lead.GetHarness() == "claude" && signIn == nil {
			return projects.ErrLeadChoiceUnavailable
		}
		lead.SignInId = startSignInID(signIn)
		description, err := readStartHarnessDescription(ctx, tx, lead.GetRunnerId(), lead.GetHarness(), lead.GetSignInId())
		if err != nil {
			return err
		}
		if !supportsLeadSelection(lead.GetHarness(), description, "", "") {
			return projects.ErrLeadChoiceUnavailable
		}
		candidates := []selection.Candidate{{Harness: lead.GetHarness(), Model: lead.GetModelId(), Effort: lead.GetEffortId()}}
		if ctx.Value(leadChoiceSelected{}) == nil {
			candidates = selection.Shipped().StartCandidates(lead.GetHarness(), "lead", linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, lead.ModelId, lead.EffortId)
		}
		supports := func(model, effort string) bool {
			return supportsLeadSelection(lead.GetHarness(), description, model, effort)
		}
		found := false
		for _, candidate := range candidates {
			choice := resolveLaunchDefaults(candidate, description, supports)
			if supports(choice.Model, choice.Effort) {
				lead.ModelId, lead.EffortId = optionalChoice(choice.Model), optionalChoice(choice.Effort)
				found = true
				break
			}
		}
		if !found {
			return projects.ErrLeadChoiceUnavailable
		}
		if signIn != nil {
			signInRevision = &signIn.Revision
		}
		mode, err = leadRunMode(ctx, tx, lead.GetRunnerId(), lead.GetHarness(), lead.GetRunMode())
		if err != nil {
			if errors.Is(err, harnesssettings.ErrInteractiveUnavailable) {
				return projects.ErrLeadInteractiveUnavailable
			}
			return err
		}
	}
	lead.RunMode = webv1.RunMode_RUN_MODE_UNSPECIFIED
	if mode == modeInteractive {
		lead.RunMode = mode
	}
	const firstTurn, firstRevision int64 = 1, 1
	_, err = tx.Exec(ctx, `
INSERT INTO agents (
    id, project_id, machine_id, name, harness, model_id, effort_id, permission_level,
    state, holds_folder, last_turn, last_item_number, thread_revision, state_thread_revision, branch,
    sign_in_id, sign_in_revision, owner_harness_default, role, chat_id, chat_opening, started_by_agent_id,
    owner_model_id, owner_effort_id, owner_sign_in_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'starting', true, $9, $9, $10, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, nullif($21, ''))`,
		lead.GetId(), lead.GetProjectId(), lead.GetRunnerId(), lead.GetName(), lead.GetHarness(),
		lead.ModelId, lead.EffortId, int32(lead.GetPermissionLevel()), firstTurn, firstRevision, lead.Branch,
		lead.SignInId, signInRevision, c.ownerDefault, c.role, c.chatID, c.opening, c.parent, ownerModel, ownerEffort, c.ownerSignIn)
	if err != nil {
		return err
	}
	if lead.ModelSelection != nil {
		data, e := proto.Marshal(lead.ModelSelection)
		if e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, "UPDATE agents SET model_selection=$2 WHERE id=$1", lead.Id, data); e != nil {
			return e
		}
	}
	if err := saveInitialRunMode(ctx, tx, lead.GetId(), mode); err != nil {
		return err
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: lead.GetId(), Change: store.Saved}); err != nil {
		return err
	}
	return insertUserItem(ctx, tx, lead.GetId(), firstTurn, firstRevision, goal, steps)
}

// BindLeadStart saves the start command identifier in the same write that created the lead, and
// binds the lead's goal to that start.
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
	if s.modelPolicy != nil {
		var data []byte
		if err := tx.QueryRow(ctx, "SELECT model_selection FROM agents WHERE id=$1", agentID).Scan(&data); err != nil {
			return err
		}
		if len(data) > 0 {
			selection := &webv1.AgentModelSelection{}
			if err := proto.Unmarshal(data, selection); err != nil {
				return err
			}
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM model_policy_assignments WHERE agent_id=$1 AND start_id=$2)", agentID, startID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				if err := s.modelPolicy.BindAssignment(ctx, tx, agentID, startID, selection.Requested); err != nil {
					return err
				}
			}
			if err := s.syncModelSelection(ctx, tx, agentID, startID); err != nil {
				return err
			}
		}
	}
	// A promoted lead opens after the repository chat. Only its new goal belongs to this start.
	_, err = tx.Exec(ctx, `
UPDATE thread_items SET start_id = $2 WHERE agent_id = $1 AND kind = 'user' AND start_id IS NULL
    AND number = (SELECT start_turn FROM agents WHERE id = $1)`, agentID, startID)
	return err
}

// Read the capabilities obtained with the exact account revision of this launch.
func readOwnerHarnessDescription(ctx context.Context, q machines.Querier, machineID, harness, signInID string) (*webv1.HarnessDescription, error) {
	var data []byte
	err := q.QueryRow(ctx, `SELECT m.harness_description FROM sign_ins s JOIN sign_in_machines m ON m.sign_in_id=s.id WHERE m.machine_id=$1 AND s.harness=$2 AND s.id=$3 AND s.enabled AND m.state='works' AND m.session_revision=s.document_revision AND s.document_revision>0 AND m.description_revision=s.document_revision`, machineID, harness, signInID).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && len(data) == 0 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var desc webv1.HarnessDescription
	if err = proto.Unmarshal(data, &desc); err != nil {
		return nil, err
	}
	return &desc, nil
}

func readStartHarnessDescription(ctx context.Context, q machines.Querier, machineID, harness, signInID string) (*webv1.HarnessDescription, error) {
	if harness == "claude" && signInID == "" {
		return nil, nil
	}
	if harness != "antigravity" || signInID == "" {
		return readLeadHarnessDescription(ctx, q, machineID, harness)
	}
	return readAccountHarnessDescription(ctx, q, machineID, harness, signInID)
}

// Use the same account inventory as the model resolver. A different
// account's machine-wide description may even report that it is signed out.
func readResolvedHarnessDescription(ctx context.Context, q machines.Querier, machineID, harness, signInID string) (*webv1.HarnessDescription, error) {
	if signInID != "" {
		desc, err := readAccountHarnessDescription(ctx, q, machineID, harness, signInID)
		if err != nil || desc != nil || harness == "antigravity" {
			return desc, err
		}
	}
	// A local login or an older machine-wide check can supply the choice
	// only if the resolver has already approved that placement.
	return readStartHarnessDescription(ctx, q, machineID, harness, signInID)
}

func readAccountHarnessDescription(ctx context.Context, q machines.Querier, machineID, harness, signInID string) (*webv1.HarnessDescription, error) {
	var data []byte
	err := q.QueryRow(ctx, `
SELECT harness_description FROM sign_in_machines
WHERE sign_in_id = $1 AND machine_id = $2 AND harness = $3 AND state IN ('not_checked', 'works')`,
		signInID, machineID, harness).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && len(data) == 0) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var description webv1.HarnessDescription
	if err := proto.Unmarshal(data, &description); err != nil {
		return nil, err
	}
	return &description, nil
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
