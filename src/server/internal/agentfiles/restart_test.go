package agentfiles

import (
	"context"
	"slices"
	"testing"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// "Restart changed agents" marks each living agent whose setup changed, hands it to the Agents
// part's restart in the same write, and the renewal that follows finds its mark once (rules 38e
// to 38h).
func TestRestartMarksTheLivingChangedAgents(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_restart")
	first := f.addProject(t, "", HarnessClaude)
	second := f.addProject(t, first.repository, HarnessClaude)
	stopped := f.addProject(t, first.repository, HarnessClaude)
	for _, p := range []project{first, second, stopped} {
		f.saveStart(t, p, f.plan(t, p.id, HarnessClaude))
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET state = 'stopped', active_turn = NULL WHERE id = $1", stopped.agent)
		return err
	})
	var restarted []string
	f.service.SetRestart(func(_ context.Context, _ *store.Tx, agentID string) error {
		restarted = append(restarted, agentID)
		return nil
	})

	reply, err := f.service.RestartChangedAgents(t.Context(), request(f, &lgtmv1.RestartChangedAgentsRequest{}))
	if err != nil || reply.Msg.GetMarked() != 0 || len(restarted) != 0 {
		t.Fatalf("Without a change the restart marked %v, %v, %v.", reply, restarted, err)
	}

	f.saveText(t, LevelRef{RepositoryID: first.repository}, 0, "A new rule.", lgtmv1.LevelMode_LEVEL_MODE_ADD)
	reply, err = f.service.RestartChangedAgents(t.Context(), request(f, &lgtmv1.RestartChangedAgentsRequest{}))
	if err != nil {
		t.Fatalf("RestartChangedAgents failed: %v", err)
	}
	want := []string{first.agent, second.agent}
	slices.Sort(want)
	slices.Sort(restarted)
	if reply.Msg.GetMarked() != 2 || !slices.Equal(restarted, want) {
		t.Fatalf("The restart marked %d agents, %v; want %v.", reply.Msg.GetMarked(), restarted, want)
	}

	renewed := func(agentID string) bool {
		var found bool
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var err error
			found, err = SetupRenewed(ctx, tx, agentID)
			return err
		})
		return found
	}
	if !renewed(first.agent) || renewed(first.agent) {
		t.Fatal("The renewal does not find the mark exactly once.")
	}
	if renewed(stopped.agent) {
		t.Fatal("A stopped agent was marked.")
	}
}
