package link

import (
	"context"
	"crypto/ed25519"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const (
	reportAgentID     = "019abcde-0001-7000-8000-000000000001"
	reportStartID     = "019abcde-0002-7000-8000-000000000002"
	reportProducerID  = "019abcde-0003-7000-8000-000000000003"
	reportItemID      = "019abcde-0004-7000-8000-000000000004"
	reportCommandID   = "019abcde-0005-7000-8000-000000000005"
	reportOperationID = "019abcde-0006-7000-8000-000000000006"
	reportOtherOpID   = "019abcde-0007-7000-8000-000000000007"
)

type sprintFiveReportCase struct {
	name  string
	kind  ReportKind
	event *linkv1.Event
}

func sprintFiveReportCases() []sprintFiveReportCase {
	return []sprintFiveReportCase{
		{"AgentStarted", ReportAgentStarted, &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
			AgentId: reportAgentID, StartId: reportStartID, RunId: reportProducerID, SessionId: "fixture-session",
			CheckedOutBranch: proto.String("work"), ModelId: proto.String("model"), EffortId: proto.String("low"), ModeId: proto.String("auto"),
		}}}},
		{"AgentStartFailed", ReportAgentStartFailed, &linkv1.Event{Report: &linkv1.Event_AgentStartFailed{AgentStartFailed: &linkv1.AgentStartFailed{
			AgentId: reportAgentID, StartId: reportStartID, RunId: reportProducerID,
			Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING, FirstCommit: proto.String("aabbcc"),
		}}}},
		{"ThreadOutput", ReportThreadOutput, threadTextReport(0, "first piece")},
		{"TurnEnded", ReportTurnEnded, &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
			AgentId: reportAgentID, StartId: reportStartID, RunId: reportProducerID, Turn: 1,
			Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED,
		}}}},
		{"AgentEnded", ReportAgentEnded, &linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: reportAgentID, StartId: reportStartID, RunId: reportProducerID,
			Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED, FirstCommit: proto.String("aabbcc"),
		}}}},
		{"HarnessDescribed", ReportHarnessDescribed, harnessDescriptionReport(&linkv1.HarnessDescription{
			AdapterVersion: "fixture-version", SignedIn: true, Cut: true,
			Modes:               []*linkv1.HarnessOption{{Id: "auto", Label: "Automatic"}},
			DefaultModelEfforts: []*linkv1.HarnessOption{{Id: "low", Label: "Low"}},
			Models: []*linkv1.HarnessModel{{Id: "model", Label: "Model",
				Efforts: []*linkv1.HarnessOption{{Id: "high", Label: "High"}}}},
		})},
		{"RepositoryMade", ReportRepositoryMade, repositoryMadeReport()},
	}
}

func threadTextReport(position uint32, text string) *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
		AgentId: reportAgentID, StartId: reportStartID, RunId: reportProducerID, Turn: 1, ItemId: reportItemID,
		Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT,
		Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Position: position, Text: text}},
	}}}
}

func harnessDescriptionReport(description *linkv1.HarnessDescription) *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_HarnessDescribed{HarnessDescribed: &linkv1.HarnessDescribed{
		CommandId: reportCommandID, Harness: "claude", Result: &linkv1.HarnessDescribed_Description{Description: description},
	}}}
}

func repositoryMadeReport() *linkv1.Event {
	return &linkv1.Event{Report: &linkv1.Event_RepositoryMade{RepositoryMade: &linkv1.RepositoryMade{
		OperationId: reportOperationID, CommandId: reportCommandID,
		Result: &linkv1.RepositoryMade_Facts{Facts: &linkv1.FolderFacts{
			ResolvedPath: "/fixture/repositories/new", Name: "new", MainBranch: "main",
			CheckedOutBranch: proto.String("main"), Clean: true,
		}},
	}}}
}

func TestSprintFiveLinkReportShape(t *testing.T) {
	t.Parallel()
	for _, tc := range sprintFiveReportCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			shape := reportShape{event: tc.event, kind: tc.kind}
			t.Run("Valid", func(t *testing.T) {
				t.Parallel()
				shape.check(t, tc.event, true)
			})
			shape.identifiers(t)
			switch tc.kind {
			case ReportAgentStarted:
				shape.text(t, "session_id", 256, false)
				shape.text(t, "checked_out_branch", 1024, true)
				for _, field := range []string{"model_id", "effort_id", "mode_id"} {
					shape.text(t, field, 128, true)
				}
			case ReportAgentStartFailed:
				// Revision 4 adds session missing, instructions missing and worktree refused to a start failure.
				// Stage 1 adds machine restarted (15) and account changed (17); runner updated (16) names only an end.
				// Stage 2, part 12, adds isolation unavailable (18) and the memory limit (19).
				// Governed starts add definitive quota and account refusals (21 and 22). A died account check is 23.
				shape.enum(t, "reason", 24, 1, 2, 3, 4, 5, 6, 7, 11, 12, 13, 14, 15, 17, 18, 19, 20, 21, 22, 23)
				shape.text(t, "first_commit", 128, true)
			case ReportAgentEnded:
				// Revision 4 lets an end name adapter missing and folder changed (issue 1815).
				// Stage 1 adds machine restarted (15) and runner updated (16); account changed (17) names only a start failure.
				// Stage 2, part 12, adds the memory limit (19); isolation unavailable (18) names only a start failure.
				shape.enum(t, "reason", 24, 1, 2, 6, 7, 8, 9, 10, 11, 15, 16, 19, 20)
				shape.text(t, "first_commit", 128, true)
			case ReportThreadOutput:
				testThreadReportShape(t, shape)
			case ReportTurnEnded:
				shape.positive(t, "turn")
				shape.enum(t, "outcome", 7, 1, 2, 3, 4, 5, 6)
			case ReportHarnessDescribed:
				testHarnessReportShape(t, shape)
			case ReportRepositoryMade:
				testRepositoryReportShape(t, shape)
			}
		})
	}
	t.Run("MissingReport", func(t *testing.T) {
		t.Parallel()
		for _, event := range []*linkv1.Event{
			nil, {},
			{Report: (*linkv1.Event_AgentStarted)(nil)}, {Report: &linkv1.Event_AgentStarted{}},
			{Report: (*linkv1.Event_AgentStartFailed)(nil)}, {Report: &linkv1.Event_AgentStartFailed{}},
			{Report: (*linkv1.Event_ThreadOutput)(nil)}, {Report: &linkv1.Event_ThreadOutput{}},
			{Report: (*linkv1.Event_TurnEnded)(nil)}, {Report: &linkv1.Event_TurnEnded{}},
			{Report: (*linkv1.Event_AgentEnded)(nil)}, {Report: &linkv1.Event_AgentEnded{}},
			{Report: (*linkv1.Event_HarnessDescribed)(nil)}, {Report: &linkv1.Event_HarnessDescribed{}},
			{Report: (*linkv1.Event_RepositoryMade)(nil)}, {Report: &linkv1.Event_RepositoryMade{}},
		} {
			(reportShape{}).check(t, event, false)
		}
	})
}

type reportShape struct {
	event *linkv1.Event
	kind  ReportKind
}

