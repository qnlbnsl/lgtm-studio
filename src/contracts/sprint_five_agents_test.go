package contracts_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

const (
	agentSource = "proto/lgtm/v1/agents.proto"
	agentGolden = "testdata/golden/web-agents.txt"
)

func TestSprintFiveAgentService(t *testing.T) {
	t.Parallel()
	d, err := protoregistry.GlobalFiles.FindDescriptorByName("lgtm.v1.AgentService")
	if err != nil {
		t.Fatal("lgtm.v1.AgentService is missing from the generated descriptors")
	}
	service, ok := d.(protoreflect.ServiceDescriptor)
	if !ok || service.ParentFile().Path() != "lgtm/v1/agents.proto" {
		t.Fatal("lgtm.v1.AgentService must be a service in lgtm/v1/agents.proto")
	}

	t.Run("procedures and records", func(t *testing.T) {
		t.Parallel()
		// Sprint 6 added ResumeAgent, ListThreadItems and GetToolOutput to the six of sprint 5, and stage 1 added SetAgentLevel.
		// Stage 2 added SetAgentChoices and CompactAgent, and the interactive parity design added
		// ChangeAgentRunMode. Models added GrantModelOverride, RevokeModelOverride and
		// CreateModelProjectIntent. The clean exit of the desktop added RequestHandoff.
		if service.Methods().Len() != 17 {
			t.Errorf("AgentService must declare seventeen procedures, found %d", service.Methods().Len())
		}
		imports := service.ParentFile().Imports()
		paths := make(map[string]bool)
		for i := 0; i < imports.Len(); i++ {
			paths[imports.Get(i).Path()] = true
		}
		if imports.Len() != 4 || !paths["lgtm/v1/common.proto"] || !paths["google/protobuf/timestamp.proto"] ||
			!paths["lgtm/v1/harness_settings.proto"] || !paths["lgtm/v1/model_defaults.proto"] {
			t.Error("agents.proto must import exactly common.proto, harness_settings.proto, model_defaults.proto and the standard timestamp")
		}
		got, golden := describe(t, agentGolden)
		want, routes, found := strings.Cut(golden, "\nconnect ")
		if !found {
			t.Fatal("the agent golden is missing its Connect paths")
		}
		want += "\n"
		if got != want {
			t.Errorf("the generated descriptors differ from %s\n--- got ---\n%s--- want ---\n%s", agentGolden, got, want)
		}
		checkAgentConnectPaths(t, strings.Split(strings.TrimSpace("connect "+routes), "\n"))
	})
	t.Run("records and actions on the wire", testAgentRecordsAndActions)
	t.Run("written rules", testAgentWrittenRules)
}

func checkAgentConnectPaths(t *testing.T, golden []string) {
	t.Helper()
	const path = "gen/go/lgtm/v1/lgtmv1connect/agents.connect.go"
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("cannot read the generated AgentService Connect declarations: %v", err)
	}
	procedures := make(map[string]string)
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.CONST {
			continue
		}
		for _, spec := range group.Specs {
			value := spec.(*ast.ValueSpec)
			if len(value.Names) != 1 || len(value.Values) != 1 {
				continue
			}
			name := value.Names[0].Name
			if literal, ok := value.Values[0].(*ast.BasicLit); ok && literal.Kind == token.STRING {
				procedures[name], _ = strconv.Unquote(literal.Value)
			}
		}
	}
	for _, row := range golden {
		fields := strings.Fields(row)
		if len(fields) != 3 || fields[0] != "connect" {
			t.Fatal("invalid Connect row in the agent golden")
		}
		if procedures[fields[1]] != fields[2] {
			t.Errorf("generated Connect constant %s must name %s", fields[1], fields[2])
		}
	}
}

