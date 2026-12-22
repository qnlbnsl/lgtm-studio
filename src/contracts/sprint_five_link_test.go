package contracts_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const (
	linkV3Package = "lgtm.link.v1."
	linkV3Agent   = "0193a2b4-0000-7000-8000-000000000001"
	linkV3Start   = "0193a2b4-0000-7000-8000-000000000002"
	linkV3Run     = "0193a2b4-0000-7000-8000-000000000003"
	linkV3Item    = "0193a2b4-0000-7000-8000-000000000004"
)

type linkV3Arm struct {
	name, message string
	tag           protowire.Number
}

var linkV3Actions = []linkV3Arm{
	{"start_agent", "StartAgent", 16},
	{"prompt", "Prompt", 17},
	{"cancel_turn", "CancelTurn", 18},
	{"stop_agent", "StopAgent", 19},
	{"describe_harness", "DescribeHarness", 20},
	{"make_repository", "MakeRepository", 21},
}

var linkV3Reports = []linkV3Arm{
	{"agent_started", "AgentStarted", 16},
	{"agent_start_failed", "AgentStartFailed", 17},
	{"thread_output", "ThreadOutput", 18},
	{"turn_ended", "TurnEnded", 19},
	{"agent_ended", "AgentEnded", 20},
	{"harness_described", "HarnessDescribed", 21},
	{"repository_made", "RepositoryMade", 22},
	{"agent_starts", "AgentStarts", 23},
}

type linkV3Envelope struct {
	inner, oneof, outer, member string
	tag                         protowire.Number
	base                        string
}

var (
	linkV3Command = linkV3Envelope{"Command", "action", "OpenResponse", "command", 5,
		`id: "` + linkV3Start + `" attempt: 4294967295 expires_at: {seconds: -62135596800 nanos: 999999999}`}
	linkV3Event = linkV3Envelope{"Event", "report", "OpenRequest", "event", 4,
		`number: 9223372036854775807 happened_at: {seconds: -62135596800 nanos: 999999999}`}
)

func linkV3ArmField(t *testing.T, inner protoreflect.Message, oneof string, arm linkV3Arm) protoreflect.FieldDescriptor {
	t.Helper()
	field := messageField(t, inner, arm.name)
	group := field.ContainingOneof()
	if field.Number() != arm.tag || field.Message() == nil ||
		field.Message().FullName() != protoreflect.FullName(linkV3Package+arm.message) ||
		group == nil || group.IsSynthetic() || string(group.Name()) != oneof {
		t.Fatalf("%s.%s must be %s at tag %d in %s", inner.Descriptor().Name(), arm.name, arm.message, arm.tag, oneof)
	}
	return field
}

func linkV3Wrap(t *testing.T, env linkV3Envelope, arm linkV3Arm, payload protoreflect.Message) (inner, outer protoreflect.Message) {
	t.Helper()
	inner = fixtureMessage(t, linkV3Package+env.inner, env.base)
	inner.Set(linkV3ArmField(t, inner, env.oneof, arm), protoreflect.ValueOfMessage(payload))
	outer = newMessage(t, linkV3Package+env.outer)
	outer.Set(messageField(t, outer, env.member), protoreflect.ValueOfMessage(inner))
	return inner, outer
}

func linkV3Marshal(t *testing.T, msg protoreflect.Message) []byte {
	t.Helper()
	data, err := proto.Marshal(msg.Interface())
	if err != nil {
		t.Fatalf("cannot encode %s", msg.Descriptor().FullName())
	}
	return data
}

// linkV3RawRoundTrip constructs both wrapper tags independently of the descriptors.
func linkV3RawRoundTrip(t *testing.T, env linkV3Envelope, arm linkV3Arm, payload protoreflect.Message) protoreflect.Message {
	t.Helper()
	_, outer := linkV3Wrap(t, env, arm, payload)
	baseline := fixtureMessage(t, linkV3Package+env.inner, env.base)
	rawInner := wireBytes(linkV3Marshal(t, baseline), arm.tag, linkV3Marshal(t, payload))
	rawOuter := wireBytes(nil, env.tag, rawInner)
	decoded := outer.New()
	if err := proto.Unmarshal(rawOuter, decoded.Interface()); err != nil || !proto.Equal(outer.Interface(), decoded.Interface()) {
		t.Fatalf("%s did not decode through %s tag %d and %s tag %d", arm.name, env.outer, env.tag, env.inner, arm.tag)
	}
	gotInner := wireRoundTrip(t, outer).Get(messageField(t, outer, env.member)).Message()
	field := messageField(t, gotInner, arm.name)
	if gotInner.WhichOneof(field.ContainingOneof()) != field {
		t.Fatalf("%s did not select %s after the round trip", env.inner, arm.name)
	}
	return gotInner.Get(field).Message()
}

