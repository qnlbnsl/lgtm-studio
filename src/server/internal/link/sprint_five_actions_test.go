package link

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

type sprintFiveActionCase struct {
	label   string
	kind    CommandKind
	owner   string
	ttl     time.Duration
	action  *linkv1.Command
	result  linkv1.CommandOutcome
	outcome SettlementOutcome
}

func sprintFiveActionCases() []sprintFiveActionCase {
	const (
		agent     = "019abcde-0001-7000-8000-000000000001"
		start     = "019abcde-0002-7000-8000-000000000002"
		operation = "019abcde-0003-7000-8000-000000000003"
	)
	return []sprintFiveActionCase{
		{
			label: "start_agent", kind: CommandStartAgent, owner: "agents", ttl: 5 * time.Minute,
			action: &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
				AgentId: agent, Harness: "claude", ResolvedPath: "/fixture/checkout", Goal: " Write the first change. ",
				PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
				FirstCommit:     proto.String("aabbcc"), ModelId: proto.String("model-fixture"), EffortId: proto.String("effort-fixture"),
			}}},
			result: linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, outcome: OutcomeDone,
		},
		{
			label: "prompt", kind: CommandPrompt, owner: "agents", ttl: 2 * time.Minute,
			action: &linkv1.Command{Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
				AgentId: agent, StartId: start, Turn: 2, Text: " Revise the first change. ",
			}}},
			result: linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED, outcome: OutcomeFailed,
		},
		{
			label: "cancel_turn", kind: CommandCancelTurn, owner: "agents", ttl: 2 * time.Minute,
			action: &linkv1.Command{Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
				AgentId: agent, StartId: start, Turn: 2,
			}}},
			result: linkv1.CommandOutcome_COMMAND_OUTCOME_EXPIRED, outcome: OutcomeExpired,
		},
		{
			label: "stop_agent", kind: CommandStopAgent, owner: "agents", ttl: 2 * time.Minute,
			action: &linkv1.Command{Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
				AgentId: agent, StartId: start,
			}}},
			result: linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED, outcome: OutcomeInterrupted,
		},
		{
			label: "describe_harness", kind: CommandDescribeHarness, owner: "agents", ttl: 5 * time.Minute,
			action: &linkv1.Command{Action: &linkv1.Command_DescribeHarness{DescribeHarness: &linkv1.DescribeHarness{
				Harness: "claude",
			}}},
			result: linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED, outcome: OutcomeUnsupported,
		},
		{
			label: "make_repository", kind: CommandMakeRepository, owner: "projects", ttl: 20 * time.Second,
			action: &linkv1.Command{Action: &linkv1.Command_MakeRepository{MakeRepository: &linkv1.MakeRepository{
				OperationId: operation, Name: "Repo-1_a.git", ExpectedRoot: "/fixture/repositories",
			}}},
			result: linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, outcome: OutcomeDone,
		},
	}
}

func TestSprintFiveLinkActionShape(t *testing.T) {
	t.Parallel()
	for _, tc := range sprintFiveActionCases() {
		t.Run(tc.label, func(t *testing.T) {
			t.Parallel()
			t.Run("DeclaredFieldsOnly", func(t *testing.T) {
				t.Parallel()
				requireSprintFiveActionShape(t, tc.label, tc.action)
			})
			t.Run("FieldBoundaries", func(t *testing.T) {
				t.Parallel()
				testSprintFiveFieldBoundaries(t, tc.action)
			})
		})
	}
	t.Run("DescribeHarnessInstall", func(t *testing.T) {
		t.Parallel()
		requireSprintFiveActionShape(t, "describe_harness", &linkv1.Command{
			Action: &linkv1.Command_DescribeHarness{DescribeHarness: &linkv1.DescribeHarness{Harness: "codex", Install: true}},
		})
	})
	t.Run("MissingArm", func(t *testing.T) {
		t.Parallel()
		missing := []*linkv1.Command{
			nil, {},
			{Action: (*linkv1.Command_StartAgent)(nil)}, {Action: &linkv1.Command_StartAgent{}},
			{Action: (*linkv1.Command_Prompt)(nil)}, {Action: &linkv1.Command_Prompt{}},
			{Action: (*linkv1.Command_CancelTurn)(nil)}, {Action: &linkv1.Command_CancelTurn{}},
			{Action: (*linkv1.Command_StopAgent)(nil)}, {Action: &linkv1.Command_StopAgent{}},
			{Action: (*linkv1.Command_DescribeHarness)(nil)}, {Action: &linkv1.Command_DescribeHarness{}},
			{Action: (*linkv1.Command_MakeRepository)(nil)}, {Action: &linkv1.Command_MakeRepository{}},
		}
		for i, input := range missing {
			_, _, err := commandAction(input)
			if !errors.Is(err, ErrInvalidMessage) {
				t.Errorf("The missing action case %d did not return the invalid-message error.", i)
			}
		}
	})
	t.Run("CompleteEnvelope", testSprintFiveCommandEnvelope)
}