func (s reportShape) check(t *testing.T, event *linkv1.Event, valid bool) {
	t.Helper()
	kind := ordinaryReportKind(event)
	if valid && kind != s.kind {
		t.Error("A valid report did not select its declared owner route.")
	}
	if !valid && kind != "" {
		t.Error("A malformed report selected an owner route.")
	}
}

func reportMessage(event *linkv1.Event) protoreflect.Message {
	m := event.ProtoReflect()
	return m.Get(m.WhichOneof(m.Descriptor().Oneofs().ByName("report"))).Message()
}

func (s reportShape) field(t *testing.T, path string, cases ...sprintFiveFieldCase) {
	t.Helper()
	t.Run(strings.ReplaceAll(path, ".", "/"), func(t *testing.T) {
		t.Parallel()
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				input := proto.CloneOf(s.event)
				message := reportMessage(input)
				names := strings.Split(path, ".")
				for _, name := range names[:len(names)-1] {
					field := message.Descriptor().Fields().ByName(protoreflect.Name(name))
					value := message.Get(field)
					if field.IsList() {
						value = value.List().Get(0)
					}
					message = value.Message()
				}
				field := message.Descriptor().Fields().ByName(protoreflect.Name(names[len(names)-1]))
				if tc.value.IsValid() {
					message.Set(field, tc.value)
				} else {
					message.Clear(field)
				}
				s.check(t, input, tc.allowed)
			})
		}
	})
}

func (s reportShape) identifiers(t *testing.T) {
	t.Helper()
	message := reportMessage(s.event)
	for _, name := range []protoreflect.Name{"agent_id", "start_id", "run_id", "item_id", "command_id", "operation_id"} {
		if field := message.Descriptor().Fields().ByName(name); field != nil {
			id := message.Get(field).String()
			s.field(t, string(name),
				sprintFiveStringCase("Empty", "", false),
				sprintFiveStringCase("Short", id[:35], false),
				sprintFiveStringCase("Long", id+"0", false),
				sprintFiveStringCase("Uppercase", strings.ToUpper(id), false),
				sprintFiveStringCase("WrongVersion", id[:14]+"4"+id[15:], false),
				sprintFiveStringCase("WrongVariant", id[:19]+"7"+id[20:], false),
				sprintFiveStringCase("FinalHexDigit", id[:35]+"f", true),
				sprintFiveStringCase("NonHexDigit", id[:35]+"g", false))
		}
	}
}

func (s reportShape) text(t *testing.T, field string, limit int, optional bool) {
	t.Helper()
	atLimit := strings.Repeat("é", limit/2)
	cases := []sprintFiveFieldCase{
		sprintFiveStringCase("AtByteLimit", atLimit, true),
		sprintFiveStringCase("OneByteOver", atLimit+"x", false),
		sprintFiveStringCase("ZeroByte", "a\x00b", false),
		sprintFiveStringCase("InvalidUTF8", "a\xff", false),
	}
	if optional {
		cases = append(cases, sprintFiveFieldCase{name: "Absent", allowed: true})
	}
	// Tool titles and choice labels have display-size bounds and no required-value rule.
	if field != "tool.title" && !strings.HasSuffix(field, ".label") {
		cases = append(cases, sprintFiveStringCase("Empty", "", false))
	}
	s.field(t, field, cases...)
}

func (s reportShape) positive(t *testing.T, name string) {
	t.Helper()
	s.field(t, name, sprintFiveFieldCase{"Zero", protoreflect.ValueOfUint64(0), false},
		sprintFiveFieldCase{"First", protoreflect.ValueOfUint64(1), true},
		sprintFiveFieldCase{"Last", protoreflect.ValueOfUint64(math.MaxInt64), true},
		sprintFiveFieldCase{"Overflow", protoreflect.ValueOfUint64(math.MaxInt64 + 1), false})
}

func (s reportShape) enum(t *testing.T, name string, unknown protoreflect.EnumNumber, allowed ...protoreflect.EnumNumber) {
	t.Helper()
	cases := make([]sprintFiveFieldCase, 0, unknown+1)
	for value := protoreflect.EnumNumber(0); value <= unknown; value++ {
		var valid bool
		for _, a := range allowed {
			valid = valid || value == a
		}
		cases = append(cases, sprintFiveFieldCase{strconv.Itoa(int(value)), protoreflect.ValueOfEnum(value), valid})
	}
	s.field(t, name, cases...)
}

func testThreadReportShape(t *testing.T, s reportShape) {
	t.Helper()
	s.positive(t, "turn")
	s.enum(t, "kind", 4, 1)
	s.text(t, "text.text", 16384, false)
	s.field(t, "text.position",
		sprintFiveFieldCase{"Zero", protoreflect.ValueOfUint32(0), true},
		sprintFiveFieldCase{"Last", protoreflect.ValueOfUint32(32768), true},
		sprintFiveFieldCase{"OneOver", protoreflect.ValueOfUint32(32769), false},
		sprintFiveFieldCase{"MaxUint32", protoreflect.ValueOfUint32(math.MaxUint32), false})

	tool := proto.CloneOf(s.event)
	tool.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS
	tool.GetThreadOutput().Part = &linkv1.ThreadOutput_Tool{Tool: &linkv1.OutputTool{
		Title: "Scripted tool", Revision: 1, Status: linkv1.ToolStatus_TOOL_STATUS_PENDING,
	}}
	toolShape := reportShape{tool, s.kind}
	toolShape.enum(t, "kind", 4, 2)
	toolShape.enum(t, "tool.status", 5, 1, 2, 3, 4)
	toolShape.text(t, "tool.title", 512, false)
	toolShape.positive(t, "tool.revision")

	note := proto.CloneOf(s.event)
	note.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE
	note.GetThreadOutput().Part = &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{
		Kind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED, Subject: proto.String("fixture subject"),
	}}
	noteShape := reportShape{note, s.kind}
	noteShape.enum(t, "kind", 4, 3)
	noteShape.enum(t, "note.kind", 5, 1, 2, 3, 4)
	noteShape.text(t, "note.subject", 1024, true)

	t.Run("MissingPart", func(t *testing.T) {
		t.Parallel()
		for _, event := range []*linkv1.Event{proto.CloneOf(s.event), proto.CloneOf(tool), proto.CloneOf(note)} {
			switch part := event.GetThreadOutput().Part.(type) {
			case *linkv1.ThreadOutput_Text:
				part.Text = nil
			case *linkv1.ThreadOutput_Tool:
				part.Tool = nil
			case *linkv1.ThreadOutput_Note:
				part.Note = nil
			}
			s.check(t, event, false)
			event.GetThreadOutput().Part = nil
			s.check(t, event, false)
		}
	})
}

