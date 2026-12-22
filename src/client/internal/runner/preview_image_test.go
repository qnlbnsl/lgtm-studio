package runner

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestPreviewScreenshotContent(t *testing.T) {
	t.Parallel()
	response := &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordResult{Fragment: "summary", ScreenshotJpeg: []byte{255, 216, 255, 217}}}}
	blocks := toolResult(response)["content"].([]map[string]string)
	if len(blocks) != 2 || !strings.Contains(blocks[0]["text"], "summary") || strings.Contains(blocks[0]["text"], "/9j/") || blocks[1]["type"] != "image" || blocks[1]["data"] != "/9j/2Q==" {
		t.Fatal(blocks)
	}
}

func TestPreviewToolArguments(t *testing.T) {
	t.Parallel()
	req, refusal := toolRequest("read_design_record", []byte(`{"kind":"preview","preview_id":"test","route":"/demo/#/icon","clicks":["button"],"screenshot":true}`))
	info := req.GetReadDesignRecord()
	if refusal != "" || !info.GetScreenshot() || info.GetRoute() != "/demo/#/icon" || info.GetPreviewId() != "test" {
		t.Fatal(req, refusal)
	}
}

func TestReadOriginalScreen(t *testing.T) {
	t.Parallel()
	req, refusal := toolRequest("read_design_record", []byte(`{"kind":"original","screen_id":"inbox","state":"empty"}`))
	got := req.GetReadDesignRecord()
	if refusal != "" || got.GetKind() != "original" || got.GetScreenId() != "inbox" || got.GetState() != "empty" {
		t.Fatal(req, refusal)
	}
}