func sprintFiveActionMessage(command *linkv1.Command) protoreflect.Message {
	message := command.ProtoReflect()
	field := message.WhichOneof(message.Descriptor().Oneofs().ByName("action"))
	return message.Get(field).Message()
}

func sprintFiveActionInput(action *linkv1.Command) *linkv1.Command {
	input := proto.CloneOf(action)
	input.Id = "019abcde-0004-7000-8000-000000000004"
	input.Attempt = 17
	input.ExpiresAt = timestamppb.New(time.Unix(1789366800, 123456000))
	unknown := []byte{0x98, 0x06, 0x01}
	input.ProtoReflect().SetUnknown(unknown)
	sprintFiveActionMessage(input).SetUnknown(unknown)
	return input
}

func requireSprintFiveActionShape(t *testing.T, label string, want *linkv1.Command) {
	t.Helper()
	input := sprintFiveActionInput(want)
	before := proto.CloneOf(input)
	kind, clean, err := commandAction(input)
	if err != nil {
		t.Fatal("The outbox refused a valid action.")
	}
	if kind != label || !proto.Equal(clean, want) {
		t.Fatal("The normalized payload changed the action label, declared fields, or optional presence, or retained caller metadata.")
	}
	if !proto.Equal(input, before) {
		t.Fatal("The outbox mutated the caller's command while normalizing it.")
	}
}

type sprintFiveFieldCase struct {
	name    string
	value   protoreflect.Value
	allowed bool
}

func sprintFiveStringCase(name, value string, allowed bool) sprintFiveFieldCase {
	return sprintFiveFieldCase{name, protoreflect.ValueOfString(value), allowed}
}

