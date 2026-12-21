package mockups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
)

var errBusyBrowser = errors.New("The preview queue reached its wait limit. Report the capacity issue to the lead. Do not poll or mark the check as failed.")

const pausedMessage = "Studio paused preview checks for this turn after repeated load failures on this revision. Stop the batch and report the blocker now. Do not sleep, retry, replace evidence or mark the work verified."

func previewUnavailable(sentence string) *linkv1.CallToolResponse {
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, Sentence: sentence}}}
}

func previewBlocked(failure *web.ImportPreviewFailure) *linkv1.CallToolResponse {
	reply := previewUnavailable(failure.Sentence)
	reply.GetRefusal().PreviewFailure = failure
	return reply
}

// Gate the interface work before dispatch. Keep live diagnostic checks available
// so the caller can demonstrate recovery without changing a saved revision.
func checkImportPreview(ctx context.Context, q querier, c caller, role string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	if c.kind != "import" {
		return nil, nil
	}
	switch req.GetTool().(type) {
	case *linkv1.CallToolRequest_RecordDesign, *linkv1.CallToolRequest_RecordMocks,
		*linkv1.CallToolRequest_RecordUiInventory, *linkv1.CallToolRequest_CaptureUiPage,
		*linkv1.CallToolRequest_CheckUiItem, *linkv1.CallToolRequest_DecideUiRegion, *linkv1.CallToolRequest_AddUiFlow:
	case *linkv1.CallToolRequest_Openpencil:
		if req.GetOpenpencil().GetOperation() != "call" {
			return nil, nil
		}
	default:
		return nil, nil
	}
	if role != "lead" && role != "team_lead" {
		return toolRefusal(errDesignRole)
	}
	failure, err := previews.AssignmentFailure(ctx, q, c.projectID, c.agent)
	if err != nil || failure == nil {
		return nil, err
	}
	return previewBlocked(failure), nil
}

// Use only the browser's typed observation. Console messages and DOM text
// come from the page and cannot decide whether to stop the batch.
func loadError(report []byte) error {
	var result struct {
		LoadFailure *struct {
			Type   string
			Status int
		}
	}
	if json.Unmarshal(report, &result) != nil {
		return errors.New("Studio could not read the browser result.")
	}
	f := result.LoadFailure
	if f == nil {
		return nil
	}
	switch f.Type {
	case "document", "script", "stylesheet":
		if f.Status >= 400 && f.Status < 600 {
			return fmt.Errorf("Studio could not load the preview %s (HTTP %d).", f.Type, f.Status)
		}
		return fmt.Errorf("Studio could not load the preview %s.", f.Type)
	default:
		return errors.New("Studio could not load the preview.")
	}
}

type previewAttempt struct {
	agent    string
	turn     int64
	revision uint32
}

// A new turn or revision can try again. This is an in-memory limit on
// retries, independent of the review verdict and the owner's requirements.
type previewFailures struct {
	mu       sync.Mutex
	failures map[previewAttempt]int
}

const maxLoadFailures = 3

func (p *previewFailures) paused(k previewAttempt) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.failures[k] >= maxLoadFailures
}

func (p *previewFailures) record(k previewAttempt, failed bool) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failures[k] >= maxLoadFailures {
		return maxLoadFailures
	}
	if !failed {
		delete(p.failures, k)
		return 0
	}
	if p.failures == nil {
		p.failures = make(map[previewAttempt]int)
	}
	if len(p.failures) >= 1024 && p.failures[k] == 0 {
		for old := range p.failures {
			delete(p.failures, old)
			break
		}
	}
	p.failures[k]++
	return p.failures[k]
}
