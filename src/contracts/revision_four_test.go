package contracts_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// The tests of this file hold link revision 11 and the website contract of sprints 6 and 7, as the
// design of 2026-11-27, section "Sprints 6 and 7 share one contract", describes them.

const widestNumber = "9223372036854775807"

func revisionFourLimits(t *testing.T) map[string]int {
	t.Helper()
	raw, err := os.ReadFile("testdata/link-v4-limits.json")
	if err != nil {
		t.Fatal(err)
	}
	var limits map[string]int
	if err := json.Unmarshal(raw, &limits); err != nil {
		t.Fatal(err)
	}
	return limits
}

func TestCurrentLinkSchema(t *testing.T) {
	t.Parallel()
	t.Run("record and revision", func(t *testing.T) {
		t.Parallel()
		raw, err := os.ReadFile(frozenRecord)
		if err != nil {
			t.Fatal(err)
		}
		var revisions []frozenRevision
		if err := json.Unmarshal(raw, &revisions); err != nil {
			t.Fatal(err)
		}
		// Stage 1 amended revision 4 in place and added requests.proto and usage.proto, because nothing has shipped.
		// Stage 2 amended it again on 2026-12-02 and added actions, labels, previews, serve, signins and tests.
		// The Architecture amendment of 2026-12-15 added architecture.proto.
		want := []string{"actions.proto", "agents.proto", "architecture.proto", "commands.proto", "events.proto", "folders.proto", "labels.proto", "link.proto",
			"previews.proto", "requests.proto", "serve.proto", "signins.proto", "tests.proto", "tools.proto", "usage.proto"}
		if len(revisions) != 11 || revisions[10].Revision != 11 || len(revisions[10].Files) != len(want) {
			t.Fatal("the final freeze record must be revision 11 and have fifteen files")
		}
		for _, name := range want {
			if _, ok := revisions[10].Files[name]; !ok {
				t.Errorf("revision 11 does not record %s", name)
			}
		}
		link := readLines(t, "link.proto")
		for _, row := range []struct{ peer, field string }{
			{"runner", "uint32 link_revision = 3;"},
			{"server", "uint32 link_revision = 5;"},
		} {
			if !strings.Contains(normalize(commentBefore(t, link, row.field)), row.peer+" speaks, which is 11.") {
				t.Errorf("the %s revision declaration must say 11", row.peer)
			}
		}
	})
	t.Run("descriptions", func(t *testing.T) {
		t.Parallel()
		matchDescription(t, "testdata/golden/link-current.txt")
	})
	t.Run("arms", func(t *testing.T) {
		t.Parallel()
		linkV3ArmField(t, newMessage(t, linkV3Package+"Command"), "action", linkV3Arm{"steer", "Steer", 24})
		linkV3ArmField(t, newMessage(t, linkV3Package+"Event"), "report", linkV3Arm{"message_delivered", "MessageDelivered", 24})
		linkV3ArmField(t, newMessage(t, linkV3Package+"ThreadOutput"), "part", linkV3Arm{"tool_output", "OutputToolOutput", 10})
		for _, name := range []string{"start_worker", "message_worker", "read_worker", "stop_worker", "list_workers"} {
			request := messageField(t, newMessage(t, linkV3Package+"CallToolRequest"), name)
			result := messageField(t, newMessage(t, linkV3Package+"CallToolResponse"), name)
			if g := request.ContainingOneof(); g == nil || g.Name() != "tool" {
				t.Errorf("CallToolRequest.%s must be in the oneof tool", name)
			}
			if g := result.ContainingOneof(); g == nil || g.Name() != "result" {
				t.Errorf("CallToolResponse.%s must be in the oneof result", name)
			}
		}
		if g := messageField(t, newMessage(t, linkV3Package+"CallToolResponse"), "refusal").ContainingOneof(); g == nil || g.Name() != "result" {
			t.Error("CallToolResponse.refusal must be in the oneof result")
		}
	})
	t.Run("calls beside the stream", func(t *testing.T) {
		t.Parallel()
		d, err := protoregistry.GlobalFiles.FindDescriptorByName("lgtm.link.v1.LinkService")
		if err != nil {
			t.Fatal(err)
		}
		methods := d.(protoreflect.ServiceDescriptor).Methods()
		// Stage 2 added ten calls: GetSignIn, PutSignIn, ReadAttachment, Serve, GetPushToken, GetStartFiles,
		// GetStartSecrets, HasTestSource, PutTestSource and GetTestSource. The calls
		// AdoptAttachmentMark and FindAttachedFolder of the attachment mark were removed with the
		// mark on 2026-12-06 (issue 2033).
		if methods.Len() != 17 {
			t.Errorf("LinkService must declare Join, Open, the two calls beside the stream the ten of stage 2 and three native session backup calls, found %d", methods.Len())
		}
		for _, name := range []protoreflect.Name{"AdoptAttachmentMark", "FindAttachedFolder"} {
			if methods.ByName(name) != nil {
				t.Errorf("LinkService must not declare %s: the attachment mark was removed", name)
			}
		}
		for _, name := range []protoreflect.Name{"GetStartInstructions", "CallTool"} {
			m := methods.ByName(name)
			if m == nil || m.IsStreamingClient() || m.IsStreamingServer() {
				t.Errorf("LinkService.%s must be a unary call", name)
			}
		}
	})
	t.Run("optional fields", func(t *testing.T) {
		t.Parallel()
		for _, row := range []struct {
			message string
			fields  []string
		}{
			{"StartAgent", []string{"resume_session_id", "worktree_branch", "shared_claim_agent_id"}},
			{"AgentStarted", []string{"worktree_path"}},
			{"StartWorkerRequest", []string{"model_id", "effort_id", "permission_level", "branch"}},
			{"ReadWorkerResult", []string{"active_turn", "failure", "branch"}},
		} {
			msg := newMessage(t, linkV3Package+row.message)
			for _, name := range row.fields {
				if !messageField(t, msg, name).HasOptionalKeyword() {
					t.Errorf("%s.%s must be explicitly optional", row.message, name)
				}
			}
		}
	})
	t.Run("unassigned tags", func(t *testing.T) {
		t.Parallel()
		for _, name := range []string{"Command", "Event"} {
			desc := newMessage(t, linkV3Package+name).Descriptor()
			for n := protowire.Number(25); n <= 39; n++ {
				if desc.Fields().ByNumber(n) != nil || desc.ReservedRanges().Has(n) {
					t.Errorf("%s tag %d must remain free for later use", name, n)
				}
			}
		}
	})
}