func testSprintFiveFieldBoundaries(t *testing.T, command *linkv1.Command) {
	t.Helper()
	message := sprintFiveActionMessage(command)
	label := string(message.Descriptor().Name())
	action := command.ProtoReflect()
	ledgerLabel := string(action.WhichOneof(action.Descriptor().Oneofs().ByName("action")).Name())
	check := func(name protoreflect.Name, cases ...sprintFiveFieldCase) {
		t.Helper()
		t.Run(string(name), func(t *testing.T) {
			t.Parallel()
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					input := proto.CloneOf(command)
					nested := sprintFiveActionMessage(input)
					field := nested.Descriptor().Fields().ByName(name)
					if field == nil {
						t.Fatal("The fixture could not locate the declared field.")
					}
					if tc.value.IsValid() {
						nested.Set(field, tc.value)
					} else {
						nested.Clear(field)
					}
					if tc.allowed {
						requireSprintFiveActionShape(t, ledgerLabel, input)
						return
					}
					if _, _, err := commandAction(input); !errors.Is(err, ErrInvalidMessage) {
						t.Fatalf("%s did not refuse an invalid field.", label)
					}
				})
			}
		})
	}

	for _, name := range []protoreflect.Name{"agent_id", "start_id", "operation_id"} {
		if field := message.Descriptor().Fields().ByName(name); field != nil {
			id := message.Get(field).String()
			check(name,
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
	if message.Descriptor().Fields().ByName("harness") != nil {
		check("harness",
			sprintFiveStringCase("Empty", "", false),
			sprintFiveStringCase("Antigravity", "antigravity", true),
			sprintFiveStringCase("Cursor", "cursor", true),
			sprintFiveStringCase("OtherHarness", "unknown", false),
			sprintFiveStringCase("WrongCase", "Claude", false),
			sprintFiveStringCase("UnsupportedAtByteLimit", strings.Repeat("a", 32), false),
			sprintFiveStringCase("AboveByteLimit", strings.Repeat("a", 33), false),
			sprintFiveStringCase("ZeroByte", "claude\x00", false),
			sprintFiveStringCase("InvalidUTF8", "claude\xff", false))
	}
	if message.Descriptor().Fields().ByName("turn") != nil {
		check("turn",
			sprintFiveFieldCase{"Zero", protoreflect.ValueOfUint64(0), false},
			sprintFiveFieldCase{"First", protoreflect.ValueOfUint64(1), true},
			sprintFiveFieldCase{"Last", protoreflect.ValueOfUint64(math.MaxInt64), true},
			sprintFiveFieldCase{"Overflow", protoreflect.ValueOfUint64(math.MaxInt64 + 1), false})
	}
	for _, name := range []protoreflect.Name{"goal", "text"} {
		if message.Descriptor().Fields().ByName(name) != nil {
			// The text of a Prompt or a Steer has 128 bytes of the server's own text on top of a
			// message (issue 194).
			limit := agentTextLimit
			switch command.GetAction().(type) {
			case *linkv1.Command_Prompt, *linkv1.Command_Steer:
				limit = 32_768 + 128
			}
			ascii := strings.Repeat("a", limit)
			multibyte := strings.Repeat("é", limit/2)
			check(name,
				sprintFiveStringCase("Empty", "", false),
				sprintFiveStringCase("Blank", " \t\n\u2003", false),
				sprintFiveStringCase("OneByte", "a", true),
				sprintFiveStringCase("AtByteLimit", ascii, true),
				sprintFiveStringCase("AboveByteLimit", ascii+"a", false),
				sprintFiveStringCase("MultibyteAtByteLimit", multibyte, true),
				sprintFiveStringCase("MultibyteAboveByteLimit", multibyte+"a", false),
				sprintFiveStringCase("ZeroByte", "a\x00b", false),
				sprintFiveStringCase("InvalidUTF8", "a\xffb", false))
		}
	}
	switch command.GetAction().(type) {
	case *linkv1.Command_StartAgent:
		for _, name := range []protoreflect.Name{"first_commit", "model_id", "effort_id"} {
			check(name,
				sprintFiveFieldCase{name: "Absent", allowed: true},
				sprintFiveStringCase("PresentEmpty", "", false),
				sprintFiveStringCase("PresentOneByte", "a", true),
				sprintFiveStringCase("PresentAtByteLimit", strings.Repeat("é", 64), true),
				sprintFiveStringCase("PresentAboveByteLimit", strings.Repeat("é", 64)+"a", false),
				sprintFiveStringCase("ZeroByte", "a\x00b", false),
				sprintFiveStringCase("InvalidUTF8", "a\xffb", false))
		}
		check("permission_level",
			sprintFiveFieldCase{"Unspecified", protoreflect.ValueOfEnum(0), false},
			sprintFiveFieldCase{"ReadOnly", protoreflect.ValueOfEnum(1), true},
			sprintFiveFieldCase{"Ask", protoreflect.ValueOfEnum(2), true},
			sprintFiveFieldCase{"Edit", protoreflect.ValueOfEnum(3), true},
			sprintFiveFieldCase{"Review", protoreflect.ValueOfEnum(4), true},
			sprintFiveFieldCase{"FullAccess", protoreflect.ValueOfEnum(5), true},
			sprintFiveFieldCase{"AboveKnownRange", protoreflect.ValueOfEnum(6), false},
			sprintFiveFieldCase{"Negative", protoreflect.ValueOfEnum(-1), false})
		atLimit := "/" + strings.Repeat("é", 4095) + "a"
		check("resolved_path", sprintFivePathCases(
			sprintFiveStringCase("AtByteLimit", atLimit, true),
			sprintFiveStringCase("AboveByteLimit", atLimit+"a", false))...)
	case *linkv1.Command_MakeRepository:
		atLimit := "/" + strings.Repeat("a", 8192-len(command.GetMakeRepository().GetName())-2)
		check("expected_root", sprintFivePathCases(
			sprintFiveStringCase("JoinedChildAtLimit", atLimit, true),
			sprintFiveStringCase("JoinedChildAboveLimit", atLimit+"a", false),
			sprintFiveStringCase("RootAtLimitChildAboveLimit", "/"+strings.Repeat("a", 8191), false),
			sprintFiveStringCase("RootAboveLimit", "/"+strings.Repeat("a", 8192), false))...)
		check("name",
			sprintFiveStringCase("Empty", "", false),
			sprintFiveStringCase("OneByte", "a", true),
			sprintFiveStringCase("AtByteLimit", strings.Repeat("a", 128), true),
			sprintFiveStringCase("AboveByteLimit", strings.Repeat("a", 129), false),
			sprintFiveStringCase("Dot", ".", false),
			sprintFiveStringCase("DotDot", "..", false),
			sprintFiveStringCase("ThreeDots", "...", true),
			sprintFiveStringCase("Slash", "a/b", false),
			sprintFiveStringCase("Backslash", "a\\b", false),
			sprintFiveStringCase("Space", "a b", false),
			sprintFiveStringCase("NonASCII", "répo", false),
			sprintFiveStringCase("ZeroByte", "a\x00b", false),
			sprintFiveStringCase("InvalidUTF8", "a\xffb", false))
	}
}

func sprintFivePathCases(boundaries ...sprintFiveFieldCase) []sprintFiveFieldCase {
	return append([]sprintFiveFieldCase{
		sprintFiveStringCase("Empty", "", false),
		sprintFiveStringCase("Root", "/", true),
		sprintFiveStringCase("Relative", "fixture/checkout", false),
		sprintFiveStringCase("Tilde", "~/checkout", false),
		sprintFiveStringCase("DotComponent", "/fixture/./checkout", false),
		sprintFiveStringCase("ParentComponent", "/fixture/../checkout", false),
		sprintFiveStringCase("RepeatedSlash", "/fixture//checkout", false),
		sprintFiveStringCase("TrailingSlash", "/fixture/checkout/", false),
		sprintFiveStringCase("ZeroByte", "/fixture/a\x00b", false),
		sprintFiveStringCase("InvalidUTF8", "/fixture/a\xffb", false),
	}, boundaries...)
}

func testSprintFiveCommandEnvelope(t *testing.T) {
	t.Parallel()
	const limit = 49152
	id := fixtureStreamID(t)
	expiry := time.Unix(1789366800, 123456000)
	action := sprintFiveActionCases()[0].action
	start := action.GetStartAgent()
	start.ResolvedPath = "/" + strings.Repeat("p", 8191)
	start.FirstCommit = proto.String(strings.Repeat("c", 128))
	start.ModelId = proto.String(strings.Repeat("m", 128))
	start.EffortId = proto.String(strings.Repeat("e", 128))
	start.Goal = strings.Repeat("g", 32768)
	t.Run("LargestDeclaredStart", func(t *testing.T) {
		t.Parallel()
		requireSprintFiveActionShape(t, "start_agent", action)
		if !commandWithinBudget(action, id, expiry) {
			t.Fatal("A start with every declared field at its maximum did not fit.")
		}
	})

	// A synthetic goal isolates the envelope budget from the tighter goal limit.
	full := proto.CloneOf(action)
	full.Id, full.ExpiresAt, full.Attempt = id, timestamppb.New(expiry), math.MaxUint32
	full.GetStartAgent().Goal += strings.Repeat("g", limit-proto.Size(full))
	atLimit := full.GetStartAgent().Goal
	for _, tc := range []struct {
		name    string
		goal    string
		size    int
		allowed bool
	}{
		{"AtLimit", atLimit, limit, true},
		{"AboveLimit", atLimit + "g", limit + 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			input := proto.CloneOf(action)
			input.GetStartAgent().Goal = tc.goal
			envelope := proto.CloneOf(full)
			envelope.GetStartAgent().Goal = tc.goal
			if len(marshalFolderProto(t, envelope)) != tc.size {
				t.Fatal("The full command fixture has the wrong encoded length.")
			}
			for _, without := range []*linkv1.Command{
				{Id: id, Attempt: 1, ExpiresAt: envelope.ExpiresAt, Action: input.Action},
				{Attempt: math.MaxUint32, ExpiresAt: envelope.ExpiresAt, Action: input.Action},
				{Id: id, Attempt: math.MaxUint32, Action: input.Action},
			} {
				if proto.Size(without) > limit {
					t.Fatal("The fixture cannot distinguish a budget check that omits a required envelope field.")
				}
			}
			if commandWithinBudget(input, id, expiry) != tc.allowed {
				t.Errorf("The command budget made the wrong decision at %d encoded bytes.", tc.size)
			}
		})
	}
}

func TestSprintFiveLinkCommandRoutes(t *testing.T) {
	t.Parallel()
	t.Run("SingleCleanupProvider", func(t *testing.T) {
		t.Parallel()
		state := NewState(nil, nil, nil)
		if err := state.RegisterPart(PartHooks{AllowAgentStart: sprintFiveCleanupClear}); err != nil {
			t.Fatal("The first cleanup provider could not register.")
		}
		duplicate := PartHooks{
			AllowAgentStart: sprintFiveCleanupClear,
			CommandSettled: map[CommandKind]func(context.Context, *store.Tx, Settlement) error{
				CommandStartAgent: sprintFiveSettlementAudit("agents", "start_agent"),
			},
		}
		if err := state.RegisterPart(duplicate); !errors.Is(err, errDuplicatePartRoute) {
			t.Error("The second cleanup provider did not return the duplicate-route error.")
		}
		duplicate.AllowAgentStart = nil
		if err := state.RegisterPart(duplicate); err != nil {
			t.Error("The refused duplicate registration left a command route installed.")
		}
	})
	t.Run("Delivery", testSprintFiveActionDelivery)
	t.Run("Rollback", testSprintFiveActionRollback)
	t.Run("Timeout", testSprintFiveActionTimeout)
	t.Run("Removal", testSprintFiveActionRemoval)
}

func sprintFiveCleanupClear(context.Context, *store.Tx, string) (bool, error) { return true, nil }

func sprintFiveAgentsInventory(context.Context, *store.Tx, string, *linkv1.AgentStarts) error {
	return nil
}

func sprintFiveProjectsInventory(context.Context, *store.Tx, string, *linkv1.AgentStarts) error {
	return nil
}

func newSprintFiveActionFixture(t *testing.T) (*handshakeFixture, []sprintFiveActionCase) {
	t.Helper()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	f.svc.streaming.options.Commands = f.state
	outboxFixtureExec(t, f.obs, `CREATE TABLE sprint_five_settlement_audit (
		machine_id text NOT NULL, command_id text NOT NULL, owner text NOT NULL, route text NOT NULL,
		command bytea NOT NULL, outcome text NOT NULL, watermark bigint)`)
	agents := PartHooks{
		CommandSettled:     make(map[CommandKind]func(context.Context, *store.Tx, Settlement) error),
		AllowAgentStart:    sprintFiveCleanupClear,
		InventoryRole:      InventoryAgents,
		AgentStartsApplied: sprintFiveAgentsInventory,
	}
	projects := PartHooks{
		CommandSettled:     make(map[CommandKind]func(context.Context, *store.Tx, Settlement) error),
		InventoryRole:      InventoryProjects,
		AgentStartsApplied: sprintFiveProjectsInventory,
	}
	cases := sprintFiveActionCases()
	for _, tc := range cases {
		hooks := agents.CommandSettled
		if tc.owner == "projects" {
			hooks = projects.CommandSettled
		}
		hooks[tc.kind] = sprintFiveSettlementAudit(tc.owner, tc.label)
	}
	registerFolderPart(t, f, agents)
	registerFolderPart(t, f, projects)
	return f, cases
}

func sprintFiveSettlementAudit(owner, route string) func(context.Context, *store.Tx, Settlement) error {
	return func(ctx context.Context, tx *store.Tx, settled Settlement) error {
		cmd := settled.Command
		payload, err := proto.Marshal(cmd)
		if err != nil || cmd.GetAction() == nil {
			return store.NewDomainError("The settlement did not contain an encodable command.")
		}
		var watermark *int64
		if settled.LastEventNumber != nil {
			number := int64(*settled.LastEventNumber)
			watermark = &number
		}
		tag, err := tx.Exec(ctx, `
INSERT INTO sprint_five_settlement_audit (machine_id, command_id, owner, route, command, outcome, watermark)
SELECT machine_id, id, $4, $5, $6, outcome, $7 FROM link_commands
WHERE id = $1 AND machine_id = $2 AND outcome = $3 AND finished_at IS NOT NULL AND payload IS NULL
  AND attempt = $8 AND expires_at = $9`,
			cmd.GetId(), settled.MachineID, string(settled.Outcome), owner, route, payload, watermark,
			int64(cmd.GetAttempt()), cmd.GetExpiresAt().AsTime())
		if err == nil && tag.RowsAffected() != 1 {
			return store.NewDomainError("The settlement owner could not see the terminal command in its transaction.")
		}
		return err
	}
}

func openSprintFiveActionPeer(t *testing.T, f *handshakeFixture) (machines.Machine, *openClientStream) {
	t.Helper()
	machine, key := f.register(t, "sprint five outbox fixture")
	f.approve(t, machine.ID)
	f.startRunner(t)
	client := steadyWire(t, f, streamTestOptions{controls: newSteadyClock().controls(), timeout: time.Minute})
	peer, _ := openSteady(t, f, client, machine.ID, key, 1)
	sendHandshake(t, peer, eventFrame(&linkv1.Event{
		Number: 1, HappenedAt: timestamppb.New(time.Unix(1789366800, 0)),
		Report: &linkv1.Event_AgentStarts{AgentStarts: &linkv1.AgentStarts{}},
	}))
	requireEventAck(t, peer, 1)
	return machine, peer
}

func testSprintFiveActionDelivery(t *testing.T) {
	t.Parallel()
	f, cases := newSprintFiveActionFixture(t)
	machine, peer := openSprintFiveActionPeer(t, f)
	streamID := f.current(t, machine.ID).StreamID
	head := f.head(t)
	ids := make([]string, len(cases))
	var refused string
	err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.r.Lock(ctx, tx, machine.ID); err != nil {
			return err
		}
		for i, tc := range cases {
			var err error
			ids[i], err = f.state.EnqueueCommand(ctx, tx, machine.ID, sprintFiveActionInput(tc.action), tc.ttl)
			if err != nil {
				refused = tc.label
				return err
			}
			if i == 0 {
				cases[1].action.GetPrompt().StartId = ids[0]
				cases[2].action.GetCancelTurn().StartId = ids[0]
				cases[3].action.GetStopAgent().StartId = ids[0]
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("The machine-locked batch did not commit all six actions. Refused action: %q. Invalid message: %t.", refused, errors.Is(err, ErrInvalidMessage))
	}
	if n := outboxCount(t, f.presenceFixture); n != int64(len(cases)) {
		t.Fatalf("The batch committed %d command rows. Want %d.", n, len(cases))
	}
	requirePartOutboxWakes(t, f.presenceFixture, head, machine.ID, 1)
	var seq int64
	frames := make([]*linkv1.Command, len(cases))
	for i, tc := range cases {
		row := readSprintFiveActionRow(t, f, machine.ID, ids[i], tc)
		if row.seq <= seq {
			t.Error("The recorded sequence did not preserve enqueue order.")
		}
		seq = row.seq
		frames[i] = row.envelope(tc.action)
	}
	for i, tc := range cases {
		frame, err := peer.Receive()
		if err != nil || !proto.Equal(frame.GetCommand(), frames[i]) {
			t.Fatalf("The %s frame did not match the stored identifier, expiry, attempt and fields at position %d.", tc.label, i+1)
		}
		waitIntegrationDispatch(t, f.presenceFixture, claimFixtureRow{id: ids[i]}, streamID, 1)
	}

	const through uint64 = 1
	for i, tc := range cases {
		result := commandResult(ids[i], frames[i].GetAttempt(), tc.result)
		result.LastEventNumber = through
		sendJoinedResult(t, peer, result)
	}
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	requireHeartbeatAck(t, peer)
	watermark := int64(through)
	var firstFinished time.Time
	for i, tc := range cases {
		finished := requireSettlementTerminal(t, f.presenceFixture, ids[i], string(tc.outcome))
		requireSprintFiveSettlement(t, f, machine.ID, tc, frames[i], &watermark)
		if i == 0 {
			firstFinished = finished
		}
	}

	duplicate := commandResult(ids[0], frames[0].GetAttempt(), linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED)
	sendJoinedResult(t, peer, duplicate)
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	requireHeartbeatAck(t, peer)
	if finished := requireSettlementTerminal(t, f.presenceFixture, ids[0], string(cases[0].outcome)); !finished.Equal(firstFinished) {
		t.Error("A later duplicate changed the first terminal result.")
	}
	requireSprintFiveSettlement(t, f, machine.ID, cases[0], frames[0], &watermark)
	requireSprintFiveSettlementCount(t, f, int64(len(cases)))
}

func testSprintFiveActionRollback(t *testing.T) {
	t.Parallel()
	f, cases := newSprintFiveActionFixture(t)
	machine, peer := openSprintFiveActionPeer(t, f)
	head := f.head(t)
	abort := store.NewDomainError("The fixture aborted the caller write.")
	err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.r.Lock(ctx, tx, machine.ID); err != nil {
			return err
		}
		for _, tc := range cases {
			if _, err := f.state.EnqueueCommand(ctx, tx, machine.ID, tc.action, tc.ttl); err != nil {
				return err
			}
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatalf("The caller did not reach its deliberate rollback after all six enqueues. Invalid message: %t.", errors.Is(err, ErrInvalidMessage))
	}
	if outboxCount(t, f.presenceFixture) != 0 {
		t.Error("The caller rollback left durable command rows.")
	}
	requirePartOutboxWakes(t, f.presenceFixture, head, machine.ID, 0)
	sendHandshake(t, peer, heartbeatFrame(nil, nil))
	requireHeartbeatAck(t, peer)
	requireSprintFiveSettlementCount(t, f, 0)
}

func testSprintFiveActionTimeout(t *testing.T) {
	t.Parallel()
	f, cases := newSprintFiveActionFixture(t)
	machine, _ := f.register(t, "sprint five offline stop")
	f.approve(t, machine.ID)
	tc := cases[3]
	id := enqueueSprintFiveAction(t, f, machine.ID, tc)
	row := readSprintFiveActionRow(t, f, machine.ID, id, tc)
	ageIntegrationCommand(t, f.presenceFixture, machine.ID, id)
	row.expires = storetest.Scalar[time.Time](t, f.obs, "SELECT expires_at FROM link_commands WHERE id = $1", id)
	if err := f.state.SweepCommands(t.Context()); err != nil {
		t.Fatal("The sweep did not finish the aged stop command.")
	}
	tc.outcome = OutcomeTimedOut
	requireSettlementTerminal(t, f.presenceFixture, id, string(tc.outcome))
	requireSprintFiveSettlement(t, f, machine.ID, tc, row.envelope(tc.action), nil)
	requireSprintFiveSettlementCount(t, f, 1)
}

func testSprintFiveActionRemoval(t *testing.T) {
	t.Parallel()
	f, cases := newSprintFiveActionFixture(t)
	machine, _ := f.register(t, "sprint five offline creation")
	f.approve(t, machine.ID)
	tc := cases[5]
	id := enqueueSprintFiveAction(t, f, machine.ID, tc)
	row := readSprintFiveActionRow(t, f, machine.ID, id, tc)
	owner := machines.NewService(f.s, nil, f.r, f.tokens).WithLink(f.state)
	if _, err := owner.RemoveClient(t.Context(), connect.NewRequest(&webv1.RemoveClientRequest{Id: machine.ID})); err != nil {
		t.Fatal("The Machines part could not remove the machine with a pending creation.")
	}
	if storetest.Scalar[bool](t, f.obs, "SELECT EXISTS (SELECT FROM machines WHERE id = $1)", machine.ID) {
		t.Error("The machine remained registered after the removal committed.")
	}
	tc.outcome = OutcomeRemoved
	requireSettlementTerminal(t, f.presenceFixture, id, string(tc.outcome))
	requireSprintFiveSettlement(t, f, machine.ID, tc, row.envelope(tc.action), nil)
	requireSprintFiveSettlementCount(t, f, 1)
}

func enqueueSprintFiveAction(t *testing.T, f *handshakeFixture, machineID string, tc sprintFiveActionCase) string {
	t.Helper()
	var id string
	err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.r.Lock(ctx, tx, machineID); err != nil {
			return err
		}
		var err error
		id, err = f.state.EnqueueCommand(ctx, tx, machineID, tc.action, tc.ttl)
		return err
	})
	if err != nil {
		t.Fatalf("The outbox refused valid %s. Invalid message: %t.", tc.label, errors.Is(err, ErrInvalidMessage))
	}
	return id
}

