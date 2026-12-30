package importscope

import (
	"context"
	"errors"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// DefaultAgents is how many builders and reviewers of an import work at the same time when the owner chose no number.
const DefaultAgents = 4

// ValidTiming rejects omitted and unknown enum values on both writes and reads.
func ValidTiming(t web.ImportExtraChoice_Timing) bool {
	switch t {
	case web.ImportExtraChoice_TIMING_NOW, web.ImportExtraChoice_TIMING_AS_YOU_GO, web.ImportExtraChoice_TIMING_SKIP:
		return true
	}
	return false
}

// DecodeExtras distinguishes an undecided project from a confirmed empty selection.
func DecodeExtras(raw string) (*web.ImportExtras, error) {
	if raw == "" {
		return nil, nil
	}
	var extras web.ImportExtras
	if err := protojson.Unmarshal([]byte(raw), &extras); err != nil {
		return nil, err
	}
	for _, cell := range extras.Cells {
		if !ValidTiming(cell.Timing) {
			return nil, errors.New("invalid import extra timing")
		}
	}
	return &extras, nil
}

// ResolveAgents fills in the number of agents of a selection that was saved without one: the default, or as
// many as the machine of the import runs.
func ResolveAgents(ctx context.Context, q rowReader, project string, extras *web.ImportExtras) error {
	if extras == nil || extras.Agents > 0 {
		return nil
	}
	var data []byte
	if err := q.QueryRow(ctx, "SELECT (SELECT facts FROM machines m WHERE m.id=p.machine_id) FROM projects p WHERE p.id=$1", project).Scan(&data); err != nil {
		return err
	}
	var facts link.Facts
	if err := proto.Unmarshal(data, &facts); err != nil {
		return err
	}
	extras.Agents = AgentsOf(&facts)
	return nil
}

// AgentsOf is the number of agents without a choice of the owner. A machine that takes no agent now can take
// some later, so the number is never zero.
func AgentsOf(facts *link.Facts) uint32 {
	return min(DefaultAgents, max(facts.GetAgentLimit(), 1))
}

// PinnedInventory is shared by the lead and the owner. A later scan cannot
// supply the paths of a different starting commit.
func PinnedInventory(raw, head string) *web.RepositoryInventory {
	inv := new(web.RepositoryInventory)
	if head == "" || raw == "" || protojson.Unmarshal([]byte(raw), inv) != nil || inv.Head != head {
		return nil
	}
	return inv
}