// measure returns the encoded size of a message.
func measure(t *testing.T, msg protoreflect.Message) int {
	t.Helper()
	data, err := proto.Marshal(msg.Interface())
	if err != nil {
		t.Fatalf("cannot encode %s", msg.Descriptor().FullName())
	}
	return len(data)
}

func TestRevisionFourLinkBudgets(t *testing.T) {
	t.Parallel()
	limits := revisionFourLimits(t)
	producer := linkV3Producer()
	item := fmt.Sprintf("%s turn: %s item_id: %q", producer, widestNumber, linkV3Item)
	agentStart := fmt.Sprintf("agent_id: %q start_id: %q", linkV3Agent, linkV3Start)
	text := func(key string) string { return strings.Repeat("t", limits[key]) }

	for _, row := range []struct {
		name    string
		env     linkV3Envelope
		arm     linkV3Arm
		payload string
	}{
		{"widest steer", linkV3Command, linkV3Arm{"steer", "Steer", 24},
			fmt.Sprintf("%s turn: %s item: %s text: %q", agentStart, widestNumber, widestNumber, text("steer_text_bytes"))},
		{"message delivered", linkV3Event, linkV3Arm{"message_delivered", "MessageDelivered", 24},
			fmt.Sprintf("%s item: %s outcome: 3", producer, widestNumber)},
		{"widest tool output piece", linkV3Event, linkV3Reports[2],
			fmt.Sprintf("%s kind: 4 tool_output: {position: %d text: %q}", item, limits["tool_output_bytes"], text("tool_output_piece_bytes"))},
		{"widest tool revision", linkV3Event, linkV3Reports[2],
			fmt.Sprintf("%s kind: 2 tool: {title: %q revision: %s status: 4 kind: 9 preview: %q output_bytes: %d output_cut: true}",
				item, strings.Repeat("t", 512), widestNumber, text("tool_preview_bytes"), limits["tool_output_bytes"])},
		{"widest start report", linkV3Event, linkV3Reports[0],
			fmt.Sprintf("%s session_id: %q checked_out_branch: %q model_id: %q effort_id: %q mode_id: %q worktree_path: %q",
				producer, strings.Repeat("s", 256), strings.Repeat("b", 1024), strings.Repeat("m", 128), strings.Repeat("m", 128),
				strings.Repeat("m", 128), strings.Repeat("w", limits["worktree_path_bytes"]))},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			payload := fixtureMessage(t, linkV3Package+row.arm.message, row.payload)
			linkV3RawRoundTrip(t, row.env, row.arm, payload)
			inner, outer := linkV3Wrap(t, row.env, row.arm, payload)
			if n := measure(t, inner); n > 49152 {
				t.Errorf("%s is %d bytes as a command or event, above 49,152", row.name, n)
			}
			if n := measure(t, outer); n > 65536 {
				t.Errorf("%s is %d bytes on the stream, above 65,536", row.name, n)
			}
		})
	}

	t.Run("start agent stays within its budget", func(t *testing.T) {
		t.Parallel()
		examples := linkV3Examples()["start_agent"]
		widest := fixtureMessage(t, linkV3Package+"StartAgent", examples[0].text)
		before := measure(t, widest)
		added := fixtureMessage(t, linkV3Package+"StartAgent", fmt.Sprintf(
			"resume_session_id: %q tool_set: AGENT_TOOL_SET_LEAD instructions_sha256: %q worktree_branch: %q shared_claim_agent_id: %q",
			strings.Repeat("s", limits["resume_session_id_bytes"]), strings.Repeat("h", limits["instructions_sha256_bytes"]),
			strings.Repeat("b", limits["worktree_branch_bytes"]), linkV3Agent))
		proto.Merge(widest.Interface(), added.Interface())
		after := measure(t, widest)
		// The resumed session is a field of sprint 6. The design's budget of 400 bytes counts the fields of sprint 7.
		sprintSeven := after - before - (limits["resume_session_id_bytes"] + 3)
		if sprintSeven >= limits["start_agent_added_bytes"] {
			t.Errorf("the fields of sprint 7 add %d bytes to StartAgent, want fewer than %d", sprintSeven, limits["start_agent_added_bytes"])
		}
		inner, _ := linkV3Wrap(t, linkV3Command, linkV3Actions[0], widest)
		if n := measure(t, inner); n > 49152 {
			t.Errorf("the widest StartAgent command is %d bytes, above 49,152", n)
		}
	})

	t.Run("calls beside the stream", func(t *testing.T) {
		t.Parallel()
		correlation := fmt.Sprintf("%s call_id: %q", producer, linkV3Item)
		optional := `model_id: "` + strings.Repeat("m", 128) + `" effort_id: "` + strings.Repeat("m", 128) + `"`
		var list strings.Builder
		for i := 0; i < limits["listed_workers"]; i++ {
			fmt.Fprintf(&list, " workers: {worker_id: %q name: %q role: 3 state: 5}", linkV3Agent, strings.Repeat("n", limits["worker_name_bytes"]))
		}
		for _, row := range []struct{ message, text string }{
			{"CallToolRequest", fmt.Sprintf("%s start_worker: {role: 3 task: %q harness: %q %s permission_level: 5 branch: %q}",
				correlation, text("tool_task_bytes"), strings.Repeat("h", 32), optional, strings.Repeat("b", limits["worktree_branch_bytes"]))},
			{"CallToolRequest", fmt.Sprintf("%s message_worker: {worker_id: %q text: %q}", correlation, linkV3Agent, text("tool_message_bytes"))},
			{"CallToolResponse", fmt.Sprintf("read_worker: {state: 5 active_turn: %s failure: %q branch: %q folder: %q last_answer: %q last_answer_cut: true}",
				widestNumber, text("worker_failure_sentence_bytes"), strings.Repeat("b", 1024), strings.Repeat("f", 8192), text("worker_last_answer_bytes"))},
			{"CallToolResponse", "list_workers: {" + list.String() + "}"},
			{"CallToolResponse", fmt.Sprintf("refusal: {kind: 12 sentence: %q}", text("tool_refusal_sentence_bytes"))},
			{"GetStartInstructionsResponse", fmt.Sprintf("text: %q", text("instructions_bytes"))},
		} {
			msg := fixtureMessage(t, linkV3Package+row.message, row.text)
			wireRoundTrip(t, msg)
			if n := measure(t, msg); n > 65536 {
				t.Errorf("the widest %s is %d bytes, above 65,536", row.message, n)
			}
		}
	})
}

