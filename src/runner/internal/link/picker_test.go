package link

import (
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

func TestPickerMissingPathSurvivesReplay(t *testing.T) {
	t.Parallel()
	seen := &linkv1.FolderSeen{OperationId: sprint5ID(1), CommandId: sprint5ID(2), Result: &linkv1.FolderSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND}}
	if !validFolderReport(seen) {
		t.Fatal("A missing path must remain a valid refusal during replay.")
	}
}

// Negotiate again on every stream, including when a retained report crosses a server upgrade or rollback.
func TestPickerMissingPathNegotiatesOnReplay(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, firstSupport := range []bool{false, true} {
		t.Run(map[bool]string{false: "old then new", true: "new then old"}[firstSupport], func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) {
				f := newRunPeerFixture(t, protocols[0])
				missing := linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND
				seen := &linkv1.Event{HappenedAt: runWelcome(waitingApproval, 1, 0).ServerTime, Report: &linkv1.Event_FolderSeen{
					FolderSeen: &linkv1.FolderSeen{OperationId: sprint5ID(1), CommandId: sprint5ID(2), Result: &linkv1.FolderSeen_Refusal{Refusal: missing}},
				}}
				scan := folderScannedPages(sprint5ID(1), sprint5ID(2), folders.ScanResult{}, missing)[0]
				list := childrenListedPages(sprint5ID(1), sprint5ID(2), folders.ListResult{}, missing)[0]
				f.seed(t, filterFixturePayload(t, seen), filterFixturePayload(t, scan), filterFixturePayload(t, list))
				cancel, done := f.start(t)
				defer cancel()
				for stream, supported := range []bool{firstSupport, !firstSupport, firstSupport} {
					delay := time.Duration(0)
					if stream > 0 {
						delay = 15 * time.Second
					}
					leg := f.next(t, delay)
					requireRevisionTwoAnnouncement(t, f, leg, 4)
					welcome := runWelcome(waitingApproval, 1, 0)
					welcome.MissingFolderRefusal = supported
					leg.send(t, welcomeFrame(welcome))
					want := missing
					if !supported {
						want = linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_FOLDER
					}
					for number := uint64(1); number <= 3; number++ {
						event := eventOnLeg(t, leg)
						got := event.GetFolderSeen().GetRefusal()
						if number == 2 {
							got = event.GetFolderScanned().GetRefusal()
						}
						if number == 3 {
							got = event.GetChildrenListed().GetRefusal()
						}
						if event.GetNumber() != number || got != want {
							t.Fatalf("stream %d, event %d: refusal = %v, want %v", stream, event.GetNumber(), got, want)
						}
					}
					if stream < 2 {
						leg.refuse <- peerError(connect.CodeUnavailable, "", "")
					}
				}
				cancel()
				f.stop(t, done, nil)
			})
		})
	}
}

// Retained model refusals must survive both server upgrades and rollbacks without blocking replay.
func TestModelAttemptRefusalsNegotiateOnReplay(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, firstSupport := range []bool{false, true} {
		t.Run(map[bool]string{false: "old then new", true: "new then old"}[firstSupport], func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) {
				f := newRunPeerFixture(t, protocols[0])
				reasons := []linkv1.AgentReportReason{
					linkv1.AgentReportReason_AGENT_REPORT_REASON_QUOTA_EXHAUSTED,
					linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_BLOCKED,
					linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING,
				}
				var payloads [][]byte
				for _, reason := range reasons {
					event := &linkv1.Event{HappenedAt: runWelcome(waitingApproval, 1, 0).ServerTime, Report: &linkv1.Event_AgentStartFailed{
						AgentStartFailed: &linkv1.AgentStartFailed{AgentId: sprint5ID(1), StartId: sprint5ID(2), RunId: sprint5ID(3), Reason: reason, ErrorMessage: "A screened refusal."},
					}}
					payloads = append(payloads, filterFixturePayload(t, event))
				}
				f.seed(t, payloads...)
				cancel, done := f.start(t)
				defer cancel()
				for stream, supported := range []bool{firstSupport, !firstSupport, firstSupport} {
					delay := time.Duration(0)
					if stream > 0 {
						delay = 15 * time.Second
					}
					leg := f.next(t, delay)
					requireRevisionTwoAnnouncement(t, f, leg, 4)
					welcome := runWelcome(waitingApproval, 1, 0)
					welcome.ModelAttemptRefusals = supported
					leg.send(t, welcomeFrame(welcome))
					for i, reason := range reasons {
						want := reason
						if !supported && i < 2 {
							want = linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER
						}
						event := eventOnLeg(t, leg)
						if got := event.GetAgentStartFailed(); event.Number != uint64(i+1) || got.GetReason() != want || got.GetErrorMessage() != "A screened refusal." {
							t.Fatalf("stream %d, event %d: got %v, want reason %v", stream, event.Number, got, want)
						}
					}
					if stream < 2 {
						leg.refuse <- peerError(connect.CodeUnavailable, "", "")
					}
				}
				cancel()
				f.stop(t, done, nil)
			})
		})
	}
}
