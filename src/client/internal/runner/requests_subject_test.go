package runner

import (
	"bufio"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestRequestSubjectWholeApartFromDisplay checks review finding 1 of issue 1904: a shortened
// preview marks the report cut for display and leaves its command whole, so that the server tests
// the owner's rules against it, while a shortened command is not whole.
func TestRequestSubjectWholeApartFromDisplay(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, command, description string
		cut, whole                 bool
	}{
		{"a_long_description_leaves_the_command_whole", "make release", strings.Repeat("d", requestPreviewLimit+10), true, true},
		{"a_long_command_is_not_whole", "echo " + strings.Repeat("x", requestCommandLimit+10), "Run", true, false},
		{"a_short_command_is_whole", "make release", "Run", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			session, _ := requestTestSession(t, claudeHarness)
			request := requestTestPermission(t, `{"sessionId":"s","toolCall":{"toolCallId":"t","title":"Run","kind":"execute","rawInput":{"command":"`+
				tc.command+`","description":"`+tc.description+`"}},"options":`+requestTestOptions("allow-once", "allow_once", "reject", "reject_once")+`}`)
			asked, _ := session.describePermission(&request, requestCall{kind: "execute"}, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE)
			if asked == nil || asked.GetCut() != tc.cut || asked.GetSubjectWhole() != tc.whole {
				t.Fatalf("the request reads as cut %t and subject_whole %t, want %t and %t", asked.GetCut(), asked.GetSubjectWhole(), tc.cut, tc.whole)
			}
		})
	}
}

// subjectTestAsk describes one request of Claude Code with the raw input, at Ask before every
// change.
func subjectTestAsk(t *testing.T, session *acpSession, kind, title, rawInput string, call requestCall) *linkv1.PermissionAsked {
	t.Helper()
	request := requestTestPermission(t, `{"sessionId":"s","toolCall":{"toolCallId":"t","title":`+jsonText(title)+`,"kind":"`+kind+
		`","rawInput":`+rawInput+`},"options":`+requestTestOptions("allow-once", "allow_once", "reject", "reject_once")+`}`)
	asked, _ := session.describePermission(&request, call, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE)
	if asked == nil {
		t.Fatal("the request was not described")
	}
	return asked
}

