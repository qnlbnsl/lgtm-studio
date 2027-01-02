package serve

import (
	"context"
	"crypto/sha256"
	"errors"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/repositoryimport"
)

func (s *Server) checkImportAnswer(c *call, request *link.MachineCall) {
	op := request.GetCheckImportAnswer()
	bad := func() { _ = c.session.send(replyError(c.id, link.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall)) }
	if request.Changes || request.CheckoutPath != "" || op.ProjectId == "" || op.Size == 0 || op.Size > importlimits.InventoryBytes || len(op.Sha256) != sha256.Size {
		bad()
		return
	}
	data, err := c.receiveInput(op.Size)
	if err != nil {
		s.inputFailed(c, err)
		return
	}
	checked, err := repositoryimport.CheckImportAnswer(op, data)
	if err != nil {
		bad()
		return
	}
	_ = c.session.send(reply(&link.CallReply{CallId: c.id, Result: &link.CallReply_CheckImportAnswer{CheckImportAnswer: checked}}))
}

func (s *Server) planImport(c *call, request *link.MachineCall) {
	op := request.GetPlanImport()
	bad := func() { _ = c.session.send(replyError(c.id, link.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall)) }
	if !importlimits.ValidOperation(op) || request.Changes != op.Apply {
		bad()
		return
	}
	data, err := c.receiveInput(op.InventorySize)
	if err != nil {
		s.inputFailed(c, err)
		return
	}
	repo, refusal := s.open(c.ctx, request)
	if refusal != nil {
		_ = c.session.send(reply(&link.CallReply{CallId: c.id, Result: &link.CallReply_Error{Error: refusal}}))
		return
	}
	defer repo.Close()
	receipt, body, err := (repositoryimport.Coordinator{Dir: s.opts.ImportStateDir, Runner: s.opts.RunnerID}).Run(c.ctx, op, request.CheckoutPath, data, func(ctx context.Context, _, complete bool) ([]byte, error) {
		if op.Drawing {
			return s.importDrawing(ctx, repo, op, data, complete)
		}
		if op.Review {
			return repositoryimport.ReviewExchange(ctx, repo, op, data)
		}
		_, body, err := repositoryimport.Exchange(ctx, repo, op, data)
		return body, err
	})
	if err != nil {
		var refusal designsession.ToolError
		if errors.As(err, &refusal) && len(refusal) <= 1024 {
			if detail, e := s.screen([]byte(refusal)); e == nil {
				_ = c.session.send(replyError(c.id, link.CallErrorKind_CALL_ERROR_KIND_OTHER, string(detail)))
				return
			}
		}
		if op.Drawing {
			failure := checkout.AsCallError(err)
			_ = c.session.send(replyError(c.id, failure.Kind, errImportDrawing.Error()))
			return
		}
		bad()
		return
	}
	if c.session.send(reply(&link.CallReply{CallId: c.id, Result: &link.CallReply_PlanImport{PlanImport: receipt}})) == nil {
		c.finishBytes(0, body)
	}
}
