package projects

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A project's machine for new agents and the grants of its leads. Stage 2, part 9, sprint I.
//
// "Runs on" names the machine where new agents of the project start; absent means the lead's
// machine. "Lead may plan" covers the sprints and teams that a lead creates, and "Lead may start
// work" the workers that it starts. A grant is allowed, not allowed, or asked for: a lead without
// the owner's grant asks with the tool ask_owner, and the owner's "Accept" records the grant until
// the owner withdraws it.

// leadSettingsRow is the part of a project's row that holds the settings of sprint I.
type leadSettingsRow struct {
	machine                   *string
	plan, start               int16
	planGranted, startGranted bool
}

// settings returns the project's settings as the contract carries them, or nil while every
// setting of sprint I has its default, so that a project's record stays as it was. The settings
// of sprint B are filled by its own item.
func (r leadSettingsRow) settings() *webv1.ProjectSettings {
	if r == (leadSettingsRow{}) {
		return nil
	}
	settings := &webv1.ProjectSettings{NewAgentsClientId: r.machine}
	if r.plan != 0 || r.planGranted {
		settings.LeadMayPlan = &webv1.LeadGrant{Setting: webv1.LeadGrantSetting(r.plan), Granted: r.planGranted}
	}
	if r.start != 0 || r.startGranted {
		settings.LeadMayStart = &webv1.LeadGrant{Setting: webv1.LeadGrantSetting(r.start), Granted: r.startGranted}
	}
	return settings
}

var errNewAgentsMachine = store.NewDomainError("The machine for new agents was not found.")

// validGrantSetting reports whether a grant's setting is a value of LeadGrantSetting.
func validGrantSetting(grant *webv1.LeadGrant) bool {
	_, known := webv1.LeadGrantSetting_name[int32(grant.GetSetting())]
	return known
}

// SetProjectSettings replaces the settings of a project in one keyed write. It stores the machine
// for new agents and the two grants of sprint I, and the settings of sprint B.
func (s *Service) SetProjectSettings(ctx context.Context, req *connect.Request[webv1.SetProjectSettingsRequest]) (*connect.Response[webv1.SetProjectSettingsResponse], error) {
	msg := req.Msg
	if msg == nil || !projectID.MatchString(msg.ProjectId) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	settings := msg.GetSettings()
	if !validGrantSetting(settings.GetLeadMayPlan()) || !validGrantSetting(settings.GetLeadMayStart()) ||
		settings.NewAgentsClientId != nil && !projectID.MatchString(settings.GetNewAgentsClientId()) ||
		!validProjectSettings(settings) {
		return nil, projectError(connect.CodeInvalidArgument, "The project's settings are invalid.")
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(settings)
	if err != nil {
		return nil, projectError(connect.CodeInvalidArgument, "The project's settings are invalid.")
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceSetProjectSettingsProcedure,
		msg.ProjectId, string(encoded))
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return s.setLeadSettings(ctx, tx, msg.ProjectId, settings)
	})
	if errors.Is(err, errNewAgentsMachine) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errNewAgentsMachine)
	}
	if err != nil {
		return nil, projectSettingsError(err)
	}
	var response webv1.SetProjectSettingsResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, projectError(connect.CodeInternal, messageProjectInternal)
	}
	return connect.NewResponse(&response), nil
}

func (s *Service) setLeadSettings(ctx context.Context, tx *store.Tx, id string, settings *webv1.ProjectSettings) ([]byte, error) {
	var machineID string
	err := tx.QueryRow(ctx, "SELECT machine_id FROM projects WHERE id = $1 AND NOT deleted", id).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errProjectMissing
	}
	if err != nil {
		return nil, err
	}
	// The project's writes hold the lock of its machine. A removed machine has no lock.
	if _, err := s.registry.Lock(ctx, tx, machineID); err != nil && !errors.Is(err, machines.ErrNoMachine) {
		return nil, err
	}
	if settings.NewAgentsClientId != nil {
		machine, err := s.registry.Get(ctx, tx, settings.GetNewAgentsClientId())
		if errors.Is(err, machines.ErrNoMachine) || err == nil && machine.Approval != machines.ApprovalApproved {
			return nil, errNewAgentsMachine
		}
		if err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `
UPDATE projects SET new_agents_machine_id = $2, lead_may_plan = $3, lead_may_plan_granted = $4,
    lead_may_start = $5, lead_may_start_granted = $6
WHERE id = $1`, id, settings.NewAgentsClientId,
		int16(settings.GetLeadMayPlan().GetSetting()), settings.GetLeadMayPlan().GetGranted(),
		int16(settings.GetLeadMayStart().GetSetting()), settings.GetLeadMayStart().GetGranted()); err != nil {
		return nil, err
	}
	// The settings of sprint B. Stage 2, part 9.
	if err := saveProjectSettings(ctx, tx, id, settings); err != nil {
		return nil, err
	}
	return savedProjectReply(ctx, tx, id, func(project *webv1.Project) proto.Message {
		return &webv1.SetProjectSettingsResponse{Project: project}
	})
}

// grantColumns returns the columns of a grant: its setting and whether the owner granted it.
func grantColumns(kind webv1.LeadGrantKind) (string, string, bool) {
	switch kind {
	case webv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN:
		return "lead_may_plan", "lead_may_plan_granted", true
	case webv1.LeadGrantKind_LEAD_GRANT_KIND_START_WORK:
		return "lead_may_start", "lead_may_start_granted", true
	}
	return "", "", false
}

// LeadGrantState is one grant of a project as a lead's tools judge it.
type LeadGrantState struct {
	Setting webv1.LeadGrantSetting
	Granted bool
}

// Allows reports whether the grant lets a lead act now: it is allowed, or it is asked for and the
// owner granted it.
func (g LeadGrantState) Allows() bool {
	switch g.Setting {
	case webv1.LeadGrantSetting_LEAD_GRANT_SETTING_DENIED:
		return false
	case webv1.LeadGrantSetting_LEAD_GRANT_SETTING_ASK:
		return g.Granted
	}
	return true
}

// ReadLeadGrant reads one grant of a project. An unknown project or kind allows.
func ReadLeadGrant(ctx context.Context, q machines.Querier, projectID string, kind webv1.LeadGrantKind) (LeadGrantState, error) {
	setting, granted, ok := grantColumns(kind)
	if !ok {
		return LeadGrantState{}, nil
	}
	var state LeadGrantState
	var value int16
	err := q.QueryRow(ctx, "SELECT "+setting+", "+granted+" FROM projects WHERE id = $1", projectID).Scan(&value, &state.Granted)
	if errors.Is(err, pgx.ErrNoRows) {
		return LeadGrantState{}, nil
	}
	state.Setting = webv1.LeadGrantSetting(value)
	return state, err
}

// RecordLeadGrant records the owner's grant of a project, in the write that accepts the lead's
// request for it, and records the change of the project for its watch.
func RecordLeadGrant(ctx context.Context, tx *store.Tx, projectID string, kind webv1.LeadGrantKind) error {
	_, granted, ok := grantColumns(kind)
	if !ok {
		return nil
	}
	if _, err := tx.Exec(ctx, "UPDATE projects SET "+granted+" = true WHERE id = $1", projectID); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: projectID, Change: store.Saved})
}
