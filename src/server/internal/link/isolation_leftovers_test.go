package link

import (
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"google.golang.org/protobuf/proto"
)

func TestSkippedReadOnlyFoldersReportBounds(t *testing.T) {
	t.Parallel()
	const id = "019ae900-0000-7aba-8000-000000000001"
	report := &linkv1.AgentStarted{AgentId: id, StartId: id, RunId: id, SessionId: "session"}
	for _, paths := range [][]string{nil, {"~/missing", "/opt/missing"}} {
		report.SkippedReadOnlyFolders = paths
		if !validAgentStarted(report) {
			t.Errorf("a start with skipped folders %q was refused", paths)
		}
	}
	for _, paths := range [][]string{{"relative"}, {"/" + strings.Repeat("a", 1024)}, slices.Repeat([]string{"~/missing"}, 17)} {
		report.SkippedReadOnlyFolders = paths
		if validAgentStarted(report) {
			t.Error("a start with out-of-bounds skipped folders was admitted")
		}
	}
	report.SkippedReadOnlyFolders = slices.Repeat([]string{"/" + strings.Repeat("s", 1023)}, 16)
	report.WorktreePath = proto.String("/" + strings.Repeat("w", 8191))
	report.AppliedFilesSha256 = make([]byte, 32)
	report.RepositoryFile = &linkv1.RepositoryFile{Text: proto.String(strings.Repeat("x", 32768))}
	event := &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: report}}
	if permittedReportKind(machines.ApprovalApproved, event) != ReportAgentStarted {
		t.Error("a start with a full skipped-folder list and repository file was refused")
	}
	report.AppliedFilesSha256 = make([]byte, 33)
	if permittedReportKind(machines.ApprovalApproved, event) != "" {
		t.Error("a malformed managed file receipt was admitted")
	}
}
