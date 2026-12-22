package link

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestTerminalTranscriptReportScreening(t *testing.T) {
	t.Parallel()
	filter := NewOutgoingFilter()
	const secret = "terminal-fixture-secret"
	filter.AddSecrets(secret)
	id := sprint5ID(24)
	prompt := &linkv1.ThreadOutput{
		AgentId: sprint5ID(20), StartId: sprint5ID(21), RunId: sprint5ID(22), ItemId: sprint5ID(23),
		TerminalTurnId: proto.String(id),
		Part:           &linkv1.ThreadOutput_OwnerPrompt{OwnerPrompt: "The input contains " + secret},
	}
	report := &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_ThreadOutput{ThreadOutput: prompt}}
	data, err := filter.encodeFilteredReport(report)
	if err != nil {
		t.Fatalf("The terminal owner's screened prompt was refused. %v", err)
	}
	if strings.Contains(string(data), secret) {
		t.Fatal("The terminal owner's text left the client with a credential.")
	}

	progress := proto.CloneOf(prompt)
	progress.Part = &linkv1.ThreadOutput_InteractiveProgress{InteractiveProgress: true}
	progress.ObservedModeId = proto.String("plan")
	progress.ObservedModelId = proto.String(secret)
	progressReport := &linkv1.Event{HappenedAt: timestamppb.New(tNow),
		Report: &linkv1.Event_ThreadOutput{ThreadOutput: progress}}
	if data, err := filter.encodeFilteredReport(progressReport); err != nil || strings.Contains(string(data), secret) {
		t.Fatalf("The progress report did not leave with its settings screened. %v", err)
	}

	end := &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
		AgentId: prompt.AgentId, StartId: prompt.StartId, RunId: prompt.RunId, TerminalTurnId: proto.String(id),
		Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED,
	}}}
	if _, err := filter.encodeFilteredReport(end); err != nil {
		t.Fatalf("The terminal owner's turn end was refused. %v", err)
	}
	end.GetTurnEnded().Turn = 1
	if _, err := filter.encodeFilteredReport(end); err == nil {
		t.Fatal("The client's link accepted a turn end with two turn identities.")
	}

	// A request of a turn that the owner typed names the turn as the turn's other reports do.
	asked := requestAskedEvent(&linkv1.PermissionAsked{
		Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Title: "Run make check",
		Subject: &linkv1.PermissionAsked_Command{Command: "make check"}, Folder: proto.String("/work/checkout"), Preview: "make check",
	})
	asked.GetRequestAsked().Turn, asked.GetRequestAsked().TerminalTurnId = 0, proto.String(id)
	if _, err := filter.encodeFilteredReport(asked); err != nil {
		t.Fatalf("The request of the terminal owner's turn was refused. %v", err)
	}
	asked.GetRequestAsked().Turn = 1
	if _, err := filter.encodeFilteredReport(asked); err == nil {
		t.Fatal("The client's link accepted a request with two turn identities.")
	}
}
