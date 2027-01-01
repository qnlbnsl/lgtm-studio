package serve

import (
	"bytes"
	"crypto/sha256"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
	"google.golang.org/protobuf/proto"
)

// The history probe does not need the capture inventory when HEAD has
// not advanced. Only an actual change requests this second, bounded pass.
func (s *Server) refreshImport(c *call, root string, request *link.ArchitectureProbe) (*link.ArchitectureProbeReply, []byte, error) {
	if request.RefreshSize > importlimits.InventoryBytes || len(request.RefreshSha256) != sha256.Size {
		return nil, nil, architecture.ErrBadJob
	}
	data, err := c.receiveInput(request.RefreshSize)
	if err != nil {
		return nil, nil, err
	}
	hash := sha256.Sum256(data)
	if uint64(len(data)) != request.RefreshSize || !bytes.Equal(hash[:], request.RefreshSha256) {
		return nil, nil, architecture.ErrBadJob
	}
	var in link.ImportRefresh
	if proto.Unmarshal(data, &in) != nil || in.Request.GetImportSince() != request.ImportSince || in.Comparison.GetRevision() != request.Revision {
		return nil, nil, architecture.ErrBadJob
	}
	result, err := s.architectureManager().Refresh(c.ctx, root, &in)
	if err != nil {
		return nil, nil, err
	}
	body, err := (proto.MarshalOptions{Deterministic: true}).Marshal(result)
	if err != nil || len(body) > importlimits.PlanBytes {
		return nil, nil, architecture.ErrBadJob
	}
	digest := sha256.Sum256(body)
	return &link.ArchitectureProbeReply{Revision: request.Revision, Branch: in.Comparison.Branch, RefreshSha256: digest[:]}, body, nil
}
