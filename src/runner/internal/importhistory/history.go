// Package importhistory checks the same Git range at hand-in and delivery.
package importhistory

import (
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

type Result struct {
	Paths   string
	Outside []string
	Setup   bool
}

// Check reads a pair of validated Git object names. Only final delivery requires
// the setup document, which Studio creates after the teams finish their work.
func Check(base, tip string, read func(...string) (string, error)) (Result, bool) {
	// A refresh merge inherits the owner's changes from its second parent.
	// Inspect ordinary commits (including reverted edits), merge resolutions
	// that differ from all parents, and the complete result against the base.
	changes, err := read("--no-replace-objects", "log", "--format=", "--diff-merges=combined", "--name-only", "--no-renames", "-z", base+".."+tip, "--")
	if err != nil {
		return Result{}, false
	}
	result, err := read("--no-replace-objects", "diff", "--no-ext-diff", "--no-textconv", "--name-only", "--no-renames", "-z", base, tip, "--")
	if err != nil {
		return Result{}, false
	}
	changes += result
	history := Result{Paths: changes}
	seen := make(map[string]bool)
	for name := range strings.SplitSeq(changes, "\x00") {
		if name == importpaths.Setup {
			history.Setup = true
		}
		if name != "" && !importpaths.Deliverable(name) && !seen[name] {
			seen[name] = true
			history.Outside = append(history.Outside, name)
		}
	}
	slices.Sort(history.Outside)
	return history, true
}
