package checkouts

import (
	"connectrpc.com/connect"
	"context"
	"errors"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func (s *Service) governedCommitMessage(ctx context.Context, c checkout) (*connect.Response[v1.GenerateCommitMessageResponse], error) {
	patch, err := s.stagedPatch(ctx, c)
	if err != nil {
		return nil, err
	}
	var call *linkv1.MachineCall
	var resolution *v1.ModelResolution
	err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var repository string
		if c.projectID == "" {
			if err := tx.QueryRow(ctx, "SELECT repository_id FROM repository_folders WHERE id=$1", c.ref.GetFolderId()).Scan(&repository); err != nil {
				return err
			}
		}
		var err error
		call, resolution, err = s.modelPolicy.PrepareGeneration(ctx, tx, c.projectID, repository, c.machineID, c.path, generateInstruction+patch)
		return err
	})
	if err != nil {
		return nil, generationPolicyError(err)
	}
	var result machinecalls.Result
	for {
		result, err = s.machines.Call(ctx, c.machineID, machinecalls.Request{Call: call})
		if err != nil {
			return nil, callTransportError(err)
		}
		failure := result.EndError
		if failure == nil {
			failure = result.Reply.GetError()
		}
		if failure == nil {
			break
		}
		var next *linkv1.MachineCall
		var nextResolution *v1.ModelResolution
		err = s.store.Write(context.WithoutCancel(ctx), func(ctx context.Context, tx *store.Tx) error {
			var err error
			next, nextResolution, err = s.modelPolicy.GenerationFailure(ctx, tx, resolution, failure)
			return err
		})
		if err != nil {
			return nil, generationPolicyError(err)
		}
		if next == nil {
			return nil, callError(failure, overrides{})
		}
		call, resolution = next, nextResolution
	}
	reply := result.Reply.GetGenerateText()
	if reply == nil {
		return nil, wrongReply()
	}
	var verified bool
	err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var err error
		verified, err = s.modelPolicy.ObserveGeneration(ctx, tx, generationCallID(call), reply.ObservedSelection)
		return err
	})
	if err != nil {
		return nil, generationPolicyError(err)
	}
	if !verified {
		return nil, generationPolicyError(modelpolicy.ErrAssignment)
	}
	message := oneLine(reply.Text)
	if message == "" {
		return nil, refuse(connect.CodeInternal, sentenceNoMessage)
	}
	return connect.NewResponse(&v1.GenerateCommitMessageResponse{Message: message, ModelResolution: resolution, ObservedSelection: reply.ObservedSelection}), nil
}
func generationPolicyError(err error) error {
	if errors.Is(err, modelpolicy.ErrAssignment) {
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return err
}

func generationCallID(call *linkv1.MachineCall) string {
	if query := call.GetGenerationOutcome(); query != nil {
		return query.OriginalCallId
	}
	return call.CallId
}
