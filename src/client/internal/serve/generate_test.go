package serve

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// GenerateText reaches the runner without a checkout, and the harness's text leaves the machine
// screened (s2-rest-B-C).
func TestGenerateTextIsAnsweredAndScreened(t *testing.T) {
	var asked *linkv1.GenerateText
	server := New(Options{
		Screen: func(text []byte) ([]byte, error) {
			return []byte(strings.ReplaceAll(string(text), "TOKEN-1234", "[redacted]")), nil
		},
		Generate: func(_ context.Context, request *linkv1.GenerateText) (*linkv1.GenerateTextReply, *linkv1.CallError) {
			asked = request
			if request.GetModelId() == "absent" {
				return nil, &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: "The model for Git messages is not available on this machine."}
			}
			return &linkv1.GenerateTextReply{Text: "Add TOKEN-1234 to the parser"}, nil
		},
	})
	stream := newFakeStream()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = server.Serve(ctx, stream) }()
	stream.next(t)
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}

	stream.call(&linkv1.MachineCall{CallId: callID(1), Kind: &linkv1.MachineCall_GenerateText{GenerateText: &linkv1.GenerateText{
		Harness: "claude", ModelId: "local", Prompt: "Write a commit message.",
	}}})
	if got := stream.next(t).GetReply().GetGenerateText().GetText(); got != "Add [redacted] to the parser" {
		t.Fatalf("the generated text is %q, want it screened", got)
	}
	if asked.GetPrompt() != "Write a commit message." {
		t.Fatal("the runner did not receive the call")
	}
	stream.call(&linkv1.MachineCall{CallId: callID(2), Kind: &linkv1.MachineCall_GenerateText{GenerateText: &linkv1.GenerateText{
		Harness: "claude", ModelId: "absent", Prompt: "Write a commit message.",
	}}})
	if refusal := stream.next(t).GetReply().GetError(); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED ||
		refusal.GetDetail() != "The model for Git messages is not available on this machine." {
		t.Fatalf("refusal = %v", refusal)
	}
}