func TestSprintFiveLinkSchema(t *testing.T) {
	t.Parallel()
	t.Run("revision", func(t *testing.T) {
		t.Parallel()
		raw, err := os.ReadFile(frozenRecord)
		if err != nil {
			t.Fatal(err)
		}
		var revisions []frozenRevision
		if err := json.Unmarshal(raw, &revisions); err != nil {
			t.Fatal(err)
		}
		// Revision 4 follows revision 3 in the record. Its own test checks the revision both programs speak.
		want := []string{"agents.proto", "commands.proto", "events.proto", "folders.proto", "link.proto"}
		if len(revisions) < 3 || revisions[2].Revision != 3 || len(revisions[2].Files) != len(want) {
			t.Error("the third freeze record must be revision 3 and have five files")
		} else {
			for _, name := range want {
				if _, ok := revisions[2].Files[name]; !ok {
					t.Errorf("revision 3 does not record %s", name)
				}
			}
		}
	})
	t.Run("descriptions", func(t *testing.T) {
		t.Parallel()
		matchDescription(t, "testdata/golden/link-agents.txt")
	})

	examples := linkV3Examples()
	for _, row := range []struct {
		env  linkV3Envelope
		arms []linkV3Arm
	}{
		{linkV3Command, linkV3Actions},
		{linkV3Event, linkV3Reports},
	} {
		for _, arm := range row.arms {
			t.Run(arm.message, func(t *testing.T) {
				t.Parallel()
				// Look up the arm first so a revision 2 build fails on the missing field.
				linkV3ArmField(t, newMessage(t, linkV3Package+row.env.inner), row.env.oneof, arm)
				for _, example := range examples[arm.name] {
					payload := fixtureMessage(t, linkV3Package+arm.message, example.text)
					decoded := linkV3RawRoundTrip(t, row.env, arm, payload)
					if example.member != "" {
						field := messageField(t, decoded, example.member)
						if group := field.ContainingOneof(); group == nil || decoded.WhichOneof(group) != field {
							t.Fatalf("%s did not retain its %s alternative", arm.message, example.member)
						}
					}
				}
			})
		}
	}

	t.Run("optional strings", func(t *testing.T) {
		t.Parallel()
		for _, example := range []struct {
			env    linkV3Envelope
			arm    linkV3Arm
			body   string
			fields []string
		}{
			{linkV3Command, linkV3Actions[0], `agent_id: "` + linkV3Agent + `" harness: "claude" resolved_path: "/checkout" permission_level: 4 goal: "hello"`, []string{"first_commit", "model_id", "effort_id"}},
			{linkV3Event, linkV3Reports[0], linkV3Producer() + ` session_id: "session"`, []string{"checked_out_branch", "model_id", "effort_id", "mode_id"}},
			{linkV3Event, linkV3Reports[1], linkV3Producer() + " reason: 11", []string{"first_commit"}},
			{linkV3Event, linkV3Reports[4], linkV3Producer() + " reason: 10", []string{"first_commit"}},
			{linkV3Event, linkV3Arm{"facts", "Facts", 10}, `os: "Linux" cores: 1`, []string{"repository_root"}},
		} {
			t.Run(example.arm.message, func(t *testing.T) {
				t.Parallel()
				linkV3ArmField(t, newMessage(t, linkV3Package+example.env.inner), example.env.oneof, example.arm)
				payload := fixtureMessage(t, linkV3Package+example.arm.message, example.body)
				absent := linkV3RawRoundTrip(t, example.env, example.arm, payload)
				for _, name := range example.fields {
					field := messageField(t, payload, name)
					if field.Kind() != protoreflect.StringKind || !field.HasOptionalKeyword() || absent.Has(field) {
						t.Errorf("%s.%s must be an explicitly optional string and stay absent", example.arm.message, name)
					}
					value := name
					if name == "repository_root" {
						value = "/checkout"
					}
					payload.Set(field, protoreflect.ValueOfString(value))
				}
				present := linkV3RawRoundTrip(t, example.env, example.arm, payload)
				for _, name := range example.fields {
					if !present.Has(messageField(t, present, name)) {
						t.Errorf("%s.%s lost its explicit presence", example.arm.message, name)
					}
				}
			})
		}
	})
	t.Run("unassigned tags", func(t *testing.T) {
		t.Parallel()
		for _, row := range []struct {
			env  linkV3Envelope
			free []protowire.Number
		}{
			{linkV3Command, []protowire.Number{14, 15, 22, 23}},
			{linkV3Event, []protowire.Number{13, 14, 15}},
		} {
			desc := newMessage(t, linkV3Package+row.env.inner).Descriptor()
			// Revision 4 took tag 24 of both envelopes. Its own test checks that 25 to 39 stay free.
			for n := protowire.Number(25); n <= 39; n++ {
				row.free = append(row.free, n)
			}
			for _, n := range row.free {
				if desc.Fields().ByNumber(n) != nil || desc.ReservedRanges().Has(n) {
					t.Errorf("%s tag %d must remain free for later use", row.env.inner, n)
				}
			}
		}
	})
}

func linkV3Producer() string {
	return fmt.Sprintf("agent_id: %q start_id: %q run_id: %q", linkV3Agent, linkV3Start, linkV3Run)
}

type linkV3Example struct {
	member, text string
	size         [3]int
}

// The three sizes measure the payload, the command or event, and the outer Open message.
func linkV3Examples() map[string][]linkV3Example {
	agentStart := fmt.Sprintf("agent_id: %q start_id: %q", linkV3Agent, linkV3Start)
	producer := linkV3Producer()
	const widestTurn = " turn: 9223372036854775807"
	item := fmt.Sprintf("%s%s item_id: %q", producer, widestTurn, linkV3Item)
	choice := strings.Repeat("m", 128)
	commit := strings.Repeat("a", 128)
	joinedRoot := strings.Repeat("/"+strings.Repeat("r", 127), 62) + "/" + strings.Repeat("r", 126)
	name := strings.Repeat("n", 128)
	path := joinedRoot + "/" + name
	correlation := fmt.Sprintf("operation_id: %q command_id: %q", linkV3Item, linkV3Start)
	return map[string][]linkV3Example{
		"start_agent": {{"", fmt.Sprintf("agent_id: %q harness: %q resolved_path: %q first_commit: %q permission_level: 5 model_id: %q effort_id: %q goal: %q",
			linkV3Agent, strings.Repeat("h", 32), path, commit, choice, choice, strings.Repeat("g", 32768)), [3]int{41434, 41502, 41506}}},
		"prompt":           {{"", agentStart + widestTurn + fmt.Sprintf(" text: %q", strings.Repeat("p", 32768)), [3]int{32858, 32926, 32930}}},
		"cancel_turn":      {{"", agentStart + widestTurn, [3]int{86, 152, 155}}},
		"stop_agent":       {{"", agentStart, [3]int{76, 142, 145}}},
		"describe_harness": {{"", `harness: "claude"`, [3]int{8, 74, 76}}, {"", fmt.Sprintf("harness: %q", strings.Repeat("h", 32)), [3]int{34, 100, 102}}},
		// The valid 8,192-byte joined path leaves 8,191 bytes for its root and name.
		"make_repository": {{"", fmt.Sprintf("operation_id: %q name: %q expected_root: %q", linkV3Item, name, joinedRoot), [3]int{8235, 8302, 8305}}},
		"agent_started": {{"", fmt.Sprintf("%s session_id: %q checked_out_branch: %q model_id: %q effort_id: %q mode_id: %q",
			producer, strings.Repeat("s", 256), strings.Repeat("b", 1024), choice, choice, choice), [3]int{1793, 1826, 1829}}},
		"agent_start_failed": {{"", fmt.Sprintf("%s reason: 6 first_commit: %q", producer, commit), [3]int{247, 280, 283}}},
		"thread_output": {
			{"text", item + fmt.Sprintf(" kind: 1 text: {position: 16384 text: %q}", strings.Repeat("t", 16384)), [3]int{16560, 16594, 16598}},
			{"tool", item + fmt.Sprintf(" kind: 2 tool: {title: %q revision: 9223372036854775807 status: 4}", strings.Repeat("t", 512)), [3]int{694, 727, 730}},
			{"note", item + fmt.Sprintf(" kind: 3 note: {kind: 1 subject: %q}", strings.Repeat("n", 1024)), [3]int{1196, 1229, 1232}},
		},
		"turn_ended":  {{"", producer + widestTurn + " outcome: 6", [3]int{126, 158, 161}}},
		"agent_ended": {{"", fmt.Sprintf("%s reason: 10 first_commit: %q", producer, commit), [3]int{247, 280, 283}}},
		"harness_described": {
			{"description", fmt.Sprintf("command_id: %q harness: \"claude\" description: {%s}", linkV3Start, linkV3Description(0)), [3]int{32818, 32852, 32856}},
			{"failure", fmt.Sprintf("command_id: %q harness: \"claude\" failure: 3", linkV3Start), [3]int{48, 80, 82}},
		},
		"repository_made": {
			{"facts", fmt.Sprintf("%s facts: {resolved_path: %q name: %q main_branch: \"main\" checked_out_branch: \"main\" clean: true}", correlation, path, name), [3]int{8419, 8452, 8455}},
			{"refusal", correlation + " refusal: 4", [3]int{78, 110, 112}},
		},
		"agent_starts": {{"", linkV3Inventory(64), [3]int{7552, 7585, 7588}}},
	}
}