// descriptionAtSize fits complete, bounded mode and model choices, including the cut flag.
func descriptionAtSize(t *testing.T, size int) *linkv1.HarnessDescription {
	t.Helper()
	model := &linkv1.HarnessModel{Id: "fixture-model", Label: "Fixture model"}
	description := &linkv1.HarnessDescription{
		AdapterVersion: "v", SignedIn: true, Cut: true,
		Modes:  []*linkv1.HarnessOption{{Id: "auto", Label: "Automatic"}},
		Models: []*linkv1.HarnessModel{model},
	}
	for n := 0; size-proto.Size(description) > 180; n++ {
		model.Efforts = append(model.Efforts, &linkv1.HarnessOption{
			Id: "effort-" + strconv.Itoa(n), Label: strings.Repeat("a", 120),
		})
	}
	// A final bounded choice and the adapter version fill the remaining space.
	last := &linkv1.HarnessOption{Id: "last", Label: "b"}
	model.Efforts = append(model.Efforts, last)
	for label := 1; label <= 128 && proto.Size(description) < size; label++ {
		last.Label = strings.Repeat("b", label)
	}
	for version := 1; version <= 128 && proto.Size(description) < size; version++ {
		description.AdapterVersion = strings.Repeat("v", version)
	}
	if proto.Size(description) != size {
		t.Fatal("The fixture could not size the encoded harness description.")
	}
	return description
}

func testHarnessReportShape(t *testing.T, s reportShape) {
	t.Helper()
	s.field(t, "harness",
		sprintFiveStringCase("Antigravity", "antigravity", true),
		sprintFiveStringCase("Cursor", "cursor", true),
		sprintFiveStringCase("OtherHarness", "unknown", false),
		sprintFiveStringCase("WrongCase", "Claude", false),
		sprintFiveStringCase("Empty", "", false),
		sprintFiveStringCase("UnsupportedAtByteLimit", strings.Repeat("a", 32), false),
		sprintFiveStringCase("OneOver", strings.Repeat("a", 33), false))
	s.text(t, "description.adapter_version", 128, false)
	for _, list := range []string{"modes", "default_model_efforts", "models", "models.efforts"} {
		for _, field := range []string{"id", "label"} {
			s.text(t, "description."+list+"."+field, 128, false)
		}
	}
	t.Run("Flags", func(t *testing.T) {
		t.Parallel()
		input := proto.CloneOf(s.event)
		input.GetHarnessDescribed().GetDescription().SignedIn = false
		input.GetHarnessDescribed().GetDescription().Cut = false
		s.check(t, input, true)
	})
	t.Run("EncodedDescription", func(t *testing.T) {
		t.Parallel()
		atLimit := descriptionAtSize(t, 32768)
		s.check(t, harnessDescriptionReport(atLimit), true)
		over := descriptionAtSize(t, 32769)
		// Removing cut makes this same description smaller than the limit.
		over.Cut = false
		s.check(t, harnessDescriptionReport(over), true)
		over.Cut = true
		s.check(t, harnessDescriptionReport(over), false)
	})
	t.Run("MissingResult", func(t *testing.T) {
		t.Parallel()
		input := proto.CloneOf(s.event)
		input.GetHarnessDescribed().Result = nil
		s.check(t, input, false)
		input.GetHarnessDescribed().Result = &linkv1.HarnessDescribed_Description{}
		s.check(t, input, false)
	})
	refusal := proto.CloneOf(s.event)
	refusal.GetHarnessDescribed().Result = &linkv1.HarnessDescribed_Failure{}
	(reportShape{refusal, s.kind}).enum(t, "failure", 4, 1, 2, 3)
}

func testRepositoryReportShape(t *testing.T, s reportShape) {
	t.Helper()
	fullPath := "/" + strings.Repeat("é", 4095) + "x"
	s.field(t, "facts.resolved_path",
		sprintFiveStringCase("AtByteLimit", fullPath, true),
		sprintFiveStringCase("OneOver", fullPath+"x", false),
		sprintFiveStringCase("Relative", "fixture/new", false),
		sprintFiveStringCase("DotSegment", "/fixture/./new", false),
		sprintFiveStringCase("ParentSegment", "/fixture/base/../new", false),
		sprintFiveStringCase("DoubleSlash", "/fixture//new", false),
		sprintFiveStringCase("TrailingSlash", "/fixture/new/", false),
		sprintFiveStringCase("ZeroByte", "/fixture/\x00new", false),
		sprintFiveStringCase("InvalidUTF8", "/fixture/\xffnew", false))
	name := strings.Repeat("a", 120) + "-1_b.git"
	s.field(t, "facts.name",
		sprintFiveStringCase("AtByteLimit", name, true),
		sprintFiveStringCase("OneOver", name+"x", false),
		sprintFiveStringCase("Empty", "", false),
		sprintFiveStringCase("Self", ".", false),
		sprintFiveStringCase("Parent", "..", false),
		sprintFiveStringCase("Slash", "a/b", false),
		sprintFiveStringCase("Space", "a b", false),
		sprintFiveStringCase("NonASCII", "é", false))
	s.text(t, "facts.main_branch", 1024, false)
	s.text(t, "facts.checked_out_branch", 1024, true)
	s.text(t, "facts.first_commit", 128, true)
	s.text(t, "facts.remote", 2048, true)
	t.Run("MissingResult", func(t *testing.T) {
		t.Parallel()
		input := proto.CloneOf(s.event)
		input.GetRepositoryMade().Result = nil
		s.check(t, input, false)
		input.GetRepositoryMade().Result = &linkv1.RepositoryMade_Facts{}
		s.check(t, input, false)
	})
	refusal := proto.CloneOf(s.event)
	refusal.GetRepositoryMade().Result = &linkv1.RepositoryMade_Refusal{}
	(reportShape{refusal, s.kind}).enum(t, "refusal", 5, 1, 2, 3, 4)
}

type reportHook = func(context.Context, *store.Tx, string, *linkv1.Event) error

func TestSprintFiveLinkReportRoutes(t *testing.T) {
	t.Parallel()
	t.Run("ApprovedWaitingAndReplay", testApprovedReportRoutes)
	t.Run("ApprovedAlternateForms", testApprovedAlternateReportRoutes)
	t.Run("LostAcknowledgement", testReportLostAcknowledgement)
	t.Run("ThreadOffsets", testReportOffsets)
	t.Run("DescriptionBudget", testReportDescriptionBudget)
	t.Run("RepositoryEvidence", testRepositoryReportRoutes)
	t.Run("Replacement", testReportReplacement)
	t.Run("RollbackThenReplayAndSettlement", testReportRollbackAndSettlement)
	t.Run("HarnessInventory", testReportHarnessInventory)
}

func newReportFixture(t *testing.T, options handshakeFixtureOptions) *handshakeFixture {
	t.Helper()
	f := newServerStreamFixture(t, options)
	eventSQL(t, f.presenceFixture, `CREATE TABLE fixture_report_effects (
		machine_id text NOT NULL, number bigint NOT NULL, route text NOT NULL, payload bytea NOT NULL)`)
	return f
}

func registerReportOwner(t *testing.T, f *handshakeFixture, kind ReportKind, hook reportHook) {
	t.Helper()
	registerFolderPart(t, f, PartHooks{ReportApplied: map[ReportKind]reportHook{kind: hook}})
}

