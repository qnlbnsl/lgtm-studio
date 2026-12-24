package board

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The review of the Board and Teams parts found that a refused post still committed the channel
// that it made. A refused call writes nothing but its receipt, so a post that is refused after its
// channel is chosen leaves no new channel: not for the limit of open posts, not for an addressee
// outside the channel, and not for a post to a team without another living agent.
func TestRefusedPostMakesNoChannel(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("The stand-in team lead could not be added", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO agents VALUES
    ('team-1', 'p1', 'm1', 'Team lead 1', 'team_lead', 'lead-1', 'claude-code', 'opus', 'high', 'working'),
    ('builder-3', 'p1', 'm1', 'Builder 3', 'builder', 'team-1', 'claude-code', 'sonnet', 'medium', 'working')`)
		return err
	})
	channelNames := func(projectID string) []string {
		t.Helper()
		var names []string
		if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			rows, err := tx.Query(ctx, "SELECT name FROM channels WHERE project_id = $1 ORDER BY name", projectID)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var name string
				if err := rows.Scan(&name); err != nil {
					return err
				}
				names = append(names, name)
			}
			return rows.Err()
		}); err != nil {
			t.Fatalf("The channels could not be read: %v", err)
		}
		return names
	}
	question := func(callerID string, req *linkv1.PostRequest) error {
		t.Helper()
		req.Kind, req.Text, req.NeedsReply = linkv1.PostKind_POST_KIND_QUESTION, cmp.Or(req.Text, "Is the plan right?"), true
		_, err := f.post(callerID, req)
		return err
	}
	// A worker and the project lead each reach the limit of open posts in their channels with the owner.
	for _, caller := range []string{builder1, lead} {
		for i := range maxOpenPosts {
			if err := question(caller, &linkv1.PostRequest{ToOwner: true, Text: fmt.Sprintf("Is part %d right?", i)}); err != nil {
				t.Fatalf("Open question %d of %s failed: %v", i+1, caller, err)
			}
		}
	}
	before := channelNames("p1")
	if want := []string{"Builder 1 and the owner", "Project lead and the owner"}; !slices.Equal(before, want) {
		t.Fatalf("Project p1 has the channels %q before the refusals, want %q.", before, want)
	}

	for _, c := range []struct {
		what    string
		caller  string
		project string
		req     *linkv1.PostRequest
		kind    linkv1.ToolRefusalKind
	}{
		{"A worker's question at the limit to a teammate without a direct channel", builder1, "p1",
			&linkv1.PostRequest{ToAgentIds: []string{builder2}}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TOO_MANY_OPEN_POSTS},
		{"The project lead's question at the limit to a team lead", lead, "p1",
			&linkv1.PostRequest{ToAgentIds: []string{"team-1"}}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TOO_MANY_OPEN_POSTS},
		{"A team lead's question to its lead and its worker, which share no channel", "team-1", "p1",
			&linkv1.PostRequest{ToLead: true, ToAgentIds: []string{"builder-3"}}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_POST_UNREACHABLE},
		{"A question to the team of a lead without workers", "lead-2", "p2",
			&linkv1.PostRequest{ToTeam: true}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
	} {
		want := channelNames(c.project)
		if err := question(c.caller, c.req); !isRefusal(err, c.kind) {
			t.Errorf("%s returned %v, want %s.", c.what, err, c.kind)
		}
		if got := channelNames(c.project); !slices.Equal(got, want) {
			t.Errorf("%s left the channels %q, want %q.", c.what, got, want)
		}
	}

	// The same posts without a reply needed are not refused, and make their channels.
	if _, err := f.post(builder1, &linkv1.PostRequest{ToAgentIds: []string{builder2}, Kind: linkv1.PostKind_POST_KIND_NOTE,
		Text: "The lexer is merged."}); err != nil {
		t.Fatalf("The worker's note to a teammate failed: %v", err)
	}
	if _, err := f.post(lead, &linkv1.PostRequest{ToAgentIds: []string{"team-1"}, Kind: linkv1.PostKind_POST_KIND_NOTE,
		Text: "The plan is merged."}); err != nil {
		t.Fatalf("The project lead's note to a team lead failed: %v", err)
	}
	if got, want := channelNames("p1"), []string{"Builder 1 and Builder 2", "Builder 1 and the owner", "Leads", "Project lead and the owner"}; !slices.Equal(got, want) {
		t.Errorf("Project p1 has the channels %q after the notes, want %q.", got, want)
	}
}
