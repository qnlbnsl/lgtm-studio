package testruns

import (
	"context"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportBaselineIsPrivateAndPinned(t *testing.T) {
	f := newFixture(t, "candidate")
	head := strings.Repeat("a", 40)
	data := []byte("candidate")
	if _, err := f.upload(t, f.header(head, data), data); err != nil {
		t.Fatal(err)
	}
	definition := goDefinition
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_deliverables='[\"Verify configured test suites\"]', import_request_id=$2,import_start_commit=$3 WHERE id=$1", f.project, newID(t), head); err != nil {
			return err
		}
		if err := StageImport(ctx, tx, f.project, &definition, nil, nil, ""); err != nil {
			return err
		}
		text, detail, err := StageQuestion(ctx, tx, f.project)
		if err != nil {
			return err
		}
		if text == "" || !strings.Contains(detail, definition) {
			t.Fatal("owner did not see exact definition")
		}
		source := &link.TestSource{TreeId: head, Commit: &head, Definition: &definition}
		req := &link.RunTestsRequest{Source: source, Scope: link.TestScope_TEST_SCOPE_ALL}
		run := func() (*link.RunTestsResult, error) {
			return f.part.RunTests(ctx, tx, f.agentMachine, f.agent, f.start, req)
		}
		if _, err := run(); err == nil {
			t.Fatal("discovery triggered execution")
		}
		if _, err := tx.Exec(ctx, "UPDATE import_options SET testing='baseline' WHERE project_id=$1", f.project); err != nil {
			return err
		}
		stale := definition + " "
		source.Definition = &stale
		if _, err := run(); err == nil {
			t.Fatal("stale settings accepted")
		}
		source.Definition = &definition
		result, err := run()
		if err != nil {
			return err
		}
		again, err := run()
		if err != nil || again.RunId != result.RunId {
			t.Fatal("repeat scheduled a second run", err)
		}
		if _, found, err := readApproved(ctx, tx, f.repository); found || err != nil {
			t.Fatal("changed live settings", err)
		}
		if msg, err := CheckImportSettings(ctx, tx, f.project, &stale, nil); err != nil || msg == "" {
			t.Fatal("missing delivery check", err)
		}
		if msg, err := CheckImportSettings(ctx, tx, f.project, &definition, nil); err != nil || msg != "" {
			t.Fatal(msg, err)
		}
		if pending, err := PendingBaseline(ctx, tx, f.project); err != nil || !pending {
			t.Fatal("unavailable runner not deferred", err)
		}
		if err := PromoteImport(ctx, tx, f.project); err != nil {
			return err
		}
		if d, found, err := readApproved(ctx, tx, f.repository); err != nil || !found || d.Text != definition {
			t.Fatal("promotion lost settings", err)
		}
		return nil
	})
}

func TestImportBaselineOutcomes(t *testing.T) {
	if baselineState("passed", 1, 0, 0, 1, 0) != "not run" ||
		baselineState("failed", 4, 2, 1, 0, 1) != "partial" ||
		baselineState("failed", 4, 2, 1, 1, 0) != "executed" ||
		baselineState("errored", 0, 0, 0, 0, 0) != "not run" ||
		baselineState("passed", 2, 1, 0, 0, 0) != "partial" {
		t.Fatal("baseline coverage misreported")
	}
}
