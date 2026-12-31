package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
)

func previewSelection(req *linkv1.ReadDesignRecordRequest) (*webv1.OpenMockFrameRequest, error) {
	screen, component := req.GetScreenId(), req.GetComponentId()
	if req.PreviewId != nil || req.Route != nil || (screen == "") == (component == "") || !validBrowserOptions(req) ||
		(screen != "" && !screenID.MatchString(screen)) || (component != "" && (!validID(component) || req.State != nil)) {
		return nil, errInvalid
	}
	return &webv1.OpenMockFrameRequest{ScreenId: screen, ComponentId: component, State: req.State}, nil
}

var (
	cssProperty   = regexp.MustCompile("^[a-zA-Z_-][a-zA-Z0-9_-]{0,99}$")
	rootDataName  = regexp.MustCompile("^data-[a-z0-9-]{1,48}$")
	rootDataValue = regexp.MustCompile("^[A-Za-z0-9_-]{1,48}$")
)

func hasStyleOptions(req *linkv1.ReadDesignRecordRequest) bool {
	return req.StyleSelector != nil || len(req.StyleProperties) > 0 || req.ColorScheme != nil || len(req.StyleAttributes) > 0
}

func validBrowserOptions(req *linkv1.ReadDesignRecordRequest) bool {
	if req.ColorScheme != nil && req.GetColorScheme() != "light" && req.GetColorScheme() != "dark" {
		return false
	}
	if len(req.StyleAttributes) > 4 || len(req.StyleProperties) > 16 {
		return false
	}
	for key, value := range req.StyleAttributes {
		if !rootDataName.MatchString(key) || !rootDataValue.MatchString(value) {
			return false
		}
	}
	if req.StyleSelector != nil {
		selector := req.GetStyleSelector()
		if len(req.StyleProperties) == 0 || strings.TrimSpace(selector) == "" || len(selector) > 200 || strings.Contains(selector, ">>") {
			return false
		}
	}
	seen := map[string]bool{}
	for _, name := range req.StyleProperties {
		if seen[name] || !cssProperty.MatchString(name) {
			return false
		}
		seen[name] = true
	}
	if req.Cursor != nil || len(req.Clicks) > 3 || (req.GetViewport() != "" && req.GetViewport() != "phone" && req.GetViewport() != "desktop") {
		return false
	}
	for _, selector := range req.Clicks {
		if strings.TrimSpace(selector) == "" || len(selector) > 200 || strings.Contains(selector, ">>") {
			return false
		}
	}
	return true
}

var errReviewService = errors.New("The isolated review browser is unavailable.")

