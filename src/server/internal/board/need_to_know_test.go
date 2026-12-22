package board

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Stage 2, part 9, sprint I: a team's need-to-know. A new team takes the default of the service's
// settings. With the switch on, a worker posts only to its lead, to its paired worker (a builder
// and a test writer of the same team) or to the owner, and never to the whole team. The lead
// still posts to its team. The owner turns the switch off, and the worker reaches the team again.
// A deleted team refuses the switch.
func TestNeedToKnow(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	(&wakeRecorder{}).install(f)
	f.write("The stand-in columns could not be added", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
ALTER TABLE projects ADD COLUMN name text NOT NULL DEFAULT 'Parser';
ALTER TABLE agents ADD COLUMN branch text, ADD COLUMN created_at timestamptz NOT NULL DEFAULT transaction_timestamp();
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES
    ('team-1', 'p1', 'm1', 'Team lead 1', 'team_lead', 'lead-1', 'claude-code', 'opus', 'high', 'working')`)
		return err
	})
	byDefault := true
	f.board.SetNeedToKnowDefault(func(context.Context, machines.Querier) (bool, error) { return byDefault, nil })

	teamOf := func(id string) *webv1.Team {
		t.Helper()
		for _, team := range f.teams("p1") {
			if team.GetId() == id {
				return team
			}
		}
		t.Fatalf("The project has no team %s.", id)
		return nil
	}
	if !teamOf(lead).GetNeedToKnow() {
		t.Fatal("The project lead's team does not take the default need-to-know.")
	}

	note := func(text string) *linkv1.PostRequest {
		return &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_NOTE, Text: text}
	}
	toLead := note("To my lead.")
	toLead.ToLead = true
	if _, err := f.post(builder1, toLead); err != nil {
		t.Errorf("A worker of a need-to-know team could not post to its lead: %v", err)
	}
	toPair := note("To my test writer.")
	toPair.ToAgentIds = []string{"tester-1"}
	if _, err := f.post(builder1, toPair); err != nil {
		t.Errorf("A builder could not post to the paired test writer: %v", err)
	}
	toOwner := note("To the owner.")
	toOwner.ToOwner = true
	if _, err := f.post(builder1, toOwner); err != nil {
		t.Errorf("A worker of a need-to-know team could not post to the owner: %v", err)
	}
	toBuilder := note("To another builder.")
	toBuilder.ToAgentIds = []string{"builder-2"}
	if _, err := f.post(builder1, toBuilder); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_POST_UNREACHABLE) {
		t.Errorf("A post to an unpaired worker of a need-to-know team returned %v, want POST_UNREACHABLE.", err)
	}
	toTeam := note("To the whole team.")
	toTeam.ToTeam = true
	if _, err := f.post(builder1, toTeam); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_POST_UNREACHABLE) {
		t.Errorf("A worker's post to a need-to-know team returned %v, want POST_UNREACHABLE.", err)
	}
	if _, err := f.post(lead, toTeam); err != nil {
		t.Errorf("The lead of a need-to-know team could not post to its team: %v", err)
	}

	// The owner turns the switch off, and the builder reaches the other builder.
	setSwitch := func(teamID string, on bool) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
			return f.board.ownerSetNeedToKnow(ctx, tx, teamID, on)
		})
		return err
	}
	if err := setSwitch(lead, false); err != nil {
		t.Fatalf("The owner could not turn need-to-know off: %v", err)
	}
	if teamOf(lead).GetNeedToKnow() {
		t.Error("The project lead's team shows need-to-know after the owner turned it off.")
	}
	if _, err := f.post(builder1, toBuilder); err != nil {
		t.Errorf("With need-to-know off, a builder could not post to another builder: %v", err)
	}

	// A team lead's team takes the default when it is made, and keeps it when the default changes.
	sprint := f.plan(lead, "One").GetSprintId()
	byDefault = false
	must(f, "The team lead's team", func(ctx context.Context, tx *store.Tx) (bool, error) {
		return true, f.board.StartTeam(ctx, tx, lead, "team-1", sprint, "")
	})
	if teamOf("team-1").GetNeedToKnow() {
		t.Error("Team 1 shows need-to-know, want the default off at its making.")
	}
	byDefault = true
	if teamOf("team-1").GetNeedToKnow() {
		t.Error("Team 1 follows a later change of the default.")
	}

	// A deleted team refuses the switch.
	f.write("The team could not be deleted", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE teams SET deleted = true WHERE id = 'team-1'")
		return err
	})
	var owner ownerError
	if err := setSwitch("team-1", true); !errors.As(err, &owner) || owner.code != connect.CodeFailedPrecondition {
		t.Errorf("The switch of a deleted team returned %v, want failed_precondition.", err)
	}
	if err := setSwitch("team-9", true); !errors.As(err, &owner) || owner.code != connect.CodeNotFound {
		t.Errorf("The switch of an unknown team returned %v, want not_found.", err)
	}
}