// This description has a signed-in base, the required mode and distinct, whole choices.
func linkV3Description(extra int) string {
	var text strings.Builder
	fmt.Fprintf(&text, "adapter_version: %q signed_in: true cut: true modes: {id: \"auto\" label: \"Auto\"}",
		strings.Repeat("v", 128))
	for i := 0; i < 123; i++ {
		fmt.Fprintf(&text, " default_model_efforts: {id: %q label: %q}",
			fmt.Sprintf("e%0127d", i), strings.Repeat("e", 128))
	}
	fmt.Fprintf(&text, " models: {id: \"default\" label: %q}", strings.Repeat("m", 11+extra))
	return text.String()
}

func linkV3Inventory(count int) string {
	var text strings.Builder
	for i := 1; i <= count; i++ {
		fmt.Fprintf(&text, " starts: {agent_id: \"0193a2b4-0001-7000-8000-%012x\" start_id: \"0193a2b4-0002-7000-8000-%012x\" run_id: %q process_alive: true}",
			i, i, linkV3Run)
	}
	return text.String()
}

func TestSprintFiveLinkBudgets(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/link-v3-limits.json")
	if err != nil {
		t.Fatal(err)
	}
	var limits map[string]int
	if err := json.Unmarshal(raw, &limits); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{
		"link_message_bytes": 65536, "command_event_bytes": 49152, "goal_message_bytes": 32768,
		"typed_path_bytes": 4096, "resolved_path_bytes": 8192, "remote_bytes": 2048,
		"thread_piece_bytes": 16384, "thread_item_bytes": 32768, "tool_title_bytes": 512, "note_bytes": 1024,
		"choice_label_bytes": 128, "choice_id_bytes": 128, "harness_description_bytes": 32768,
		"repository_name_bytes": 128, "harness_name_bytes": 32, "first_commit_bytes": 128,
		"session_id_bytes": 256, "branch_bytes": 1024, "adapter_version_bytes": 128,
		"unacked_events": 32, "held_agent_starts": agentcapacity.Max, "create_project_read_bytes": 262144, "send_message_read_bytes": 262144,
	}
	if !maps.Equal(limits, want) {
		t.Fatalf("link-v3-limits.json has limits %v, want %v", limits, want)
	}
	examples := linkV3Examples()
	for _, row := range []struct {
		env  linkV3Envelope
		arms []linkV3Arm
	}{
		{linkV3Command, linkV3Actions},
		{linkV3Event, linkV3Reports},
	} {
		for _, arm := range row.arms {
			t.Run(arm.message, func(t *testing.T) {
				t.Parallel()
				linkV3ArmField(t, newMessage(t, linkV3Package+row.env.inner), row.env.oneof, arm)
				for _, example := range examples[arm.name] {
					payload := fixtureMessage(t, linkV3Package+arm.message, example.text)
					inner, outer := linkV3Wrap(t, row.env, arm, payload)
					linkV3Measure(t, payload, inner, outer, example.size)
					if example.size[1] > limits["command_event_bytes"] || example.size[2] > limits["link_message_bytes"] {
						t.Errorf("%s %s exceeds its envelope budget", arm.message, example.member)
					}
				}
			})
		}
	}

	t.Run("facts root", func(t *testing.T) {
		t.Parallel()
		arm := linkV3Arm{"facts", "Facts", 10}
		for _, tc := range []struct {
			limit uint32
			size  [3]int
		}{
			{64, [3]int{8605, 8637, 8640}},
			// The widest representable agent_limit gives the declared wire upper bound.
			{4294967295, [3]int{8609, 8641, 8644}},
		} {
			payload := fixtureMessage(t, linkV3Package+arm.message, fmt.Sprintf(
				"os: %q cores: 4294967295 memory_bytes: 18446744073709551615 client_version: %q workspace: %q agent_limit: %d repository_root: %q",
				strings.Repeat("o", 64), strings.Repeat("v", 64), strings.Repeat("w", 256), tc.limit, "/"+strings.Repeat("r", 8191)))
			inner, outer := linkV3Wrap(t, linkV3Event, arm, payload)
			linkV3Measure(t, payload, inner, outer, tc.size)
		}
	})
	t.Run("nested description", func(t *testing.T) {
		t.Parallel()
		arm := linkV3Reports[5]
		linkV3ArmField(t, newMessage(t, linkV3Package+"Event"), "report", arm)
		nestedCap := limits["harness_description_bytes"]
		for _, extra := range []int{0, 1} {
			payload := fixtureMessage(t, linkV3Package+arm.message, fmt.Sprintf(
				"command_id: %q harness: \"claude\" description: {%s}", linkV3Start, linkV3Description(extra)))
			inner, outer := linkV3Wrap(t, linkV3Event, arm, payload)
			linkV3Measure(t, payload, inner, outer, [3]int{32818 + extra, 32852 + extra, 32856 + extra})
			report := wireRoundTrip(t, outer).Get(messageField(t, outer, "event")).Message()
			report = report.Get(messageField(t, report, arm.name)).Message()
			description := report.Get(messageField(t, report, "description")).Message()
			if !description.Get(messageField(t, description, "cut")).Bool() {
				t.Error("the encoded description must include cut")
			}
			nested, reportSize := proto.Size(description.Interface()), proto.Size(report.Interface())
			if nested != nestedCap+extra || reportSize <= nestedCap {
				t.Errorf("nested description and enclosing report have %d and %d bytes for a nested cap of %d", nested, reportSize, nestedCap)
			}
			if proto.Size(inner.Interface()) > limits["command_event_bytes"] || proto.Size(outer.Interface()) > limits["link_message_bytes"] {
				t.Error("only the description may exceed its cap")
			}
		}
	})
	t.Run("independent envelope caps", func(t *testing.T) {
		t.Parallel()
		arm := linkV3Reports[2]
		linkV3ArmField(t, newMessage(t, linkV3Package+"Event"), "report", arm)
		payload := fixtureMessage(t, linkV3Package+arm.message, examples[arm.name][0].text)
		inner, outer := linkV3Wrap(t, linkV3Event, arm, payload)
		for _, extra := range []int{0, 1} {
			target := limits["command_event_bytes"] + extra
			padWireMessage(t, inner, target)
			decoded := wireRoundTrip(t, outer)
			event := decoded.Get(messageField(t, decoded, "event")).Message()
			if got := proto.Size(event.Interface()); got != target || (got > limits["command_event_bytes"]) != (extra == 1) {
				t.Errorf("decoded Event is %d bytes and must be %d", got, target)
			}
			if got := proto.Size(decoded.Interface()); got != target+4 || got > limits["link_message_bytes"] {
				t.Errorf("outer Open message has %d bytes with a %d-byte Event", got, target)
			}
		}
		padWireMessage(t, inner, limits["command_event_bytes"])
		for _, extra := range []int{0, 1} {
			padWireMessage(t, outer, limits["link_message_bytes"]+extra)
		}
	})
	t.Run("field boundaries", func(t *testing.T) {
		t.Parallel()
		linkV3FieldBoundaries(t, limits)
	})
	t.Run("joined repository path", func(t *testing.T) {
		t.Parallel()
		arm := linkV3Actions[5]
		linkV3ArmField(t, newMessage(t, linkV3Package+"Command"), "action", arm)
		payload := fixtureMessage(t, linkV3Package+arm.message, examples[arm.name][0].text)
		root := messageField(t, payload, "expected_root")
		name := messageField(t, payload, "name")
		at := payload.Get(root).String()
		for _, extra := range []int{0, 1} {
			// Keep the individual fields within their caps and cross only the joined cap.
			payload.Set(root, protoreflect.ValueOfString(at+strings.Repeat("r", extra)))
			got := linkV3RawRoundTrip(t, linkV3Command, arm, payload)
			rootBytes, nameBytes := len(got.Get(root).String()), len(got.Get(name).String())
			cap := limits["resolved_path_bytes"]
			if rootBytes > cap || nameBytes != limits["repository_name_bytes"] || rootBytes+1+nameBytes != cap+extra {
				t.Errorf("joined fixture has root %d and name %d bytes, want joined length %d", rootBytes, nameBytes, cap+extra)
			}
		}
	})
	t.Run("multibyte output", func(t *testing.T) {
		t.Parallel()
		linkV3TextBoundaries(t, limits)
	})
	t.Run("inventory correlations", func(t *testing.T) {
		t.Parallel()
		linkV3InventoryBoundaries(t, limits["held_agent_starts"])
	})
	t.Run("size rules", func(t *testing.T) {
		t.Parallel()
		linkV3SizeRules(t)
	})
}