func (s *Service) reviewPreview(ctx context.Context, q querier, c caller, req *linkv1.ReadDesignRecordRequest) (*linkv1.CallToolResponse, error) {
	if req.PreviewId != nil {
		return s.reviewLive(ctx, q, c, req)
	}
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
	inputs := new(previewInputs)
	handler, suffix := s.previewPage(entry, saved, inputs)
	report, err := s.inspectBrowser(ctx, t, handler, suffix, req, map[string]any{
		"agent": fmt.Sprintf("%x", sha256.Sum256([]byte(key.agent))),
	})
	var image []byte
	if err == nil {
		report, image, err = splitImage(report, req.Screenshot)
		if err == nil && req.GetKind() == "preview_review" && len(image) > 0 {
			if _, err := sweepPicture(image); err != nil {
				image = nil
			}
		}
	}
	if err == nil {
		err = loadError(report)
	}
	if err != nil {
		if errors.Is(err, errBusyBrowser) {
			if req.GetKind() == "preview_review" {
				return previewUnavailable("Studio could not admit this page. No check was recorded. Keep this cursor and resume when browser capacity is available."), nil
			}
			return previewUnavailable(err.Error()), nil
		}
		if errors.Is(err, errReviewService) {
			if saved.reviewing {
				if _, err := s.savePreviewObservation(ctx, key, t, req, nil, false, nil); err != nil {
					return nil, err
				}
			}
			return previewUnavailable(err.Error()), nil
		}
		if saved.reviewing {
			// A failed load is still a current observation. An empty report
			// represents an unreadable inspection and yields a failed outcome.
			if report == nil {
				report = []byte{}
			}
			if _, saveErr := s.savePreviewObservation(ctx, key, t, req, report, false, nil); saveErr != nil {
				return nil, saveErr
			}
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
	var observation string
	if saved.reviewing {
		observation, err = s.savePreviewObservation(ctx, key, t, req, report, len(image) > 0, inputs.snapshot())
		if err != nil {
			return nil, err
		}
	}
	if observation == "" && req.GetKind() == "preview_review" {
		return previewUnavailable("This picture was not recorded. The assignment or submitted revision changed. Restart preview_review without a cursor."), nil
	}
	if observation == "" {
		observation = previewOutcome(report, len(req.Clicks), "", len(image) > 0)
	}
	if !saved.reviewing && (observation == "viewed" || observation == "interactive") && len(image) > 0 {
		if err := saveOriginal(ctx, s.options.Store, key, t, req, saved.record, image); err != nil {
			return nil, err
		}
	}
	fragment, err := json.Marshal(struct {
		Commit      string          `json:"commit"`
		Entry       string          `json:"entry"`
		State       string          `json:"state,omitempty"`
		Browser     json.RawMessage `json:"browser"`
		Observation string          `json:"observation"`
	}{saved.record.Commit, entry, req.GetState(), report, observation})
	if err != nil {
		return nil, err
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordResult{
		Revision: uint64(saved.number), Fragment: string(fragment), ScreenshotJpeg: image,
	}}}, nil
}

// Use the website's handler and release the capability before returning.
// No owner session, arbitrary navigation or agent-supplied checkout enters Chromium.
func (s *Service) inspectFrame(ctx context.Context, t target, handler http.Handler, suffix string, req *linkv1.ReadDesignRecordRequest) (json.RawMessage, error) {
	return s.inspectBrowser(ctx, t, handler, suffix, req, nil)
}
func (s *Service) inspectBrowser(ctx context.Context, t target, handler http.Handler, suffix string, req *linkv1.ReadDesignRecordRequest, session map[string]any) (json.RawMessage, error) {
	if s.options.Display == nil || s.options.ReviewBrowserURL == "" {
		return nil, fmt.Errorf("%w The isolated review browser is not configured on this server. Report this to the lead without requesting a shared tab.", errReviewService)
	}
	wait := 34 * time.Second
	if req.GetKind() == "preview_review" {
		wait = 220 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	// Leave display ports for the owner while a burst waits for Chromium.
	if s.browserSlots != nil {
		select {
		case s.browserSlots <- struct{}{}:
			defer func() { <-s.browserSlots }()
		case <-ctx.Done():
			return nil, errBusyBrowser
		}
	}
	var frame display.Frame
	for {
		var err error
		frame, err = s.options.Display.Open(ctx, display.Spec{Internal: true, Kind: display.KindPage, Owner: frameOwner + t.key(), Handler: handler, KeyInPath: true})
		if err == nil {
			break
		}
		if connect.CodeOf(err) != connect.CodeResourceExhausted {
			return nil, fmt.Errorf("%w A preview port is unavailable. Retry after another preview closes.", errReviewService)
		}
		select {
		case <-ctx.Done():
			return nil, errBusyBrowser
		case <-time.After(250 * time.Millisecond):
		}
	}
	defer s.options.Display.Release(frame.ID)
	address, err := url.Parse(frame.URL)
	if err != nil {
		return nil, fmt.Errorf("%w The preview address is invalid.", errReviewService)
	}
	if session == nil {
		session = make(map[string]any)
	}
	inputs, trace := handler.(*previewInputs)
	if trace {
		session["traceMessages"] = true
	}
	session["port"] = frame.Port
	session["path"] = address.Path + suffix
	session["viewport"] = req.GetViewport()
	session["clicks"] = append([]string{}, req.Clicks...)
	session["screenshot"] = req.Screenshot
	if req.GetKind() == "preview_review" {
		session["auditLinks"] = true
		var position sweepPosition
		if err := json.Unmarshal([]byte(req.GetCursor()), &position); err == nil {
			session["auditScroll"] = position.Scroll
			session["auditPane"] = position.Pane
			session["auditLayout"] = position.Layout
			session["auditOffset"] = position.Offset
			session["auditManifest"] = position.Manifest
		}
	}
	if req.StyleSelector != nil {
		session["style_selector"] = req.GetStyleSelector()
	}
	if len(req.StyleProperties) > 0 {
		session["style_properties"] = req.StyleProperties
	}
	if len(req.StyleAttributes) > 0 {
		session["style_attributes"] = req.StyleAttributes
	}
	if req.ColorScheme != nil {
		session["color_scheme"] = req.GetColorScheme()
	}
	payload, _ := json.Marshal(session)
	call, err := http.NewRequestWithContext(ctx, http.MethodPost, s.options.ReviewBrowserURL+"/inspect", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("%w The review browser address is invalid.", errReviewService)
	}
	call.Header.Set("Content-Type", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// Retry a lost inspection once. Only a refusal before admission is
	// safe to replay when a check can click a control.
	var response *http.Response
	for attempt := 0; ; attempt++ {
		response, err = client.Do(call)
		busy := err == nil && response.StatusCode == http.StatusTooManyRequests
		lost := err != nil || response.StatusCode == http.StatusServiceUnavailable || response.StatusCode == http.StatusBadGateway
		if !busy && !lost {
			break
		}
		if inputs, ok := handler.(*previewInputs); ok {
			inputs.fail()
		}
		if err == nil {
			response.Body.Close()
		}
		if attempt > 0 || (lost && len(req.Clicks) > 0) || ctx.Err() != nil {
			if busy {
				return nil, errBusyBrowser
			}
			return nil, fmt.Errorf("%w The isolated review browser could not be reached. Report the infrastructure issue to the lead.", errReviewService)
		}
		select {
		case <-ctx.Done():
			return nil, errBusyBrowser
		case <-time.After(500 * time.Millisecond):
		}
		call.Body, _ = call.GetBody()
	}
	defer response.Body.Close()
	limit := recordPageBytes
	if req.Screenshot {
		limit += 44 * 1024
	}
	readLimit := limit
	if trace {
		readLimit += 3072
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, int64(readLimit+1)))
	if trace && len(raw) <= readLimit {
		raw = inputs.stripMessageReads(raw)
	}
	if response.StatusCode != http.StatusOK || err != nil || len(raw) > limit || !json.Valid(raw) || bytes.Contains(raw, []byte(address.Path)) {
		return nil, errors.New("The browser could not inspect this preview. Check the saved entry and its assets.")
	}
	return raw, nil
}

func (s *Service) ReviewBrowserHealthy(ctx context.Context) bool {
	if s.options.ReviewBrowserURL == "" || s.options.Display == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.options.ReviewBrowserURL+"/ready", nil)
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
