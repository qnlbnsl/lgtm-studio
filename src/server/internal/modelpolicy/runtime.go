package modelpolicy

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var ErrAssignment = store.NewDomainError("The model assignment is missing, stale, blocked, or incompatible with this process. Start a newly resolved worker.")

// LaunchPolicy exposes only bounded, approved metadata through the contract.
func (s *Service) LaunchPolicy(r *v1.ModelResolution) (*v1.ModelLaunchPolicy, error) {
	if r.GetSelection() == nil || r.Failure != 0 {
		return nil, ErrAssignment
	}
	p := &v1.ModelLaunchPolicy{Version: 1, ResolutionId: r.Id, AttemptId: r.AttemptId, CanonicalModel: r.Selection.CanonicalModel, NormalizedEffort: r.Selection.Effort, RequiredTier: v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD, RequiredCapabilities: slices.Clone(r.RequiredCapabilities), ApprovedPolicyRevision: r.ApprovedPolicyRevision, Placement: proto.CloneOf(r.Placement)}
	if active := s.active.Load(); active != nil {
		for _, profile := range active.profiles {
			if profile.Harness == r.Selection.Harness && profile.ModelId == r.Selection.ModelId {
				p.ContextWindow = profile.ContextWindow
				break
			}
		}
	}
	for _, h := range s.catalog().HarnessModels {
		if h.Harness != r.Selection.Harness || h.ModelID != r.Selection.ModelId {
			continue
		}
		m := &v1.HarnessModelPolicy{Model: proto.CloneOf(r.Selection), PolicyRevision: h.PolicyRevision, ProfileId: h.ProfileID, ProfileRevision: h.ProfileRevision, RequiresInteractive: h.RequiresInteractive, EffortEncodedInModelId: h.EncodedEffort != "", FixedEffortSemantics: effort(h.FixedSemantics)}
		for _, alias := range h.AdapterAliases {
			m.AdapterAliases = append(m.AdapterAliases, &v1.ModelAdapterAlias{AdapterVersion: alias.AdapterVersion, ModelId: alias.ModelID})
		}
		for _, c := range h.Tags {
			m.Capabilities = append(m.Capabilities, v1.ModelCapability(v1.ModelCapability_value["MODEL_CAPABILITY_"+upper(string(c))]))
		}
		for _, e := range h.Efforts {
			m.Efforts = append(m.Efforts, effort(e))
		}
		for _, t := range h.Tiers {
			m.LaunchTiers = append(m.LaunchTiers, v1.ModelLaunchTier(v1.ModelLaunchTier_value["MODEL_LAUNCH_TIER_"+upper(t)]))
		}
		for _, model := range s.catalog().Models {
			if model.Canonical == h.Canonical {
				m.VerifiedAliases = slices.Clone(model.Aliases)
			}
		}
		p.ApprovedModel = m
	}
	if p.ApprovedModel == nil || p.ApprovedModel.PolicyRevision != p.ApprovedPolicyRevision || proto.Size(p) > 2048 {
		return nil, ErrAssignment
	}
	return p, nil
}

