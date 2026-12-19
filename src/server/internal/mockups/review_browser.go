package mockups

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
)

func previewSelection(req *linkv1.ReadDesignRecordRequest) (*webv1.OpenMockFrameRequest, error) {
	screen, component := req.GetScreenId(), req.GetComponentId()
	if (screen == "") == (component == "") || req.Cursor != nil || len(req.Clicks) > 3 ||
		(screen != "" && !screenID.MatchString(screen)) || (component != "" && (!validID(component) || req.State != nil)) ||
		(req.GetViewport() != "" && req.GetViewport() != "phone" && req.GetViewport() != "desktop") {
		return nil, errInvalid
	}
	for _, selector := range req.Clicks {
		if strings.TrimSpace(selector) == "" || len(selector) > 200 || strings.Contains(selector, ">>") {
			return nil, errInvalid
		}
	}
	return &webv1.OpenMockFrameRequest{ScreenId: screen, ComponentId: component, State: req.State}, nil
}

var errReviewService = errors.New("The isolated review browser is unavailable.")

func (s *Service) reviewPreview(ctx context.Context, q querier, c caller, req *linkv1.ReadDesignRecordRequest) (*linkv1.CallToolResponse, error) {
	t := c.target
	selection, err := previewSelection(req)
	if err != nil {
		return toolRefusal(err)
	}
	saved, err := selectMock(ctx, q, t.key(), "", 0)
	if errors.Is(err, pgx.ErrNoRows) {
		return toolRefusal(errMissingPath)
	}
	if err != nil {
		return nil, err
	}
	entry := framePage(selection, saved.record)
	if entry == "" {
		return toolRefusal(errMissingPath)
	}
	saved.place, err = previewCheckout(ctx, q, t.projectID, saved.place)
	if err != nil {
		return nil, err
	}
	var turn int64
	if err := q.QueryRow(ctx, "SELECT coalesce(active_turn,0) FROM agents WHERE id=$1", c.agent).Scan(&turn); err != nil {
		return nil, err
	}
	key := previewAttempt{c.agent, turn, saved.number}
	return link.PreparePreview(ctx, func(ctx context.Context) (*linkv1.CallToolResponse, error) {
		saved.reviewing = c.reviewing
		return s.inspectSavedPreview(ctx, key, t, req, entry, saved)
	})
}

func (s *Service) inspectSavedPreview(ctx context.Context, key previewAttempt, t target, req *linkv1.ReadDesignRecordRequest, entry string, saved mockRevision) (*linkv1.CallToolResponse, error) {
	if s.previewLoads.paused(key) {
		return previewUnavailable(pausedMessage), nil
	}
	handler, suffix := s.previewPage(entry, saved)
	report, err := s.inspectFrame(ctx, t, handler, suffix, req)
	if err == nil {
		err = loadError(report)
	}
	if err != nil {
		if errors.Is(err, errBusyBrowser) || errors.Is(err, errReviewService) {
			if saved.reviewing {
				if err := s.savePreviewObservation(ctx, key, t, req, nil); err != nil {
					return nil, err
				}
			}
			return previewUnavailable(err.Error()), nil
		}
		switch s.previewLoads.record(key, true) {
		case 2:
			return previewUnavailable(err.Error() + " Two previews failed to load. Stop the batch and report the blocker now. Do not sleep or retry."), nil
		case maxLoadFailures:
			return previewUnavailable(err.Error() + " " + pausedMessage), nil
		}
		return previewUnavailable(err.Error() + " This page is unverified. Do not sleep or retry the batch. Check one other page before reporting the blocker."), nil
	}
	s.previewLoads.record(key, false)
	if saved.reviewing {
		if err := s.savePreviewObservation(ctx, key, t, req, report); err != nil {
			return nil, err
		}
	}
	fragment, err := json.Marshal(struct {
		Commit  string          `json:"commit"`
		Entry   string          `json:"entry"`
		Browser json.RawMessage `json:"browser"`
	}{saved.record.Commit, entry, report})
	if err != nil {
		return nil, err
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordResult{
		Revision: uint64(saved.number), Fragment: string(fragment),
	}}}, nil
}

// Use the website's handler and release the capability before returning.
// No owner session, arbitrary navigation or agent-supplied checkout enters Chromium.
func (s *Service) inspectFrame(ctx context.Context, t target, handler http.Handler, suffix string, req *linkv1.ReadDesignRecordRequest) (json.RawMessage, error) {
	if s.options.Display == nil || s.options.ReviewBrowserURL == "" {
		return nil, fmt.Errorf("%w The isolated review browser is not configured on this server. Report this to the lead without requesting a shared tab.", errReviewService)
	}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	frame, err := s.options.Display.Open(ctx, display.Spec{Kind: display.KindPage, Owner: frameOwner + t.key(), Handler: handler, KeyInPath: true})
	if err != nil {
		return nil, fmt.Errorf("%w A preview port is unavailable. Retry after another preview closes.", errReviewService)
	}
	defer s.options.Display.Release(frame.ID)
	address, err := url.Parse(frame.URL)
	if err != nil {
		return nil, fmt.Errorf("%w The preview address is invalid.", errReviewService)
	}
	payload, _ := json.Marshal(map[string]any{"port": frame.Port, "path": address.Path + suffix, "viewport": req.GetViewport(), "clicks": append([]string{}, req.Clicks...)})
	call, err := http.NewRequestWithContext(ctx, http.MethodPost, s.options.ReviewBrowserURL+"/inspect", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("%w The review browser address is invalid.", errReviewService)
	}
	call.Header.Set("Content-Type", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(call)
	if err != nil {
		return nil, fmt.Errorf("%w The isolated review browser could not be reached. Report the infrastructure issue to the lead.", errReviewService)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusServiceUnavailable {
		return nil, errBusyBrowser
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, recordPageBytes+1))
	if response.StatusCode != http.StatusOK || err != nil || len(raw) > recordPageBytes || !json.Valid(raw) || bytes.Contains(raw, []byte(address.Path)) {
		return nil, errors.New("The browser could not inspect this preview. Check the saved entry and its assets.")
	}
	return raw, nil
}

func (s *Service) ReviewBrowserHealthy(ctx context.Context) bool {
	if s.options.ReviewBrowserURL == "" || s.options.Display == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.options.ReviewBrowserURL+"/health", nil)
	if err != nil {
		return false
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode == http.StatusNoContent
}