func recordReportEffect(ctx context.Context, tx *store.Tx, kind ReportKind, machine string, event *linkv1.Event) error {
	payload, err := proto.Marshal(event)
	if err != nil {
		return store.NewDomainError("The fixture callback could not encode the report.")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO fixture_report_effects VALUES ($1, $2, $3, $4)`,
		machine, int64(event.GetNumber()), string(kind), payload); err != nil {
		return err
	}
	return tx.Record(store.ChangeRef{Topic: "fixture_reports", Scope: machine, Key: string(kind), Change: store.Saved})
}

func reportOwner(kind ReportKind) reportHook {
	return func(ctx context.Context, tx *store.Tx, machine string, event *linkv1.Event) error {
		return recordReportEffect(ctx, tx, kind, machine, event)
	}
}

func requireReportEffect(t *testing.T, f *handshakeFixture, machine string, kind ReportKind, event *linkv1.Event, after int64) {
	t.Helper()
	payloads := storetest.Rows[[]byte](t, f.obs, `SELECT payload FROM fixture_report_effects WHERE number = $1`, int64(event.GetNumber()))
	if len(payloads) != 1 {
		t.Fatalf("The report callback committed %d effects for the event. Want exactly one.", len(payloads))
	}
	if !storetest.Scalar[bool](t, f.obs,
		`SELECT machine_id = $2 AND route = $3 FROM fixture_report_effects WHERE number = $1`,
		int64(event.GetNumber()), machine, string(kind)) {
		t.Fatal("The report callback received the wrong authenticated machine or owner route.")
	}
	got := new(linkv1.Event)
	if proto.Unmarshal(payloads[0], got) != nil || !proto.Equal(got, event) {
		t.Fatal("The owner did not save the original report with its exact fields and producing run.")
	}
	if count := storetest.Scalar[int64](t, f.obs, `SELECT count(*) FROM feed
		WHERE position > $1 AND topic = 'fixture_reports' AND scope = $2 AND key = $3 AND change = 'saved'`,
		after, machine, string(kind)); count != 1 {
		t.Fatal("The committed write did not publish exactly one matching owner reference.")
	}
}

func requireNoReportEffect(t *testing.T, f *handshakeFixture, number uint64, after int64) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.obs, `SELECT
		NOT EXISTS (SELECT FROM fixture_report_effects WHERE number = $1)
		AND NOT EXISTS (SELECT FROM feed WHERE position > $2 AND topic = 'fixture_reports')`, int64(number), after) {
		t.Fatal("A discarded or rolled-back report left an owner effect or feed reference.")
	}
}

func newReportWire(t *testing.T, f *handshakeFixture) linkv1connect.LinkServiceClient {
	t.Helper()
	return steadyWire(t, f, streamTestOptions{controls: newSteadyClock().controls(), timeout: time.Minute})
}

func numberedReport(event *linkv1.Event, number uint64) *linkv1.Event {
	event = proto.CloneOf(event)
	event.Number = number
	event.HappenedAt = timestamppb.New(time.Unix(1789366800, 0))
	return event
}

// startReportProof sends the Hello and lets the caller release the signed proof.
func startReportProof(t *testing.T, f *handshakeFixture, client linkv1connect.LinkServiceClient,
	machine, run string, key ed25519.PrivateKey, nonce byte, acknowledged, last uint64) (*openClientStream, *linkv1.OpenRequest) {
	t.Helper()
	peer := startHandshake(t, client, nil)
	hello := helloFrame(machine, LinkRevision, nonce)
	hello.GetHello().RunId = run
	hello.GetHello().FirstEventNumber = acknowledged + 1
	hello.GetHello().AcknowledgedEventNumber = acknowledged
	hello.GetHello().LastEventNumber = last
	sendHandshake(t, peer, hello)
	challenge := requireChallenge(t, peer, f.serverKey, hello.GetHello())
	return peer, proofFrame(key, hello.GetHello(), challenge)
}

func testApprovedReportRoutes(t *testing.T) {
	t.Parallel()
	f := newReportFixture(t, handshakeFixtureOptions{})
	approved, key := f.register(t, "approved reports")
	waiting, waitingKey := f.register(t, "waiting reports")
	f.approve(t, approved.ID)
	cases := sprintFiveReportCases()
	for _, tc := range cases {
		if tc.kind == ReportAgentEnded {
			// The current run confirms cleanup of the start whose producer was an earlier run.
			tc.event.GetAgentEnded().RunId = approved.ID
		}
		registerReportOwner(t, f, tc.kind, reportOwner(tc.kind))
	}
	client := newReportWire(t, f)
	waitingPeer, _ := openSteady(t, f, client, waiting.ID, waitingKey, 1)
	for i, tc := range cases {
		number := uint64(i + 1)
		head := f.head(t)
		sendHandshake(t, waitingPeer, eventFrame(numberedReport(tc.event, number)))
		requireEventAck(t, waitingPeer, number)
		requireNoReportEffect(t, f, number, head)
	}

	peer, _ := openSteady(t, f, client, approved.ID, key, 2)
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases advance the same report stream.
			number := uint64(i + 1)
			head := f.head(t)
			event := numberedReport(tc.event, number)
			sendHandshake(t, peer, eventFrame(event))
			requireEventAck(t, peer, number)
			requireReportEffect(t, f, approved.ID, tc.kind, event, head)
		})
	}
	mark := uint64(len(cases))
	for _, i := range []int{0, 2, 4, 6} {
		tc := cases[i]
		event := numberedReport(tc.event, uint64(i+1))
		before := f.head(t)
		sendHandshake(t, peer, eventFrame(event))
		requireEventAck(t, peer, mark)
		if f.head(t) != before {
			t.Error("A repeat published an additional feed reference.")
		}
		if count := storetest.Scalar[int64](t, f.obs, `SELECT count(*) FROM fixture_report_effects WHERE number = $1`,
			int64(event.GetNumber())); count != 1 {
			t.Error("A repeated branch, output, release or repository report did not leave exactly one owner effect.")
		}
	}
	if eventMark(t, f.presenceFixture, approved.ID) != mark || eventMark(t, f.presenceFixture, waiting.ID) != mark {
		t.Error("Both machines did not commit their own contiguous marks.")
	}
}

func testApprovedAlternateReportRoutes(t *testing.T) {
	t.Parallel()
	f := newReportFixture(t, handshakeFixtureOptions{})
	machine, key := f.register(t, "alternate approved reports")
	f.approve(t, machine.ID)
	for _, kind := range []ReportKind{ReportThreadOutput, ReportHarnessDescribed, ReportRepositoryMade} {
		registerReportOwner(t, f, kind, reportOwner(kind))
	}
	peer, _ := openSteady(t, f, newReportWire(t, f), machine.ID, key, 1)
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	requireHeartbeatAck(t, peer)

	tool := threadTextReport(0, "")
	tool.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS
	tool.GetThreadOutput().Part = &linkv1.ThreadOutput_Tool{Tool: &linkv1.OutputTool{
		Title: "Scripted tool", Revision: 2, Status: linkv1.ToolStatus_TOOL_STATUS_COMPLETED,
	}}
	note := threadTextReport(0, "")
	note.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE
	note.GetThreadOutput().Part = &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{
		Kind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED, Subject: proto.String("fixture subject"),
	}}
	failure := harnessDescriptionReport(nil)
	failure.GetHarnessDescribed().Result = &linkv1.HarnessDescribed_Failure{
		Failure: linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT,
	}
	refusal := repositoryMadeReport()
	refusal.GetRepositoryMade().Result = &linkv1.RepositoryMade_Refusal{
		Refusal: linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_PATH_NOT_USABLE,
	}
	for i, tc := range []sprintFiveReportCase{
		{"ToolUpdate", ReportThreadOutput, tool},
		{"PermissionNote", ReportThreadOutput, note},
		{"HarnessDescriptionFailure", ReportHarnessDescribed, failure},
		{"RepositoryRefusal", ReportRepositoryMade, refusal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases advance the same report stream.
			number := uint64(i + 1)
			event := numberedReport(tc.event, number)
			head := f.head(t)
			sendHandshake(t, peer, eventFrame(event))
			requireEventAck(t, peer, number)
			requireReportEffect(t, f, machine.ID, tc.kind, event, head)
		})
	}
}

func testReportLostAcknowledgement(t *testing.T) {
	t.Parallel()
	committed := make(chan struct{}, 1)
	ended := make(chan struct{}, 1)
	f := newReportFixture(t, handshakeFixtureOptions{seams: Seams{
		BeforeEventAck: func(ctx context.Context, _ string, _ uint64) {
			committed <- struct{}{}
			<-ctx.Done()
			ended <- struct{}{}
		},
	}})
	machine, key := f.register(t, "lost report acknowledgement")
	f.approve(t, machine.ID)
	registerReportOwner(t, f, ReportThreadOutput, reportOwner(ReportThreadOutput))
	peer, _ := openSteady(t, f, newReportWire(t, f), machine.ID, key, 1)
	head := f.head(t)
	event := numberedReport(threadTextReport(0, "persisted before acknowledgement"), 1)
	sendHandshake(t, peer, eventFrame(event))
	storetest.Receive(t, "the report committed before its acknowledgement", committed)
	requireReportEffect(t, f, machine.ID, ReportThreadOutput, event, head)
	if err := peer.CloseResponse(); err != nil {
		t.Fatal("The scripted peer could not close before receiving the acknowledgement.")
	}
	storetest.Receive(t, "the unacknowledged stream being canceled", ended)

	f = restartAdmissionFixture(t, f)
	f.svc.streaming.options.Seams.BeforeEventAck = nil
	registerReportOwner(t, f, ReportThreadOutput, reportOwner(ReportThreadOutput))
	peer, proof := startReportProof(t, f, newReportWire(t, f), machine.ID, machine.ID, key, 2, 0, 1)
	sendHandshake(t, peer, proof)
	if requireWelcome(t, peer).GetLastEventNumber() != 1 {
		t.Fatal("The reopened Link lost the mark of the unacknowledged report.")
	}
	head = f.head(t)
	sendHandshake(t, peer, eventFrame(event))
	requireEventAck(t, peer, 1)
	requireReportEffect(t, f, machine.ID, ReportThreadOutput, event, 0)
	if f.head(t) != head {
		t.Error("Replaying after restart advanced the feed beyond the original saved output.")
	}
}

func testReportOffsets(t *testing.T) {
	t.Parallel()
	f := newReportFixture(t, handshakeFixtureOptions{})
	machine, key := f.register(t, "thread report offsets")
	f.approve(t, machine.ID)
	eventSQL(t, f.presenceFixture, `CREATE TABLE fixture_report_thread (body text NOT NULL);
		INSERT INTO fixture_report_thread VALUES ('')`)
	registerReportOwner(t, f, ReportThreadOutput, func(ctx context.Context, tx *store.Tx, id string, event *linkv1.Event) error {
		if err := recordReportEffect(ctx, tx, ReportThreadOutput, id, event); err != nil {
			return err
		}
		piece := event.GetThreadOutput().GetText()
		// The Agents double appends only at the saved end and keeps the body on a mismatch.
		_, err := tx.Exec(ctx, `UPDATE fixture_report_thread SET body = body || $1
			WHERE octet_length(body) = $2 AND octet_length(body) + octet_length($1) <= 32768`,
			piece.GetText(), int64(piece.GetPosition()))
		return err
	})

	peer, _ := openSteady(t, f, newReportWire(t, f), machine.ID, key, 1)
	for i, tc := range []struct {
		name    string
		offset  uint32
		applied bool
	}{
		{"Zero", 0, true}, {"MismatchAgainstSavedText", 3, true},
		{"Ceiling", 32768, true}, {"AboveCeiling", 32769, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases advance the same report stream.
			head := f.head(t)
			event := numberedReport(threadTextReport(tc.offset, "text"), uint64(i+1))
			sendHandshake(t, peer, eventFrame(event))
			requireEventAck(t, peer, event.GetNumber())
			if tc.applied {
				requireReportEffect(t, f, machine.ID, ReportThreadOutput, event, head)
			} else {
				requireNoReportEffect(t, f, event.GetNumber(), head)
			}
			if storetest.Scalar[string](t, f.obs, "SELECT body FROM fixture_report_thread") != "text" {
				t.Error("The Agents double did not keep the text saved by the byte-zero piece.")
			}
		})
	}
}

func testReportDescriptionBudget(t *testing.T) {
	t.Parallel()
	f := newReportFixture(t, handshakeFixtureOptions{})
	machine, key := f.register(t, "description budget")
	f.approve(t, machine.ID)
	registerReportOwner(t, f, ReportHarnessDescribed, reportOwner(ReportHarnessDescribed))
	peer, _ := openSteady(t, f, newReportWire(t, f), machine.ID, key, 1)
	for i, size := range []int{32768, 32769} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			// Serial. The cases advance the same report stream.
			head := f.head(t)
			event := numberedReport(harnessDescriptionReport(descriptionAtSize(t, size)), uint64(i+1))
			if proto.Size(event) <= size || proto.Size(event) > 49152 {
				t.Fatal("The containing event does not isolate the nested description cap.")
			}
			sendHandshake(t, peer, eventFrame(event))
			requireEventAck(t, peer, event.GetNumber())
			if size == 32768 {
				requireReportEffect(t, f, machine.ID, ReportHarnessDescribed, event, head)
			} else {
				requireNoReportEffect(t, f, event.GetNumber(), head)
			}
		})
	}
}

func testRepositoryReportRoutes(t *testing.T) {
	t.Parallel()
	f := newReportFixture(t, handshakeFixtureOptions{})
	machine, key := f.register(t, "repository evidence")
	f.approve(t, machine.ID)
	eventSQL(t, f.presenceFixture, `CREATE TABLE fixture_creation_decisions (number bigint NOT NULL, outcome text NOT NULL)`)
	registerReportOwner(t, f, ReportRepositoryMade, func(ctx context.Context, tx *store.Tx, id string, event *linkv1.Event) error {
		report := event.GetRepositoryMade()
		if report.GetOperationId() != reportOperationID || report.GetCommandId() != reportCommandID || id != machine.ID {
			_, err := tx.Exec(ctx, `INSERT INTO fixture_creation_decisions VALUES ($1, 'foreign')`, int64(event.GetNumber()))
			return err
		}
		if err := recordReportEffect(ctx, tx, ReportRepositoryMade, id, event); err != nil {
			return err
		}
		facts := report.GetFacts()
		outcome := "created"
		if !proto.Equal(facts, repositoryMadeReport().GetRepositoryMade().GetFacts()) {
			outcome = "path_not_usable"
		}
		_, err := tx.Exec(ctx, `INSERT INTO fixture_creation_decisions VALUES ($1, $2)`, int64(event.GetNumber()), outcome)
		return err
	})
	peer, _ := openSteady(t, f, newReportWire(t, f), machine.ID, key, 1)
	for i, tc := range []struct {
		name string
		edit func(*linkv1.FolderFacts)
	}{
		{"MatchingChild", func(*linkv1.FolderFacts) {}},
		{"DifferentNameFromBase", func(f *linkv1.FolderFacts) { f.Name = "other" }},
		{"WrongDirectChild", func(f *linkv1.FolderFacts) { f.ResolvedPath = "/other/root/new" }},
		{"NestedChild", func(f *linkv1.FolderFacts) { f.ResolvedPath = "/fixture/repositories/nested/new" }},
		{"WrongMainBranch", func(f *linkv1.FolderFacts) { f.MainBranch = "other" }},
		{"WrongCheckoutBranch", func(f *linkv1.FolderFacts) { f.CheckedOutBranch = proto.String("other") }},
		{"MissingCheckoutBranch", func(f *linkv1.FolderFacts) { f.CheckedOutBranch = nil }},
		{"Dirty", func(f *linkv1.FolderFacts) { f.Clean = false }},
		{"Origin", func(f *linkv1.FolderFacts) { f.Remote = proto.String("https://example.test/repo") }},
		{"FirstCommit", func(f *linkv1.FolderFacts) { f.FirstCommit = proto.String("aabbcc") }},
		{"OmittedOrigin", func(f *linkv1.FolderFacts) { f.RemoteOmitted = true }},
		{"OriginAndOmission", func(f *linkv1.FolderFacts) {
			f.Remote = proto.String("https://example.test/repo")
			f.RemoteOmitted = true
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases advance the same report stream.
			event := numberedReport(repositoryMadeReport(), uint64(i+1))
			tc.edit(event.GetRepositoryMade().GetFacts())
			head := f.head(t)
			sendHandshake(t, peer, eventFrame(event))
			requireEventAck(t, peer, event.GetNumber())
			requireReportEffect(t, f, machine.ID, ReportRepositoryMade, event, head)
			want := "path_not_usable"
			if i == 0 {
				want = "created"
			}
			if storetest.Scalar[string](t, f.obs, `SELECT outcome FROM fixture_creation_decisions WHERE number = $1`,
				int64(event.GetNumber())) != want {
				t.Error("The Projects double did not distinguish matching facts from contradictory creation evidence.")
			}
		})
	}
	number := eventMark(t, f.presenceFixture, machine.ID)
	for _, tc := range []struct{ operation, decision string }{{"malformed", ""}, {reportOtherOpID, "foreign"}} {
		number++
		head := f.head(t)
		event := numberedReport(repositoryMadeReport(), number)
		event.GetRepositoryMade().OperationId = tc.operation
		sendHandshake(t, peer, eventFrame(event))
		requireEventAck(t, peer, number)
		requireNoReportEffect(t, f, number, head)
		if storetest.Scalar[string](t, f.obs, `SELECT COALESCE((SELECT outcome FROM fixture_creation_decisions WHERE number = $1), '')`,
			int64(number)) != tc.decision {
			t.Error("Link must discard malformed correlation and deliver a well-formed foreign key to its owner for matching.")
		}
	}
}

func testReportReplacement(t *testing.T) {
	t.Parallel()
	ackHeld := make(chan struct{}, 1)
	ackRelease, resumeAck := storetest.Signal(t)
	defer resumeAck()
	f := newReportFixture(t, handshakeFixtureOptions{seams: Seams{
		BeforeEventAck: func(_ context.Context, _ string, mark uint64) {
			if mark == 1 {
				ackHeld <- struct{}{}
				<-ackRelease
			}
		},
	}})
	machine, key := f.register(t, "replacement reports")
	f.approve(t, machine.ID)
	held := make(chan int32, 1)
	release, resume := storetest.Signal(t)
	defer resume()
	registerReportOwner(t, f, ReportThreadOutput, func(ctx context.Context, tx *store.Tx, id string, event *linkv1.Event) error {
		if err := recordReportEffect(ctx, tx, ReportThreadOutput, id, event); err != nil {
			return err
		}
		if event.GetNumber() == 1 {
			var pid int32
			if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
				return err
			}
			held <- pid
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	client := newReportWire(t, f)
	old, _ := openSteady(t, f, client, machine.ID, key, 1)
	oldID := f.current(t, machine.ID).StreamID
	next, proof := startReportProof(t, f, client, machine.ID, machine.ID, key, 2, 0, 1)
	head := f.head(t)
	event := numberedReport(threadTextReport(0, "replacement piece"), 1)
	sendHandshake(t, old, eventFrame(event))
	oldResponse := storetest.Start(t, func() openReceiveResult { return receiveOpenFrame(old) })
	var blocker int32
	select {
	case blocker = <-held:
	case <-oldResponse.Done():
		t.Fatal("The report stream responded without entering the owner callback.")
	case <-time.After(storetest.ObservationTimeout):
		t.Fatal("The report owner did not reach the transaction hold.")
	}
	sendHandshake(t, next, proof)
	storetest.Poll(t, "replacement waiting for the report's machine lock", func() bool {
		return storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (SELECT FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'
			AND lower(query) LIKE '%for no key update%' AND $1 = ANY(pg_blocking_pids(pid)))`, blocker)
	})
	requireNoReportEffect(t, f, 1, head)
	if eventMark(t, f.presenceFixture, machine.ID) != 0 {
		t.Fatal("The report advanced the durable mark while its callback was held.")
	}
	resume()
	storetest.Receive(t, "the incumbent reaching its acknowledgement hold", ackHeld)
	if requireWelcome(t, next).GetLastEventNumber() != 1 {
		t.Fatal("The replacing stream missed the committed mark of the report holding its machine lock.")
	}
	requireReportEffect(t, f, machine.ID, ReportThreadOutput, event, head)
	awaitAdmissionPublication(t, f, machine.ID)
	resumeAck()

	head = f.head(t)
	stale := numberedReport(threadTextReport(0, "stale piece"), 2)
	if _, err := f.state.ApplyEvent(t.Context(), machine.ID, oldID, stale); err != ErrNotCurrent {
		t.Fatal("The applying write accepted a report from the replaced stream.")
	}
	requireNoReportEffect(t, f, 2, head)
	if eventMark(t, f.presenceFixture, machine.ID) != 1 {
		t.Fatal("The report from the replaced stream changed the committed mark.")
	}
	sendHandshake(t, next, eventFrame(stale))
	requireEventAck(t, next, 2)
	requireReportEffect(t, f, machine.ID, ReportThreadOutput, stale, head)

	// Replacement canceled the incumbent before its acknowledgement could begin writing.
	oldResult := oldResponse.Wait(t)
	checkOpenEnd(t, oldResult.frame, oldResult.err, connect.CodeAborted, openReplaced, "")
}

