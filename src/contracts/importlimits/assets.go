package importlimits

import (
	"encoding/json"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Assets is the portable index in the repository setup.
type Assets struct {
	Outdated bool                      `json:"outdated,omitempty"`
	Version  int                       `json:"version"`
	Design   *link.RecordDesignRequest `json:"design,omitempty"`
	Mockups  *link.RecordMocksRequest  `json:"mockups,omitempty"`
}

// UnmarshalJSON reads the optional site separately so even a wrong JSON type
// in that entry cannot discard the screens, components or drawing.
func (a *Assets) UnmarshalJSON(data []byte) error {
	type plain Assets
	var in struct {
		*plain
		Mockups *struct {
			link.RecordMocksRequest
			Site json.RawMessage `json:"preview_site"`
		} `json:"mockups"`
	}
	in.plain = (*plain)(a)
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	a.Mockups = nil
	if m := in.Mockups; m != nil {
		a.Mockups = &m.RecordMocksRequest
		var site link.MockPreviewSite
		if json.Unmarshal(m.Site, &site) == nil && ValidPreviewSite(site.Command, site.Port) {
			a.Mockups.PreviewSite = &site
		}
	}
	return nil
}
