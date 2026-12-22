package link

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// The link runs SetChoices and Compact on the runner within their bounds, and it numbers and
// replays ContextObserved and the two notes of a compaction within theirs (s2-extras-C1).
func TestExtrasBounds(t *testing.T) {
	t.Parallel()
	choices := func(model string, effort *string) *linkv1.Command {
		return &linkv1.Command{Id: "set-choices", Action: &linkv1.Command_SetChoices{SetChoices: &linkv1.SetChoices{
			AgentId: testAgentID, StartId: testStartID, ModelId: model, EffortId: effort,
		}}}
	}
	compact := func(turn uint64) *linkv1.Command {
		return &linkv1.Command{Id: "compact", Action: &linkv1.Command_Compact{Compact: &linkv1.Compact{
			AgentId: testAgentID, StartId: testStartID, Turn: turn,
		}}}
	}
	for _, valid := range []*linkv1.Command{choices("model", nil), choices(strings.Repeat("m", 128), proto.String("high")), compact(1)} {
		if kind, err := runnerCommandKind(valid); err != nil || kind == 0 {
			t.Fatalf("the link did not take %v for the runner", valid.GetAction())
		}
	}
	for _, invalid := range []*linkv1.Command{
		choices("", nil), choices(strings.Repeat("m", 129), nil), choices("model", proto.String("")),
		choices("model", proto.String(strings.Repeat("e", 129))), compact(0),
	} {
		if _, err := runnerCommandKind(invalid); err != ErrInvalidCommand {
			t.Fatalf("the link took %v", invalid.GetAction())
		}
	}

	observed := func(used, window uint64) *linkv1.Event {
		return &linkv1.Event{Number: 1, Report: &linkv1.Event_ContextObserved{ContextObserved: &linkv1.ContextObserved{
			AgentId: testAgentID, StartId: testStartID, RunId: testRunID, UsedTokens: used, WindowTokens: window,
		}}}
	}
	filter := NewOutgoingFilter()
	for _, valid := range []*linkv1.Event{observed(0, 1), observed(10_000_000, 10_000_000)} {
		if _, err := filter.filterReport(proto.CloneOf(valid)); err != nil {
			t.Fatalf("the filter refused %v", valid.GetContextObserved())
		}
		if !validAgentReport(valid) {
			t.Fatalf("the replay refused %v", valid.GetContextObserved())
		}
	}
	for _, invalid := range []*linkv1.Event{observed(1, 0), observed(1, 10_000_001), observed(10_000_001, 200_000)} {
		if _, err := filter.filterReport(proto.CloneOf(invalid)); err == nil {
			t.Fatalf("the filter took %v", invalid.GetContextObserved())
		}
		if validAgentReport(invalid) {
			t.Fatalf("the replay took %v", invalid.GetContextObserved())
		}
	}

	for _, kind := range []linkv1.OutputNoteKind{linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED, linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED} {
		note := &linkv1.Event{Number: 1, Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
			AgentId: testAgentID, StartId: testStartID, RunId: testRunID, Turn: 1, ItemId: testAgentID,
			Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE,
			Part: &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{Kind: kind}},
		}}}
		if !validAgentReport(note) {
			t.Fatalf("the replay refused the note %s", kind)
		}
	}
}
