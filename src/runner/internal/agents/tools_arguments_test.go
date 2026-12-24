package agents

import (
	"encoding/json"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestWorkerToolsRefuseUndeclaredArguments checks finding 7 of the review of the runner's agent supervisor
// in stage 1: the five worker tools declare a closed object, so an argument that the schema does
// not list by its exact name is refused with a sentence that names it, as the board's tools
// refuse it. A misspelt permission_level is no longer dropped, and a key in another case is no
// longer read as the declared one.
func TestWorkerToolsRefuseUndeclaredArguments(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ tool, arguments, argument string }{
		{"start_worker", `{"role":"builder","task":"Build it.","harness":"claude","permision_level":"read_only"}`, "permision_level"},
		{"start_worker", `{"role":"builder","task":"Build it.","harness":"claude","Permission_Level":"read_only"}`, "Permission_Level"},
		{"start_worker", `{"Role":"builder","task":"Build it.","harness":"claude"}`, "Role"},
		{"message_worker", `{"worker_id":"w","text":"Go on.","urgent":true}`, "urgent"},
		{"read_worker", `{"worker_id":"w","verbose":true}`, "verbose"},
		{"stop_worker", `{"worker_id":"w","force":true}`, "force"},
		{"list_workers", `{"all":true}`, "all"},
	} {
		request, refusal := toolRequest(tc.tool, json.RawMessage(tc.arguments))
		if request != nil || refusal != "The tool "+tc.tool+" has no argument "+tc.argument+"." {
			t.Fatalf("%s with %s must be refused for %s, got the refusal %q", tc.tool, tc.arguments, tc.argument, refusal)
		}
	}

	// The declared arguments still pass, and the level that the agent asked for arrives.
	request, refusal := toolRequest("start_worker", json.RawMessage(
		`{"role":"builder","task":"Build it.","harness":"claude","permission_level":"read_only"}`))
	if refusal != "" || request.GetStartWorker().GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		t.Fatalf("start_worker with permission_level must carry the level, got the refusal %q", refusal)
	}
	for _, tool := range []string{"list_workers"} {
		if _, refusal := toolRequest(tool, json.RawMessage(`{}`)); refusal != "" {
			t.Fatalf("%s without arguments must pass, got %q", tool, refusal)
		}
	}
	if _, refusal := toolRequest("no_such_tool", json.RawMessage(`{"x":1}`)); !strings.Contains(refusal, "does not exist") {
		t.Fatalf("an unknown tool must still be refused as one that does not exist, got %q", refusal)
	}
}
