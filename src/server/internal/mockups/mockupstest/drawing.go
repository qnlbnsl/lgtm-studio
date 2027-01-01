// Package mockupstest supplies a runner checkout for import transport tests.
package mockupstest

import (
	"bytes"
	"crypto/sha256"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"google.golang.org/protobuf/proto"
)

// Drawing stages a renderer's output in the runner until a separate authorized
// apply. The caller serializes access to this fixture and its checkout.
type Drawing struct {
	staged []byte
	scope  *pb.ImportOperation
	base   []byte
	path   string
}

type Render func(args []byte) (result, document []byte, err error)

func (d *Drawing) Answer(call *pb.MachineCall, upload []byte, reply *pb.CallReply, file *[]byte, render Render) []byte {
	op := call.GetPlanImport()
	fail := func(kind pb.CallErrorKind, msg string) []byte {
		reply.Result = &pb.CallReply_Error{Error: &pb.CallError{Kind: kind, Detail: msg}}
		return nil
	}
	var in pb.ImportDrawing
	if !op.GetDrawing() || op.Apply != call.Changes || !importlimits.MatchesInventory(op, upload) ||
		proto.Unmarshal(upload, &in) != nil || in.Path == "" || op.Apply != (len(in.StagedSha256) > 0) {
		return fail(pb.CallErrorKind_CALL_ERROR_KIND_OTHER, "Invalid drawing operation.")
	}
	var base []byte
	if *file != nil {
		digest := sha256.Sum256(*file)
		base = digest[:]
	}
	if !bytes.Equal(in.BaseSha256, base) {
		return fail(pb.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The drawing changed.")
	}
	var out pb.ImportDrawingResult
	if op.Apply {
		digest := sha256.Sum256(d.staged)
		if len(in.Arguments) != 0 || in.CanSave || d.scope == nil || d.scope.ProjectId != op.ProjectId ||
			d.scope.CheckoutGeneration != op.CheckoutGeneration || d.scope.ScopeRevision != op.ScopeRevision ||
			d.path != in.Path || !bytes.Equal(d.base, base) || !bytes.Equal(in.StagedSha256, digest[:]) {
			return fail(pb.CallErrorKind_CALL_ERROR_KIND_OTHER, "The edit was not staged.")
		}
		*file = d.staged
		*d = Drawing{}
		out.StagedSha256 = digest[:]
	} else {
		result, document, err := render(in.Arguments)
		if err != nil {
			return fail(pb.CallErrorKind_CALL_ERROR_KIND_OTHER, err.Error())
		}
		out.Result = result
		if document != nil {
			if !in.CanSave {
				return fail(pb.CallErrorKind_CALL_ERROR_KIND_OTHER, "The check attempted a save.")
			}
			*d = Drawing{staged: document, scope: op, base: base, path: in.Path}
			digest := sha256.Sum256(document)
			out.StagedSha256 = digest[:]
		}
	}
	data, err := proto.Marshal(&out)
	if err != nil {
		return fail(pb.CallErrorKind_CALL_ERROR_KIND_OTHER, err.Error())
	}
	sum := sha256.Sum256(data)
	reply.Result = &pb.CallReply_PlanImport{PlanImport: &pb.ImportReceipt{Operation: op, PlanSize: uint64(len(data)), PlanSha256: sum[:]}}
	return data
}
