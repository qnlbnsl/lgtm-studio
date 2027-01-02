package app

import (
	"context"
	"strings"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportOverrideNotifiesLead(t *testing.T) {
	for _, mode := range []string{"working", "paused"} {
		t.Run(mode, func(t *testing.T) {
			wholeServers(t, func(t *testing.T, w wholeServer) {
				i := readyForImportReview(t, w)
				i.requestReview()
				starts, tip := i.startCandidateBatch(2)
				for _, start := range starts {
					var area string
					i.read("SELECT area FROM import_review_workers WHERE worker_id=$1", []any{start.GetStartAgent().AgentId}, &area)
					if area == "sources" {
						i.answerCandidate(start, "two findings")
					} else {
						i.answerCandidate(start, "approved")
					}
				}
				i.requestReview()
				if mode == "paused" {
					_, err := w.web.PauseProject(t.Context(), projectRequest(&web.PauseProjectRequest{ProjectId: i.project}, i.key()))
					sqliteCheck(t, err)
				}
				m := &web.OverrideImportFindingRequest{ProjectId: i.project, Manifest: strings.Repeat("a", 64), AssignmentId: "sources", FindingId: "first", Reason: "Accepted exception"}
				key := i.key()
				for range 2 {
					_, err := i.work.OverrideImportFinding(t.Context(), projectRequest(m, key))
					sqliteCheck(t, err)
				}
				var remaining, instructions string
				sqliteCheck(t, i.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					var err error
					remaining, instructions, err = board.ImportReviewReminder(ctx, tx, i.project)
					return err
				}))
				if remaining != "Second gap." || !strings.Contains(instructions, tip) {
					t.Fatalf("wrong recovery reminder: %q %q", remaining, instructions)
				}
				var queued, sent int
				var text string
				i.read(`SELECT count(*) FILTER (WHERE queued), count(*) FILTER (WHERE NOT queued),coalesce(max(text),'') FROM (
					SELECT true AS queued,text FROM agent_waiting_notices WHERE lead_id=$1
					UNION ALL SELECT false,text FROM thread_items WHERE agent_id=$1
				) notices WHERE text LIKE '%First gap.%'`, []any{i.lead.GetStartAgent().AgentId}, &queued, &sent, &text)
				if sent+queued != 1 || (mode == "paused") != (queued == 1) || !strings.Contains(text, instructions) || !strings.Contains(text, "Do not repair") ||
					!strings.Contains(text, "undo only") || !strings.Contains(text, "Save unrelated work elsewhere") ||
					!strings.Contains(text, "branch and working tree to exactly commit "+tip) || !strings.Contains(text, "move_project to delivery") || !strings.Contains(text, m.Reason) || strings.Contains(text, "Second gap.") {
					t.Fatalf("expected one targeted notice, got %d sent, %d queued, %q", sent, queued, text)
				}
			})
		})
	}
}
