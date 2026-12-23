package link

import (
	"crypto/sha256"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestMemoryLimitReportsSurviveLinkReplay(t *testing.T) {
	t.Parallel()
	const reason = linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT
	failed := &linkv1.AgentStartFailed{AgentId: testAgentID, StartId: testStartID, RunId: testRunID, Reason: reason}
	ended := &linkv1.AgentEnded{AgentId: testAgentID, StartId: testStartID, RunId: testRunID, Reason: reason}
	for _, report := range []*linkv1.Event{
		{Report: &linkv1.Event_AgentStartFailed{AgentStartFailed: failed}},
		{Report: &linkv1.Event_AgentEnded{AgentEnded: ended}},
	} {
		report.HappenedAt = timestamppb.Now()
		payload, err := encodeReport(report)
		if err != nil {
			t.Errorf("the link refused %T: %v", report.GetReport(), err)
			continue
		}
		got, err := decodeNumberedReport(1, payload)
		if err != nil {
			t.Fatal(err)
		}
		got.Number = 0
		if !proto.Equal(report, got) {
			t.Errorf("the replay changed %T", report.GetReport())
		}
	}
}

func TestSkippedReadOnlyFoldersSurviveLinkReplay(t *testing.T) {
	t.Parallel()
	const secret = "example-outgoing-secret"
	filter := NewOutgoingFilter()
	filter.addSecrets([]string{secret})
	started := &linkv1.AgentStarted{AgentId: testAgentID, StartId: testStartID, RunId: testRunID, SessionId: "session",
		SkippedReadOnlyFolders: []string{"~/missing", "/opt/" + secret}}
	event := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentStarted{AgentStarted: started}}
	payload, err := filter.encodeFilteredReport(event)
	if err != nil {
		t.Error("a path containing a secret prevented the start report from being sent")
	} else if screened, err := decodeNumberedReport(1, payload); err != nil ||
		!slices.Equal(screened.GetAgentStarted().GetSkippedReadOnlyFolders(), []string{"~/missing"}) {
		t.Error("the screen failed to preserve only the safe path")
	}

	// A maximum-size start can also carry its repository file and worktree path.
	text := strings.Repeat("x", 32768)
	digest := sha256.Sum256([]byte(text))
	started.AppliedFilesSha256 = digest[:]
	started.RepositoryFile = &linkv1.RepositoryFile{Name: "AGENTS.md", Size: uint64(len(text)), Sha256: digest[:], Text: &text}
	started.WorktreePath = proto.String("/" + strings.Repeat("w", 8191))
	started.SkippedReadOnlyFolders = slices.Repeat([]string{"/" + strings.Repeat("s", 1023)}, 16)
	payload, err = filter.encodeFilteredReport(event)
	if err != nil {
		t.Fatal(err)
	}
	if decoded, err := decodeNumberedReport(1, payload); err != nil ||
		!proto.Equal(decoded.GetAgentStarted(), started) {
		t.Error("the link could not replay a start with the largest read-only folder list and repository file")
	}
	started.AppliedFilesSha256 = digest[:31]
	if _, err := filter.encodeFilteredReport(event); err == nil {
		t.Error("the link admitted a truncated managed file receipt")
	}
}
