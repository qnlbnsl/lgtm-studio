package link

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/synctest"

	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const sprint5ScreeningValue = "planted-fixture-credential-6c8c"

func sprint5TextEvent(run string) *linkv1.Event {
	return &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_ThreadOutput{
		ThreadOutput: &linkv1.ThreadOutput{
			AgentId: sprint5ID(20), StartId: sprint5ID(21), RunId: run, Turn: 2, ItemId: sprint5ID(30),
			Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT,
			Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: "a café"}},
		},
	}}
}

func sprint5Inventory(run string, count int) *linkv1.Event {
	inventory := &linkv1.AgentStarts{}
	for i := range count {
		inventory.Starts = append(inventory.Starts, &linkv1.HeldAgentStart{
			AgentId: sprint5ID(100 + i), StartId: sprint5ID(200 + i), RunId: run, ProcessAlive: i%2 == 0,
		})
	}
	return &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_AgentStarts{AgentStarts: inventory}}
}

func sprint5ReportCases() map[string]*linkv1.Event {
	actions := sprint5Commands("/fixture/repo")
	run := sprint5ID(12)
	eventTime := timestamppb.New(tNow)
	end := sprint5ActionReport(run, actions[3])
	text := sprint5TextEvent(run)
	tool, note := proto.CloneOf(text), proto.CloneOf(text)
	tool.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS
	tool.GetThreadOutput().Part = &linkv1.ThreadOutput_Tool{Tool: &linkv1.OutputTool{
		Title: "Read a file", Revision: math.MaxInt64, Status: linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS, Kind: linkv1.ToolKind_TOOL_KIND_READ,
	}}
	note.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE
	note.GetThreadOutput().Part = &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{
		Kind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED, Subject: proto.String("Read a file"),
	}}
	return map[string]*linkv1.Event{
		"start": sprint5ActionReport(run, actions[0]),
		"start failure": {HappenedAt: eventTime, Report: &linkv1.Event_AgentStartFailed{
			AgentStartFailed: &linkv1.AgentStartFailed{
				AgentId: sprint5ID(20), StartId: actions[0].Id, RunId: run,
				Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED,
			},
		}},
		"start installing": {HappenedAt: eventTime, Report: &linkv1.Event_AgentStartInstalling{
			AgentStartInstalling: &linkv1.AgentStartInstalling{
				AgentId: sprint5ID(20), StartId: actions[0].Id, RunId: run, Tool: "node",
			},
		}},
		"text": text, "tool": tool, "note": note,
		"turn end": {HappenedAt: eventTime, Report: &linkv1.Event_TurnEnded{
			TurnEnded: &linkv1.TurnEnded{AgentId: sprint5ID(20), StartId: actions[0].Id, RunId: run,
				Turn: 2, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED},
		}},
		"agent end":           end,
		"description refusal": sprint5ActionReport(run, actions[4]),
		"repository": {HappenedAt: eventTime, Report: &linkv1.Event_RepositoryMade{
			RepositoryMade: &linkv1.RepositoryMade{
				OperationId: actions[5].GetMakeRepository().OperationId, CommandId: actions[5].Id,
				Result: &linkv1.RepositoryMade_Facts{Facts: &linkv1.FolderFacts{
					Name: "new-repo", ResolvedPath: "/fixture/repo/new-repo", MainBranch: "main",
					CheckedOutBranch: proto.String("main"), Clean: true,
				}},
			},
		}},
		"empty inventory":     sprint5Inventory(run, 0),
		"populated inventory": sprint5Inventory(run, 126),
	}
}

func TestSprint5ReportShapes(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	for _, name := range []string{"start", "start failure", "start installing", "text", "tool", "note", "turn end", "agent end", "description refusal", "repository", "empty inventory", "populated inventory"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			folder, _ := newState(t)
			store := mustCreate(t, folder, StoreOptions{})
			sprint5RequireAppend(t, store, NewOutgoingFilter(), sprint5ReportCases()[name], 1)
		})
	}
	t.Run("invalid reports leave next unchanged", func(t *testing.T) {
		t.Parallel()
		testSprint5InvalidReports(t, sprint5ReportCases())
	})
	t.Run("safe optional fields", testSprint5SafeOptionals)
	t.Run("exact encoded description size", testSprint5DescriptionBudget)
	t.Run("proposed number counts toward the whole event", testSprint5WholeEventBudget)
	t.Run("retained screening", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, testSprint5RetainedScreening)
	})
	t.Run("adoption validates covered rows", testSprint5AdoptionValidation)
	t.Run("fixed screening diagnostic", testSprint5ScreenedReplayDiagnostic)
}