func testAgentRecordsAndActions(t *testing.T) {
	t.Parallel()
	const agentID = "0193a2b4-0000-7000-8000-000000000001"
	for _, example := range []struct {
		name, message, fixture string
	}{
		{"starting with adapter defaults", "WatchAgentsResponse", `
			all { agents {
				id: "0193a2b4-0000-7000-8000-000000000001"
				project_id: "0193a2b4-0000-7000-8000-000000000002"
				runner_id: "0193a2b4-0000-7000-8000-000000000003"
				role: AGENT_ROLE_PROJECT_LEAD name: "Documentation lead" harness: "claude-code"
				permission_level: PERMISSION_LEVEL_AUTOMATIC_REVIEW
				state: AGENT_STATE_STARTING thread_revision: 1 holds_folder: true
			} }
			position { value: 100 }
		`},
		{"failure before start keeps the hold", "WatchAgentsResponse", `
			saved {
				id: "0193a2b4-0000-7000-8000-000000000001"
				role: AGENT_ROLE_PROJECT_LEAD state: AGENT_STATE_FAILED holds_folder: true
				failure { reason: AGENT_FAILURE_REASON_HISTORY_RESTORED before_start: true }
				thread_revision: 3
			}
			position { value: 105 }
		`},
		{"failure after start keeps choices and the hold", "WatchAgentsResponse", `
			saved {
				id: "0193a2b4-0000-7000-8000-000000000001"
				role: AGENT_ROLE_PROJECT_LEAD state: AGENT_STATE_FAILED holds_folder: true
				failure { reason: AGENT_FAILURE_REASON_PROCESS_NOT_REPORTED }
				harness: "claude-code" model_id: "sample-model" effort_id: "normal"
				started_at { seconds: 1700000000 } last_output_at { seconds: 1700000001 nanos: 42 }
				thread_revision: 6
			}
			position { value: 110 }
		`},
		{"working with pending owner stop", "WatchAgentsResponse", `
			saved {
				id: "0193a2b4-0000-7000-8000-000000000001"
				role: AGENT_ROLE_PROJECT_LEAD state: AGENT_STATE_WORKING active_turn: 4
				stopping: true holds_folder: true thread_revision: 5
			}
			position { value: 108 }
		`},
		{"same harness on two machines", "WatchHarnessChoicesResponse", `
			all {
				choices {
					id: "0193a2b4-0000-7000-8000-000000000004"
					runner_id: "0193a2b4-0000-7000-8000-000000000003" harness: "claude-code"
					description {
						adapter_version: "1.0.0" signed_in: true cut: true
						modes { id: "auto" label: "Automatic review" }
						default_model_efforts { id: "normal" label: "Normal" }
						models { id: "sample-model" label: "Sample" efforts { id: "high" label: "High" } }
					}
				}
				choices {
					id: "0193a2b4-0000-7000-8000-000000000005"
					runner_id: "0193a2b4-0000-7000-8000-000000000006" harness: "claude-code"
					description { adapter_version: "1.0.0" signed_in: false }
				}
			}
			position { value: 112 }
		`},
		{"choice refusal replaces a description", "WatchHarnessChoicesResponse", `
			saved {
				id: "0193a2b4-0000-7000-8000-000000000004"
				runner_id: "0193a2b4-0000-7000-8000-000000000003" harness: "claude-code"
				failure: HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT
			}
			position { value: 113 }
		`},
		{"choice removal uses the pair identifier", "WatchHarnessChoicesResponse", `
			removed_id: "0193a2b4-0000-7000-8000-000000000004" position { value: 114 }
		`},
		{"thread tool and history notes", "WatchThreadResponse", `
			all {
				items { number: 7 turn: 6 began_at { seconds: 1700000000 }
					kind: THREAD_ITEM_KIND_TOOLS thread_revision: 8
					tool { title: "Read a file" status: TOOL_STATUS_COMPLETED } }
				items { number: 8 turn: 6 began_at { seconds: 1700000001 }
					kind: THREAD_ITEM_KIND_NOTE thread_revision: 9 note { kind: THREAD_NOTE_KIND_HISTORY_RESTORED } }
				items { number: 9 turn: 6 began_at { seconds: 1700000002 }
					kind: THREAD_ITEM_KIND_NOTE thread_revision: 10 note { kind: THREAD_NOTE_KIND_CANCELLATION_UNCONFIRMED } }
				items { number: 10 turn: 6 began_at { seconds: 1700000003 }
					kind: THREAD_ITEM_KIND_NOTE thread_revision: 11 note { kind: THREAD_NOTE_KIND_AGENT_FAILED } }
				thread_revision: 11
			}
			position { value: 118 }
		`},
		{"agent watch request", "WatchAgentsRequest", ""},
		{"choices watch request", "WatchHarnessChoicesRequest", ""},
		{"thread watch request", "WatchThreadRequest", `agent_id: "` + agentID + `"`},
		{"send message request", "SendMessageRequest", `agent_id: "` + agentID + `" text: "Continue with café notes."`},
		{"send message response", "SendMessageResponse", `turn: 9007199254740993`},
		{"cancel reply request", "CancelReplyRequest", `agent_id: "` + agentID + `" turn: 9007199254740993`},
		{"cancel reply response", "CancelReplyResponse", ""},
		{"stop agent request", "StopAgentRequest", `agent_id: "` + agentID + `"`},
		{"stop agent response", "StopAgentResponse", ""},
		{"request handoff request", "RequestHandoffRequest", `agent_id: "` + agentID + `"`},
		{"request handoff response", "RequestHandoffResponse", `request_id: "` + agentID + `"`},
	} {
		t.Run(example.name, func(t *testing.T) {
			t.Parallel()
			msg := fixtureMessage(t, "lgtm.v1."+example.message, example.fixture)
			wireRoundTrip(t, msg)
			webAgentJSONRoundTrip(t, msg)
		})
	}
}