func linkV3Measure(t *testing.T, body, inner, outer protoreflect.Message, want [3]int) {
	t.Helper()
	got := [3]int{len(linkV3Marshal(t, body)), len(linkV3Marshal(t, inner)), len(linkV3Marshal(t, outer))}
	if got != want {
		t.Errorf("%s payload, envelope and Open sizes are %v, want %v", body.Descriptor().Name(), got, want)
	}
}

func linkV3FieldBoundaries(t *testing.T, limits map[string]int) {
	for _, row := range []struct {
		message, field, limit, prefix string
	}{
		{"StartAgent", "goal", "goal_message_bytes", ""},
		{"Prompt", "text", "goal_message_bytes", ""},
		{"StartAgent", "resolved_path", "resolved_path_bytes", "/"},
		{"Facts", "repository_root", "resolved_path_bytes", "/"},
		{"FolderFacts", "resolved_path", "resolved_path_bytes", "/"},
		{"StartAgent", "harness", "harness_name_bytes", ""},
		{"DescribeHarness", "harness", "harness_name_bytes", ""},
		{"AgentStarted", "session_id", "session_id_bytes", ""},
		{"AgentStarted", "checked_out_branch", "branch_bytes", ""},
		{"StartAgent", "first_commit", "first_commit_bytes", ""},
		{"AgentStartFailed", "first_commit", "first_commit_bytes", ""},
		{"AgentEnded", "first_commit", "first_commit_bytes", ""},
		{"StartAgent", "model_id", "choice_id_bytes", ""},
		{"StartAgent", "effort_id", "choice_id_bytes", ""},
		{"AgentStarted", "model_id", "choice_id_bytes", ""},
		{"AgentStarted", "effort_id", "choice_id_bytes", ""},
		{"AgentStarted", "mode_id", "choice_id_bytes", ""},
		{"HarnessOption", "id", "choice_id_bytes", ""},
		{"HarnessOption", "label", "choice_label_bytes", ""},
		{"HarnessModel", "id", "choice_id_bytes", ""},
		{"HarnessModel", "label", "choice_label_bytes", ""},
		{"HarnessDescription", "adapter_version", "adapter_version_bytes", ""},
		{"MakeRepository", "name", "repository_name_bytes", ""},
		{"OutputText", "text", "thread_piece_bytes", ""},
		{"OutputTool", "title", "tool_title_bytes", ""},
		{"OutputNote", "subject", "note_bytes", ""},
	} {
		t.Run(row.message+"."+row.field, func(t *testing.T) {
			t.Parallel()
			msg := newMessage(t, linkV3Package+row.message)
			field := messageField(t, msg, row.field)
			limit := limits[row.limit]
			at := row.prefix + strings.Repeat("a", limit-len(row.prefix))
			for _, value := range []string{at, at + "b"} {
				msg.Set(field, protoreflect.ValueOfString(value))
				got := wireRoundTrip(t, msg).Get(field).String()
				if got != value || (len(got) > limit) != (value != at) {
					t.Errorf("decoded field uses %d bytes for a %d-byte cap", len(got), limit)
				}
				want := protowire.SizeTag(field.Number()) + protowire.SizeBytes(len(value))
				if got := len(linkV3Marshal(t, msg)); got != want {
					t.Errorf("encoded field uses %d bytes, want %d", got, want)
				}
			}
		})
	}
}

func linkV3TextBoundaries(t *testing.T, limits map[string]int) {
	pieceCap, itemCap := limits["thread_piece_bytes"], limits["thread_item_bytes"]
	for _, row := range []struct {
		name   string
		input  string
		pieces []string
		offset []uint64
		items  []string
	}{
		{"piece", strings.Repeat("a", pieceCap-1) + "🙂b",
			[]string{strings.Repeat("a", pieceCap-1), "🙂b"}, []uint64{0, 16383}, []string{linkV3Item, linkV3Item}},
		{"item", strings.Repeat("a", itemCap-1) + "🙂b",
			[]string{strings.Repeat("a", pieceCap), strings.Repeat("a", pieceCap-1), "🙂b"},
			[]uint64{0, 16384, 0}, []string{linkV3Item, linkV3Item, linkV3Start}},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			var joined strings.Builder
			for i, text := range row.pieces {
				arm := linkV3Reports[2]
				linkV3ArmField(t, newMessage(t, linkV3Package+"Event"), "report", arm)
				payload := fixtureMessage(t, linkV3Package+arm.message, fmt.Sprintf(
					"%s turn: 1 item_id: %q kind: 1 text: {position: %d text: %q}", linkV3Producer(), row.items[i], row.offset[i], text))
				got := linkV3RawRoundTrip(t, linkV3Event, arm, payload)
				if got.Get(messageField(t, got, "item_id")).String() != row.items[i] {
					t.Error("decoded piece changed its item")
				}
				part := got.Get(messageField(t, got, "text")).Message()
				decoded := part.Get(messageField(t, part, "text")).String()
				if pos := part.Get(messageField(t, part, "position")).Uint(); pos != row.offset[i] ||
					pos+uint64(len(decoded)) > uint64(itemCap) || len(decoded) > pieceCap || !utf8.ValidString(decoded) {
					t.Errorf("piece %d has invalid position %d or length %d", i, pos, len(decoded))
				}
				joined.WriteString(decoded)
			}
			if joined.String() != row.input {
				t.Error("valid pieces lost or changed output bytes")
			}
			if utf8.ValidString(row.input[:pieceCap]) != (row.name == "item") ||
				(row.name == "item" && utf8.ValidString(row.input[:itemCap])) {
				t.Error("the fixture must split the four-byte character at the tested cap")
			}
		})
	}
}

