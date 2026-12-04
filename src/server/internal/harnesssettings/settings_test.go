package harnesssettings

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

func TestCheckSettings(t *testing.T) {
	settings := &webv1.HarnessSettings{
		LeadHarness: proto.String("codex"), LeadModelId: proto.String("named"),
		Harnesses: []*webv1.HarnessDefault{{Harness: "codex", EffortId: proto.String("high")}},
	}
	got, err := checkSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.GetHarnesses()) != 4 || got.GetLeadModelId() != "named" {
		t.Fatalf("The defaults are incomplete: %v.", got)
	}
	for _, row := range got.GetHarnesses() {
		if row.GetRunMode() != webv1.RunMode_RUN_MODE_ACP {
			t.Fatalf("The default run mode of %s is %v.", row.GetHarness(), row.GetRunMode())
		}
		if row.GetHarness() == "codex" && row.GetEffortId() != "high" {
			t.Fatalf("The Codex effort was lost: %v.", row)
		}
	}
	settings.Harnesses[0].RunMode = webv1.RunMode_RUN_MODE_INTERACTIVE
	if _, err := checkSettings(settings); connect.CodeOf(err) != connect.CodeFailedPrecondition || err.Error() != "failed_precondition: Interactive is not available for this harness." {
		t.Fatalf("Saving Interactive for unproven Codex returned %v.", err)
	}
}

func TestModelDecisionKeepsTheActiveRowUntilApproval(t *testing.T) {
	db := migrated.NewStore(t, "harness_model_decision")
	write := func(run func(context.Context, *store.Tx) error) {
		t.Helper()
		if err := db.Write(t.Context(), run); err != nil {
			t.Fatal(err)
		}
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE TABLE projects (id text PRIMARY KEY);
CREATE TABLE agents (id text PRIMARY KEY, machine_id text);
CREATE TABLE agent_waiting_notices (machine_id text, lead_id text, origin text, text text);
INSERT INTO projects VALUES ('first'), ('second');
INSERT INTO agents VALUES ('lead', 'machine');`)
		return err
	})
	if err := db.Migrate(t.Context(), Migrations()); err != nil {
		t.Fatal(err)
	}
	service := New(Options{Store: db})
	row := func(model string) *webv1.ModelRow {
		return &webv1.ModelRow{Harness: "claude", Role: "builder", Complexity: "medium", Choices: []*webv1.ModelChoice{{ModelId: model}}}
	}
	read := func(project, want string, revision uint64) *webv1.ModelTable {
		t.Helper()
		var table *webv1.ModelTable
		err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			table, err = selection.ModelTable(ctx, tx, project)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if table.GetRevision() != revision {
			t.Fatalf("The revision of %q is %d, want %d.", project, table.GetRevision(), revision)
		}
		for _, effective := range table.GetEffective() {
			if effective.GetHarness() == "claude" && effective.GetRole() == "builder" && effective.GetComplexity() == "medium" {
				if effective.GetChoices()[0].GetModelId() != want {
					t.Fatalf("The effective row of %q is %v, want %q.", project, effective, want)
				}
				return table
			}
		}
		t.Fatalf("The effective row of %q is missing.", project)
		return nil
	}
	save := func(key string, project *string, revision uint64, row *webv1.ModelRow) error {
		req := connect.NewRequest(&webv1.SaveModelRowRequest{ProjectId: project, BaseRevision: revision, Row: row})
		req.Header().Set(store.RequestKeyHeader, key)
		_, err := service.SaveModelRow(t.Context(), req)
		return err
	}
	if err := save("global", nil, 0, row("global")); err != nil {
		t.Fatal(err)
	}
	if err := save("stale", proto.String("first"), 0, row("stale")); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("An edit from before the global change got %v.", err)
	}
	if err := save("project", proto.String("first"), 1, row("current")); err != nil {
		t.Fatal(err)
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		return selection.ProposeModelRow(ctx, tx, "first", "lead", row("proposed"))
	})
	before := read("first", "current", 3)
	if len(before.GetOverrides()) != 2 || !before.GetOverrides()[1].GetProposed() {
		t.Fatalf("The pending proposal did not appear alongside the active row: %v.", before.GetOverrides())
	}
	read("second", "global", 1)

	approve := connect.NewRequest(&webv1.ApproveModelRowRequest{ProjectId: "first", Harness: "claude", Role: "builder", Complexity: "medium"})
	approve.Header().Set(store.RequestKeyHeader, "approve")
	for range 2 {
		if _, err := service.ApproveModelRow(t.Context(), approve); err != nil {
			t.Fatal(err)
		}
	}
	read("first", "proposed", 4)
	write(func(ctx context.Context, tx *store.Tx) error {
		return selection.ProposeModelRow(ctx, tx, "first", "lead", row("refused"))
	})
	refuse := connect.NewRequest(&webv1.RefuseModelRowRequest{ProjectId: "first", Harness: "claude", Role: "builder", Complexity: "medium"})
	refuse.Header().Set(store.RequestKeyHeader, "refuse")
	if _, err := service.RefuseModelRow(t.Context(), refuse); err != nil {
		t.Fatal(err)
	}
	read("first", "proposed", 6)
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var count int
		err := tx.QueryRow(ctx, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id = 'lead' AND origin = 'lgtm_studio'").Scan(&count)
		if err == nil && count != 2 {
			t.Errorf("The lead received %d queued notices, want 2.", count)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	reset := row("")
	reset.Choices = nil
	if err := save("reset", proto.String("first"), 6, reset); err != nil {
		t.Fatal(err)
	}
	read("first", "global", 7)
}
