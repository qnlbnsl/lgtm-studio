package importscope

import (
	"errors"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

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

// PinnedInventory is shared by the lead and the owner. A later scan cannot
// supply the paths of a different starting commit.
func PinnedInventory(raw, head string) *web.RepositoryInventory {
	inv := readInventory(raw, head)
	if inv != nil {
		inv.ScreenSources = nil
	}
	return inv
}

func readInventory(raw, head string) *web.RepositoryInventory {
	inv := new(web.RepositoryInventory)
	if head == "" || raw == "" || protojson.Unmarshal([]byte(raw), inv) != nil || inv.Head != head {
		return nil
	}
	return inv
}

// screenSources are the files of the starting commit that can draw a screen. It says false without a
// complete snapshot of exactly that commit.
func screenSources(raw, head string) ([]byte, bool) {
	inv := readInventory(raw, head)
	return inv.GetScreenSources(), inv != nil && inv.ScreenSources != nil
}
