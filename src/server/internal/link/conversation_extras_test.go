package link

import (
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestConversationExtrasShapes covers the shapes of stage 2, part 8: SetChoices and Compact are
// admitted with only their declared fields and refused without a model or a turn; a reading of the
// context window routes as ContextObserved only within its bounds; and the runner's notes of a
// compaction are accepted thread output.
func TestConversationExtrasShapes(t *testing.T) {
	t.Parallel()
	choices := &linkv1.SetChoices{AgentId: revisionFourAgent, StartId: revisionFourStart, ModelId: "model", EffortId: proto.String("high")}
	kind, admitted, err := agentCommandAction(&linkv1.Command{Action: &linkv1.Command_SetChoices{SetChoices: choices}})
	if err != nil || kind != string(CommandSetChoices) || !proto.Equal(admitted.GetSetChoices(), choices) {
		t.Errorf("A valid SetChoices was admitted as %q with error %v.", kind, err)
	}
	for _, bad := range []*linkv1.SetChoices{
		{AgentId: revisionFourAgent, StartId: revisionFourStart},
		{AgentId: revisionFourAgent, StartId: revisionFourStart, ModelId: "model", EffortId: proto.String("")},
		{AgentId: "agent", StartId: revisionFourStart, ModelId: "model"},
	} {
		if _, _, err := agentCommandAction(&linkv1.Command{Action: &linkv1.Command_SetChoices{SetChoices: bad}}); err == nil {
			t.Errorf("An invalid SetChoices %v was admitted.", bad)
		}
	}

	compact := &linkv1.Compact{AgentId: revisionFourAgent, StartId: revisionFourStart, Turn: 3}
	kind, admitted, err = agentCommandAction(&linkv1.Command{Action: &linkv1.Command_Compact{Compact: compact}})
	if err != nil || kind != string(CommandCompact) || !proto.Equal(admitted.GetCompact(), compact) {
		t.Errorf("A valid Compact was admitted as %q with error %v.", kind, err)
	}
	if _, _, err := agentCommandAction(&linkv1.Command{Action: &linkv1.Command_Compact{Compact: &linkv1.Compact{
		AgentId: revisionFourAgent, StartId: revisionFourStart,
	}}}); err == nil {
		t.Error("A Compact without a turn was admitted.")
	}
	if !requiredSettlement(CommandSetChoices) || !requiredSettlement(CommandCompact) {
		t.Error("SetChoices and Compact settle without a required owner.")
	}

	reading := func(used, window uint64) *linkv1.Event {
		return &linkv1.Event{Report: &linkv1.Event_ContextObserved{ContextObserved: &linkv1.ContextObserved{
			AgentId: revisionFourAgent, StartId: revisionFourStart, RunId: revisionFourRun, UsedTokens: used, WindowTokens: window,
		}}}
	}
	for _, test := range []struct {
		used, window uint64
		want         ReportKind
	}{
		{0, 1, ReportContextObserved}, {10_000_000, 10_000_000, ReportContextObserved},
		{1, 0, ""}, {1, 10_000_001, ""}, {10_000_001, 200_000, ""},
	} {
		if got := ordinaryReportKind(reading(test.used, test.window)); got != test.want {
			t.Errorf("A reading of %d of %d tokens routes as %q, want %q.", test.used, test.window, got, test.want)
		}
	}

	for _, note := range []linkv1.OutputNoteKind{linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED, linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED} {
		output := &linkv1.ThreadOutput{
			AgentId: revisionFourAgent, StartId: revisionFourStart, RunId: revisionFourRun, ItemId: revisionFourItem, Turn: 2,
			Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE,
			Part: &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{Kind: note}},
		}
		if !validThreadOutput(output) {
			t.Errorf("The runner's note %v is not accepted.", note)
		}
	}
}
