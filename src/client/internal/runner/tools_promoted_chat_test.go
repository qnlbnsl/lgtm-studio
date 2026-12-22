package runner

import (
	"encoding/json"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestReadPromotedChatTool(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`{}`, `{"before":"9007199254740993"}`} {
		request, refusal := toolRequest(readPromotedChatTool, json.RawMessage(raw))
		read := request.GetReadPromotedChat()
		if refusal != "" || read == nil || (raw == "{}" && read.Before != nil) || (raw != "{}" && read.GetBefore() != "9007199254740993") {
			t.Fatalf("The request %s became %v with refusal %q.", raw, request, refusal)
		}
	}
	for _, raw := range []string{`{"agent_id":"another"}`, `{"project_id":"another"}`, `{"before":1}`} {
		if _, refusal := toolRequest(readPromotedChatTool, json.RawMessage(raw)); refusal == "" {
			t.Fatalf("The tool accepted %s.", raw)
		}
	}
	result := toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadPromotedChat{
		ReadPromotedChat: &linkv1.ReadPromotedChatResult{
			Messages: []*linkv1.PromotedChatMessage{{Number: "6", Turn: "4",
				Author: linkv1.PromotedChatAuthor_PROMOTED_CHAT_AUTHOR_OWNER, Text: "Continue."}},
			NextBefore: proto.String("6"),
		},
	}})
	content, _ := result["content"].([]map[string]string)
	const want = `{"messages":[{"author":"owner","number":"6","text":"Continue.","turn":"4"}],"next_before":"6"}`
	if len(content) != 1 || content[0]["text"] != want {
		t.Fatalf("The lead received %v, want %s.", result, want)
	}
}
