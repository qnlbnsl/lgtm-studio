package mockups

import (
	"encoding/json"
	"slices"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"google.golang.org/protobuf/proto"
)

// No chat text, owner notes, sample values, or server proofs travel with a clone.
type portableAssets struct {
	Outdated bool                      `json:"outdated,omitempty"`
	Version  int                       `json:"version"`
	Design   *link.RecordDesignRequest `json:"design,omitempty"`
	Mockups  *link.RecordMocksRequest  `json:"mockups,omitempty"`
}

func portableIndex(design *link.RecordDesignRequest, mock *link.RecordMocksRequest) ([]byte, error) {
	if design == nil && mock == nil {
		return nil, nil
	}
	out := portableAssets{Version: 1}
	if design != nil {
		out.Design = proto.CloneOf(design)
		out.Design.Commit = ""
	}
	if mock != nil {
		m := proto.CloneOf(mock)
		m.Commit, m.Note, m.OmittedStates = "", "", nil
		for _, s := range m.Screens {
			s.Note = ""
			for _, state := range s.States {
				state.RenamedFrom = ""
			}
		}
		for _, c := range m.Components {
			c.Note = ""
		}
		for _, f := range m.Fields {
			f.Note, f.Sample = "", ""
		}
		out.Mockups = m
	}
	return json.Marshal(out)
}

// A file supplied by a repository never bypasses the live tool's validation.
func readPortable(data []byte, head, design string, screens []string) (portableAssets, error) {
	var index portableAssets
	if len(data) == 0 {
		return index, nil
	}
	if len(data) > importlimits.IndexBytes || json.Unmarshal(data, &index) != nil || index.Version != 1 || index.Design.GetFile() != design {
		return index, errInvalid
	}
	if d := index.Design; d != nil {
		d.Commit = head
		d.SourcePaths = slices.DeleteFunc(d.SourcePaths, importpaths.DesignGuide)
		if _, err := designPaths(d); err != nil {
			return index, err
		}
	}
	if len(screens) != len(index.Mockups.GetScreens()) {
		return index, errInvalid
	}
	if m := index.Mockups; m != nil {
		m.Commit = head
		for _, s := range m.Screens {
			if !slices.Contains(screens, s.GetPath()) {
				return index, errInvalid
			}
		}
		if _, err := mockPaths(m); err != nil {
			return index, err
		}
	}
	return index, nil
}
