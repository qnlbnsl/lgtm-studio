package agentactions

import (
	"encoding/json"
	"io"
	"regexp"
	"strings"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Studio implements these two named OpenPencil operations on the server.
// Both ends authorize the named operation, never general access to OpenPencil.
func UIListTool(op *pb.OpenPencilRequest) string {
	if op.GetOperation() == "call" && (op.Tool == "capture_ui_page" || op.Tool == "check_ui_item") {
		return op.Tool
	}
	return ""
}

type UIState struct {
	Key    string           `json:"key"`
	Script *pb.UiPageScript `json:"script,omitempty"`
}
type UIList struct {
	Cancel  bool      `json:"cancel,omitempty"`
	Agent   string    `json:"agent_id,omitempty"`
	Cursor  string    `json:"cursor,omitempty"`
	Queued  bool      `json:"list_queued,omitempty"`
	ID      string    `json:"list_id,omitempty"`
	Preview string    `json:"preview_id,omitempty"`
	States  []UIState `json:"states,omitempty"`
	Offset  uint32    `json:"offset,omitempty"`
	Detail  string    `json:"detail_key,omitempty"`
}

var listName = regexp.MustCompile("^[a-zA-Z0-9._-]{1,80}$")

// ParseUIList separates submissions and cancellations from queue and result reads.
func ParseUIList(op *pb.OpenPencilRequest) (UIList, bool) {
	var l UIList
	name := UIListTool(op)
	d := json.NewDecoder(strings.NewReader(op.GetArgumentsJson()))
	d.DisallowUnknownFields()
	if name == "" || op.BaseSha256 != "" || d.Decode(&l) != nil || d.Decode(new(any)) != io.EOF || strings.ContainsRune(l.Preview, 0) {
		return l, false
	}
	if l.Cursor != "" && (!l.Queued || !listName.MatchString(l.Cursor)) {
		return l, false
	}
	if l.Cancel {
		return l, listName.MatchString(l.ID) && len(l.Agent) <= 128 && !strings.ContainsRune(l.Agent, 0) &&
			!l.Queued && l.Detail == "" && l.Preview == "" && l.States == nil && l.Offset == 0
	}
	if l.Agent != "" {
		return l, false
	}
	if l.Queued {
		return l, l.Offset == 0 && l.ID == "" && l.States == nil && l.Preview == "" && l.Detail == ""
	}
	if l.Detail != "" {
		return l, l.ID == "" && l.States == nil && l.Preview == "" && !strings.ContainsRune(l.Detail, 0)
	}
	if !listName.MatchString(l.ID) {
		return l, false
	}
	if l.States == nil {
		return l, l.Preview == ""
	}
	capture := name == "capture_ui_page"
	if l.Offset != 0 || len(l.States) == 0 || len(l.States) > 128 || capture && l.Preview == "" {
		return l, false
	}
	seen := map[string]bool{}
	for i, state := range l.States {
		if capture && state.Script == nil {
			state.Script = &pb.UiPageScript{}
			l.States[i] = state
		}
		if state.Key == "" || len(state.Key) > 128 || strings.ContainsRune(state.Key, 0) || seen[state.Key] || capture != (state.Script != nil) {
			return l, false
		}
		seen[state.Key] = true
	}
	return l, true
}

// UIFlowPagesProblem checks only the envelope. Link errors belong to each page.
func UIFlowPagesProblem(flow *pb.AddUiFlowRequest) string {
	if flow.ScreenKey != "" || len(flow.Links) != 0 || len(flow.Pages) < 1 || len(flow.Pages) > 32 {
		return "Give either screen_key and links or pages with 1 to 32 screens."
	}
	seen := make(map[string]bool)
	for _, page := range flow.Pages {
		if seen[page.GetScreenKey()] {
			return "Give each screen_key only once in pages."
		}
		seen[page.GetScreenKey()] = true
	}
	return ""
}