func linkV3InventoryBoundaries(t *testing.T, max int) {
	arm := linkV3Reports[7]
	linkV3ArmField(t, newMessage(t, linkV3Package+"Event"), "report", arm)
	full := linkV3Inventory(max)
	for _, row := range []struct {
		name, data string
		valid      bool
	}{
		{"empty", "", true},
		{"complete", full, true},
		{"one extra", linkV3Inventory(max + 1), false},
		{"duplicate agent", strings.Replace(full, "0193a2b4-0001-7000-8000-000000000002", "0193a2b4-0001-7000-8000-000000000001", 1), false},
		{"duplicate start", strings.Replace(full, "0193a2b4-0002-7000-8000-000000000002", "0193a2b4-0002-7000-8000-000000000001", 1), false},
		{"invalid agent", strings.Replace(full, "0193a2b4-0001-7000-8000-000000000001", "", 1), false},
		{"invalid start", strings.Replace(full, "0193a2b4-0002-7000-8000-000000000001", "0193a2b4-0002-4000-8000-000000000001", 1), false},
		{"invalid producer", strings.Replace(full, linkV3Run, "not a UUID", 1), false},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			payload := fixtureMessage(t, linkV3Package+arm.message, row.data)
			got := linkV3RawRoundTrip(t, linkV3Event, arm, payload)
			if valid := linkV3InventoryFixtureIsValid(t, got, max); valid != row.valid {
				t.Errorf("decoded inventory fixture validity is %t, want %t", valid, row.valid)
			}
		})
	}
}

// This checks fixture validity after decoding. The link applies these rules at runtime.
func linkV3InventoryFixtureIsValid(t *testing.T, got protoreflect.Message, max int) bool {
	t.Helper()
	entries := got.Get(messageField(t, got, "starts")).List()
	if entries.Len() > max {
		return false
	}
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	agents, starts := map[string]bool{}, map[string]bool{}
	for i := 0; i < entries.Len(); i++ {
		entry := entries.Get(i).Message()
		agent := entry.Get(messageField(t, entry, "agent_id")).String()
		start := entry.Get(messageField(t, entry, "start_id")).String()
		run := entry.Get(messageField(t, entry, "run_id")).String()
		if !uuid.MatchString(agent) || !uuid.MatchString(start) || !uuid.MatchString(run) || agents[agent] || starts[start] {
			return false
		}
		agents[agent], starts[start] = true, true
	}
	return true
}