// BindAssignment must commit with its start or brief. The immutable resolution never changes.
func (s *Service) BindAssignment(ctx context.Context, tx *store.Tx, agentID, startID string, r *v1.ModelResolution) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	if r.GetSelection() == nil || r.AssignmentId == "" || agentID == "" || startID == "" {
		return ErrAssignment
	}
	var request []byte
	if err := tx.QueryRow(ctx, `SELECT request FROM model_policy_resolutions WHERE id=$1`, r.Id).Scan(&request); err != nil {
		return err
	}
	data, err := proto.Marshal(r)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE model_policy_assignments SET state='completed' WHERE agent_id=$1 AND state='active' AND id<>$2`, agentID, r.AssignmentId); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO model_policy_assignments(id,agent_id,task_id,start_id,resolution_id,resolution,request,state,pair_id) VALUES($1,$2,$3,$4,$5,$6,$7,'active',$8)`, r.AssignmentId, agentID, r.TaskId, startID, r.Id, data, request, r.PairedAssignmentId); err != nil {
		return err
	}
	selection, err := proto.Marshal(&v1.AgentModelSelection{Requested: r})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO model_policy_agent_selections(agent_id,start_id,selection) VALUES($1,$2,$3) ON CONFLICT(agent_id,start_id) DO NOTHING`, agentID, startID, selection)
	if err == nil && r.TaskId != "" && s.taskChanged != nil {
		err = s.taskChanged(ctx, tx, r.TaskId)
	}
	return err
}

func (s *Service) Binding(ctx context.Context, q Querier, agentID string) (*v1.ModelContinuationBinding, error) {
	var data []byte
	var start string
	err := q.QueryRow(ctx, `SELECT resolution,start_id FROM model_policy_assignments WHERE agent_id=$1 AND state='active'`, agentID).Scan(&data, &start)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrAssignment
	}
	if err != nil {
		return nil, err
	}
	r := &v1.ModelResolution{}
	if err = proto.Unmarshal(data, r); err != nil {
		return nil, err
	}
	return &v1.ModelContinuationBinding{RecipientAgentId: agentID, AssignmentId: r.AssignmentId, AssignmentResolutionId: r.Id, ClassificationRevision: r.ClassificationRevision, ActiveLaunchId: start}, nil
}

// ValidateContinuation retains the original selection and authority, but reloads hard policy
// against the exact running placement. Preferences alone cannot replace a granted assignment.
func (s *Service) ValidateContinuation(ctx context.Context, tx *store.Tx, b *v1.ModelContinuationBinding) (*v1.ModelContinuationValidation, error) {
	v, err := s.validateContinuation(ctx, tx, b)
	if err == errVerificationPending || err == errAccountUnavailable {
		return nil, ErrAssignment
	}
	return v, err
}

var (
	errVerificationPending = errors.New("pending verification")
	errAccountUnavailable  = errors.New("account unavailable")
)

func (s *Service) validateContinuation(ctx context.Context, tx *store.Tx, b *v1.ModelContinuationBinding) (*v1.ModelContinuationValidation, error) {
	if err := Lock(ctx, tx); err != nil {
		return nil, err
	}
	if b == nil || b.AssignmentId == "" || b.ActiveLaunchId == "" {
		return nil, ErrAssignment
	}
	var data, request []byte
	var state, start, agent string
	err := tx.QueryRow(ctx, `SELECT resolution,request,state,start_id,agent_id FROM model_policy_assignments WHERE id=$1 FOR UPDATE`, b.AssignmentId).Scan(&data, &request, &state, &start, &agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrAssignment
	}
	if err != nil {
		return nil, err
	}
	r := &v1.ModelResolution{}
	if err = proto.Unmarshal(data, r); err != nil {
		return nil, err
	}
	if state != "active" || start != b.ActiveLaunchId || agent != b.RecipientAgentId || r.Id != b.AssignmentResolutionId || r.ClassificationRevision != b.ClassificationRevision {
		return nil, ErrAssignment
	}
	if err = s.verifiedProcess(ctx, tx, agent, start); err != nil {
		return nil, err
	}
	if err = s.checkProcessBinding(ctx, tx, agent, start, r); err != nil {
		return nil, err
	}
	if err = s.checkAssignmentPair(ctx, tx, r); err != nil {
		return nil, err
	}
	// A blocked task stays with its worker, so its lead can still answer and the worker can still
	// finish it (issue 2568).
	if err = s.checkTaskBinding(ctx, tx, r, agent, "claimed", "blocked"); err != nil {
		return nil, err
	}
	// A post may wait for the original machine to reconnect. The stored binding
	// carries no validation until delivery checks the current placement and policy.
	if s.options.Online != nil && !s.options.Online(r.GetPlacement().GetMachineId()) {
		return nil, errVerificationPending
	}
	var original ResolveRequest
	if err = json.Unmarshal(request, &original); err != nil {
		return nil, err
	}
	if err = s.lockInventory(ctx, tx); err != nil {
		return nil, err
	}
	req, src, err := s.request(ctx, tx, original.Request)
	if err != nil {
		return nil, err
	}
	if req.Key.Kind == md.Reviewer {
		if err = s.ReviewContext(ctx, tx, &req, r.TaskId); err != nil {
			return nil, err
		}
	}
	if err = s.bindPairRequest(ctx, tx, r, &req); err != nil {
		return nil, err
	}
	req.ExactChoice = &md.Rung{ID: r.RungId, Harness: r.Selection.Harness, ModelID: r.Selection.ModelId, Canonical: r.Selection.CanonicalModel, Effort: r.Selection.EffortId, Tier: "standard"}
	// The stored assignment, rather than a caller-supplied identifier, is the authority here.
	req.GrantID = r.Id
	req.TargetMachine = r.Placement.MachineId
	req.TargetSignIn = r.Placement.SignInId
	req.UseConfiguredRunModes = false
	req.RunMode = r.Placement.RunMode
	result, err := s.catalog().Resolve(req)
	if err != nil || result.Selection == nil {
		// Only an intact assignment can wait. A disabled account, an explicit
		// refusal or a new login must not inherit the old process's authority.
		if s.options.Inventory == nil && !strings.HasPrefix(r.Placement.SignInId, "local:") {
			var pending, blocked bool
			err := tx.QueryRow(ctx, `SELECT
 s.registry_id<>'' AND s.enabled AND s.revision<=$3 AND s.document_revision>=$3
 AND coalesce(m.state,'not_checked')<>'signed_out' AND NOT coalesce(m.state='refused' AND m.check_failure=$4,false)
 AND (m.state IS DISTINCT FROM 'works' OR m.session_revision<>s.document_revision
      OR m.description_revision<>s.document_revision OR m.harness_description IS NULL),
 NOT s.enabled OR coalesce(m.state='signed_out' OR (m.state='refused' AND (s.registry_id='' OR m.check_failure=$4)),false)
 FROM sign_ins s LEFT JOIN sign_in_machines m ON m.sign_in_id=s.id AND m.machine_id=$2
 WHERE s.id=$1`, r.Placement.SignInId, r.Placement.MachineId, r.Placement.CredentialRevision, int32(v1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED)).Scan(&pending, &blocked)
			if errors.Is(err, pgx.ErrNoRows) || blocked {
				return nil, errAccountUnavailable
			}
			if err != nil {
				return nil, err
			}
			if pending {
				return nil, errVerificationPending
			}
		}
		return nil, ErrAssignment
	}
	current := placementPB(result.Selection.Placement)
	if !SamePlacement(r.Placement, current) {
		renewed, err := VerifiedSessionRenewal(ctx, tx, r.Selection.Harness, r.Placement, current)
		if err != nil {
			return nil, err
		}
		if !renewed {
			return nil, ErrAssignment
		}
	}
	id, err := store.NewID()
	if err != nil {
		return nil, err
	}
	v := &v1.ModelContinuationValidation{Id: id, Binding: proto.CloneOf(b), CurrentSources: src, OriginalGrantId: r.UserModelGrantId, ReviewExceptionGrantId: r.ReviewExceptionGrantId, ActualPlacement: proto.CloneOf(r.Placement), ValidatedAt: timestamppb.Now()}
	encoded, err := proto.Marshal(v)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO model_policy_continuations(id,assignment_id,evidence) VALUES($1,$2,$3)`, id, b.AssignmentId, encoded)
	return v, err
}

