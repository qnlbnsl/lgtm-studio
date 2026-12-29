package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

var designToken = regexp.MustCompile("^[0-9a-f]{32}$")

// A nil output with no error lets the existing adapter handle an unsupported tool.
// Never replay a refused or uncertain execution through the other editor.
func (s *Service) prepareDesign(ctx context.Context, p place, name string, in openPencilInput, base string) (*pencilOutput, error) {
	runner, ok := s.options.Machines.(interface{ SupportsDesignSession(string) bool })
	if !ok || !runner.SupportsDesignSession(p.machine) {
		return nil, nil
	}
	request := &linkv1.PrepareDesign{
		Path: name, Actor: p.agent, Tool: in.Tool, ArgumentsJson: string(in.Arguments),
	}
	if in.CanSave {
		digest, err := hex.DecodeString(base)
		if err != nil || len(digest) != sha256.Size {
			return nil, errInvalid
		}
		request.BaseSha256 = digest
	}
	result, err := s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{
		Kind: &linkv1.MachineCall_PrepareDesign{PrepareDesign: request},
	}})
	if err != nil {
		// A replacement stream can drop the capability before dispatch.
		if connect.CodeOf(err) == connect.CodeUnimplemented {
			return nil, nil
		}
		return nil, publicError(err)
	}
	if result.EndError != nil {
		return nil, errMachineReply
	}
	if failure := result.Reply.GetError(); failure != nil {
		switch failure.Kind {
		case linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED:
			return nil, nil
		case linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED:
			return nil, errPencilChanged
		case linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY:
			return nil, errors.New("The design file is read-only.")
		default:
			return nil, errMachineReply
		}
	}
	prepared := result.Reply.GetPrepareDesign()
	if len(prepared.GetBaseSha256()) != sha256.Size || len(prepared.ResultJson) > pencilResultLimit || !json.Valid([]byte(prepared.ResultJson)) {
		return nil, errMachineReply
	}
	if in.CanSave && !bytes.Equal(prepared.BaseSha256, request.BaseSha256) {
		return nil, errPencilChanged
	}
	out := &pencilOutput{answer: &linkv1.OpenPencilResult{
		ResultJson: prepared.ResultJson, Sha256: hex.EncodeToString(prepared.BaseSha256),
	}}
	if prepared.Token != "" || len(prepared.UpdatedSha256) != 0 {
		if !in.CanSave || !designToken.MatchString(prepared.Token) || len(prepared.UpdatedSha256) != sha256.Size {
			return nil, errMachineReply
		}
		out.commit = &linkv1.CommitDesign{
			Path: name, Actor: p.agent, Token: prepared.Token,
			BaseSha256: request.BaseSha256, UpdatedSha256: prepared.UpdatedSha256,
		}
	}
	return out, nil
}

// Only the final, reauthorized step may spend the runner's proposal token.
func (s *Service) commitDesign(ctx context.Context, p place, id string, proposal *linkv1.CommitDesign) ([]byte, int) {
	if ctx.Err() != nil {
		return nil, http.StatusBadGateway
	}
	result, err := s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{
		CallId: id, Changes: true, Kind: &linkv1.MachineCall_CommitDesign{CommitDesign: proposal},
	}})
	return designSaveResult(result, err, result.Reply.GetCommitDesign().GetSha256(), proposal.UpdatedSha256)
}
