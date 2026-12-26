package testruns

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Only an authenticated import lead can record a failed attempt or explicitly
// defer that attempt. Lock the same row as importBaseline, so a late report
// can never displace a real run or grant permission to run tests.
func baselinePreparation(ctx context.Context, tx *store.Tx, machine string, req *link.CallToolRequest) (*link.CallToolResponse, error) {
	denied := refuse(link.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "Only the active import lead can defer a failed baseline on the authorized baseline commit.")
	tests := req.GetRunTests()
	commit := req.GetDeferImportBaseline().GetCommit()
	reason := ""
	if tests != nil {
		if tests.Source != nil || tests.Scope != link.TestScope_TEST_SCOPE_ALL {
			return nil, denied
		}
		commit = tests.GetCommit()
		switch tests.SourcePreparationFailure {
		case "too_large":
			reason = "The packed source exceeds 256 MiB."
		case "unreadable":
			reason = "The runner could not read the source."
		case "upload_failed":
			reason = "The runner could not upload the source."
		default:
			return nil, denied
		}
	}
	if commit == "" {
		return nil, denied
	}
	var project, failed, extras, definition string
	var deferred bool
	err := tx.QueryRow(ctx, `SELECT o.project_id,o.failed_baseline_commit,o.baseline_deferred,p.import_extras,o.test_definition FROM import_options o
        JOIN projects p ON p.id=o.project_id JOIN agents a ON a.id=p.lead_agent_id AND a.project_id=p.id
        WHERE a.id=$1 AND p.machine_id=$2 AND a.machine_id=$2 AND coalesce(nullif(o.baseline_commit,''),p.import_start_commit)=$3
          AND p.import_request_id IS NOT NULL AND NOT p.archived AND NOT p.deleted
          AND o.testing='baseline' AND o.run_id='' AND NOT o.promoted FOR UPDATE OF o`,
		req.AgentId, machine, commit).Scan(&project, &failed, &deferred, &extras, &definition)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, denied
	}
	if err != nil {
		return nil, err
	}
	if deferred || tests == nil && failed != commit || tests != nil && !matchingBaseline(extras, tests.Suites, definition) {
		return nil, denied
	}

	detail := "Baseline " + commit + " · not run · "
	var result link.CallToolResponse
	if tests != nil {
		detail += reason
		// Return a refusal as data, so the tool savepoint commits this evidence.
		result.Result = &link.CallToolResponse_Refusal{Refusal: &link.ToolRefusal{Kind: link.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, Sentence: reason + " No tests ran. Retry after recovery or use defer_import_baseline with the original commit to leave the baseline pending for a later import."}}
	} else {
		detail += "Deferred to a later import."
		result.Result = &link.CallToolResponse_DeferImportBaseline{DeferImportBaseline: &link.DeferImportBaselineResult{}}
	}
	if _, err = tx.Exec(ctx, "UPDATE import_options SET failed_baseline_commit=$2,baseline_deferred=$3 WHERE project_id=$1", project, commit, tests == nil); err != nil {
		return nil, err
	}
	var old string
	if err = tx.QueryRow(ctx, "SELECT detail FROM import_discovery WHERE project_id=$1 AND part='tests' FOR UPDATE", project).Scan(&old); err != nil {
		return nil, err
	}
	if !strings.Contains(old, detail) {
		if _, err = tx.Exec(ctx, "UPDATE import_discovery SET detail=detail || $2 WHERE project_id=$1 AND part='tests'", project, "\n"+detail); err != nil {
			return nil, err
		}
	}
	return &result, tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}