func sprint5RequireAppend(t *testing.T, store *Store, filter *OutgoingFilter, candidate *linkv1.Event, want uint64) {
	t.Helper()
	n, err := store.appendFilteredReport(t.Context(), filter, candidate)
	if err != nil || n != want {
		t.Fatalf("the healthy report did not commit at event %d", want)
	}
	rows, err := store.Read(n, 1)
	if err != nil || len(rows) != 1 || rows[0].Seq != n {
		t.Fatal("append did not retain the numbered row")
	}
	event, err := decodeNumberedReport(n, rows[0].Payload)
	expected := proto.CloneOf(candidate)
	expected.Number = want
	if err != nil || !proto.Equal(event, expected) || candidate.GetNumber() != 0 {
		t.Fatal("the retained report did not preserve its exact shape and identity")
	}
}

func testSprint5InvalidReports(t *testing.T, valid map[string]*linkv1.Event) {
	folder, _ := newState(t)
	store := mustCreate(t, folder, StoreOptions{})
	filter := NewOutgoingFilter()
	for _, tc := range []struct {
		name, report string
		change       func(*linkv1.Event)
	}{
		{"missing timestamp", "start", func(e *linkv1.Event) { e.HappenedAt = nil }},
		{"invalid timestamp", "start", func(e *linkv1.Event) { e.HappenedAt.Nanos = -1 }},
		{"already numbered", "start", func(e *linkv1.Event) { e.Number = 17 }},
		{"missing agent", "start", func(e *linkv1.Event) { e.GetAgentStarted().AgentId = "" }},
		{"old identifier version", "start", func(e *linkv1.Event) { e.GetAgentStarted().StartId = uid(1) }},
		{"uppercase identifier", "agent end", func(e *linkv1.Event) { e.GetAgentEnded().StartId = strings.ToUpper(sprint5ID(26)) }},
		{"oversize tool", "start installing", func(e *linkv1.Event) { e.GetAgentStartInstalling().Tool = strings.Repeat("t", 65) }},
		{"installation without a start", "start installing", func(e *linkv1.Event) { e.GetAgentStartInstalling().StartId = "" }},
		{"missing run", "start failure", func(e *linkv1.Event) { e.GetAgentStartFailed().RunId = "" }},
		{"missing session", "start", func(e *linkv1.Event) { e.GetAgentStarted().SessionId = "" }},
		{"oversize session", "start", func(e *linkv1.Event) { e.GetAgentStarted().SessionId = strings.Repeat("s", 257) }},
		{"end reason in start failure", "start failure", func(e *linkv1.Event) {
			e.GetAgentStartFailed().Reason = linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED
		}},
		{"start reason in end", "agent end", func(e *linkv1.Event) {
			e.GetAgentEnded().Reason = linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED
		}},
		{"undefined end reason", "agent end", func(e *linkv1.Event) { e.GetAgentEnded().Reason = 99 }},
		{"missing item", "text", func(e *linkv1.Event) { e.GetThreadOutput().ItemId = "" }},
		{"wrong kind for text", "text", func(e *linkv1.Event) { e.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE }},
		{"wrong kind for tool", "tool", func(e *linkv1.Event) { e.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT }},
		{"wrong kind for note", "note", func(e *linkv1.Event) { e.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS }},
		{"missing part", "text", func(e *linkv1.Event) { e.GetThreadOutput().Part = nil }},
		{"empty text", "text", func(e *linkv1.Event) { e.GetThreadOutput().GetText().Text = "" }},
		{"oversize text", "text", func(e *linkv1.Event) { e.GetThreadOutput().GetText().Text = strings.Repeat("x", 16385) }},
		{"oversize item end", "text", func(e *linkv1.Event) { e.GetThreadOutput().GetText().Position = 32768 }},
		{"wrapped item end", "text", func(e *linkv1.Event) { e.GetThreadOutput().GetText().Position = math.MaxUint32 }},
		{"unknown nested field", "text", func(e *linkv1.Event) {
			e.GetThreadOutput().GetText().ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, 100, protowire.VarintType), 1))
		}},
		{"tool revision zero", "tool", func(e *linkv1.Event) { e.GetThreadOutput().GetTool().Revision = 0 }},
		{"tool revision beyond signed range", "tool", func(e *linkv1.Event) { e.GetThreadOutput().GetTool().Revision = math.MaxInt64 + 1 }},
		{"unknown tool status", "tool", func(e *linkv1.Event) { e.GetThreadOutput().GetTool().Status = 99 }},
		{"unknown note kind", "note", func(e *linkv1.Event) { e.GetThreadOutput().GetNote().Kind = 99 }},
		{"turn zero", "turn end", func(e *linkv1.Event) { e.GetTurnEnded().Turn = 0 }},
		{"turn outcome zero", "turn end", func(e *linkv1.Event) { e.GetTurnEnded().Outcome = 0 }},
		{"unknown description failure", "description refusal", func(e *linkv1.Event) {
			e.GetHarnessDescribed().Result = &linkv1.HarnessDescribed_Failure{Failure: 99}
		}},
		{"description for another harness", "description refusal", func(e *linkv1.Event) { e.GetHarnessDescribed().Harness = "gemini" }},
		{"no repository result", "repository", func(e *linkv1.Event) { e.GetRepositoryMade().Result = nil }},
		{"missing repository operation", "repository", func(e *linkv1.Event) { e.GetRepositoryMade().OperationId = "" }},
		{"invalid repository refusal", "repository", func(e *linkv1.Event) { e.GetRepositoryMade().Result = &linkv1.RepositoryMade_Refusal{} }},
		{"unsorted starts", "populated inventory", func(e *linkv1.Event) {
			starts := e.GetAgentStarts().Starts
			starts[0], starts[1] = starts[1], starts[0]
		}},
		{"duplicate start", "populated inventory", func(e *linkv1.Event) {
			e.GetAgentStarts().Starts[1].StartId = e.GetAgentStarts().Starts[0].StartId
		}},
		{"duplicate agent", "populated inventory", func(e *linkv1.Event) {
			e.GetAgentStarts().Starts[1].AgentId = e.GetAgentStarts().Starts[0].AgentId
		}},
		{"too many starts", "populated inventory", func(e *linkv1.Event) { e.Report = sprint5Inventory(sprint5ID(12), agentcapacity.Max+1).Report }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases update the same store.
			candidate := proto.CloneOf(valid[tc.report])
			tc.change(candidate)
			if _, err := encodeReport(candidate); err == nil {
				t.Error("the invalid report passed structural validation")
			}
			if n, err := store.appendFilteredReport(t.Context(), filter, candidate); n != 0 || err == nil {
				t.Error("the invalid report was allowed to take a number")
			}
			if store.Next() != 1 || store.Len() != 0 {
				t.Fatal("the rejected candidate changed the retained history")
			}
		})
	}
	sprint5RequireAppend(t, store, filter, valid["text"], 1)
}

