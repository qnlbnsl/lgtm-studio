package requests

import (
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func TestImportOverrideReminder(t *testing.T) {
	for _, backend := range filingDatabases {
		t.Run(backend, func(t *testing.T) {
			for _, decision := range []string{"one", "all", "other candidate"} {
				t.Run(decision, func(t *testing.T) {
					f := newStallFixture(t, backend)
					f.importing(t)
					f.exec(t, "UPDATE tasks SET state='done' WHERE id=$1", f.task)
					f.exec(t, "UPDATE sprints SET phase_id='done' WHERE id=$1", f.sprint)
					pending, err := proto.Marshal(&link.ImportReviewProgress{Manifest: "current", Summaries: []*link.ImportReviewSummary{
						{AssignmentId: "guide", FindingIds: []string{"first", "second"}, Findings: []string{"Old link.", "Wrong command."}},
					}})
					if err != nil {
						t.Fatal(err)
					}
					f.exec(t, `INSERT INTO import_candidate_reviews(project_id,commit_id,input_key,scope_revision,manifest,problem,pending)
						VALUES($1,'head','key','scope','current','Old link. Wrong command.',$2)`, f.project, pending)
					manifest := "current"
					if decision == "other candidate" {
						manifest = "previous"
					}
					for _, id := range []string{"first", "second"} {
						if id == "second" && decision != "all" {
							continue
						}
						f.exec(t, `INSERT INTO import_finding_overrides(project_id,manifest,assignment_id,finding_id,finding,reason,recorded_at)
							VALUES($1,$2,'guide',$3,'finding','owner decision',now())`, f.project, manifest, id)
					}
					f.quiet(t, 0, 25*time.Minute)
					wakes := f.wakes(f.lead.id)
					if len(wakes) != 1 || strings.Contains(wakes[0], "Old link.") != (decision == "other candidate") || strings.Contains(wakes[0], "Wrong command.") != (decision != "all") || (decision == "all" && !strings.Contains(wakes[0], "move_project")) {
						t.Fatalf("wrong reminder after owner decision %q", wakes)
					}
				})
			}
		})
	}
}