// VerifiedSessionRenewal distinguishes a background refresh from a new login.
// A login advances both revisions. A refresh advances only document_revision.
// Keep the actual process bound to its original launch and observations. Only
// continuity of the same session may use this exception, never a new launch.
func VerifiedSessionRenewal(ctx context.Context, q Querier, harness string, prior, current *v1.ModelPlacement) (bool, error) {
	if prior == nil || current == nil || prior.MachineId != current.MachineId ||
		prior.SignInId != current.SignInId || prior.RunMode != current.RunMode ||
		prior.SignInId == "" || strings.HasPrefix(prior.SignInId, "local:") ||
		prior.CredentialRevision == 0 || current.CredentialRevision <= prior.CredentialRevision {
		return false, nil
	}
	var verified bool
	err := q.QueryRow(ctx, `SELECT EXISTS (
    SELECT 1 FROM sign_ins s JOIN sign_in_machines m ON m.sign_in_id=s.id
    WHERE s.id=$1 AND s.harness=$2 AND s.enabled AND s.registry_id<>'' AND s.sync_session
      AND s.revision>0 AND s.revision<=$3 AND s.document_revision=$4
      AND m.machine_id=$5 AND m.state='works' AND m.session_revision=s.document_revision
      AND m.description_revision=s.document_revision AND m.harness_description IS NOT NULL
)`, prior.SignInId, harness, prior.CredentialRevision, current.CredentialRevision, prior.MachineId).Scan(&verified)
	return verified, err
}

