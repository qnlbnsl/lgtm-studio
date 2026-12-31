package requests

import (
	"context"
	"errors"
	"io/fs"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
)

// SetExtrasNotice wakes the lead when Finish did not deliver a question answer.
func (s *Service) SetExtrasNotice(notify AgentMessageFunc) { s.notifyExtras = notify }

func validExtras(msg *web.FinishImportExtrasRequest) bool {
	e := msg.GetExtras()
	if e == nil || len(e.Suites) > 0 || e.TestDefinitionSha256 != "" || len(e.Cells) > 1024 {
		return false
	}
	seen := map[web.ImportPart]map[string]bool{web.ImportPart_IMPORT_PART_TESTS: {}, web.ImportPart_IMPORT_PART_INTERFACE: {}}
	for _, c := range e.Cells {
		paths := seen[c.GetPart()]
		if paths == nil || !fs.ValidPath(c.Component) || !cleanText(c.Component, 1024) || paths[c.Component] {
			return false
		}
		if !importscope.ValidTiming(c.Timing) {
			return false
		}
		paths[c.Component] = true
	}
	return true
}

// FinishImportExtras uses one receipt for the project settings, the baseline
// authorization, and the answer and delivery of the current scope question.
func (s *Service) FinishImportExtras(ctx context.Context, req *connect.Request[web.FinishImportExtrasRequest]) (*connect.Response[web.FinishImportExtrasResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, writeError(store.ErrInvalidRequestKey)
	}
	msg := req.Msg
	if !requestID.MatchString(msg.GetProjectId()) || !validExtras(msg) {
		return nil, writeError(errNotOffered)
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(msg)
	if err != nil {
		return nil, writeError(errInternal)
	}
	receipt := store.Request{Key: keys[0], Caller: requestOwner, Procedure: lgtmv1connect.RequestServiceFinishImportExtrasProcedure, ReceiptSafe: true, FingerprintVersion: 1, Fingerprints: map[int16][]byte{1: data}}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		result, err := s.finishExtras(ctx, tx, msg)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(result)
	})
	if err != nil {
		return nil, writeError(err)
	}
	var result web.FinishImportExtrasResponse
	if err := proto.Unmarshal(reply, &result); err != nil {
		return nil, writeError(errInternal)
	}
	return connect.NewResponse(&result), nil
}

func (s *Service) finishExtras(ctx context.Context, tx *store.Tx, msg *web.FinishImportExtrasRequest) (*web.FinishImportExtrasResponse, error) {
	id := msg.ProjectId
	var machine, target, lead, raw, definition, testing string
	if err := tx.QueryRow(ctx, `SELECT machine_id,coalesce(new_agents_machine_id,machine_id) FROM projects WHERE id=$1 AND kind='import' AND NOT archived AND NOT deleted`, id).Scan(&machine, &target); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNoRequest
		}
		return nil, err
	}
	host, err := s.registry.Lock(ctx, tx, machine)
	if err != nil {
		return nil, err
	}
	// New workers can run elsewhere. Lock the second machine without
	// waiting, as worker placement does, then check the choice under lock.
	if target != machine {
		host, err = s.registry.TryLock(ctx, tx, target)
		if err != nil {
			return nil, err
		}
	}
	// importForm takes the same project lock before creating a serial question. The owner can decide
	// about a refused interface also after the import ended without it.
	err = tx.QueryRow(ctx, `SELECT p.lead_agent_id,p.import_extras,o.test_definition,o.testing
 FROM projects p JOIN import_options o ON o.project_id=p.id
 WHERE p.id=$1 AND p.machine_id=$2 AND coalesce(p.new_agents_machine_id,p.machine_id)=$4 AND p.kind='import' AND (p.import_status=1 OR $3 AND p.import_status IN (3,4)) AND NOT p.import_end_requested AND p.import_start_commit IS NOT NULL AND NOT p.archived AND NOT p.deleted FOR UPDATE`, id, machine, msg.ReconsiderPreviews, target).Scan(&lead, &raw, &definition, &testing)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotWaiting
	}
	if err != nil {
		return nil, err
	}
	e := proto.CloneOf(msg.Extras)
	result := &web.FinishImportExtrasResponse{Extras: e}
	if raw != "" {
		saved, err := importscope.DecodeExtras(raw)
		if err != nil {
			return nil, err
		}
		e.Suites, e.TestDefinitionSha256 = saved.Suites, saved.TestDefinitionSha256
		if msg.ReconsiderPreviews {
			e.ResourceUsage = saved.ResourceUsage
		}
		if msg.ReconsiderPreviews {
			return result, s.reconsiderPreviews(ctx, tx, id, machine, lead, saved, e)
		}
		if !proto.Equal(e, saved) || saved.TestDefinitionSha256 != "" && msg.TestDefinitionSha256 != saved.TestDefinitionSha256 {
			return nil, errNotWaiting
		}
		return result, nil
	}
	if msg.ReconsiderPreviews {
		return nil, errNotWaiting
	}
	var defining bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM project_stages WHERE project_id=$1 AND phase_id='define')`, id).Scan(&defining); err != nil {
		return nil, err
	}
	if !defining || testing != "" {
		return nil, errNotWaiting
	}
	if d, err := importscope.ReadDiscovery(ctx, tx, id); err != nil {
		return nil, err
	} else if !d.Settled {
		return nil, errDiscoveryOpen
	}
	var waiting bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM import_choices c JOIN requests r ON r.id=c.request_id AND r.project_id=c.project_id
 WHERE c.project_id=$1 AND c.kind='products' AND r.open)`, id).Scan(&waiting); err != nil {
		return nil, err
	}
	if waiting {
		return nil, errNotWaiting
	}

	inventory, err := readExtrasInventory(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if inventory.ProductsPending || inventory.Inventory == nil {
		return nil, errNotWaiting
	}
	if !matchesInventory(inventory, msg) {
		return nil, errNotOffered
	}
	if !machines.AllowsResourceUsage(host.ResourceUsage, e.ResourceUsage) {
		return nil, errNotOffered
	}
	hasTests := len(importscope.NowPaths(e, web.ImportPart_IMPORT_PART_TESTS)) > 0
	if hasTests && msg.TestDefinitionSha256 != inventory.TestDefinitionSha256 {
		return nil, errDefinitionChanged
	}
	if definition != "" && hasTests {
		d, err := testruns.ParseDefinition(definition)
		if err != nil {
			return nil, err
		}
		e.Suites = testruns.SelectedSuites(d.Suites, e.Cells)
	}
	policy := "discover"
	if len(e.Suites) > 0 {
		if err := testruns.KeepPriorSettings(ctx, tx, id); err != nil {
			return nil, err
		}
		e.TestDefinitionSha256 = inventory.TestDefinitionSha256
		policy = "baseline"
	}
	if _, err := tx.Exec(ctx, "UPDATE import_options SET testing=$2 WHERE project_id=$1", id, policy); err != nil {
		return nil, err
	}
	if err := importscope.SaveExtras(ctx, tx, id, e); err != nil {
		return nil, err
	}
	if s.notifyExtras != nil {
		if err := s.notifyExtras(ctx, tx, machine, lead, lead, "The owner confirmed Extras. Use read_import_extras before continuing the import."); err != nil {
			return nil, err
		}
	}
	return result, nil
}