func webAgentJSONRoundTrip(t *testing.T, msg protoreflect.Message) protoreflect.Message {
	t.Helper()
	encoded, err := protojson.Marshal(msg.Interface())
	if err != nil {
		t.Fatalf("%s could not be encoded as Protocol Buffers JSON", msg.Descriptor().FullName())
	}
	decoded := msg.New()
	if err := protojson.Unmarshal(encoded, decoded.Interface()); err != nil {
		t.Fatalf("%s could not be decoded from Protocol Buffers JSON", msg.Descriptor().FullName())
	}
	if !proto.Equal(msg.Interface(), decoded.Interface()) {
		t.Errorf("%s changed on a Protocol Buffers JSON round-trip", msg.Descriptor().FullName())
	}
	return decoded
}

func testAgentWrittenRules(t *testing.T) {
	t.Parallel()
	lines := webAgentSourceLines(t, agentSource)
	service := normalize(commentBefore(t, lines, "service AgentService {"))
	requireWrittenRules(t, "AgentService", service, [][2]string{
		{"that all calls require a session", `\b(every|all) (call|rpc|method)s?[^.]*session|session[^.]*\b(every|all) (call|rpc|method)s?`},
	})
	requireWrittenRules(t, "AgentService watches", normalize(lines), [][2]string{
		{"that a session is required throughout each watch", `session[^.]*(throughout|duration|lifetime)[^.]*watch|watch[^.]*session[^.]*(throughout|duration|lifetime)`},
	})
	for _, name := range []string{"SendMessage", "CancelReply", "StopAgent"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const optionalKey = `(does not require|never requires|optional)[^.]*lgtm-request-key|lgtm-request-key[^.]*(is optional|is not required)`
			comment := normalize(commentBefore(t, lines, "rpc "+name+"("))
			requireWrittenRules(t, name, comment, [][2]string{
				{"that the call requires Lgtm-Request-Key", `requir[^.]*lgtm-request-key|lgtm-request-key[^.]*requir`},
			})
			if regexp.MustCompile(optionalKey).MatchString(strings.ToLower(comment)) {
				t.Error("the method comment makes the required request key optional")
			}
		})
	}
	requireWrittenRules(t, "Agent fields", normalize(lines), [][2]string{
		{"that the active turn is present only while that turn is active", `(active_turn|active turn)[^.]*(present|set|exists)[^.]*(only|while)[^.]*turn|(?:active_turn|active turn)[^.]*(absent|omitted|cleared)[^.]*(outside|ends|no turn|no active turn)`},
	})
}

func webAgentSourceLines(t *testing.T, file string) []string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("cannot read contract comments in %s: %v", file, err)
	}
	return strings.Split(string(raw), "\n")
}