func testSprint5SafeOptionals(t *testing.T) {
	t.Parallel()
	folder, _ := newState(t)
	store := mustCreate(t, folder, StoreOptions{})
	filter := NewOutgoingFilter()
	filter.AddSecrets(sprint5ScreeningValue)
	ev := sprint5ReportCases()["start"]
	start := ev.GetAgentStarted()
	start.CheckedOutBranch = proto.String(sprint5ScreeningValue)
	start.ModelId = proto.String(strings.Repeat("m", 128))
	start.EffortId = proto.String(strings.Repeat("e", 129))
	start.ModeId = proto.String("auto")
	n, err := store.appendFilteredReport(t.Context(), filter, ev)
	if err != nil || n != 1 {
		t.Fatal("unsafe optional keys prevented otherwise valid start evidence")
	}
	rows, err := store.Read(1, 1)
	if err != nil || len(rows) != 1 {
		t.Fatal("the report was not retained")
	}
	checkNoFixtureSecrets(t, string(rows[0].Payload), sprint5ScreeningValue)
	got, err := decodeNumberedReport(1, rows[0].Payload)
	if err != nil {
		t.Fatal("the screened report could not be decoded")
	}
	run := got.GetAgentStarted()
	if run.CheckedOutBranch != nil || run.EffortId != nil || run.GetModelId() != start.GetModelId() ||
		run.GetModeId() != start.GetModeId() || run.GetSessionId() != start.GetSessionId() ||
		run.GetStartId() != start.GetStartId() || run.GetRunId() != start.GetRunId() || run.GetAgentId() != start.GetAgentId() {
		t.Fatal("screening did not omit unsafe optional keys and preserve safe keys exactly")
	}
}

