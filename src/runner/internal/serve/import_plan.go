package serve

import (
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/repositoryimport"
)

func (s *Server) planImport(c *call, request *link.MachineCall) {
	op := request.GetPlanImport()
	bad := func() { _ = c.session.send(replyError(c.id, link.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall)) }
	if request.Changes || !importlimits.ValidOperation(op) {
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
	receipt, body, err := repositoryimport.Exchange(c.ctx, repo, op, data)
	if err != nil {
		bad()
		return
	}
	if c.session.send(reply(&link.CallReply{CallId: c.id, Result: &link.CallReply_PlanImport{PlanImport: receipt}})) == nil {
		c.finishBytes(0, body)
	}
}