// SamePlacement reports the same machine, account, credential and run mode, whatever the inventory is.
func SamePlacement(a, b *v1.ModelPlacement) bool {
	return a != nil && b != nil && a.MachineId == b.MachineId && a.SignInId == b.SignInId && a.CredentialRevision == b.CredentialRevision && a.RunMode == b.RunMode
}

// VerifiedProcess requires actual observation evidence from this launch, even for idle reuse.
func (s *Service) VerifiedProcess(ctx context.Context, q Querier, agent, start string) error {
	err := s.verifiedProcess(ctx, q, agent, start)
	if err == errVerificationPending {
		return ErrAssignment
	}
	return err
}

func (s *Service) verifiedProcess(ctx context.Context, q Querier, agent, start string) error {
	a, err := s.Selection(ctx, q, agent, start)
	if err != nil {
		return err
	}
	// The runner has not yet identified the process. Its first observation
	// must match before any message can leave the queue.
	if a != nil && !a.ModelDiscrepancy && len(a.Observations) == 0 {
		return errVerificationPending
	}
	if a == nil || a.ModelDiscrepancy || !s.MatchesObservation(a.Requested, a.Observations[len(a.Observations)-1]) {
		return ErrAssignment
	}
	return nil
}

func (s *Service) checkTaskBinding(ctx context.Context, q Querier, r *v1.ModelResolution, agent string, states ...string) error {
	if r.TaskId == "" {
		return nil
	}
	var revision uint64
	var state string
	var holder *string
	err := q.QueryRow(ctx, `SELECT classification_revision,state,holder_agent_id FROM tasks WHERE id=$1`, r.TaskId).Scan(&revision, &state, &holder)
	if err != nil {
		return err
	}
	if revision != r.ClassificationRevision || !slices.Contains(states, state) || holder == nil || *holder != agent {
		return ErrAssignment
	}
	return nil
}

// Observe records every observation. A matching later report cannot clear an earlier block.
func (s *Service) Observe(ctx context.Context, tx *store.Tx, agent, start string, o *v1.ModelObservedSelection) error {
	return s.observe(ctx, tx, agent, start, o, true)
}

// ObserveStartFailure preserves pre-start evidence without confirming a successful launch.
func (s *Service) ObserveStartFailure(ctx context.Context, tx *store.Tx, agent, start string, o *v1.ModelObservedSelection) error {
	return s.observe(ctx, tx, agent, start, o, false)
}

