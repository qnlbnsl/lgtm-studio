package acceptance

import (
	"fmt"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// ComponentCoverage checks the links in a structured mockup record. An early
// component batch may precede its screens. Source and demo paths still apply.
func ComponentCoverage(record *linkv1.RecordMocksRequest, complete bool) string {
	screenPaths := map[string]bool{}
	for _, screen := range record.Screens {
		screenPaths[screen.Path] = true
		for _, state := range screen.States {
			screenPaths[state.Path] = true
		}
	}
	if complete && len(record.Components) == 0 {
		return "Include the approved components with source paths, separate demos and links to their screens."
	}
	covered := map[string]bool{}
	var missing []string
	for i, c := range record.Components {
		if c.SourcePath == "" || c.DemoPath == "" || c.SourcePath == c.DemoPath || screenPaths[c.DemoPath] || screenPaths[c.SourcePath] {
			return fmt.Sprintf("Give component %d (%q) a source and a separate interactive demo. Neither path can be a screen or state.", i+1, c.Id)
		}
		if complete && len(c.ScreenIds) == 0 {
			missing = append(missing, c.Id)
		}
		for _, id := range c.ScreenIds {
			covered[id] = true
		}
	}
	if !complete {
		return ""
	}
	if len(missing) > 0 {
		return fmt.Sprintf("Add screen_ids for %d unlinked components. Check %q.", len(missing), missing[:min(8, len(missing))])
	}
	for _, screen := range record.Screens {
		if !covered[screen.Id] {
			return "Link screen " + screen.Id + " to its reusable components with source paths and demos."
		}
	}
	return ""
}
