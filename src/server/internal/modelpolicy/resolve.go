package modelpolicy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

// ResolveRequest is supplied by trusted server assignment code, never decoded from agent input.
// Task and project relationships are reloaded before policy selection. Saved task classifications
// and pair reservations are derived by TaskRequest and the assignment integration.
type ResolveRequest struct {
	RetryOf                                                     string
	Request                                                     md.Request
	LaunchID, AttemptID                                         string
	TaskID, AssignmentID, PairedAssignmentID, ReviewedSubjectID string
	ClassificationRevision                                      uint64
	PairedTaskID                                                string
	ComplexityReason                                            string
	// OwnerSignIn is the account that the owner picked for the agent. It stays when a resume resolves the
	// request again, and it is empty when Studio chose the account of TargetSignIn.
	OwnerSignIn string `json:",omitempty"`
	// Only a restart of an already blocked holder can dispatch while blocked.
	ResumeBlocked bool `json:",omitempty"`
}

// ResolveInTx persists one immutable selection or refusal and its fallback attention history.
// The caller can queue its command in this same transaction. This method never queues work.
func (s *Service) ResolveInTx(ctx context.Context, tx *store.Tx, r ResolveRequest) (*v1.ModelResolution, error) {
	if err := Lock(ctx, tx); err != nil {
		return nil, err
	}
	fingerprint, err := s.fingerprint(&r)
	if err != nil {
		return nil, err
	}
	var oldRequest, oldResolution []byte
	err = tx.QueryRow(ctx, `SELECT request,resolution FROM model_policy_resolutions WHERE launch_id=$1 AND attempt_id=$2`, r.LaunchID, r.AttemptID).Scan(&oldRequest, &oldResolution)
	if err == nil {
		if !bytes.Equal(oldRequest, fingerprint) {
			return nil, store.ErrRequestKeyConflict
		}
		out := &v1.ModelResolution{}
		err = proto.Unmarshal(oldResolution, out)
		return out, err
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	var unreconciled bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM model_policy_resolutions r JOIN model_policy_attempts a ON a.resolution_id=r.id WHERE r.launch_id=$1 AND a.state IN ('prepared','uncertain','started'))`, r.LaunchID).Scan(&unreconciled); err != nil {
		return nil, err
	}
	if unreconciled {
		return nil, ErrAssignment
	}
	if err = s.lockInventory(ctx, tx); err != nil {
		return nil, err
	}
	if r.TaskID != "" {
		var project string
		err = tx.QueryRow(ctx, `SELECT project_id FROM tasks WHERE id=$1`, r.TaskID).Scan(&project)
		if err != nil {
			return nil, missing
		}
		if r.Request.ProjectID != "" && r.Request.ProjectID != project {
			return nil, invalid
		}
		r.Request.ProjectID = project
	}
	req, src, err := s.request(ctx, tx, r.Request)
	if err != nil {
		return nil, err
	}
	if err = s.applyAttemptRefusals(ctx, tx, r.LaunchID, &req); err != nil {
		return nil, err
	}
	var result md.Result
	var pairID string
	if r.TaskID != "" && r.PairedTaskID != "" && (req.Key.Kind == md.Builder || req.Key.Kind == md.TestWriter) {
		result, pairID, err = s.resolveTaskPair(ctx, tx, r, req)
	} else if r.TaskID == "" && req.Key.Kind == md.TestWriter && r.PairedAssignmentID != "" {
		result, pairID, err = s.resolveAdHocPair(ctx, tx, r, req)
	} else {
		result, err = s.catalog().Resolve(req)
	}
	if err != nil {
		return nil, invalid
	}
	out := resolutionPB(result, req, src)
	out.Id, err = store.NewID()
	if err != nil {
		return nil, err
	}
	if req.ExactChoice != nil {
		out.UserModelGrantId = req.GrantID
	}
	if req.ReviewException != nil {
		out.ReviewExceptionGrantId = req.ReviewException.GrantID
	}
	out.AttemptId = r.AttemptID
	out.TaskId = r.TaskID
	out.AssignmentId = r.AssignmentID
	out.PairedAssignmentId = r.PairedAssignmentID
	if pairID != "" {
		out.PairedAssignmentId = pairID
	}
	out.ClassificationRevision = r.ClassificationRevision
	out.ReviewedSubjectId = req.ReviewedSubjectID
	out.RequiredCapabilities = capabilitiesPB(req)
	for _, f := range out.ScopeFallbacks {
		if f.Replacement != nil {
			f.Replacement.ResolutionId = out.Id
			f.Replacement.AttemptId = out.AttemptId
		}
	}
	data, err := proto.Marshal(out)
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO model_policy_resolutions(id,launch_id,attempt_id,request,resolution) VALUES($1,$2,$3,$4,$5)`, out.Id, r.LaunchID, r.AttemptID, fingerprint, data); err != nil {
		return nil, err
	}
	state := "prepared"
	if out.Selection == nil {
		state = "exhausted"
	}
	if _, err = tx.Exec(ctx, `INSERT INTO model_policy_attempts(resolution_id,state) VALUES($1,$2)`, out.Id, state); err != nil {
		return nil, err
	}
	contextData, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	if err = s.recordFallbacks(ctx, tx, r.LaunchID, contextData, out); err != nil {
		return nil, err
	}
	data, err = proto.Marshal(out)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE model_policy_resolutions SET resolution=$2 WHERE id=$1`, out.Id, data)
	return out, err
}

// fingerprint names the launch and the attempt of a request, and returns the request as it is saved. It
// excludes live inventory and scope records, which callers cannot supply as authority.
func (s *Service) fingerprint(r *ResolveRequest) ([]byte, error) {
	if r.LaunchID == "" {
		id, err := store.NewID()
		if err != nil {
			return nil, err
		}
		r.LaunchID = id
	}
	if r.AttemptID == "" {
		r.AttemptID = r.LaunchID
	}
	r.Request.Scopes = nil
	r.Request.Inventory = nil
	r.Request.InventoryRevision = ""
	r.Request.ServiceID = s.options.ServiceID
	return json.Marshal(*r)
}

// KeepRequest saves the request of a start that waits for an answer about its sign-in, for
// OriginalRequest to read at the next try. It selects nothing and reports no order as failed.
func (s *Service) KeepRequest(ctx context.Context, tx *store.Tx, r ResolveRequest) (string, error) {
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	request, err := s.fingerprint(&r)
	if err != nil {
		return "", err
	}
	resolution, err := proto.Marshal(&v1.ModelResolution{Id: id, AttemptId: r.AttemptID, AssignmentId: r.AssignmentID})
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO model_policy_resolutions(id,launch_id,attempt_id,request,resolution) VALUES($1,$2,$3,$4,$5)`, id, r.LaunchID, r.AttemptID, request, resolution); err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO model_policy_attempts(resolution_id,state) VALUES($1,'exhausted')`, id)
	return id, err
}

func (s *Service) request(ctx context.Context, q Querier, req md.Request) (md.Request, *v1.ModelSourceRevisions, error) {
	return s.requestFor(ctx, q, req, false)
}

func (s *Service) requestFor(ctx context.Context, q Querier, req md.Request, continuing bool) (md.Request, *v1.ModelSourceRevisions, error) {
	target := scopePB("service", s.options.ServiceID)
	if req.ProjectID != "" {
		target = scopePB("project", req.ProjectID)
	} else if req.RepositoryID != "" {
		target = scopePB("repository", req.RepositoryID)
	}
	scopes, inv, project, repository, err := s.load(ctx, q, target, continuing)
	if err != nil {
		return req, nil, err
	}
	if req.RepositoryID != "" && req.RepositoryID != repository {
		return req, nil, invalid
	}
	req.ProjectID = project
	req.RepositoryID = repository
	req.ServiceID = s.options.ServiceID
	req.Scopes = nil
	for _, v := range scopes {
		req.Scopes = append(req.Scopes, scope(v))
	}
	req.Inventory = inv.Placements
	if s.options.RequireRunnerPolicy {
		req.Inventory = slices.Clone(req.Inventory)
		supported := map[string]bool{}
		checked := map[string]bool{}
		for i, p := range req.Inventory {
			if !checked[p.MachineID] {
				supported[p.MachineID] = CheckRunner(ctx, q, p.MachineID, req.Key.Kind == md.GitMessages) == nil
				checked[p.MachineID] = true
			}
			req.Inventory[i].EligibleMachine = req.Inventory[i].EligibleMachine && supported[p.MachineID]
		}
	}
	req.InventoryRevision = inv.Revision
	return req, sources(scopes, inv, s.list.ListVersion), nil
}
func capabilitiesPB(req md.Request) []v1.ModelCapability {
	tags := slices.Clone(req.Required)
	add := func(c md.Capability) {
		if !slices.Contains(tags, c) {
			tags = append(tags, c)
		}
	}
	switch req.Key.Kind {
	case md.RepositoryAgent, md.ProjectLead, md.TeamLead:
		add(md.Coordinates)
	case md.Builder:
		if req.ReadOnly {
			add(md.ReadOnlyScouting)
		} else {
			add(md.WritesCode)
		}
	case md.TestWriter:
		add(md.WritesTests)
	case md.Reviewer:
		add(md.Reviews)
	case md.GitMessages:
		add(md.WritesMessages)
	}
	if req.WritesProduction {
		add(md.WritesCode)
	}
	var out []v1.ModelCapability
	for _, c := range tags {
		out = append(out, v1.ModelCapability(v1.ModelCapability_value["MODEL_CAPABILITY_"+upper(string(c))]))
	}
	return out
}

// importLead is the request for the lead of an import, before its project exists.
func importLead(machine string) md.Request {
	return md.Request{Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, ImportPlanning: true, TargetMachine: machine, RunMode: "acp"}
}

// ImportHarnesses names the harnesses that can lead an import of the repository on the machine, in
// the planning order. It includes one whose only obstacle is its sign-in there, and selects nothing.
func (s *Service) ImportHarnesses(ctx context.Context, q Querier, repository, machine string) ([]string, error) {
	req := importLead(machine)
	req.RepositoryID = repository
	req, _, err := s.request(ctx, q, req)
	if err != nil {
		return nil, err
	}
	return s.catalog().Harnesses(req)
}

// OrderHarnesses names the harnesses of the order of a request, best first, whether each can start now or not.
func (s *Service) OrderHarnesses(ctx context.Context, q Querier, req md.Request) ([]string, error) {
	req, _, err := s.request(ctx, q, req)
	if err != nil {
		return nil, err
	}
	req.Inventory = nil
	return s.catalog().Harnesses(req)
}

// ImportArchitecture selects the configured high planning model on the runner
// that owns the import checkout. The Architecture chat owns its own session.
func (s *Service) ImportArchitecture(ctx context.Context, tx *store.Tx, project, machine string) (*v1.ModelResolution, error) {
	req := importLead(machine)
	req.ProjectID = project
	req, src, err := s.request(ctx, tx, req)
	if err != nil {
		return nil, err
	}
	result, err := s.catalog().Resolve(req)
	if err != nil {
		return nil, err
	}
	return resolutionPB(result, req, src), nil
}
