package importscope

import (
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

// DecodeExtras distinguishes an undecided project from a confirmed empty selection.
func DecodeExtras(raw string) (*web.ImportExtras, error) {
	if raw == "" {
		return nil, nil
	}
	var extras web.ImportExtras
	if err := protojson.Unmarshal([]byte(raw), &extras); err != nil {
		return nil, err
	}
	return &extras, nil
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