func testSprint5DescriptionBudget(t *testing.T) {
	t.Parallel()
	folder, _ := newState(t)
	store := mustCreate(t, folder, StoreOptions{})
	filter := NewOutgoingFilter()
	desc := &linkv1.HarnessDescription{
		AdapterVersion: "fixture-version", SignedIn: true, Cut: true,
		Modes: []*linkv1.HarnessOption{{Id: "auto", Label: "Automatic review"}},
	}
	for i := 0; ; i++ {
		model := &linkv1.HarnessModel{Id: fmt.Sprintf("model-%03d", i), Label: strings.Repeat("m", 128)}
		desc.Models = append(desc.Models, model)
		size := proto.Size(desc)
		if size < 32768 {
			continue
		}
		for size > 32768 {
			model.Label = model.Label[:len(model.Label)-1]
			size = proto.Size(desc)
		}
		if size != 32768 || len(model.Label) == 128 {
			t.Fatal("the description fixture did not land at the contract boundary")
		}
		break
	}
	event := sprint5ReportCases()["description refusal"]
	event.GetHarnessDescribed().Result = &linkv1.HarnessDescribed_Description{Description: desc}
	sprint5RequireAppend(t, store, filter, event, 1)
	desc.Models[len(desc.Models)-1].Label += "m"
	if proto.Size(desc) != 32769 {
		t.Fatal("the fixture did not grow exactly one byte")
	}
	if n, err := store.appendFilteredReport(t.Context(), filter, event); err == nil || n != 0 || store.Next() != 2 {
		t.Fatal("an oversized nested description took a number")
	}
	desc.AdapterVersion = strings.Repeat("v", 32768)
	if proto.Size(event) <= 65536 {
		t.Fatal("the outer-cap fixture is too small")
	}
	if _, err := encodeReport(event); err == nil {
		t.Fatal("the outer-cap fixture passed the off-wire validator")
	}
}

func testSprint5WholeEventBudget(t *testing.T) {
	t.Parallel()
	folder, _ := newState(t)
	store := mustCreate(t, folder, StoreOptions{})
	if changed, err := store.adoptWelcomeMark(t.Context(), 126, nil, nil); !changed || err != nil {
		t.Fatal("could not position the outbox at the number-width boundary")
	}
	event := &linkv1.Event{Number: 127, HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_FolderSeen{
		FolderSeen: &linkv1.FolderSeen{OperationId: sprint5ID(1), CommandId: sprint5ID(2), Result: &linkv1.FolderSeen_Facts{
			Facts: &linkv1.FolderFacts{Name: "repo", MainBranch: "main", ResolvedPath: "/fixture/repo", FirstCommit: proto.String("c")},
		}},
	}}
	facts := event.GetFolderSeen().GetFacts()
	facts.FirstCommit = proto.String(strings.Repeat("c", 49152-proto.Size(event)-16))
	for proto.Size(event) < 49152 {
		*facts.FirstCommit += "c"
	}
	if proto.Size(event) != 49152 {
		t.Fatal("the fixture did not meet the full event budget at event 127")
	}
	event.Number = 0
	sprint5RequireAppend(t, store, nil, event, 127)
	safe := proto.CloneOf(event)
	safe.GetFolderSeen().Result = &linkv1.FolderSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE}
	n, err := store.appendFilteredReport(t.Context(), nil, event)
	if err != nil || n != 128 {
		t.Fatal("the legacy folder refusal did not take number 128")
	}
	rows, err := store.Read(128, 1)
	if err != nil || len(rows) != 1 {
		t.Fatal("the capped refusal was not retained")
	}
	got, err := decodeNumberedReport(128, rows[0].Payload)
	safe.Number = 128
	if err != nil || !proto.Equal(got, safe) || store.Next() != 129 {
		t.Fatal("the proposed event number was excluded from the event size check")
	}
}

// sprint5RawReport supplies exact retained bytes without asking the write-side validator.
func sprint5RawReport(t *testing.T, event *linkv1.Event) []byte {
	t.Helper()
	data, err := (proto.MarshalOptions{}).MarshalAppend([]byte{reportVersion}, event)
	if err != nil {
		t.Fatal("could not encode retained evidence")
	}
	return data
}