func TestRevisionFourRulesAreWritten(t *testing.T) {
	t.Parallel()
	agents := normalize(readLines(t, "agents.proto"))
	requireWrittenRules(t, "agents.proto", agents, [][2]string{
		{"that Steer expires after 2 minutes", `steer puts a message[^.]*\. the command expires after 2 minutes`},
		{"that TurnEnded comes before MessageDelivered of a message that began the next turn", `numbers turnended of a turn before messagedelivered of a message that began the next turn`},
		{"that at most eight messages wait", `at most eight messages of one agent without messagedelivered`},
		{"that a cancellation never drops a message", `a cancellation never drops a message`},
		{"that every piece of the whole output comes before the final status", `sends every piece before the tool revision that carries a completed or failed status`},
		{"that a resume falls back to session/load", `session/resume when the adapter advertises it, and otherwise session/load`},
		{"that a start fails with instructions missing", `within the start's 120 seconds fails with agent_report_reason_instructions_missing`},
	})
	link := normalize(readLines(t, "link.proto"))
	requireWrittenRules(t, "link.proto", link, [][2]string{
		{"that a call beside the stream presents the token", `each is a unary call that presents the connection token of the machine's current stream in the header lgtm-link-token`},
		{"that an unapplied start gets unavailable", `unavailable[^.]*calltool names a start whose agentstarted the server has not applied yet`},
		{"that an unregistered call gets unimplemented", `unimplemented no part of the server answers the call`},
		{"that a repeated call identifier returns the first reply", `repeated call identifier with the same request returns the first reply and acts once`},
	})
}

