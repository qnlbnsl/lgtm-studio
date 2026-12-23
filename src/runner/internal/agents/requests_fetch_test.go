package agents

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestRequestFetchWithoutHost checks finding 14 of the review of the runner's agent supervisor in stage 1.
// Claude Code's adapter reports a web search as a call of the kind fetch that names a query and
// no address. The agent supervisor reports it as Fetch without a subject, so the owner is asked and no rule
// for a host can answer it. Before, the agent supervisor refused it by itself.
func TestRequestFetchWithoutHost(t *testing.T) {
	t.Parallel()
	session, _ := requestTestSession(t, claudeHarness)
	options := requestTestOptions("allow-once", "allow_once", "reject", "reject_once")
	for _, tc := range []struct{ name, input string }{
		{"web_search_names_a_query", `{"query":"release notes of Go"}`},
		{"address_without_a_host", `{"url":"file:///etc/hosts"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases use the same session.
			request := requestTestPermission(t, `{"sessionId":"s","toolCall":{"toolCallId":"toolu_ws","title":"Web search","rawInput":`+
				tc.input+`},"options":`+options+`}`)
			asked, held := session.describePermission(&request, requestCall{kind: "fetch"},
				linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE)
			if asked == nil || held == nil {
				t.Fatal("the runner refused a fetch whose host it cannot read")
			}
			if asked.GetAction() != linkv1.RequestAction_REQUEST_ACTION_FETCH || asked.GetSubject() != nil {
				t.Fatalf("the request read as %v, want Fetch without a subject", asked)
			}
			if held.allow != "allow-once" || held.deny != "reject" {
				t.Fatalf("the request holds allow %q and deny %q", held.allow, held.deny)
			}
		})
	}

	// A fetch with an address still names its host.
	request := requestTestPermission(t, `{"sessionId":"s","toolCall":{"toolCallId":"toolu_wf","title":"Fetch","rawInput":`+
		`{"url":"https://example.com/a"}},"options":`+options+`}`)
	asked, _ := session.describePermission(&request, requestCall{kind: "fetch"}, linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE)
	if asked.GetHost() != "example.com" {
		t.Fatalf("a fetch with an address must name its host, got %v", asked)
	}
}
