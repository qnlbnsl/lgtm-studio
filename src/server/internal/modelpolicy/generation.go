package modelpolicy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func (s *Service) PrepareGeneration(ctx context.Context, tx *store.Tx, project, repository, machine, path, prompt string) (*linkv1.MachineCall, *v1.ModelResolution, error) {
	if err := Lock(ctx, tx); err != nil {
		return nil, nil, err
	}
	if err := CheckRunner(ctx, tx, machine, true); err != nil {
		return nil, nil, err
	}
	if call, r, err := s.pendingGeneration(ctx, tx, project, repository, machine, path, prompt); err != nil || call != nil {
		return call, r, err
	}
	id, err := store.NewID()
	if err != nil {
		return nil, nil, err
	}
	r, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{Key: md.Key{Kind: md.GitMessages, Area: md.None, Complexity: md.ComplexityNone}, ProjectID: project, RepositoryID: repository, TargetMachine: machine, RunMode: "acp"}, LaunchID: id, AssignmentID: id})
	if err != nil {
		return nil, nil, err
	}
	if r.Selection == nil {
		return nil, nil, s.RefusedStart(ctx, tx, r, ErrAssignment)
	}
	return s.generationCall(ctx, tx, id, machine, path, prompt, r)
}

// A checkout-free review contains private report text. Retain only its
// digest in the model policy ledger, so deleting reports removes the source.
// The runner still receives the original text after dispatch validation.
func generationRecord(call *linkv1.MachineCall) *linkv1.MachineCall {
	if call.CheckoutPath != "" || call.GetGenerateText() == nil {
		return call
	}
	record := proto.CloneOf(call)
	sum := sha256.Sum256([]byte(call.GetGenerateText().Prompt))
	record.GetGenerateText().Prompt = hex.EncodeToString(sum[:])
	return record
}

func (s *Service) generationCall(ctx context.Context, tx *store.Tx, id, machine, path, prompt string, r *v1.ModelResolution) (*linkv1.MachineCall, *v1.ModelResolution, error) {
	p, err := s.LaunchPolicy(r)
	if err != nil {
		return nil, nil, err
	}
	q := &linkv1.GenerateText{Harness: r.Selection.Harness, ModelId: r.Selection.ModelId, EffortId: proto.String(r.Selection.EffortId), Prompt: prompt, LaunchPolicy: p}
	if !strings.HasPrefix(r.Placement.SignInId, "local:") {
		q.SignInId = proto.String(r.Placement.SignInId)
	}
	call := &linkv1.MachineCall{CallId: id, CheckoutPath: path, Kind: &linkv1.MachineCall_GenerateText{GenerateText: q}}
	data, err := proto.Marshal(generationRecord(call))
	if err != nil {
		return nil, nil, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO model_policy_generations(call_id,machine_id,resolution_id,request) VALUES($1,$2,$3,$4)`, id, machine, r.Id, data)
	return call, r, err
}
func (s *Service) ValidateGeneration(ctx context.Context, tx *store.Tx, machine string, call *linkv1.MachineCall) error {
	if call.GetGenerationOutcome() != nil {
		return s.validateGenerationQuery(ctx, tx, machine, call)
	}
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	if err := CheckRunner(ctx, tx, machine, true); err != nil {
		return err
	}
	var data, resolution []byte
	var blocked bool
	err := tx.QueryRow(ctx, `SELECT g.request,r.resolution,g.blocked FROM model_policy_generations g JOIN model_policy_resolutions r ON r.id=g.resolution_id WHERE g.call_id=$1 AND g.machine_id=$2`, call.GetCallId(), machine).Scan(&data, &resolution, &blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAssignment
	}
	if err != nil {
		return err
	}
	stored := &linkv1.MachineCall{}
	r := &v1.ModelResolution{}
	if err = proto.Unmarshal(data, stored); err != nil {
		return err
	}
	if err = proto.Unmarshal(resolution, r); err != nil {
		return err
	}
	if blocked || !proto.Equal(stored, generationRecord(call)) {
		return ErrAssignment
	}
	original, err := s.OriginalRequest(ctx, tx, r.Id)
	if err != nil {
		return err
	}
	if err := s.validateExact(ctx, tx, original, r, true, false); err != nil {
		return err
	}
	return s.DispatchAttempt(ctx, tx, r.Id)
}

// GenerationHolds reports whether a generation that was dispatched to the machine runs with the
// sign-in, so that the machine may fetch it. The runner gives a generation one minute, and the attempt's
// time precedes the locks and checks of its dispatch, so the fetch may come up to 90 seconds after it.
func (s *Service) GenerationHolds(ctx context.Context, tx *store.Tx, machine, signIn string) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT g.request FROM model_policy_generations g JOIN model_policy_attempts a ON a.resolution_id=g.resolution_id
WHERE g.machine_id=$1 AND NOT g.blocked AND a.state='uncertain' AND a.updated_at>clock_timestamp()-interval '90 seconds'`, machine)
	if err != nil {
		return false, err
	}
	requests, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return false, err
	}
	for _, data := range requests {
		call := &linkv1.MachineCall{}
		if err := proto.Unmarshal(data, call); err != nil {
			return false, err
		}
		if q := call.GetGenerateText(); q.GetSignInId() == signIn && signIn != "" {
			return true, nil
		}
	}
	return false, nil
}

// ObserveGeneration commits discrepancy evidence before the caller refuses the generated text.
func (s *Service) ObserveGeneration(ctx context.Context, tx *store.Tx, callID string, o *v1.ModelObservedSelection) (bool, error) {
	if err := Lock(ctx, tx); err != nil {
		return false, err
	}
	var data []byte
	var blocked bool
	if err := tx.QueryRow(ctx, `SELECT r.resolution,g.blocked FROM model_policy_generations g JOIN model_policy_resolutions r ON r.id=g.resolution_id WHERE g.call_id=$1 FOR UPDATE OF g`, callID).Scan(&data, &blocked); err != nil {
		return false, err
	}
	r := &v1.ModelResolution{}
	if err := proto.Unmarshal(data, r); err != nil {
		return false, err
	}
	if o == nil || proto.Size(o) > 4096 {
		o = &v1.ModelObservedSelection{}
	}
	blocked = blocked || !s.MatchesObservation(r, o)
	data, err := proto.Marshal(o)
	if err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE model_policy_generations SET observation=CASE WHEN blocked THEN observation ELSE $2 END,blocked=$3 WHERE call_id=$1`, callID, data, blocked); err != nil {
		return false, err
	}
	if !blocked {
		err = s.ConfirmAttempt(ctx, tx, r.Id, r.AttemptId)
	}
	return !blocked, err
}