func checkThreadSnapshotShape(t *testing.T, list protoreflect.MessageDescriptor) {
	t.Helper()
	if list.FullName() != "lgtm.v1.ThreadItemList" || list.Fields().Len() != 3 {
		t.Error("WatchThread.all must be a ThreadItemList with exactly three fields")
	}
	items := list.Fields().ByNumber(1)
	if items == nil || items.Name() != "items" || !items.IsList() || items.Message() == nil ||
		items.Message().FullName() != "lgtm.v1.ThreadItem" {
		t.Error("ThreadItemList.items must be repeated ThreadItem at tag 1")
	}
	for _, want := range []struct {
		number protoreflect.FieldNumber
		name   protoreflect.Name
		kind   protoreflect.Kind
	}{
		{2, "thread_revision", protoreflect.Uint64Kind},
		{3, "has_older_items", protoreflect.BoolKind},
	} {
		f := list.Fields().ByNumber(want.number)
		if f == nil || f.Name() != want.name || f.Kind() != want.kind || f.IsList() || f.HasPresence() {
			t.Errorf("ThreadItemList.%s must be a plain %s at tag %d", want.name, want.kind, want.number)
		}
	}
}

func TestThreadWindowCarriesItsRevision(t *testing.T) {
	t.Parallel()
	response := newMessage(t, "lgtm.v1.WatchThreadResponse")
	wrapper := response.Descriptor()
	all, saved := messageField(t, response, "all"), messageField(t, response, "saved")
	removed, position := messageField(t, response, "removed_id"), messageField(t, response, "position")
	change := wrapper.Oneofs().ByName("change")
	if wrapper.Fields().Len() != 4 || change == nil || change.Fields().Len() != 3 || all.Number() != 1 || saved.Number() != 2 ||
		removed.Number() != 3 || position.Number() != 4 || all.ContainingOneof() != change ||
		saved.ContainingOneof() != change || removed.ContainingOneof() != change || position.ContainingOneof() != nil ||
		all.Message() == nil || saved.Message() == nil || saved.Message().FullName() != "lgtm.v1.ThreadItem" ||
		removed.Kind() != protoreflect.StringKind || position.IsList() || position.Message() == nil ||
		position.Message().FullName() != "lgtm.v1.FeedPosition" {
		t.Fatal("WatchThreadResponse must have all, saved, removed_id and position in the shared watch shape")
	}
	checkThreadSnapshotShape(t, all.Message())
	revision := saved.Message().Fields().ByNumber(5)
	if revision == nil || revision.Name() != "thread_revision" || revision.Kind() != protoreflect.Uint64Kind ||
		revision.IsList() || revision.HasPresence() {
		t.Error("ThreadItem.thread_revision must be a plain uint64 at tag 5")
	}

	t.Run("replacement snapshots", func(t *testing.T) {
		t.Parallel()
		empty := fixtureMessage(t, "lgtm.v1.WatchThreadResponse", `
			all { thread_revision: 26 }
			position { value: 501 }
		`)
		cut := fixtureMessage(t, "lgtm.v1.WatchThreadResponse", `
			all {
				items { number: 11 turn: 11 began_at { seconds: 1700000000 }
					kind: THREAD_ITEM_KIND_USER thread_revision: 28 text: "Read the chapter." }
				items { number: 12 turn: 11 began_at { seconds: 1700000001 }
					kind: THREAD_ITEM_KIND_AGENT thread_revision: 29 text: "I read the" }
				thread_revision: 30 has_older_items: true
			}
			position { value: 520 }
		`)
		for _, snapshot := range []protoreflect.Message{empty, cut} {
			wireRoundTrip(t, snapshot)
			webAgentJSONRoundTrip(t, snapshot)
		}
	})

	t.Run("delivery revision survives a reread", func(t *testing.T) {
		t.Parallel()
		// Both deliveries of item 12 see the final saved text. The first delivery still
		// represents row 31, and the note between those deliveries has revision 32.
		for _, example := range []struct {
			fixture  string
			revision uint64
		}{
			{`saved { number: 12 turn: 11 began_at { seconds: 1700000001 }
				kind: THREAD_ITEM_KIND_AGENT thread_revision: 31 text: "I read the chapter." }
				position { value: 530 }`, 31},
			{`saved { number: 13 turn: 11 began_at { seconds: 1700000002 }
				kind: THREAD_ITEM_KIND_NOTE thread_revision: 32
				note { kind: THREAD_NOTE_KIND_PERMISSION_REFUSED subject: "Edit a file" } }
				position { value: 534 }`, 32},
			{`saved { number: 12 turn: 11 began_at { seconds: 1700000001 }
				kind: THREAD_ITEM_KIND_AGENT thread_revision: 33 text: "I read the chapter." }
				position { value: 542 }`, 33},
		} {
			msg := fixtureMessage(t, "lgtm.v1.WatchThreadResponse", example.fixture)
			for _, decoded := range []protoreflect.Message{wireRoundTrip(t, msg), webAgentJSONRoundTrip(t, msg)} {
				item := requiredMessage(t, decoded, "saved")
				if got := item.Get(messageField(t, item, "thread_revision")).Uint(); got != example.revision {
					t.Errorf("the saved item carried thread revision %d, want ordered delivery revision %d", got, example.revision)
				}
			}
		}

		agent := fixtureMessage(t, "lgtm.v1.WatchAgentsResponse", `
			saved { id: "0193a2b4-0000-7000-8000-000000000001"
				role: AGENT_ROLE_PROJECT_LEAD state: AGENT_STATE_IDLE thread_revision: 33 holds_folder: true }
			position { value: 542 }
		`)
		wireRoundTrip(t, agent)
		webAgentJSONRoundTrip(t, agent)
	})

	t.Run("written snapshot and state barrier rules", func(t *testing.T) {
		t.Parallel()
		common := normalize(webAgentSourceLines(t, "proto/lgtm/v1/common.proto"))
		requireWrittenRules(t, "the common Watch contract", common, [][2]string{
			{"that ThreadItemList carries both snapshot metadata fields",
				`threaditemlist[^.]*thread_revision[^.]*has_older_items|threaditemlist[^.]*has_older_items[^.]*thread_revision`},
		})
		agent := normalize(webAgentSourceLines(t, agentSource))
		requireWrittenRules(t, "the thread watch contract", agent, [][2]string{
			{"that the snapshot revision comes from the same read",
				`(same|single|one) (snapshot|read|transaction)[^.]*revision|revision[^.]*(same|single|one) (snapshot|read|transaction)`},
			{"that the same snapshot read includes the window and feed position",
				`(?:items|window)[^.]*(feed (position|high.water)|high.water)[^.]*(same|single|one) (snapshot|read|transaction)|(?:same|single|one) (snapshot|read|transaction)[^.]*(?:items|window)[^.]*(feed (position|high.water)|high.water)`},
			{"that an empty snapshot still carries its thread revision",
				`(revision[^.]*even[^.]*empty|empty[^.]*(carr|includ|retain|report)[^.]*revision)`},
			{"the 500-item and 2,097,152-byte snapshot limits",
				`500[^.]*(2097152|2,097,152|2 mebibytes|2 mib)|(2097152|2,097,152|2 mebibytes|2 mib)[^.]*500`},
			{"that a saved item uses the ordered feed change revision, including on a newer reread",
				`(feed (row|key|change)|ordered (feed|change|delivery))[^.]*revision[^.]*(newer|later)|revision[^.]*(feed (row|key|change)|ordered (feed|change|delivery))[^.]*(newer|later)|(newer|later)[^.]*(feed (row|key|change)|ordered (feed|change|delivery))[^.]*revision`},
			{"that coalescing cannot skip another item's intervening change",
				`coalesc[^.]*(contiguous|consecutive)[^.]*item|coalesc[^.]*(cannot|never|must not)[^.]*(skip|cross)[^.]*(intervening|another item|different item)`},
			{"that the website applies agent state only after observing at least the agent's thread revision",
				`website applies the state only after its watch has observed at least this thread revision\.`},
		})
	})
}
