package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

var errDrawingSetup = store.NewDomainError("The runner could not prepare the drawing worker. Check the editor installation and temporary storage, then retry.")

// A drawing stays in the owning checkout. Only evidence and digests cross
// the link. The final apply shares the caller's write transaction with the
// permission check, the guarded file replacement and the tool receipts.
func (s *Service) drawingCall(ctx context.Context, tx *store.Tx, j *uiJob, in *pb.ImportDrawing) (*pb.ImportDrawingResult, error) {
	apply := len(in.StagedSha256) != 0
	if (tx != nil) != apply {
		return nil, errInvalid
	}
	var out pb.ImportDrawingResult
	if err := s.runAssignment(ctx, tx, j, in, true, apply, &out); err != nil {
		return nil, err
	}
	if len(out.StagedSha256) != 0 && len(out.StagedSha256) != sha256.Size ||
		apply && (!bytes.Equal(out.StagedSha256, in.StagedSha256) || len(out.Result) != 0) ||
		!apply && (!json.Valid(out.Result) || len(out.Result) > uiBytes || !in.CanSave && len(out.StagedSha256) != 0) {
		return nil, errMachineReply
	}
	return &out, nil
}

// A failed read revokes its attempt. Let an identical caller get a new
// attempt after that cleanup, without blocking independent operations.
func (s *Service) waitAssignment(ctx context.Context, project, operation string) (func(), error) {
	key := [2]string{project, operation}
	done := make(chan struct{})
	for {
		prior, loaded := s.assignments.LoadOrStore(key, done)
		if !loaded {
			return func() { s.assignments.Delete(key); close(done) }, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-prior.(chan struct{}):
		}
	}
}
func (s *Service) runAssignment(ctx context.Context, tx *store.Tx, j *uiJob, in proto.Message, drawing, apply bool, out proto.Message) error {
	data, err := (proto.MarshalOptions{Deterministic: true}).Marshal(in)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	key := fmt.Sprintf("import-%t-%t-%x", drawing, apply, digest)
	if apply {
		if j.applyIntent == "" {
			return errInvalid
		}
		key += fmt.Sprintf("-%x", sha256.Sum256([]byte(j.applyIntent)))
	}
	if tx == nil {
		unlock, err := s.waitAssignment(ctx, j.project, key)
		if err != nil {
			return err
		}
		defer unlock()
	}
	var op *pb.ImportOperation
	var unavailable error
	// A revoked permission is a refusal even on an approved project.
	// Only a still-authorized assignment can wait for a new writer.
	unavailableReason := func(ctx context.Context, t *store.Tx) error {
		approved, err := projects.ImportWorkApproved(ctx, t, j.project, false)
		if err != nil {
			return err
		}
		var permitted bool
		if approved {
			if err := t.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects p JOIN agents a ON a.id=p.lead_agent_id AND a.project_id=p.id
                WHERE p.id=$1 AND a.permission_level>1 AND a.machine_id=$2)`, j.project, j.owner.machine).Scan(&permitted); err != nil {
				return err
			}
		}
		unavailable = errUIUnapproved
		if permitted {
			unavailable = errUIOffline
		}
		return nil
	}
	write := func(f func(context.Context, *store.Tx) error) error {
		if tx != nil {
			return f(ctx, tx)
		}
		return s.options.Store.Write(ctx, f)
	}
	err = write(func(ctx context.Context, t *store.Tx) error {
		var e error
		op, e = projects.AuthorizeImport(ctx, t, projects.ImportInput{Project: j.project, Runner: j.owner.machine, Checkout: j.owner.checkout,
			Operation: key, Size: uint64(len(data)), Digest: digest[:], Drawing: drawing, Apply: apply})
		if errors.Is(e, projects.ErrImportAuthority) {
			return unavailableReason(ctx, t)
		}
		return e
	})
	if err != nil {
		return err
	}
	if unavailable != nil {
		return unavailable
	}
	complete := false
	defer func() {
		if complete || tx != nil {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.options.Store.Write(cleanup, func(ctx context.Context, t *store.Tx) error {
			return projects.RevokeImportOperation(ctx, t, j.owner.machine, j.owner.checkout, op)
		})
	}()
	result, err := s.call(ctx, j.owner, machinecalls.Request{Call: &pb.MachineCall{Changes: apply, Kind: &pb.MachineCall_PlanImport{PlanImport: op}}, Upload: data, Download: importlimits.PlanBytes})
	if err != nil {
		return errUIOffline
	}
	if failure := result.Reply.GetError(); failure != nil {
		if failure.Kind == pb.CallErrorKind_CALL_ERROR_KIND_BUSY {
			return errEditorWait
		}
		if drawing && failure.Kind == pb.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
			return errDrawingSetup
		}
		if failure.Kind == pb.CallErrorKind_CALL_ERROR_KIND_WORKER_LOST {
			return errPencilUnavailable
		}
		if failure.Kind == pb.CallErrorKind_CALL_ERROR_KIND_CHANGED {
			return errUIWriteChanged
		}
		if len(failure.Detail) > 0 && len(failure.Detail) <= 1024 {
			return errors.New(failure.Detail)
		}
		return errMachineReply
	}
	receipt := result.Reply.GetPlanImport()
	if result.EndError != nil || !importlimits.MatchesPlan(op, receipt, result.Data) || proto.Unmarshal(result.Data, out) != nil {
		return errMachineReply
	}
	err = write(func(ctx context.Context, t *store.Tx) error {
		e := projects.CompleteImportOperation(ctx, t, j.owner.machine, j.owner.checkout, receipt)
		// A lead restart can fence an in-flight read. Discard its result
		// and schedule a fresh attempt under the next valid grant.
		if !apply && errors.Is(e, projects.ErrImportAuthority) {
			return unavailableReason(ctx, t)
		}
		return e
	})
	if err == nil && unavailable != nil {
		return unavailable
	}
	complete = err == nil
	return err
}
func (s *Service) renderDrawing(ctx context.Context, j *uiJob, base, args []byte, save bool) ([]byte, []byte, error) {
	out, err := s.drawingCall(ctx, nil, j, &pb.ImportDrawing{Path: j.Path, BaseSha256: base, Arguments: args, CanSave: save})
	if err != nil {
		return nil, nil, err
	}
	return out.Result, out.StagedSha256, nil
}
func (s *Service) applyDrawing(ctx context.Context, tx *store.Tx, j *uiJob, req *pb.CallToolRequest, base, updated []byte) int {
	// The same bytes can be intentionally applied again after an owner undo.
	// Retries of the same tool call retain their original receipt identity.
	if req.GetCallId() == "" {
		return http.StatusBadGateway
	}
	apply := *j
	apply.applyIntent = req.AgentId + "\x00" + req.StartId + "\x00" + req.CallId
	if len(updated) != sha256.Size {
		return http.StatusBadGateway
	}
	release, err := s.lockUpload(ctx, j.owner, j.Path)
	if err != nil {
		return http.StatusBadGateway
	}
	defer release()
	_, err = s.drawingCall(ctx, tx, &apply, &pb.ImportDrawing{Path: j.Path, BaseSha256: base, StagedSha256: updated})
	if errors.Is(err, errUIWriteChanged) {
		return http.StatusPreconditionFailed
	}
	if err != nil {
		return http.StatusBadGateway
	}
	return http.StatusNoContent
}