func jsonText(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// TestRequestSubjectNotWholeWhenLost checks review round 2 of issue 1904: the runner marks a
// subject whole only when nothing between the harness and the report shortened, joined or changed
// the part that a rule matches.
func TestRequestSubjectNotWholeWhenLost(t *testing.T) {
	t.Parallel()
	session, _ := requestTestSession(t, claudeHarness)
	fetch := requestCall{kind: "fetch"}

	t.Run("a_host_cut_inside_the_address's_authority", func(t *testing.T) {
		// Serial. The cases use the same session.
		// The read bound of the address falls inside the host after the user part: the runner reads
		// "example.c" of "example.com.elsewhere.org".
		address := "https://" + strings.Repeat("u", requestURLRead-len("https://")-len("@example.c")) + "@example.com.elsewhere.org/x"
		asked := subjectTestAsk(t, session, "fetch", "Fetch", `{"url":"`+address+`"}`, fetch)
		if asked.GetHost() == "" || asked.GetSubjectWhole() {
			t.Fatalf("the host %q of a cut authority reads as whole %t, want not whole", asked.GetHost(), asked.GetSubjectWhole())
		}
		long := "https://example.com/" + strings.Repeat("p", requestURLRead)
		if asked := subjectTestAsk(t, session, "fetch", "Fetch", `{"url":"`+long+`"}`, fetch); asked.GetHost() != "example.com" || !asked.GetSubjectWhole() {
			t.Fatalf("an address cut after its host reads as %q, whole %t, want example.com whole", asked.GetHost(), asked.GetSubjectWhole())
		}
	})
	t.Run("a_command_joined_from_its_arguments", func(t *testing.T) {
		// Serial. The cases use the same session.
		execute := requestCall{kind: "execute"}
		if asked := subjectTestAsk(t, session, "execute", "Run", `{"command":["git","commit","-m","a b"]}`, execute); asked.GetCommand() != "git commit -m a b" || asked.GetSubjectWhole() {
			t.Fatalf("a joined command reads as %q, whole %t, want it not whole", asked.GetCommand(), asked.GetSubjectWhole())
		}
		if asked := subjectTestAsk(t, session, "execute", "Run", `{"command":["bash","-lc","make release"]}`, execute); asked.GetCommand() != "make release" || !asked.GetSubjectWhole() {
			t.Fatalf("a shell's script reads as %q, whole %t, want it whole", asked.GetCommand(), asked.GetSubjectWhole())
		}
		if asked := subjectTestAsk(t, session, "execute", "Run", `{"command":["ls"]}`, execute); !asked.GetSubjectWhole() {
			t.Fatal("a command of one word reads as not whole")
		}
	})
	t.Run("a_command_that_the_display_screening_changed", func(t *testing.T) {
		t.Parallel()
		masking, _ := requestTestSession(t, claudeHarness)
		display := masking.filter.Display
		masking.filter.Display = func(text string, limit int) string {
			return display(strings.ReplaceAll(text, "hunter2", "[redacted]"), limit)
		}
		asked := subjectTestAsk(t, masking, "execute", "Run", `{"command":"login --password hunter2"}`, requestCall{kind: "execute"})
		if asked.GetCommand() != "login --password [redacted]" || asked.GetSubjectWhole() {
			t.Fatalf("a screened command reads as %q, whole %t, want it not whole", asked.GetCommand(), asked.GetSubjectWhole())
		}
		tool := subjectTestAsk(t, masking, "other", "hunter2_tool", `{}`, requestCall{kind: "other"})
		if tool.GetAction() != linkv1.RequestAction_REQUEST_ACTION_TOOL || tool.GetSubjectWhole() {
			t.Fatalf("a tool named by a screened title reads as %v, whole %t, want it not whole", tool.GetTool(), tool.GetSubjectWhole())
		}
	})
	t.Run("a_tool_name_cut_by_the_tool_update", func(t *testing.T) {
		t.Parallel()
		codex, _ := requestTestSession(t, codexHarness)
		long := strings.Repeat("t", toolNameRead+6)
		for name, input := range map[string]string{
			"the tool":   `{"server":"docs","tool":"` + long + `"}`,
			"the server": `{"server":"` + long + `","tool":"search"}`,
		} {
			var frame toolFrame
			d := acpDecoder{ctx: t.Context(), reader: bufio.NewReader(strings.NewReader(input)), skipRecording: true}
			if err := d.toolInput(&frame, 1); err != nil {
				t.Fatal(err)
			}
			frame.id, frame.kind, frame.start, frame.mcp = "call-1", "execute", true, true
			codex.requests.observe(&frame)
			codex.requests.mu.Lock()
			call := codex.requests.calls["call-1"]
			codex.requests.mu.Unlock()
			request := requestTestPermission(t, `{"sessionId":"s","toolCall":{"toolCallId":"call-1","kind":"execute","status":"pending"},`+
				`"_meta":{"is_mcp_tool_approval":true},"options":`+requestTestOptions("allow_once", "allow_once", "cancel", "reject_once")+`}`)
			asked, _ := codex.describePermission(&request, call, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE)
			if asked == nil || asked.GetAction() != linkv1.RequestAction_REQUEST_ACTION_TOOL || asked.GetSubjectWhole() {
				t.Fatalf("a call whose update cut %s reads as %v, want a tool that is not whole", name, asked)
			}
		}
		whole := requestCall{kind: "execute", server: "docs", tool: "search"}
		request := requestTestPermission(t, `{"sessionId":"s","toolCall":{"toolCallId":"call-2","kind":"execute","status":"pending"},`+
			`"_meta":{"is_mcp_tool_approval":true},"options":`+requestTestOptions("allow_once", "allow_once", "cancel", "reject_once")+`}`)
		if asked, _ := codex.describePermission(&request, whole, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE); asked == nil || !asked.GetSubjectWhole() {
			t.Fatalf("a call whose update named docs and search reads as %v, want a whole tool", asked)
		}
	})
}
