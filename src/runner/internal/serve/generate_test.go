package serve

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// GenerateText reaches the runner without a checkout, and the harness's text leaves the machine
// screened (s2-rest-B-C).
func TestGenerateTextIsAnsweredAndScreened(t *testing.T) {
	t.Parallel()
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
			return &linkv1.GenerateTextReply{Text: "Add TOKEN-1234 to the parser", ObservedSelection: &v1.ModelObservedSelection{ResolutionId: "resolution"}}, nil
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
	observed := stream.next(t).GetReply().GetGenerateText()
	if observed.GetObservedSelection().GetResolutionId() != "resolution" {
		t.Fatal("screening discarded the observed selection")
	}
	if got := observed.GetText(); got != "Add [redacted] to the parser" {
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

func TestLegacyGenerationUsesCompatibleRefusals(t *testing.T) {
	t.Parallel()
	for _, kind := range []linkv1.CallErrorKind{
		linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_QUOTA_EXHAUSTED,
		linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_ACCOUNT_BLOCKED,
		linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_OUTCOME_UNCERTAIN,
		linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED,
	} {
		t.Run(kind.String(), func(t *testing.T) {
			t.Parallel()
			server := New(Options{Generate: func(context.Context, *linkv1.GenerateText) (*linkv1.GenerateTextReply, *linkv1.CallError) {
				return nil, &linkv1.CallError{Kind: kind, Detail: "A screened refusal."}
			}})
			stream := newFakeStream()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go func() { _ = server.Serve(ctx, stream) }()
			stream.next(t)
			stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}
			stream.call(&linkv1.MachineCall{CallId: callID(1), Kind: &linkv1.MachineCall_GenerateText{GenerateText: &linkv1.GenerateText{Harness: "claude", ModelId: "opus", Prompt: "Write a message."}}})
			want := kind
			if kind != linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
				want = linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER
			}
			if got := stream.next(t).GetReply().GetError(); got.GetKind() != want || got.GetDetail() != "A screened refusal." {
				t.Fatalf("legacy refusal = %v, want %v", got, want)
			}
		})
	}
}

func TestGovernedGenerationReplaysDurableReplyAcrossServerRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	count := 0
	request := &linkv1.MachineCall{CallId: callID(7), Kind: &linkv1.MachineCall_GenerateText{GenerateText: &linkv1.GenerateText{Harness: "claude", ModelId: "approved", Prompt: "Write a commit message.", LaunchPolicy: &v1.ModelLaunchPolicy{ResolutionId: "resolution"}}}}
	run := func(server *Server, call *linkv1.MachineCall) *linkv1.CallReply {
		stream := newFakeStream()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() { _ = server.Serve(ctx, stream) }()
		stream.next(t)
		stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}
		stream.call(call)
		return stream.next(t).GetReply()
	}
	generate := func(context.Context, *linkv1.GenerateText) (*linkv1.GenerateTextReply, *linkv1.CallError) {
		count++
		return &linkv1.GenerateTextReply{Text: "Preserve the parser", ObservedSelection: &v1.ModelObservedSelection{ResolutionId: "resolution"}}, nil
	}
	first := run(New(Options{GenerationStateDir: dir, Generate: generate}), request)
	replay := run(New(Options{GenerationStateDir: dir, Generate: generate}), request)
	if count != 1 || replay.GetGenerateText().GetText() != first.GetGenerateText().GetText() || replay.GetGenerateText().GetObservedSelection().GetResolutionId() != "resolution" {
		t.Fatalf("generation ran %d times or lost its durable observation", count)
	}
}

func TestGenerationReconciliationFencesALateOriginalCall(t *testing.T) {
	t.Parallel()
	count := 0
	server := New(Options{GenerationStateDir: t.TempDir(), Generate: func(context.Context, *linkv1.GenerateText) (*linkv1.GenerateTextReply, *linkv1.CallError) {
		count++
		return &linkv1.GenerateTextReply{Text: "Unexpected"}, nil
	}})
	stream := newFakeStream()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = server.Serve(ctx, stream) }()
	stream.next(t)
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}
	original := &linkv1.GenerateText{Harness: "claude", ModelId: "approved", Prompt: "Write the message.", LaunchPolicy: &v1.ModelLaunchPolicy{ResolutionId: "resolution"}}
	stream.call(&linkv1.MachineCall{CallId: callID(8), Kind: &linkv1.MachineCall_GenerationOutcome{GenerationOutcome: &linkv1.GenerationOutcome{OriginalCallId: callID(7), OriginalRequest: original}}})
	if stream.next(t).GetReply().GetError() == nil {
		t.Fatal("missing original should have a definitive failure")
	}
	stream.call(&linkv1.MachineCall{CallId: callID(7), Kind: &linkv1.MachineCall_GenerateText{GenerateText: original}})
	if stream.next(t).GetReply().GetError() == nil || count != 0 {
		t.Fatal("late original executed after reconciliation")
	}
}

func TestPendingGenerationRequiresCleanupAcrossRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	generated, reconciled := 0, 0
	request := &linkv1.GenerateText{Harness: "claude", ModelId: "approved", Prompt: "Write the message.", LaunchPolicy: &v1.ModelLaunchPolicy{ResolutionId: "resolution"}}
	run := func(server *Server, call *linkv1.MachineCall) *linkv1.CallReply {
		stream := newFakeStream()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() { _ = server.Serve(ctx, stream) }()
		stream.next(t)
		stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}}
		stream.call(call)
		return stream.next(t).GetReply()
	}
	generator := func(context.Context, *linkv1.GenerateText) (*linkv1.GenerateTextReply, *linkv1.CallError) {
		generated++
		return nil, &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_OUTCOME_UNCERTAIN}
	}
	original := &linkv1.MachineCall{CallId: callID(9), Kind: &linkv1.MachineCall_GenerateText{GenerateText: request}}
	run(New(Options{GenerationStateDir: dir, Generate: generator}), original)
	server := New(Options{GenerationStateDir: dir, Generate: generator, ReconcileGeneration: func(context.Context, *linkv1.GenerateText) *linkv1.CallError {
		reconciled++
		if reconciled == 1 {
			return nil
		}
		return &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: "Cleanup is proved."}
	}})
	query := &linkv1.MachineCall{CallId: callID(10), Kind: &linkv1.MachineCall_GenerationOutcome{GenerationOutcome: &linkv1.GenerationOutcome{OriginalCallId: original.CallId, OriginalRequest: request}}}
	if run(server, query).GetError().GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_OUTCOME_UNCERTAIN {
		t.Fatal("unproved cleanup became a definitive result")
	}
	if run(server, query).GetError().GetDetail() != "Cleanup is proved." {
		t.Fatal("proved cleanup was not retained")
	}
	if run(New(Options{GenerationStateDir: dir, Generate: generator}), original).GetError().GetDetail() != "Cleanup is proved." || generated != 1 || reconciled != 2 {
		t.Fatal("restart executed a pending generation again")
	}
}
