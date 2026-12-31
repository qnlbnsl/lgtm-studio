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
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

var designToken = regexp.MustCompile("^[0-9a-f]{32}$")

// A nil output with no error lets the existing adapter handle an unsupported tool.
// Never replay a refused or uncertain execution through the other editor.
func (s *Service) prepareDesign(ctx context.Context, c caller, name string, in openPencilInput, base string) (*pencilOutput, error) {
	p := c.place
	runner, ok := s.options.Machines.(interface{ SupportsDesignSession(string) bool })
	if !ok || !runner.SupportsDesignSession(p.machine) {
		return nil, nil
	}
	request := &linkv1.PrepareDesign{
		Path: name, Actor: p.agent, ActorName: c.actorName, Save: in.Operation == "save", Tool: in.Tool, ArgumentsJson: string(in.Arguments),
	}
	if len(request.ActorName) > 128 {
		request.ActorName = request.ActorName[:128]
		for !utf8.ValidString(request.ActorName) {
			request.ActorName = request.ActorName[:len(request.ActorName)-1]
		}
	}
	if request.Save {
		if !in.CanSave {
			return nil, errInvalid
		}
	} else if in.CanSave {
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
		switch connect.CodeOf(err) {
		case connect.CodeResourceExhausted:
			return nil, errDesignBusy
		case connect.CodeUnimplemented:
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
		case linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY:
			return nil, errDesignBusy
		case linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED:
			if request.Save {
				return nil, errors.New("The drawing was replaced.")
			}
			return nil, errPencilChanged
		case linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY:
			return nil, errors.New("The design file is read-only.")
		default:
			return nil, errMachineReply
		}
	}
	prepared := result.Reply.GetPrepareDesign()
	if len(prepared.GetBaseSha256()) != sha256.Size {
		return nil, errMachineReply
	}
	if request.Save {
		if prepared.ResultJson != "" || prepared.ToolError != "" || prepared.Token != "" || len(prepared.UpdatedSha256) > 0 {
			return nil, errMachineReply
		}
		return &pencilOutput{answer: &linkv1.OpenPencilResult{Saved: true, Sha256: hex.EncodeToString(prepared.BaseSha256)}}, nil
	}
	if in.CanSave && !bytes.Equal(prepared.BaseSha256, request.BaseSha256) {
		return nil, errPencilChanged
	}
	if detail := prepared.ToolError; detail != "" {
		if prepared.Token != "" || len(prepared.UpdatedSha256) != 0 || prepared.ResultJson != "" ||
			len(detail) > 1024 || !utf8.ValidString(detail) || strings.TrimSpace(detail) == "" || strings.ContainsRune(detail, 0) {
			return nil, errMachineReply
		}
		return nil, errors.New(detail)
	}
	if len(prepared.ResultJson) > pencilResultLimit || !json.Valid([]byte(prepared.ResultJson)) {
		return nil, errMachineReply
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
func (s *Service) commitDesign(ctx context.Context, p place, id string, out *pencilOutput) ([]byte, int) {
	if ctx.Err() != nil {
		return nil, http.StatusBadGateway
	}
	// A transport failure can leave the commit in flight. Disarm cleanup
	// before dispatch so a discard can never race that write.
	proposal := out.commit
	out.commit = nil
	result, err := s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{
		CallId: id, Changes: true, Kind: &linkv1.MachineCall_CommitDesign{CommitDesign: proposal},
	}})
	// Both limits are checked before execution, so the proposal is unused.
	if connect.CodeOf(err) == connect.CodeResourceExhausted || (err == nil && result.Reply.GetError().GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY) {
		out.commit = proposal
		return nil, http.StatusTooManyRequests
	}
	if failure := result.Reply.GetError(); err == nil && result.EndError == nil && failure.GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED {
		detail := failure.Detail
		if len(detail) <= 256 && utf8.ValidString(detail) && !strings.ContainsAny(detail, "\x00\r\n") && strings.HasPrefix(detail, "Layer ") && strings.HasSuffix(detail, " or its page was removed.") {
			out.removedLayer = errors.New(detail)
		}
	}
	return designSaveResult(result, err, result.Reply.GetCommitDesign().GetSha256(), proposal.UpdatedSha256)
}

// A cancelled request still releases its proposal. If the runner is offline,
// its expiry timer frees the slot. This separate call cannot write the file.
func (s *Service) discardDesign(ctx context.Context, p place, proposal *linkv1.CommitDesign) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_, _ = s.call(ctx, p, machinecalls.Request{Call: &linkv1.MachineCall{
		Kind: &linkv1.MachineCall_DiscardDesign{DiscardDesign: proposal},
	}})
}