type sprintFiveActionRow struct {
	id      string
	seq     int64
	expires time.Time
	attempt uint32
}

func (row sprintFiveActionRow) envelope(action *linkv1.Command) *linkv1.Command {
	return &linkv1.Command{
		Id: row.id, ExpiresAt: timestamppb.New(row.expires), Attempt: row.attempt, Action: action.GetAction(),
	}
}

func readSprintFiveActionRow(t *testing.T, f *handshakeFixture, machine, id string, tc sprintFiveActionCase) sprintFiveActionRow {
	t.Helper()
	var row sprintFiveActionRow
	var action string
	var payload []byte
	var created time.Time
	var attempt int64
	err := f.obs.QueryRow(t.Context(), `
SELECT id, seq, action, payload, created_at, expires_at, attempt
FROM link_commands WHERE id = $1 AND machine_id = $2 AND outcome IS NULL`, id, machine).
		Scan(&row.id, &row.seq, &action, &payload, &created, &row.expires, &attempt)
	if err != nil {
		t.Fatalf("The database had no readable pending row for the returned %s identifier.", tc.label)
	}
	if row.id != id || !streamVersion7.MatchString(id) || attempt != 1 {
		t.Fatalf("The pending %s row has the wrong generated identifier or first attempt.", tc.label)
	}
	if action != tc.label {
		t.Errorf("The pending %s row has the wrong action label.", tc.label)
	}
	row.attempt = uint32(attempt)
	if row.expires.Sub(created) != tc.ttl {
		t.Errorf("The pending %s row did not preserve its enqueue lifetime.", tc.label)
	}
	var stored linkv1.Command
	if err := proto.Unmarshal(payload, &stored); err != nil || !proto.Equal(&stored, tc.action) {
		t.Errorf("The pending %s row did not store exactly the declared payload.", tc.label)
	}
	return row
}

