package runner

import (
	"context"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"testing"
)

func TestTemporaryDebugOutputRetainsAgentTextAndIdentity(t *testing.T) {
	t.Parallel()
	var agent, text string
	r := &Runner{opts: Options{DebugOutput: func(e *linkv1.Event, snapshot func() ([]string, bool)) {
		agent = e.GetThreadOutput().GetAgentId()
		text = e.GetThreadOutput().GetText().GetText()
	}}}
	e := &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{AgentId: "agent-one", StartId: "start-one", Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: "arbitrary\nλ tool and source text"}}}}}
	r.ctx = t.Context()
	r.opts.Emit = func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil }
	if _, err := r.emit(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	if _, err := r.emitTaken(nil, e, keeperTakenMark{}); err != nil {
		t.Fatal(err)
	}
	if agent != "agent-one" || text != "arbitrary\nλ tool and source text" {
		t.Fatalf("lost captured output: %q %q", agent, text)
	}
}