func testSprint5RetainedScreening(t *testing.T) {
	folder, _ := newState(t)
	store := mustCreate(t, folder, StoreOptions{})
	unavailable := false
	filter := NewCheckedOutgoingFilter(func() ([]string, error) {
		if unavailable {
			return nil, errors.New("fixture credential refresh is unavailable")
		}
		return nil, nil
	})
	candidate := sprint5TextEvent(sprint5ID(12))
	candidate.GetThreadOutput().GetText().Text = sprint5ScreeningValue
	payload := sprint5RawReport(t, candidate)
	if n, err := store.Append(payload); n != 1 || err != nil {
		t.Fatal("could not seed the healthy retained row")
	}
	unavailable = true
	cursor, err := newReplayWithFilter(store, 0, filter)
	if err != nil {
		checkNoFixtureSecrets(t, err.Error(), sprint5ScreeningValue)
		t.Fatal("a refresh outage prevented opening the intact required history")
	}
	verifyBlocked := func(message string) {
		t.Helper()
		handed := false
		event, err := cursor.next(func(*linkv1.Event) { handed = true })
		if err != nil {
			checkNoFixtureSecrets(t, err.Error(), sprint5ScreeningValue)
		}
		if handed || event != nil || errors.Is(err, ErrStoreDamaged) || cursor.ceiling != 0 {
			t.Fatal(message)
		}
		rows, err := store.Read(1, 1)
		if err != nil || len(rows) != 1 || rows[0].Seq != 1 || !bytes.Equal(rows[0].Payload, payload) || store.Next() != 2 {
			t.Fatal("a screening pause changed the saved bytes or number")
		}
	}
	verifyBlocked("a refresh outage handed off a row or called the store damaged")
	unavailable = false
	matches := false
	got, err := cursor.next(func(event *linkv1.Event) {
		want := proto.CloneOf(candidate)
		want.Number = 1
		matches = proto.Equal(event, want)
	})
	if err != nil || got.GetNumber() != 1 || !matches {
		t.Fatal("a safe refresh did not allow the same retained number and bytes to replay")
	}
	cursor, err = newReplayWithFilter(store, 0, filter)
	if err != nil {
		t.Fatal("could not replay from the unacknowledged prefix")
	}
	filter.AddSecrets(sprint5ScreeningValue)
	verifyBlocked("a newly screened row was transmitted, skipped, or classified as damage")
	if adopted, err := store.adoptWelcomeMark(t.Context(), 5, filter, nil); !adopted || err != nil {
		t.Fatal("an authoritative mark could not cover structurally valid screened history")
	}
	if store.Next() != 6 || store.Len() != 0 {
		t.Fatal("adoption did not advance past the blocked but covered row")
	}
}

func testSprint5AdoptionValidation(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	folder, _ := newState(t)
	store := mustCreate(t, folder, StoreOptions{})
	event := sprint5TextEvent(sprint5ID(12))
	event.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE
	if _, err := store.Append(sprint5RawReport(t, event)); err != nil {
		t.Fatal("could not seed a structurally invalid retained row")
	}
	before := historyFileBytes(t, folder.Paths().Store)
	calls := 0
	defer swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
		calls++
		return db.Update(write)
	})()
	adopted, err := store.adoptWelcomeMark(t.Context(), 5, NewOutgoingFilter(), nil)
	if adopted || !errors.Is(err, ErrStoreDamaged) || calls != 0 || store.Next() != 2 ||
		!bytes.Equal(before, historyFileBytes(t, folder.Paths().Store)) {
		t.Fatal("adoption altered history before validating a damaged covered row")
	}
}

func checkSprint5Diagnostics(t *testing.T, f *sprint5Peer) {
	t.Helper()
	f.log.mu.Lock()
	raw := f.log.buffer.String()
	f.log.mu.Unlock()
	f.checkOutput(t, raw)
	checkNoFixtureSecrets(t, raw, fixtureToken, sprint5ScreeningValue)
}

func testSprint5ScreenedReplayDiagnostic(t *testing.T) {
	t.Parallel()
	// A screening fault must carry no dynamic credential text.
	folder, _ := newState(t)
	store := mustCreate(t, folder, StoreOptions{})
	filter := NewOutgoingFilter()
	event := sprint5TextEvent(sprint5ID(12))
	event.GetThreadOutput().GetText().Text = sprint5ScreeningValue
	if _, err := store.Append(sprint5RawReport(t, event)); err != nil {
		t.Fatal("could not seed the retained screening control")
	}
	cursor, err := newReplayWithFilter(store, 0, filter)
	if err != nil {
		t.Fatal("could not open structurally valid retained history")
	}
	filter.AddSecrets(sprint5ScreeningValue)
	if _, err := cursor.next(); err == nil || errors.Is(err, ErrStoreDamaged) ||
		strings.Contains(err.Error(), sprint5ScreeningValue) {
		t.Fatal("blocked handoff did not carry a fixed screening diagnostic")
	}
}
