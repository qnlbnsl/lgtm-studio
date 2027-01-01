package repositoryimport

import (
	"encoding/json"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

type layer struct {
	Occurrence string
	Children   []layer
	Boxes      []layer
}

// Observations checks the one-to-one mapping before a preview can supply
// evidence. Flattened paths remain visible to the planner as atomic.
func Observations(data []byte) ([]*link.ImportObservation, error) {
	var capture struct {
		Spec         *layer
		Observations []*link.ImportObservation
	}
	if json.Unmarshal(data, &capture) != nil || capture.Spec == nil || capture.Observations == nil || len(capture.Observations) > 4096 {
		return nil, invalid
	}
	if err := validate(&link.ImportItem{Key: "capture", Observations: capture.Observations}); err != nil {
		return nil, err
	}
	editable := map[string]bool{}
	for _, o := range capture.Observations {
		if !o.Atomic {
			editable[o.Path] = true
		}
	}
	var visit func(*layer) bool
	visit = func(n *layer) bool {
		if n.Occurrence != "" {
			if !editable[n.Occurrence] {
				return false
			}
			delete(editable, n.Occurrence)
		}
		for i := range n.Children {
			if !visit(&n.Children[i]) {
				return false
			}
		}
		for i := range n.Boxes {
			if !visit(&n.Boxes[i]) {
				return false
			}
		}
		return true
	}
	if !visit(capture.Spec) || len(editable) != 0 {
		return nil, invalid
	}
	return capture.Observations, nil
}
