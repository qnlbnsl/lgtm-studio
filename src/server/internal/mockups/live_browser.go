package mockups

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func liveRoute(req *linkv1.ReadDesignRecordRequest) (string, error) {
	if !validBrowserOptions(req) || req.ScreenId != nil || req.ComponentId != nil || req.State != nil || req.GetPreviewId() == "" || len(req.GetPreviewId()) > 64 {
		return "", errInvalid
	}
	route := req.GetRoute()
	if route == "" {
		route = "/"
	}
	u, err := url.Parse(route)
	if err != nil || len(route) > 1200 || !strings.HasPrefix(route, "/") || u.IsAbs() || u.Host != "" || strings.HasPrefix(u.Path, "//") || strings.ContainsAny(u.Path, "\\\r\n\x00") {
		return "", errInvalid
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return "", errInvalid
		}
	}
	return route, nil
}

func splitImage(raw json.RawMessage, requested bool) (json.RawMessage, []byte, error) {
	if !requested {
		return raw, nil, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, nil, errInvalid
	}
	var image []byte
	if data, ok := fields["screenshot"]; ok {
		if json.Unmarshal(data, &image) != nil || len(image) > 32<<10 || !bytes.HasPrefix(image, []byte{0xff, 0xd8}) {
			return nil, nil, errInvalid
		}
		delete(fields, "screenshot")
	}
	report, err := json.Marshal(fields)
	if err != nil || len(report) > recordPageBytes {
		return nil, nil, errInvalid
	}
	return report, image, nil
}

// Development pages may include uncommitted changes. They never write an
// import_preview_observation or stand in for the saved revision.
func (s *Service) reviewLive(ctx context.Context, q querier, c caller, req *linkv1.ReadDesignRecordRequest) (*linkv1.CallToolResponse, error) {
	route, err := liveRoute(req)
	if err != nil || c.projectID == "" || s.options.ImportPage == nil {
		return toolRefusal(errInvalid)
	}
	id := req.GetPreviewId()
	launch, err := previews.ImportLaunch(ctx, q, id, c.agent)
	if errors.Is(err, pgx.ErrNoRows) {
		if failure, err := previews.FailedImportLaunch(ctx, q, id, c.agent, nil); err != nil {
			return nil, err
		} else if failure != nil {
			return previewBlocked(failure), nil
		}
		return previewUnavailable("No running import preview with that ID is available to this assignment. Check the preview status with the lead. Do not retry in a loop."), nil
	}
	starting := errors.Is(err, previews.ErrImportStarting)
	if err != nil && !starting {
		return nil, err
	}
	return link.PreparePreview(ctx, func(ctx context.Context) (*linkv1.CallToolResponse, error) {
		if starting {
			err := previews.WaitImportLaunch(ctx, s.options.Store, id, c.agent, launch)
			if errors.Is(err, previews.ErrImportStarting) {
				return previewUnavailable(err.Error()), nil
			}
			if errors.Is(err, pgx.ErrNoRows) {
				var failure *web.ImportPreviewFailure
				if err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
					var lookupErr error
					failure, lookupErr = previews.FailedImportLaunch(ctx, tx, id, c.agent, &launch)
					return lookupErr
				}); err != nil {
					return nil, err
				}
				if failure != nil {
					return previewBlocked(failure), nil
				}
				return previewUnavailable("The preview stopped or the assignment changed during startup. Check with the launching lead."), nil
			}
			if err != nil {
				return nil, err
			}
		}
		handler := s.options.ImportPage(id, launch.ID, c.agent, launch.Assignment)
		scope := map[string]any{
			"agent":   fmt.Sprintf("%x", sha256.Sum256([]byte(c.agent))),
			"session": fmt.Sprintf("%x", sha256.Sum256([]byte(launch.ID+"/"+launch.Assignment))),
		}
		report, err := s.inspectBrowser(ctx, c.target, handler, route[1:], req, scope)
		if errors.Is(err, errBusyBrowser) {
			return previewUnavailable(err.Error()), nil
		}
		var image []byte
		if err == nil {
			report, image, err = splitImage(report, req.Screenshot)
		}
		reason := web.PreviewFailureReason_PREVIEW_FAILURE_REASON_BROWSER
		if err == nil {
			reason = liveFailure(report)
		}
		var failure *web.ImportPreviewFailure
		err = s.options.Store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			var saveErr error
			failure, saveErr = previews.RecordImportPage(ctx, tx, id, c.agent, launch, route, reason)
			return saveErr
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, previews.ErrImportStarting) {
				return previewUnavailable("The assignment or preview changed during the check. Discard this observation."), nil
			}
			return nil, err
		}
		if failure != nil {
			return previewBlocked(failure), nil
		}
		data, err := json.Marshal(map[string]any{"live": true, "preview_id": id, "launch_id": launch.ID, "route": route, "browser": report})
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordResult{Fragment: string(data), ScreenshotJpeg: image}}}, nil
	})
}

// A missed click or a console message does not establish a broken launch.
func liveFailure(report []byte) web.PreviewFailureReason {
	var observation struct {
		RuntimeFailure bool
		LoadFailure    *struct{ Type string }
	}
	if json.Unmarshal(report, &observation) != nil {
		return web.PreviewFailureReason_PREVIEW_FAILURE_REASON_BROWSER
	}
	if f := observation.LoadFailure; f != nil {
		switch f.Type {
		case "script":
			return web.PreviewFailureReason_PREVIEW_FAILURE_REASON_SCRIPT
		case "stylesheet":
			return web.PreviewFailureReason_PREVIEW_FAILURE_REASON_STYLESHEET
		default:
			return web.PreviewFailureReason_PREVIEW_FAILURE_REASON_DOCUMENT
		}
	}
	if observation.RuntimeFailure {
		return web.PreviewFailureReason_PREVIEW_FAILURE_REASON_RUNTIME
	}
	return 0
}