func TestSprintSixSevenAgentService(t *testing.T) {
	t.Parallel()
	lines := webAgentSourceLines(t, agentSource)
	for _, name := range []string{"ResumeAgent"} {
		comment := normalize(commentBefore(t, lines, "rpc "+name+"("))
		requireWrittenRules(t, name, comment, [][2]string{
			{"that the call requires Lgtm-Request-Key", `requir[^.]*lgtm-request-key`},
		})
	}
	service := normalize(commentBefore(t, lines, "service AgentService {"))
	requireWrittenRules(t, "AgentService", service, [][2]string{
		{"that the two reads take no request key", `listthreaditems and gettooloutput only read, and take no request key`},
	})
	send := normalize(commentBefore(t, lines, "rpc SendMessage("))
	requireWrittenRules(t, "SendMessage", send, [][2]string{
		{"that a message to a working agent joins its active turn", `a message to a working agent joins its active turn`},
		{"that a ninth waiting message is refused", `eight messages that have not reached it returns failed_precondition`},
	})
	if strings.Contains(send, "already answering") {
		t.Error("SendMessage must no longer refuse a message while a turn runs")
	}

	const agentID = "0193a2b4-0000-7000-8000-000000000001"
	for _, example := range []struct{ name, message, fixture string }{
		{"a worker with its lead, task, branch and worktree", "WatchAgentsResponse", `
			saved {
				id: "0193a2b4-0000-7000-8000-000000000009" role: AGENT_ROLE_BUILDER name: "Builder 1"
				state: AGENT_STATE_STOPPED can_resume: true resume_opens_new_session: false
				started_by_agent_id: "` + agentID + `" task: "Build the parser." branch: "feature/parser"
				worktree_path: "/workspace/0193a2b4-0000-7000-8000-000000000009" thread_revision: 4
			}
			position { value: 120 }
		`},
		{"a failed lead whose resume opens a new session", "WatchAgentsResponse", `
			saved {
				id: "` + agentID + `" role: AGENT_ROLE_PROJECT_LEAD state: AGENT_STATE_FAILED
				failure { reason: AGENT_FAILURE_REASON_SESSION_MISSING } can_resume: true resume_opens_new_session: true
			}
			position { value: 121 }
		`},
		{"messages with their origin and delivery, a tool with its details, and the resumed note", "WatchThreadResponse", `
			all {
				items { number: 20 turn: 20 kind: THREAD_ITEM_KIND_NOTE thread_revision: 30 note { kind: THREAD_NOTE_KIND_AGENT_RESUMED } }
				items { number: 21 turn: 21 kind: THREAD_ITEM_KIND_USER thread_revision: 31 text: "LGTM Studio resumed this conversation."
					origin: MESSAGE_ORIGIN_LGTM_STUDIO delivery: MESSAGE_DELIVERY_BEGAN_TURN }
				items { number: 22 turn: 21 kind: THREAD_ITEM_KIND_TOOLS thread_revision: 32
					tool { title: "Run tests" status: TOOL_STATUS_COMPLETED kind: TOOL_KIND_EXECUTE preview: "go test ./..." output_bytes: 1048576 output_cut: true } }
				items { number: 23 turn: 21 kind: THREAD_ITEM_KIND_USER thread_revision: 33 text: "Also check the docs."
					origin: MESSAGE_ORIGIN_OWNER delivery: MESSAGE_DELIVERY_STEERED }
				items { number: 24 turn: 24 kind: THREAD_ITEM_KIND_USER thread_revision: 34 text: "Builder 1 finished its turn."
					origin: MESSAGE_ORIGIN_NOTICE delivery: MESSAGE_DELIVERY_SENT origin_agent_id: "0193a2b4-0000-7000-8000-000000000009" }
				thread_revision: 34 has_older_items: true
			}
			position { value: 122 }
		`},
		{"send message response names the item", "SendMessageResponse", `turn: 21 item: 23`},
		{"resume request with a message", "ResumeAgentRequest", `agent_id: "` + agentID + `" text: "Continue."`},
		{"resume request without a message", "ResumeAgentRequest", `agent_id: "` + agentID + `"`},
		{"resume response", "ResumeAgentResponse", `turn: 9007199254740993`},
		{"page request", "ListThreadItemsRequest", `agent_id: "` + agentID + `" before: 501`},
		{"page response", "ListThreadItemsResponse", `items { number: 300 turn: 300 kind: THREAD_ITEM_KIND_AGENT text: "Earlier." } has_older_items: true`},
		{"tool output request", "GetToolOutputRequest", `agent_id: "` + agentID + `" item: 22`},
		{"tool output response", "GetToolOutputResponse", `text: "ok\n" cut: true`},
	} {
		t.Run(example.name, func(t *testing.T) {
			t.Parallel()
			msg := fixtureMessage(t, "lgtm.v1."+example.message, example.fixture)
			wireRoundTrip(t, msg)
			webAgentJSONRoundTrip(t, msg)
		})
	}

	t.Run("an absent resume message stays absent", func(t *testing.T) {
		t.Parallel()
		msg := fixtureMessage(t, "lgtm.v1.ResumeAgentRequest", `agent_id: "`+agentID+`"`)
		if wireRoundTrip(t, msg).Has(messageField(t, msg, "text")) {
			t.Error("ResumeAgentRequest.text must keep its absence")
		}
	})
}
