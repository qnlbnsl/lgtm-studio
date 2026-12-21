package link

import (
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestTerminalTranscriptReportIdentities(t *testing.T) {
	t.Parallel()
	terminal := proto.String("019abcde-0009-7000-8000-000000000009")

	for _, test := range []struct {
		name     string
		turn     uint64
		terminal *string
		accept   bool
	}{
		{name: "server", turn: 2, accept: true},
		{name: "terminal", terminal: terminal, accept: true},
		{name: "both", turn: 2, terminal: terminal},
		{name: "neither"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			output := &linkv1.ThreadOutput{
				AgentId: revisionFourAgent, StartId: revisionFourStart, RunId: revisionFourRun, ItemId: revisionFourItem,
				Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT,
				Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: "A terminal answer."}},
			}
			end := &linkv1.TurnEnded{
				AgentId: revisionFourAgent, StartId: revisionFourStart, RunId: revisionFourRun,
				Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED,
			}
			outputEvent := &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: output}}
			endEvent := &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: end}}
			// A request of a turn that the owner typed names the turn as the turn's other reports do.
			request := askedEvent(executeAsked())
			asked := request.GetRequestAsked()
			output.Turn, output.TerminalTurnId = test.turn, test.terminal
			end.Turn, end.TerminalTurnId = test.turn, test.terminal
			asked.Turn, asked.TerminalTurnId = test.turn, test.terminal
			wantOutput, wantEnd, wantAsked := ReportKind(""), ReportKind(""), ReportKind("")
			if test.accept {
				wantOutput, wantEnd, wantAsked = ReportThreadOutput, ReportTurnEnded, ReportRequestAsked
			}
			if got := ordinaryReportKind(request); got != wantAsked {
				t.Errorf("Request routed as %q, want %q.", got, wantAsked)
			}
			if got := ordinaryReportKind(outputEvent); got != wantOutput {
				t.Errorf("Thread output routed as %q, want %q.", got, wantOutput)
			}
			if got := ordinaryReportKind(endEvent); got != wantEnd {
				t.Errorf("Turn end routed as %q, want %q.", got, wantEnd)
			}
		})
	}
}
