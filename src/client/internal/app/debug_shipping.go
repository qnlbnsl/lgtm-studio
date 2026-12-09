package app

import (
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/link"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// debugObserver attaches the temporary sender without refreshing credential
// files or allowing a busy product filter to stall an accepted agent report.
func debugObserver(observe func(*linkv1.Event, []string), filter *link.OutgoingFilter) func(*linkv1.Event, []string) {
	if observe == nil {
		return nil
	}
	return func(event *linkv1.Event, _ []string) {
		if values, ok := filter.DebugSecrets(); ok {
			observe(event, values)
		}
	}
}