func TestSprintFiveLinkRules(t *testing.T) {
	t.Parallel()
	t.Run("lost Welcome", func(t *testing.T) {
		t.Parallel()
		open := normalize(commentBefore(t, readLines(t, "link.proto"), "rpc Open("))
		const carryover = "After a reset, when its Welcome is lost, the server carries the pending first-frame wait to the succeeding stream until it has received a qualifying client frame after that stream's Welcome. SetState retains its standing exception."
		if !strings.Contains(open, carryover) {
			t.Error("LinkService.Open must carry the pending first-frame wait through a lost Welcome")
		}
		if regexp.MustCompile(`(?i)first-frame wait[^.]*lives only in the stream`).MatchString(open) {
			t.Error("LinkService.Open still limits the first-frame wait to the original stream")
		}
	})

	for _, row := range []struct {
		source, name, expiry, done, reset, staged string
	}{
		{"agents.proto", "StartAgent", "5|five",
			`goal[^.]*(written|write)[^.]*agentstarted[^.]*buffer|writ[^.]*goal[^.]*buffer[^.]*agentstarted`,
			`still (unresolved|starting)[^.]*cutoff[^.]*history_restored|cutoff[^.]*still (unresolved|starting)[^.]*history_restored`,
			`done start[^.]*without[^.]*evidence[^.]*cutoff|done start[^.]*lack[^.]*report[^.]*cutoff|done start[^.]*no applied start evidence[^.]*cutoff`},
		{"agents.proto", "Prompt", "2|two",
			`text[^.]*written[^.]*partial write[^.]*agentended|partial write[^.]*teardown[^.]*agentended`,
			`exact turn[^.]*active[^.]*cutoff[^.]*thread_note_kind_history_restored|thread_note_kind_history_restored[^.]*exact turn[^.]*active[^.]*cutoff`,
			`done[^.]*leaves?[^.]*turn[^.]*(matching|terminal) report|done[^.]*terminal report[^.]*turn`},
		{"agents.proto", "CancelTurn", "2|two",
			`(exact|named) turn[^.]*(cancel|cancellation)[^.]*withheld[^.]*ended|cancel[^.]*(exact|named) turn[^.]*withh[^.]*ended`,
			`exact turn[^.]*active[^.]*cutoff[^.]*thread_note_kind_cancellation_unconfirmed|thread_note_kind_cancellation_unconfirmed[^.]*exact turn[^.]*active[^.]*cutoff`,
			`done[^.]*leaves?[^.]*turn[^.]*(matching|terminal) report|done[^.]*terminal report[^.]*turn`},
		{"agents.proto", "StopAgent", "2|two",
			`durab[^.]*refus[^.]*group[^.]*gone[^.]*agentended[^.]*buffer|durab[^.]*refus[^.]*group[^.]*gone[^.]*buffer[^.]*agentended`,
			`(history_restored|reset)[^.]*stop intent|stop intent[^.]*(history_restored|reset)`,
			`done[^.]*stop[^.]*intent[^.]*(until|requires)[^.]*(confirmation|cleanup report)|done[^.]*requires[^.]*cleanup report`},
		{"agents.proto", "DescribeHarness", "5|five",
			`harnessdescribed[^.]*buffer|buffer[^.]*harnessdescribed`,
			`keep[^.]*latest[^.]*description[^.]*(valid inventory|later matching description)`,
			`(newest|latest) (command|describeharness)[^.]*machine[^.]*harness`},
		{"folders.proto", "MakeRepository", "20|twenty",
			`success[^.]*fixed refusal[^.]*buffer|buffer[^.]*success[^.]*fixed refusal`,
			`(lack|without)[^.]*report[^.]*cutoff[^.]*unknown|unknown[^.]*(lack|without)[^.]*report[^.]*cutoff`,
			`original key[^.]*subsequent matching report|late report[^.]*open or unknown[^.]*retained`},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			lines := readLines(t, row.source)
			unit := "minutes"
			if row.name == "MakeRepository" {
				unit = "seconds"
			}
			requireWrittenRules(t, row.name, normalize(commentBefore(t, lines, "message "+row.name+" {")), [][2]string{
				{"the expiry", `expir[^.]*\b(` + row.expiry + `) ` + unit},
				{"the evidence for done", row.done},
			})
			// Shared settlement rules can live beside Command or the affected action.
			settlement := normalize(readLines(t, "commands.proto")) + " " + normalize(lines)
			requireWrittenRules(t, row.name, settlement, [][2]string{
				{"the reset outcome", row.reset},
				{"the staged-result rule", row.staged},
			})
		})
	}

	t.Run("settlement and folder release", func(t *testing.T) {
		t.Parallel()
		commands := normalize(readLines(t, "commands.proto"))
		agents := normalize(readLines(t, "agents.proto"))
		requireWrittenRules(t, "start settlement", commands+" "+agents, [][2]string{
			{"an ordinary covered done start fails with OTHER while its report is missing and keeps its hold",
				`ordinary covered done start[^.]*lack[^.]*report[^.]*fails with other[^.]*keeps[^.]*hold pending cleanup`},
			{"HISTORY_RESTORED is reserved for an unresolved repair cutoff",
				`history_restored[^.]*only[^.]*unresolved repair cutoff`},
			{"defer applies only to newly settled start, prompt, cancel and repository commands after a mark advance or reset",
				`(mark[^.]*advance|rais[^.]*mark|chang[^.]*mark)[^.]*reset[^.]*newly settled[^.]*start[^.]*prompt[^.]*cancel[^.]*repositor|newly settled[^.]*start[^.]*prompt[^.]*cancel[^.]*repositor[^.]*(mark|reset)`},
			{"deferred effects survive a lost Welcome",
				`(pending|deferred) effects?[^.]*(surviv|persist)[^.]*(lost welcome|stream replacement)|lost welcome[^.]*(pending|deferred) effects?[^.]*(surviv|persist)`},
			{"retained reports precede deferred settlement and RunChanged owns the prior live run's failure",
				`retained reports[^.]*first[^.]*runchanged|retained reports[^.]*first[^.]*\.\s*[^.]*runchanged[^.]*failure`},
			{"the next accepted fresh AgentStarts report is the cutoff",
				`(fresh agentstarts|fresh report)[^.]*cutoff|cutoff[^.]*(fresh agentstarts|fresh report)`},
			{"deferred effects apply once after liveness reconciliation",
				`liveness[^.]*deferred effect[^.]*once`},
			{"an unresolved repair start fails before start, closes its turn, requests cleanup and retains the project and reservation",
				`fail[^.]*before start[^.]*history_restored[^.]*thread_note_kind_agent_failed[^.]*cleanup[^.]*\.\s*[^.]*keep[^.]*project[^.]*reservation`},
			{"a machine-wide watermark does not prove a particular report or a turn end",
				`(machine-wide )?watermark[^.]*(neither|does not prove)[^.]*report[^.]*turn end`},
			{"only matching release evidence or removal releases a reservation",
				`only[^.]*matching[^.]*release[^.]*report[^.]*machine removal[^.]*releases?[^.]*reservation|releases?[^.]*reservation only[^.]*matching[^.]*report[^.]*removal`},
			{"a lost command alone cannot free its checkout",
				`(lost command|command outcome)[^.]*(never|cannot|does not)[^.]*(release|free)[^.]*(hold|reservation|checkout|folder)|neither[^.]*command outcome[^.]*frees?[^.]*hold`},
			{"the stop intent is separate from the unsettled command and retried after ready admission or sweep",
				`stop[^.]*intent[^.]*separate[^.]*unsettled command[^.]*\.\s*[^.]*admission[^.]*sweep[^.]*fresh stop|stop intent[^.]*separate[^.]*unsettled[^.]*admission[^.]*sweep`},
			{"the exact active turn receives a history or cancellation note without being closed",
				`exact turn[^.]*active[^.]*thread_note_kind_history_restored[^.]*\.\s*[^.]*keep[^.]*turn active|keep[^.]*turn active[^.]*terminal[^.]*fresh cancellation`},
			{"reset effects are recorded in the existing agent, thread and folder-operation records",
				`(existing|watched)[^.]*agent[^.]*thread[^.]*folder.operation records`},
		})
	})
	t.Run("checkout and reports", func(t *testing.T) {
		t.Parallel()
		agents := readLines(t, "agents.proto")
		agentText := normalize(agents)
		requireWrittenRules(t, "StartAgent", normalize(commentBefore(t, agents, "message StartAgent {")), [][2]string{
			{"the client checks the saved checkout under the rule of identity and launches in the same opened directory",
				`exact saved checkout[^.]*folder_target[^.]*rule of identity[^.]*launch[^.]*same opened directory`},
			{"the rule compares the target's whole set, and an empty or unknown set is accepted",
				`whole set of folder_target\.root_commits[^.]*empty or unknown set[^.]*accepted`},
			{"root redirection, disjoint roots and physical aliases refuse the start",
				`folder_changed[^.]*redirect[^.]*share none[^.]*physical`},
			{"the physical claim lasts through group exit and buffered release",
				`claim[^.]*group exit[^.]*release[^.]*buffer`},
		})
		requireWrittenRules(t, "AgentStartFailed", normalize(commentBefore(t, agents, "message AgentStartFailed {")), [][2]string{
			{"before launch durable refusal and exclusion of concurrent spawn precede the report",
				`before launch[^.]*durab[^.]*refus[^.]*exclud[^.]*spawn`},
			{"startup failure cancels or joins the spawn and waits for the guard and full group to be gone",
				`startup[^.]*cancel[^.]*join[^.]*spawn[^.]*guard[^.]*group[^.]*gone`},
		})
		requireWrittenRules(t, "AgentEnded", normalize(commentBefore(t, agents, "message AgentEnded {")), [][2]string{
			{"natural exit, stop and cleanup require a gone guard and group and durable refusal",
				`(natural (end|exit)|stop|cleanup)[^.]*guard[^.]*group[^.]*gone[^.]*durab[^.]*refus|durab[^.]*refus[^.]*guard[^.]*group[^.]*gone`},
			{"a later run can confirm an old or unknown start for cleanup only and cannot bind a producer or revive the lead",
				`(new|later) run[^.]*(earlier|old)[^.]*(unknown|cleanup)[^.]*\.\s*[^.]*cleanup only[^.]*\.\s*[^.]*no producer binding[^.]*revive|cleanup only[^.]*no producer[^.]*revive`},
			{"a later run checks saved guards, excludes in-flight launch and durably refuses the start",
				`(new|later) run[^.]*saved guards[^.]*exclud[^.]*in.flight launch[^.]*durab[^.]*refus`},
		})
		requireWrittenRules(t, "agent reports", agentText, [][2]string{
			{"correlation derives the machine from the authenticated stream and preserves the producing run on replay",
				`machine[^.]*authenticated stream[^.]*\.\s*[^.]*producing run[^.]*replay|producing run[^.]*replay[^.]*\.\s*[^.]*machine[^.]*authenticated stream`},
			{"output matches agent, start, producer run and known turn",
				`match[^.]*agent[^.]*start[^.]*producing run[^.]*output[^.]*known turn|output[^.]*match[^.]*agent[^.]*start[^.]*producing run[^.]*known turn`},
			{"an end report for a turn must match a known turn, with the same producing identity",
				`turnended[^.]*match[^.]*agent[^.]*start[^.]*producing run[^.]*known turn|match[^.]*agent[^.]*start[^.]*producing run[^.]*known turn[^.]*turnended`},
			{"a matching late start binds historical output even after finality and cannot replace the first binding",
				`late agentstarted[^.]*bind[^.]*historical output[^.]*final[^.]*\.\s*[^.]*first binding`},
			{"late evidence preserves final state, failure phase, active turn, branch, stop intent and reservation",
				`(leaves?|preserv|unchanged)[^.]*final state[^.]*failure phase[^.]*active turn[^.]*branch[^.]*stop intent[^.]*reservation`},
			{"cleanup records first commit only when the same held checkout began unborn",
				`first_commit[^.]*only[^.]*unborn[^.]*same held (directory|checkout)|unborn[^.]*same held (directory|checkout)[^.]*first_commit`},
			{"release accepts an absent or matching first commit without overwriting an existing identity",
				`(absent first commit|first commit[^.]*absent)[^.]*same[^.]*\.\s*[^.]*conflicting[^.]*never replaces`},
			{"a fresh cancellation can repeat matching terminal TurnEnded",
				`fresh cancellation[^.]*(buffers?|repeats?)[^.]*(matching|exact)[^.]*turnended`},
			{"an unknown current turn tears down with fixed OTHER and an older target cannot affect its successor",
				`(neither cancel|cannot cancel)[^.]*prov[^.]*end[^.]*newer turn[^.]*(teardown|agentended)[^.]*other[^.]*\.\s*[^.]*older[^.]*never alters[^.]*successor`},
		})
	})
	t.Run("fresh inventory", func(t *testing.T) {
		t.Parallel()
		agents := readLines(t, "agents.proto")
		inventory := normalize(commentBefore(t, agents, "message AgentStarts {"))
		requireWrittenRules(t, "AgentStarts", inventory, [][2]string{
			{"a usable Welcome or approval sends fresh inventory after the retained suffix",
				`usable welcome[^.]*fresh[^.]*\.\s*[^.]*approval[^.]*\.\s*[^.]*after[^.]*retained|welcome[^.]*approval[^.]*after[^.]*retained`},
			{"held preparation and cleanup count until release is buffered",
				`preparation[^.]*cleanup[^.]*until[^.]*release[^.]*buffer`},
			{"the inventory is complete, ordered by start identifier, and bounded at 8,192",
				`8,192[^.]*\.\s*[^.]*order[^.]*start (id|identifier)|order[^.]*start (id|identifier)[^.]*\.\s*[^.]*8,192`},
			{"the sender discards an unnumbered snapshot when its stream is replaced",
				`discard[^.]*unnumbered[^.]*stream[^.]*replaced`},
			{"entry correlations use canonical version 7 identifiers and reject duplicate agents or starts",
				`canonical version 7[^.]*\.\s*[^.]*duplicate agents? or starts?`},
			{"the first valid current approved report exceeds both Hello and Welcome last event numbers",
				`first valid[^.]*current approved stream[^.]*above both[^.]*hello\.last_event_number[^.]*welcome\.last_event_number`},
			{"admission closes the gate and retained inventory cannot reopen it",
				`retained inventory[^.]*(cannot|never)[^.]*open[^.]*gate[^.]*\.\s*[^.]*(clear|clos)[^.]*gate[^.]*admission|admission[^.]*(clear|clos)[^.]*gate[^.]*\.\s*[^.]*retained inventory[^.]*(cannot|never)[^.]*open`},
			{"the machine cannot store or offer a StartAgent until the current report commits",
				`until[^.]*report commits[^.]*stores or offers no startagent|no startagent[^.]*(stored|offered)[^.]*until[^.]*report commits`},
			{"inventory applies in one machine-locked write after replay and run promotion",
				`applying write[^.]*after replay[^.]*run promotion[^.]*machine locked|after replay[^.]*run promotion[^.]*machine.locked[^.]*write`},
			{"unknown held starts block new starts until matching cleanup, including preparation before spawn",
				`held start[^.]*missing[^.]*cleanup stop[^.]*\.\s*[^.]*blocks[^.]*new starts[^.]*until[^.]*cleanup`},
			{"missing or dead live starts fail with PROCESS_NOT_REPORTED and end the turn with AGENT_FAILED",
				`(absent|no longer live)[^.]*process_not_reported[^.]*\.\s*[^.]*active turn[^.]*agent_failed`},
			{"inventory alone cannot release a reservation",
				`inventory[^.]*alone never releases?[^.]*reservation|neither inventory[^.]*frees?[^.]*hold`},
		})
	})
	t.Run("first-turn report order", func(t *testing.T) {
		t.Parallel()
		agents := readLines(t, "agents.proto")
		started := normalize(commentBefore(t, agents, "message AgentStarted {"))
		requireWrittenRules(t, "AgentStarted", started, [][2]string{
			{"the ordered sender must number AgentStarted before every report of a successfully started first turn, including TurnEnded without output",
				`(?:^|[.!?] )(?:the ordered sender (?:must )?numbers? agentstarted|agentstarted (?:must be|is) numbered by the ordered sender) before every report of (?:a|the) successfully started first turn[^.!?]*including[^.!?]*turnended[^.!?]*(?:without|with no) output`},
		})
		ended := normalize(commentBefore(t, agents, "message TurnEnded {"))
		const numbered = `(?:is|must be) numbered|(?:gets|receives) (?:its|a) (?:event )?number`
		const firstEnd = `(?:\bfirst turn\b[^.!?]*\b(?:numbers? turnended|turnended (?:` + numbered + `))|` +
			`\bturnended (?:of|for) (?:a|the) first turn (?:` + numbered + `))`
		const evenWithoutOutput = `\b(?:even (?:if|when) (?:(?:the turn|it) (?:has|produces|produced) no output|no output (?:is|was) produced)|` +
			`including (?:a )?turns? (?:without|with no) output)\b`
		requireWrittenRules(t, "TurnEnded", ended, [][2]string{
			{"a first turn's TurnEnded is numbered after AgentStarted even when the turn produces no output",
				firstEnd + ` after agentstarted\b[^.!?]*` + evenWithoutOutput},
		})
		const turnEnd = `\b(?:turnended|the (?:turn )?end(?: report)?|turn end(?: report)?)\b`
		const agentStart = `\b(?:agentstarted|(?:the )?start report)\b`
		const clause = `[^.!?]*`
		const before = `\b(?:before|ahead of|earlier than|precedes?|lower than|less than)\b`
		const after = `\b(?:after|behind|later than|follows?|higher than|greater than)\b`
		reverseOrder := regexp.MustCompile(
			`(?i)` + turnEnd + clause + before + clause + agentStart + `|` +
				agentStart + clause + after + clause + turnEnd + `|` +
				`\bbefore ` + agentStart + clause + turnEnd + `|` +
				`\bafter ` + turnEnd + clause + agentStart,
		)
		if reverseOrder.MatchString(strings.ReplaceAll(started, "`", "")) ||
			reverseOrder.MatchString(strings.ReplaceAll(ended, "`", "")) {
			t.Error("TurnEnded must follow AgentStarted even if the first turn has no output")
		}
	})
	t.Run("output rules", func(t *testing.T) {
		t.Parallel()
		agentText := normalize(readLines(t, "agents.proto"))
		requireWrittenRules(t, "thread output", agentText, [][2]string{
			{"the client numbers output before TurnEnded and AgentEnded and buffers evidence before the command result",
				`number[^.]*output[^.]*before[^.]*(turnended|turn end)[^.]*(agentended|agent end)[^.]*\.\s*[^.]*buffer[^.]*report[^.]*before[^.]*command result`},
			{"the filter runs before offsets are counted",
				`(position|offset)[^.]*(after|post.filter)[^.]*filter|filter[^.]*before[^.]*(offset|position)`},
			{"the streaming filter precedes logging and buffering",
				`filter[^.]*before[^.]*logging[^.]*buffering`},
			{"the filter stays active across input pieces and timer flushes preserve its pending content",
				`filter[^.]*active[^.]*across[^.]*pieces[^.]*\.\s*[^.]*timer flush[^.]*preserv[^.]*pending|timer flush[^.]*preserv[^.]*filter[^.]*pending`},
			{"the client batches for 300 milliseconds",
				`300 milliseconds`},
			{"malformed or zero display bytes are replaced before measuring",
				`replace[^.]*zero[^.]*malformed[^.]*u\+fffd[^.]*before measur|replace[^.]*malformed[^.]*zero[^.]*u\+fffd[^.]*before measur`},
			{"cuts take the longest complete UTF-8 prefix under the piece and item caps",
				`longest complete utf-8 prefix[^.]*(item[^.]*piece|piece[^.]*item)`},
			{"the next item starts at offset zero with a new identifier",
				`next item[^.]*offset (0|zero)[^.]*new (id|identifier)`},
			{"stored item identity binds producer, start, turn and kind in one write",
				`bind[^.]*item[^.]*producer[^.]*start[^.]*turn[^.]*kind`},
			{"reject empty or conflicting appends or a wrapped or oversized aggregate in the same write",
				`reject[^.]*conflict[^.]*empty[^.]*32,?768[^.]*same write`},
			{"an equal wholly stored slice is ignored and another mismatched offset leaves a missing-output note",
				`ignore[^.]*wholly stored equal slice[^.]*\.\s*[^.]*offset mismatch[^.]*output_missing|wholly[^.]*equal[^.]*ignor[^.]*\.\s*[^.]*offset[^.]*output_missing`},
			{"the highest tool revision wins and a conflicting equal revision is ignored",
				`highest tool revision[^.]*\.\s*[^.]*ignor[^.]*conflicting equal revision`},
			{"an unrecognized tool state is omitted and cancelled maps to failed",
				`cancelled to failed[^.]*\.\s*[^.]*omit[^.]*unrecognized tool state`},
			{"the runner pauses at a full buffer, retains at most 65,536 bytes per agent, stops the process and drains before AgentEnded",
				`full buffer[^.]*pause[^.]*65,?536[^.]*per agent[^.]*\.\s*[^.]*stop[^.]*kills[^.]*\.\s*[^.]*drain[^.]*before[^.]*agentended`},
		})
	})
	t.Run("repository evidence", func(t *testing.T) {
		t.Parallel()
		folders := normalize(readLines(t, "folders.proto"))
		requireWrittenRules(t, "repository creation", folders, [][2]string{
			{"the client compares the expected root to the opened configured root before mutation",
				`compare[^.]*expected root[^.]*opened configured root[^.]*before mutation`},
			{"the successful folder is the exact requested direct child, on main and clean, with no first commit or origin",
				`exact requested name[^.]*direct child[^.]*main[^.]*clean[^.]*absent first commit[^.]*origin[^.]*remote_omitted=false`},
			{"creation and attachment reuse the machine-locked resolved-path lookup and preserve reservations",
				`reuse[^.]*machine-locked[^.]*resolved-path[^.]*lookup[^.]*\.\s*[^.]*preserv[^.]*reservations`},
			{"valid correlated evidence can repair unknown while retained and expires at the first terminal write plus 24 hours",
				`late report[^.]*open or unknown[^.]*retained[^.]*\.\s*[^.]*24.hour[^.]*first terminal write`},
			{"the logical expiry prevents repair even before the sweep deletes the operation",
				`logical expiry[^.]*cannot repair[^.]*sweep[^.]*delete`},
			{"contradictory facts use the fixed path refusal and change no folder",
				`contradictory[^.]*(path.unusable refusal|repository_refusal_path_not_usable)[^.]*changes? no folder`},
			{"a fixed refusal proves no usable folder was left",
				`fixed[^.]*refusal[^.]*left no usable[^.]*folder`},
			{"for expired or unsupported, return command not taken, and for other missing reports return unknown",
				`expired or unsupported[^.]*without a report[^.]*command.not.taken|expired or unsupported without a report[^.]*\.\s*[^.]*command.not.taken`},
		})
	})
}

