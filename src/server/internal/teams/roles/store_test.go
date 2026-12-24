package roles_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/changes"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// The text of a start is stored with it, answers GetStartInstructions for that start and machine
// only, is replaced by the agent's next start, and keeps the role for a resume.
func TestStoredInstructions(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "roles_store"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	write := func(what string, run func(context.Context, *store.Tx) error) {
		t.Helper()
		if err := db.Write(t.Context(), run); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	// The table of the Agents part stands in with its key only, so this test does not build that part.
	write("The agents table could not be made", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE agents (id text PRIMARY KEY); INSERT INTO agents VALUES ('agent-1')")
		return err
	})
	if err := db.Migrate(t.Context(), roles.Migrations(), changes.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}

	library := roles.Library{}
	builder, _ := library.Compose(webv1.AgentRole_AGENT_ROLE_BUILDER, "Builder 1")
	reviewer, _ := library.Compose(webv1.AgentRole_AGENT_ROLE_REVIEWER, "Builder 1")
	fetch := func(machineID, startID string) (string, error) {
		var text string
		var refusal error
		// The store removes a foreign error's details, so the handler's own error is kept here.
		err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			reply, err := roles.GetStartInstructions(ctx, tx, machineID, &linkv1.GetStartInstructionsRequest{AgentId: "agent-1", StartId: startID})
			text, refusal = reply.GetText(), err
			return err
		})
		if refusal != nil {
			return "", refusal
		}
		return text, err
	}

	if _, err := fetch("machine-1", "start-1"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A start without stored instructions answered %v, want failed_precondition.", connect.CodeOf(err))
	}
	write("The first start's instructions could not be saved", func(ctx context.Context, tx *store.Tx) error {
		return builder.Save(ctx, tx, "machine-1", "agent-1", "start-1")
	})
	if text, err := fetch("machine-1", "start-1"); err != nil || text != builder.Text {
		t.Fatalf("The first start did not return its stored text (%v).", err)
	}
	if _, err := fetch("machine-2", "start-1"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("Another machine read the agent's instructions.")
	}

	write("The second start's instructions could not be saved", func(ctx context.Context, tx *store.Tx) error {
		return reviewer.Save(ctx, tx, "machine-1", "agent-1", "start-2")
	})
	if _, err := fetch("machine-1", "start-1"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("The earlier start still answered after the agent's next start.")
	}
	if text, err := fetch("machine-1", "start-2"); err != nil || text != reviewer.Text {
		t.Fatalf("The second start did not return its stored text (%v).", err)
	}
	write("The role could not be read", func(ctx context.Context, tx *store.Tx) error {
		role, found, err := roles.RoleOf(ctx, tx, "agent-1")
		if err == nil && (!found || role != webv1.AgentRole_AGENT_ROLE_REVIEWER) {
			t.Errorf("The stored role is %v, want the reviewer of the latest start.", role)
		}
		return err
	})
}
