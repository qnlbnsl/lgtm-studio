package linktest

import (
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// Issue 2138, decision of 2026-12-09: Models has no approved Cursor lead.
// Saving valid Cursor agent files cannot authorize that start in any deployment mode.
// The runner agent supervisor tests cover composition without changing the Models policy.
func TestAgentFilesCursorLeadIsRefused(t *testing.T) {
	t.Parallel()
	const rule = "H13 Cursor global rule."
	const document = `{
  "network": {"useHttp1ForAgent": true},
  "mcpServers": {"owner-docs": {"command": "owner-docs-server", "args": ["--stdio"]}}
}`
	cf := newCursorFixture(t, nil)
	cf.addKey(t)
	f := &filesFixture{signInFixture: cf.signInFixture,
		files: lgtmv1connect.NewAgentFilesServiceClient(copyProjectHTTPClient(cf.server.HTTPClient), cf.server.URL)}

	err := f.saveDocument(t, globalLevel, "cursor", `{"approvalMode": "unrestricted"}`, levelGlobal)
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "approvalMode") {
		t.Fatalf("A Cursor document with a reserved key was not refused by name (%v).", err)
	}
	f.saveText(t, globalLevel, rule, levelGlobal)
	f.requireDocument(t, globalLevel, "cursor", document, levelGlobal)

	cf.server.KeepModelDefaults(t, newPairedID())
	_, err = cf.projects.CreateProject(t.Context(), keyed(cf.projectRequest("Cursor agent files goal", "",
		webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)))
	var refusal *connect.Error
	const reason = "The selected agent choice is not available on this machine."
	if !errors.As(err, &refusal) || refusal.Code() != connect.CodeFailedPrecondition || refusal.Message() != reason {
		t.Fatalf("The unsupported Cursor lead did not return the website's unavailable-choice reason (%v).", err)
	}
	if cf.machine.startCount() != 0 {
		t.Fatal("The refused Cursor lead reached the runner in a start.")
	}
}
