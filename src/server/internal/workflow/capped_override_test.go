package workflow_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestCappedOverrideAfterTheUpgrade upgrades a repository's own workflow that was saved twice with a
// lead's cap of points that was not zero, before the owner's decision of 2026-12-06 (issue 1635).
// Its file and its two version files still hold the cap; migration 4 removed it from the record.
// After the upgrade the latest version and the older one open, and a save from the editor writes
// version 3 without the cap: a file that differs from the record only by the removed setting is not
// a change by hand.
func TestCappedOverrideAfterTheUpgrade(t *testing.T) {
	t.Parallel()
	first := withSetting(t, named("Capped loop"), "lead_cap_points", 4)
	second := withSetting(t, named("Capped loop, second"), "lead_cap_points", 6)
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	f := newUpgradedOverridesFixture(t, "workflow_capped_override", "0004_", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO workflow_overrides (scope, repository_id, version, body, saved_at, save_id)
VALUES ('repository', $1, 2, $2, $3, 'old-save')`, repoOne, second, at); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO workflow_override_versions (scope, repository_id, version, saved_at)
VALUES ('repository', $1, 1, $2), ('repository', $1, 2, $2)`, repoOne, at)
		return err
	})
	f.machine.set(func(m *fakeMachine) {
		m.files[checkoutPath+"/.lgtm/build-loop.json"] = second
		m.files[checkoutPath+"/.lgtm/versions/build-loop.1.json"] = first
		m.files[checkoutPath+"/.lgtm/versions/build-loop.2.json"] = second
	})
	repository := webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY

	if e := f.effective(t, "p1"); e.Source != webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY || e.Workflow.GetName() != "Capped loop, second" {
		t.Errorf("The repository's project used %v %q, want the repository's own workflow.", e.Source, e.Workflow.GetName())
	}
	latest, err := f.definition(t, repository, repoOne, nil)
	if err != nil || latest.GetVersion() != 2 || latest.GetWorkflow().GetName() != "Capped loop, second" {
		t.Errorf("The latest version opened as %d %q (%v), want version 2.", latest.GetVersion(), latest.GetWorkflow().GetName(), err)
	}
	one := uint32(1)
	older, err := f.definition(t, repository, repoOne, &one)
	if err != nil || older.GetVersion() != 1 || older.GetWorkflow().GetName() != "Capped loop" {
		t.Errorf("Version 1 opened as %d %q (%v), want the first save.", older.GetVersion(), older.GetWorkflow().GetName(), err)
	}

	version, err := f.save(t, repository, repoOne, 2, named("Edited after the upgrade"))
	if err != nil || version != 3 {
		t.Fatalf("A save after the upgrade got version %d (%v), want 3.", version, err)
	}
	body, ok := f.machine.file(checkoutPath + "/.lgtm/build-loop.json")
	if !ok || !strings.Contains(string(body), "Edited after the upgrade") || strings.Contains(string(body), "lead_cap_points") {
		t.Errorf("The file after the save is %q, want the edit without the cap.", body)
	}

	// A file that the owner changed by hand is still not overwritten.
	f.machine.set(func(m *fakeMachine) {
		m.files[checkoutPath+"/.lgtm/build-loop.json"] = withSetting(t, named("Changed by hand"), "lead_cap_points", 6)
	})
	_, err = f.save(t, repository, repoOne, 3, named("Another edit"))
	wantRefusal(t, "A save over a file changed by hand", err, connect.CodeAborted, "The workflow changed since you opened it.")
}
