package notify

import (
	"context"
	"net/url"
	"strings"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RecordNightlyRun writes one owner notification alongside the settled run.
func (s *Service) RecordNightlyRun(ctx context.Context, tx *store.Tx, runID, projectID string, state lgtmv1.RunState) error {
	settings, err := readDispatchSettings(ctx, tx)
	if err != nil {
		return err
	}
	outcome := strings.ToLower(strings.TrimPrefix(state.String(), "RUN_STATE_"))
	pending, err := insert(ctx, tx, settings, candidate{
		event: lgtmv1.NotifyEvent_NOTIFY_EVENT_NIGHTLY_RUN, sourceID: runID, sourceKey: runID,
		title: "Nightly full run " + outcome + ".",
		route: "/p/" + url.PathEscape(projectID) + "/actions?run=" + url.QueryEscape(runID),
	}, s.now())
	if err == nil && pending {
		s.Wake()
	}
	return err
}