func linkV3SizeRules(t *testing.T) {
	t.Helper()
	agentLines := readLines(t, "agents.proto")
	agents := normalize(agentLines)
	eventLines := readLines(t, "events.proto")
	events := normalize(eventLines)
	commands := normalize(readLines(t, "commands.proto"))
	link := normalize(readLines(t, "link.proto"))
	const reportRule = "HarnessDescribed carries the description or a fixed failure for the named command. " +
		"The command identifier, harness and result wrapper count toward the 49,152-byte complete Event limit. " +
		"The outer link limit applies independently."
	report := normalize(commentBefore(t, agentLines, "message HarnessDescribed {"))
	if strings.ReplaceAll(report, "`", "") != reportRule {
		t.Error("HarnessDescribed must state the complete Event budget and independent outer link limit, with no separate report cap")
	}
	const descriptionRule = "The 32,768-byte limit measures the encoded nested HarnessDescription, including cut."
	description := normalize(commentBefore(t, agentLines, "message HarnessDescription {"))
	description = strings.ReplaceAll(description, "`", "")
	if !strings.Contains(description, ". "+descriptionRule) ||
		len(regexp.MustCompile(`\b32,?768\b`).FindAllString(description, -1)) != 1 {
		t.Error("HarnessDescription must state exactly one 32,768-byte cap on the encoded nested description, including cut")
	}
	arm := normalize(commentBefore(t, eventLines, "HarnessDescribed harness_described ="))
	if regexp.MustCompile(`(?i)\b(?:32[,_ ]?768|32[ -]?(?:kib|kibibytes?))\b`).MatchString(arm) {
		t.Error("Event.harness_described must leave the 32,768-byte cap on the nested HarnessDescription")
	}
	requireWrittenRules(t, "revision 3 byte limits", agents+" "+events+" "+commands+" "+link, [][2]string{
		{"the 49,152-byte cap measures the complete command or event",
			`command_event_bytes=49152[^.]*complete command or event|complete[^.]*(command or event|event or command)[^.]*49,?152`},
		{"the 65,536-byte outer cap holds on the wire and after decompression",
			`65,?536 bytes on the wire[^.]*after decompression|link_message_bytes=65536[^.]*outer link message[^.]*wire[^.]*after decompression`},
		{"the text piece cap is 16,384 bytes",
			`(text piece|chunk)[^.]*16,?384 bytes|16,?384.byte[^.]*(text piece|chunk)`},
		{"the item cap is 32,768 bytes",
			`(text item|item of text|item cap|total)[^.]*32,?768 bytes|32,?768.byte[^.]*(text item|item cap)`},
		{"the client charges the base and cut before taking modes, default efforts, the default model and remaining models in order",
			`base[^.]*cut[^.]*before[^.]*recognized[^.]*permission modes[^.]*default.model efforts[^.]*default model[^.]*remaining models[^.]*adapter order`},
		{"the client keeps the longest fitting group prefix and fitting nested effort prefix",
			`longest fitting prefix[^.]*next group[^.]*\.\s*[^.]*model[^.]*longest fitting effort prefix`},
		{"choice identifiers are validated, deduplicated, and omission uses adapter defaults",
			`invalid identifiers[^.]*first occurrence[^.]*\.\s*[^.]*\.\s*[^.]*omitted choices[^.]*adapter defaults`},
		{"explicit choices use the latest selectable description and a refusal or removal clears selectability",
			`explicit choices[^.]*latest selectable[^.]*\.\s*[^.]*\.\s*[^.]*refusal[^.]*inventory[^.]*clears selectability`},
	})
}