func requireSprintFiveSettlement(t *testing.T, f *handshakeFixture, machine string, tc sprintFiveActionCase, command *linkv1.Command, wantWatermark *int64) {
	t.Helper()
	if n := storetest.Scalar[int64](t, f.obs, `SELECT count(*) FROM sprint_five_settlement_audit WHERE command_id = $1`, command.GetId()); n != 1 {
		t.Errorf("The %s command reached %d settlement callbacks. Want exactly one.", tc.label, n)
		return
	}
	var payload []byte
	err := f.obs.QueryRow(t.Context(), `
SELECT command FROM sprint_five_settlement_audit
WHERE command_id = $1 AND machine_id = $2 AND owner = $3 AND route = $4 AND outcome = $5
  AND watermark IS NOT DISTINCT FROM $6`,
		command.GetId(), machine, tc.owner, tc.label, string(tc.outcome), wantWatermark).Scan(&payload)
	if err != nil {
		t.Errorf("The %s settlement did not reach its named owner and route with the expected machine, outcome and watermark.", tc.label)
		return
	}
	var decoded linkv1.Command
	if err := proto.Unmarshal(payload, &decoded); err != nil || !proto.Equal(&decoded, command) {
		t.Errorf("The %s settlement callback did not receive the expected decoded command.", tc.label)
	}
}

func requireSprintFiveSettlementCount(t *testing.T, f *handshakeFixture, want int64) {
	t.Helper()
	if n := storetest.Scalar[int64](t, f.obs, "SELECT count(*) FROM sprint_five_settlement_audit"); n != want {
		t.Errorf("The owner callbacks left %d audit rows. Want %d.", n, want)
	}
}
