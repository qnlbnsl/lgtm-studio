package board

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Stage 2, part 9, sprint B, check B4: a project with agent review off and 2 full rounds plans a
// sprint whose copy of the workflow has both. A sprint planned before a change keeps its copy.
func TestSprintCopyCarriesProjectValues(t *testing.T) {
	f := newFixture(t)
	values := &webv1.ProjectSettings{AgentReview: proto.Bool(false), FullRounds: proto.Uint32(2)}
	f.board.SetProjectValues(func(context.Context, *store.Tx, string) (*webv1.ProjectSettings, error) {
		return values, nil
	})
	kept := func(sprintID string) *webv1.WorkflowSettings {
		t.Helper()
		var settings *webv1.WorkflowSettings
		f.write("The sprint's copy could not be read", func(ctx context.Context, tx *store.Tx) error {
			var sum []byte
			if err := tx.QueryRow(ctx, "SELECT workflow_sha256 FROM sprints WHERE id = $1", sprintID).Scan(&sum); err != nil {
				return err
			}
			copied, err := workflow.Kept(ctx, tx, sum)
			settings = copied.GetSettings()
			return err
		})
		return settings
	}
	first := f.plan(lead, "First").GetSprintId()
	if got := kept(first); got.GetAgentReview() || got.GetFullRounds() != 2 {
		t.Fatalf("The copy has agent review %v and %d full rounds, want off and 2.", got.GetAgentReview(), got.GetFullRounds())
	}
	shipped := workflow.Shipped().Workflow.GetSettings()
	if got := kept(first); got.GetStuckPoints() != shipped.GetStuckPoints() || got.GetLeadCapPoints() != shipped.GetLeadCapPoints() {
		t.Errorf("The copy changed values that the project leaves to the file: %v.", got)
	}

	values = &webv1.ProjectSettings{FullRounds: proto.Uint32(5)}
	second := f.plan(lead, "Second").GetSprintId()
	if got := kept(second); got.GetFullRounds() != 5 || got.GetAgentReview() != shipped.GetAgentReview() {
		t.Errorf("The later sprint's copy has %d full rounds and agent review %v.", got.GetFullRounds(), got.GetAgentReview())
	}
	if got := kept(first); got.GetFullRounds() != 2 {
		t.Errorf("The earlier sprint's copy changed to %d full rounds.", got.GetFullRounds())
	}
}