func (s *Service) observe(ctx context.Context, tx *store.Tx, agent, start string, o *v1.ModelObservedSelection, confirm bool) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	var data []byte
	err := tx.QueryRow(ctx, `SELECT selection FROM model_policy_agent_selections WHERE agent_id=$1 AND start_id=$2 FOR UPDATE`, agent, start).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	a := &v1.AgentModelSelection{}
	if err = proto.Unmarshal(data, a); err != nil {
		return err
	}
	r := a.Requested
	if o == nil || proto.Size(o) > 4096 {
		o = &v1.ModelObservedSelection{}
	}
	a.Observations = append(a.Observations, proto.CloneOf(o))
	if len(a.Observations) > 128 {
		a.Observations = append(a.Observations[:1], a.Observations[len(a.Observations)-127:]...)
	}
	if !s.MatchesObservation(r, o) {
		a.ModelDiscrepancy = true
		a.BlockingReason = "The observed model, effort, tier, or account differs from the authorised resolution. A verified new launch and rerun are required."
	}
	data, err = proto.Marshal(a)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE model_policy_agent_selections SET selection=$2 WHERE agent_id=$1 AND start_id=$3`, agent, data, start); err != nil {
		return err
	}
	if err = s.revalidateObservedPair(ctx, tx, r); err != nil {
		return err
	}
	if a.ModelDiscrepancy {
		_, err = tx.Exec(ctx, `UPDATE model_policy_assignments SET state='blocked',blocking_reason=$2 WHERE agent_id=$1 AND start_id=$3 AND state IN ('active','completed')`, agent, a.BlockingReason, start)
		if err != nil {
			return err
		}
		return s.invalidateProcessTasks(ctx, tx, agent, start)
	}
	if confirm {
		return s.ConfirmAttempt(ctx, tx, r.Id, r.AttemptId)
	}
	return nil
}

func (s *Service) MatchesObservation(r *v1.ModelResolution, o *v1.ModelObservedSelection) bool {
	if o == nil || o.ResolutionId != r.Id || !SamePlacement(r.Placement, o.Placement) || o.Selection == nil {
		return false
	}
	a, b := r.Selection, o.Selection
	canonical := ""
	verifiedIdentifier := false
	for _, m := range s.catalog().Models {
		if m.Canonical == b.CanonicalModel || slices.Contains(m.Aliases, b.CanonicalModel) {
			canonical = m.Canonical
			verifiedIdentifier = b.ModelId == m.Canonical || slices.Contains(m.Aliases, b.ModelId)
		}
	}
	if mapped, ok := s.catalog().AdvertisedIdentity(b.Harness, o.AdapterVersion, b.ModelId); ok && mapped.Canonical == canonical {
		verifiedIdentifier = true
	}
	approved := false
	for _, m := range s.catalog().HarnessModels {
		if m.Harness == b.Harness && m.Canonical == canonical && (m.ModelID == b.ModelId || m.ModelID == a.GetModelId() && verifiedIdentifier) {
			approved = true
		}
	}
	return approved && a != nil && a.Harness == b.Harness && canonical == a.CanonicalModel && b.Effort == a.Effort && b.EffortId == a.EffortId && b.LaunchTier == v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD
}

func (s *Service) CheckCompletion(ctx context.Context, tx *store.Tx, agent, task string) error {
	b, err := s.Binding(ctx, tx, agent)
	if err != nil {
		return err
	}
	var data, assignment []byte
	if err = tx.QueryRow(ctx, "SELECT resolution FROM model_policy_assignments WHERE id=$1", b.AssignmentId).Scan(&assignment); err != nil {
		return err
	}
	r := &v1.ModelResolution{}
	if err = proto.Unmarshal(assignment, r); err != nil {
		return err
	}
	if r.TaskId != task {
		return ErrAssignment
	}
	if err = tx.QueryRow(ctx, "SELECT selection FROM model_policy_agent_selections WHERE agent_id=$1 AND start_id=$2", agent, b.ActiveLaunchId).Scan(&data); err != nil {
		return err
	}
	selection := &v1.AgentModelSelection{}
	if err = proto.Unmarshal(data, selection); err != nil {
		return err
	}
	if selection.ModelDiscrepancy || len(selection.Observations) == 0 || !s.MatchesObservation(selection.Requested, selection.Observations[len(selection.Observations)-1]) {
		return ErrAssignment
	}
	_, err = s.ValidateContinuation(ctx, tx, b)
	return err
}

func (s *Service) checkProcessBinding(ctx context.Context, q Querier, agent, start string, r *v1.ModelResolution) error {
	if s.options.ProcessBinding != nil {
		return s.options.ProcessBinding(ctx, q, agent, start, r)
	}
	var actualStart, machine, harness, model, effort, signIn string
	var credential *uint64
	var mode int32
	if err := q.QueryRow(ctx, `SELECT coalesce(start_id,''),machine_id,harness,coalesce(model_id,''),coalesce(effort_id,''),coalesce(sign_in_id,''),sign_in_revision,start_mode FROM agents WHERE id=$1`, agent).Scan(&actualStart, &machine, &harness, &model, &effort, &signIn, &credential, &mode); err != nil {
		return err
	}
	if actualStart != start || machine != r.Placement.MachineId || harness != r.Selection.Harness || model != r.Selection.ModelId || effort != r.Selection.EffortId {
		return ErrAssignment
	}
	if strings.HasPrefix(r.Placement.SignInId, "local:") {
		if signIn != "" {
			return ErrAssignment
		}
	} else if signIn != r.Placement.SignInId || credential == nil || *credential != r.Placement.CredentialRevision {
		return ErrAssignment
	}
	expected := "acp"
	if mode == 2 {
		expected = "interactive"
	}
	if expected != r.Placement.RunMode {
		return ErrAssignment
	}
	return nil
}

func (s *Service) invalidateProcessTasks(ctx context.Context, tx *store.Tx, agent, start string) error {
	rows, err := tx.Query(ctx, "SELECT task_id FROM model_policy_assignments WHERE agent_id=$1 AND start_id=$2 AND task_id<>''", agent, start)
	if err != nil {
		return err
	}
	tasks, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if len(tasks) == 0 {
		return nil
	}
	// Completion and dependency credit is withdrawn in the same serialized write as the report.
	rows, err = tx.Query(ctx, `WITH RECURSIVE affected(id) AS (
 SELECT id FROM tasks WHERE id=ANY($1)
 UNION SELECT t.id FROM tasks t JOIN affected a ON a.id=ANY(t.depends_on) OR t.tests_task_id=a.id OR t.subject_task_id=a.id OR t.paired_build_task_id=a.id
 ) UPDATE tasks SET state='blocked',outcome=NULL,completed_by_agent_id=NULL WHERE id IN(SELECT id FROM affected) AND state<>'dropped' RETURNING id`, tasks)
	if err != nil {
		return err
	}
	changed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if s.taskChanged != nil {
		for _, task := range changed {
			if err := s.taskChanged(ctx, tx, task); err != nil {
				return err
			}
		}
	}
	return nil
}

// Selection returns the preserved launch request and its bounded observation history.
func (s *Service) Selection(ctx context.Context, q Querier, agent, start string) (*v1.AgentModelSelection, error) {
	var data []byte
	err := q.QueryRow(ctx, "SELECT selection FROM model_policy_agent_selections WHERE agent_id=$1 AND ($2='' OR start_id=$2) ORDER BY created_at DESC,start_id DESC LIMIT 1", agent, start).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := &v1.AgentModelSelection{}
	err = proto.Unmarshal(data, out)
	return out, err
}

// TaskResolution returns the latest preserved assignment, including a blocked request.
func (s *Service) TaskResolution(ctx context.Context, q Querier, task string) (*v1.ModelResolution, error) {
	var data []byte
	err := q.QueryRow(ctx, `SELECT resolution FROM model_policy_assignments WHERE task_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1`, task).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := &v1.ModelResolution{}
	err = proto.Unmarshal(data, out)
	return out, err
}

// SetTaskChanged installs the board feed writer before requests are served.
func (s *Service) SetTaskChanged(write func(context.Context, *store.Tx, string) error) {
	s.taskChanged = write
}
