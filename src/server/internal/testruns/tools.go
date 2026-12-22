package testruns

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// IsTool reports whether a call is run_tests or read_test_run.
func IsTool(req *linkv1.CallToolRequest) bool {
	switch req.GetTool().(type) {
	case *linkv1.CallToolRequest_RunTests, *linkv1.CallToolRequest_ReadTestRun, *linkv1.CallToolRequest_DeferImportBaseline:
		return true
	}
	return false
}

// CallTool answers run_tests and read_test_run in Link's write of the caller's machine. The caller
// checked that the agent is a working agent of the machine. A broken rule is a *Refusal.
func (p *Part) CallTool(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	switch tool := req.GetTool().(type) {
	case *linkv1.CallToolRequest_DeferImportBaseline:
		return baselinePreparation(ctx, tx, machineID, req)
	case *linkv1.CallToolRequest_RunTests:
		if tool.RunTests.GetSourcePreparationFailure() != "" {
			return baselinePreparation(ctx, tx, machineID, req)
		}
		result, err := p.RunTests(ctx, tx, machineID, req.GetAgentId(), req.GetStartId(), tool.RunTests)
		// A first submission proposes a definition even though it cannot start
		// a run. Return the refusal as a completed tool response so the team's
		// savepoint commits the proposal and the owner notification together.
		var refusal *Refusal
		if errors.As(err, &refusal) && refusal.Kind == linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TEST_DEFINITION &&
			tool.RunTests.GetSource() != nil && tool.RunTests.GetSource().Definition != nil {
			return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{
				Refusal: &linkv1.ToolRefusal{Kind: refusal.Kind, Sentence: refusal.Sentence},
			}}, nil
		}
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RunTests{RunTests: result}}, nil
	case *linkv1.CallToolRequest_ReadTestRun:
		result, err := p.ReadTestRun(ctx, tx, req.GetAgentId(), tool.ReadTestRun)
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadTestRun{ReadTestRun: result}}, nil
	}
	return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The tool is not a tool of tests.")
}

// ReadTestRun returns the account of a run of the agent's repository.
func (p *Part) ReadTestRun(ctx context.Context, tx *store.Tx, agentID string, req *linkv1.ReadTestRunRequest) (*linkv1.ReadTestRunResult, error) {
	unknown := refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_TEST_RUN, "No test run of this repository has that identifier.")
	id, page, paged := strings.Cut(req.GetRunId(), failurePageMarker)
	if !lowerUUID.MatchString(id) {
		return nil, unknown
	}
	var visible bool
	err := tx.QueryRow(ctx, `
SELECT true FROM test_runs r JOIN projects p ON p.repository_id = r.repository_id JOIN agents a ON a.project_id = p.id
WHERE r.id = $1 AND r.class <> 'mutation' AND a.id = $2
  AND (p.import_request_id IS NULL OR (p.lead_agent_id = a.id AND a.role = 'lead'))`, id, agentID).Scan(&visible)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, unknown
	}
	if err != nil {
		return nil, err
	}
	var text string
	if paged {
		offset, parseErr := strconv.ParseUint(page, 10, 31)
		if parseErr != nil || strconv.FormatUint(offset, 10) != page {
			return nil, unknown
		}
		text, err = failurePage(ctx, tx, id, int(offset))
		if err == nil && text == "" {
			return nil, unknown
		}
	} else {
		text, err = runAccount(ctx, tx, id, false)
	}
	if err != nil {
		return nil, err
	}
	return &linkv1.ReadTestRunResult{Text: text}, nil
}