func testReportRollbackAndSettlement(t *testing.T) {
	t.Parallel()
	release, resume := storetest.Signal(t)
	defer resume()
	gate := &streamCommitGate{pid: make(chan uint32, 1), release: release}
	var refuse atomic.Bool
	var applyingBackend atomic.Uint32
	var ownerCalls, settlementCalls, ackCalls atomic.Int32
	logs := new(handshakeLog)
	f := newReportFixture(t, handshakeFixtureOptions{
		configure: func(cfg *pgxpool.Config) {
			gate.configure(cfg)
			trace := cfg.ConnConfig.Tracer
			cfg.ConnConfig.Tracer = handshakeQueryTrace(func(ctx context.Context, conn *pgx.Conn, query pgx.TraceQueryStartData) context.Context {
				if conn.PgConn().PID() == applyingBackend.Load() {
					return trace.TraceQueryStart(ctx, conn, query)
				}
				return ctx
			})
		},
		logger: slog.New(slog.NewJSONHandler(logs, nil)),
		seams: Seams{BeforeEventAck: func(context.Context, string, uint64) {
			ackCalls.Add(1)
		}},
	})
	f.svc.streaming.options.Commands = f.state
	machine, key := f.register(t, "report rollback")
	f.approve(t, machine.ID)
	newSettlementAudit(t, f.presenceFixture)
	registerReportOwner(t, f, ReportThreadOutput, func(ctx context.Context, tx *store.Tx, id string, event *linkv1.Event) error {
		if err := recordReportEffect(ctx, tx, ReportThreadOutput, id, event); err != nil {
			return err
		}
		ownerCalls.Add(1)
		if refuse.Load() {
			return store.NewDomainError("The report fixture refused the applying write.")
		}
		return nil
	})
	registerRestartSettlement(t, f.presenceFixture, func(ctx context.Context, tx *store.Tx, settlement Settlement) error {
		settlementCalls.Add(1)
		var sawReport bool
		if err := tx.QueryRow(ctx, `SELECT count(*) = 1 FROM fixture_report_effects
			WHERE machine_id = $1 AND number = 1 AND route = $2`, settlement.MachineID, string(ReportThreadOutput)).Scan(&sawReport); err != nil {
			return err
		}
		if !sawReport {
			return store.NewDomainError("The covered settlement ran before its report marker.")
		}
		if err := recordRestartSettlement(ctx, tx, settlement); err != nil {
			return err
		}
		if err := tx.Record(store.ChangeRef{Topic: "fixture_settlements", Key: settlement.Command.GetId(), Change: store.Saved}); err != nil {
			return err
		}
		var pid int32
		if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			return err
		}
		applyingBackend.Store(uint32(pid))
		return nil
	})

	client := newReportWire(t, f)
	peer, _ := openSteady(t, f, client, machine.ID, key, 1)
	awaitAdmissionPublication(t, f, machine.ID)
	streamID := f.current(t, machine.ID).StreamID
	command := seedSettlementCommand(t, f.presenceFixture, machine.ID, streamID, restartAction(), time.Minute)
	result := commandResult(command.id, 1, linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED)
	result.LastEventNumber = 1
	sendJoinedResult(t, peer, result)
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	requireHeartbeatAck(t, peer)
	if !hasSettlementStage(t, f.presenceFixture, command.id, "interrupted", 1) {
		t.Fatal("The real result did not stage its outcome and awaited event number.")
	}
	const fixtureText = "planted fixture report text"
	event := numberedReport(threadTextReport(0, fixtureText), 1)
	head := f.head(t)
	refuse.Store(true)
	sendHandshake(t, peer, eventFrame(event))
	failed := receiveOpenFrame(peer)
	if failed.frame.GetEventAck() != nil || ackCalls.Load() != 0 {
		t.Fatal("The service acknowledged a report whose owner refused the applying write.")
	}
	if settlementCalls.Load() != 0 {
		t.Fatal("The covered settlement ran before the report callback could finish.")
	}
	if ownerCalls.Load() != 1 {
		t.Fatal("The owner did not write its marker and then refuse the applying write.")
	}
	checkOpenEnd(t, failed.frame, failed.err, connect.CodeUnavailable, openDatabase, "")
	requireNoReportEffect(t, f, 1, head)
	if eventMark(t, f.presenceFixture, machine.ID) != 0 ||
		!hasSettlementStage(t, f.presenceFixture, command.id, "interrupted", 1) ||
		settlementAuditCount(t, f.presenceFixture, command.id) != 0 {
		t.Fatal("The failed applying write committed a mark or altered the staged result.")
	}

	replay, proof := startReportProof(t, f, client, machine.ID, machine.ID, key, 2, 0, 1)
	sendHandshake(t, replay, proof)
	if requireWelcome(t, replay).GetLastEventNumber() != 0 {
		t.Fatal("The redial Welcome did not request replay of the failed report.")
	}
	awaitAdmissionPublication(t, f, machine.ID)
	head = f.head(t)
	refuse.Store(false)
	gate.armed.Store(true)
	sendHandshake(t, replay, eventFrame(event))
	wire := storetest.Start(t, func() openReceiveResult { return receiveOpenFrame(replay) })
	select {
	case <-gate.pid:
	case <-wire.Done():
		t.Fatal("The replay responded before its report and settlement reached commit.")
	case <-time.After(storetest.ObservationTimeout):
		t.Fatal("The replay did not reach the applying write's commit.")
	}
	requireNoReportEffect(t, f, 1, head)
	if ackCalls.Load() != 0 || settlementCalls.Load() != 1 || ownerCalls.Load() != 2 ||
		eventMark(t, f.presenceFixture, machine.ID) != 0 ||
		!hasSettlementStage(t, f.presenceFixture, command.id, "interrupted", 1) ||
		settlementAuditCount(t, f.presenceFixture, command.id) != 0 {
		t.Fatal("The held write did not run report and settlement before commit, with their effects and acknowledgement still pending.")
	}
	resume()
	response := wire.Wait(t)
	if response.err != nil || response.frame.GetEventAck().GetThrough() != 1 || ackCalls.Load() != 1 {
		t.Fatal("The replay did not receive its acknowledgement after commit.")
	}
	requireReportEffect(t, f, machine.ID, ReportThreadOutput, event, head)
	watermark := int64(1)
	requireSettlementAudit(t, f.presenceFixture, command.id, OutcomeInterrupted, &watermark, 1)
	finished := requireSettlementTerminal(t, f.presenceFixture, command.id, "interrupted")
	if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (
		SELECT FROM fixture_report_effects r, fixture_settlements s, link_machines m, feed freport, feed fsettlement
		WHERE r.machine_id = $1 AND r.number = 1 AND s.command_id = $2 AND m.machine_id = r.machine_id AND m.event_mark = 1
		AND freport.position > $3 AND freport.topic = 'fixture_reports' AND freport.scope = r.machine_id
		AND fsettlement.position > freport.position AND fsettlement.topic = 'fixture_settlements' AND fsettlement.key = s.command_id
		AND r.xmin = s.xmin AND r.xmin = m.xmin AND r.xmin = freport.xmin AND r.xmin = fsettlement.xmin)`,
		machine.ID, command.id, head) {
		t.Error("The report, owner feed, covered settlement and mark did not commit in the same ordered write.")
	}
	head = f.head(t)
	sendHandshake(t, replay, eventFrame(event))
	requireEventAck(t, replay, 1)
	if ownerCalls.Load() != 2 || settlementCalls.Load() != 1 || f.head(t) != head ||
		!requireSettlementTerminal(t, f.presenceFixture, command.id, "interrupted").Equal(finished) {
		t.Error("An acknowledged repeat changed the report, feed or terminal settlement.")
	}
	if logs.contains(fixtureText) {
		t.Error("Raw report text appeared in the Link diagnostics.")
	}
}

func testReportHarnessInventory(t *testing.T) {
	t.Parallel()
	var attempts, ackCalls atomic.Int32
	f := newReportFixture(t, handshakeFixtureOptions{seams: Seams{
		BeforeEventAck: func(context.Context, string, uint64) { ackCalls.Add(1) },
	}})
	machine, key := f.register(t, "harness inventory")
	f.approve(t, machine.ID)
	registerReportOwner(t, f, ReportHarnessesFound, func(ctx context.Context, tx *store.Tx, id string, event *linkv1.Event) error {
		var payload []byte
		var scanned bool
		if err := tx.QueryRow(ctx, `SELECT harnesses, harnesses_scanned FROM machines WHERE id = $1`, id).
			Scan(&payload, &scanned); err != nil {
			return err
		}
		inventory := new(linkv1.HarnessesFound)
		if !scanned || proto.Unmarshal(payload, inventory) != nil || !proto.Equal(inventory, event.GetHarnessesFound()) {
			return store.NewDomainError("The inventory owner did not see the applied inventory inside its write.")
		}
		if err := recordReportEffect(ctx, tx, ReportHarnessesFound, id, event); err != nil {
			return err
		}
		_, err := f.state.EnqueueCommand(ctx, tx, id,
			&linkv1.Command{Action: &linkv1.Command_DescribeHarness{DescribeHarness: &linkv1.DescribeHarness{Harness: "claude"}}},
			5*time.Minute)
		if err != nil {
			return err
		}
		if attempts.Add(1) == 1 {
			return store.NewDomainError("The inventory owner refused its first applying write.")
		}
		return nil
	})
	client := newReportWire(t, f)
	peer, _ := openSteady(t, f, client, machine.ID, key, 1)
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	requireHeartbeatAck(t, peer)
	heard := storetest.Scalar[time.Time](t, f.obs, `SELECT last_heard_at FROM link_connections WHERE machine_id = $1`, machine.ID)
	head := f.head(t)
	event := harnessEvent(1, &linkv1.Harness{Name: "claude", Version: proto.String("fixture-v1")})
	sendHandshake(t, peer, eventFrame(event))
	failed := receiveOpenFrame(peer)
	if failed.frame.GetEventAck() != nil || ackCalls.Load() != 0 {
		t.Fatal("The service acknowledged inventory whose owner refused the applying write.")
	}
	checkOpenEnd(t, failed.frame, failed.err, connect.CodeUnavailable, openDatabase, "")
	if attempts.Load() != 1 {
		t.Fatal("The inventory owner did not write its marker and enqueue before refusing.")
	}
	requireNoReportEffect(t, f, 1, head)
	if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (
		SELECT FROM machines m JOIN link_connections c ON c.machine_id = m.id
		WHERE m.id = $1 AND m.harnesses IS NULL AND NOT m.harnesses_scanned
		AND NOT c.harnesses_received AND c.last_heard_at = $2
		AND NOT EXISTS (SELECT FROM link_commands q WHERE q.machine_id = m.id))`, machine.ID, heard) ||
		eventMark(t, f.presenceFixture, machine.ID) != 0 || f.head(t) != head {
		t.Fatal("The refused inventory changed stored inventory, presence, the queue, the mark or the feed.")
	}

	replay, proof := startReportProof(t, f, client, machine.ID, machine.ID, key, 2, 0, 1)
	sendHandshake(t, replay, proof)
	if requireWelcome(t, replay).GetLastEventNumber() != 0 {
		t.Fatal("The replay Welcome did not retain the mark before the refused inventory.")
	}
	sendHandshake(t, replay, heartbeatFrame(nil, nil))
	requireHeartbeatAck(t, replay)
	head = f.head(t)
	sendHandshake(t, replay, eventFrame(event))
	requireEventAck(t, replay, 1)
	if attempts.Load() != 2 || ackCalls.Load() != 1 {
		t.Fatal("The replay did not run the inventory owner and acknowledge its committed advance once.")
	}
	requireReportEffect(t, f, machine.ID, ReportHarnessesFound, event, head)
	if count := storetest.Scalar[int64](t, f.obs,
		`SELECT count(*) FROM link_commands WHERE machine_id = $1`, machine.ID); count != 1 {
		t.Fatal("The replay did not commit exactly one description command.")
	}
	if !storetest.Scalar[bool](t, f.obs, `SELECT EXISTS (
		SELECT FROM machines m JOIN link_connections c ON c.machine_id = m.id
		JOIN link_commands q USING (machine_id) JOIN fixture_report_effects r USING (machine_id)
		JOIN link_machines lm USING (machine_id)
		WHERE m.id = $1 AND m.harnesses_scanned AND c.harnesses_received AND q.action = 'describe_harness'
		AND lm.event_mark = 1 AND r.number = 1
		AND m.xmin = c.xmin AND c.xmin = q.xmin AND q.xmin = r.xmin AND r.xmin = lm.xmin)`, machine.ID) {
		t.Fatal("The inventory, presence, marker, queue and mark did not commit together.")
	}
	saved := new(linkv1.HarnessesFound)
	inventory := storetest.Scalar[[]byte](t, f.obs, `SELECT harnesses FROM machines WHERE id = $1`, machine.ID)
	if proto.Unmarshal(inventory, saved) != nil || !proto.Equal(saved, event.GetHarnessesFound()) {
		t.Fatal("The replay did not commit the reported inventory.")
	}
	payload := storetest.Scalar[[]byte](t, f.obs,
		`SELECT payload FROM link_commands WHERE machine_id = $1 AND action = 'describe_harness'`, machine.ID)
	queued := new(linkv1.Command)
	if proto.Unmarshal(payload, queued) != nil || queued.GetDescribeHarness().GetHarness() != "claude" {
		t.Fatal("The saved description command did not name the applied harness.")
	}
	head = f.head(t)
	sendHandshake(t, replay, eventFrame(event))
	requireEventAck(t, replay, 1)
	if attempts.Load() != 2 || f.head(t) != head || storetest.Scalar[int64](t, f.obs,
		`SELECT count(*) FROM link_commands WHERE machine_id = $1 AND action = 'describe_harness'`, machine.ID) != 1 {
		t.Error("Replaying the scan enqueued or published another description.")
	}
}
