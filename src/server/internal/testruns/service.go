package testruns

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// lowerUUID matches the identifiers that the server makes.
var lowerUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// The sizes of the lists of GetTestRun and ListTestResults.
const (
	notableLimit    = 200
	slowestLimit    = 20
	defaultPageSize = 200
	largestPageSize = 1000
)

// GetTestRun reads one run with its failed, over-budget and slowest results.
func (p *Part) GetTestRun(ctx context.Context, req *connect.Request[lgtmv1.GetTestRunRequest]) (*connect.Response[lgtmv1.GetTestRunResponse], error) {
	id := req.Msg.GetRunId()
	if !lowerUUID.MatchString(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	response := &lgtmv1.GetTestRunResponse{}
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		runs, err := readRuns(ctx, tx, runFilter{runID: id, limit: 1})
		if err != nil {
			return err
		}
		if len(runs) == 0 {
			return errNoRun
		}
		response.Run = runs[0]
		var gaps []byte
		if err := tx.QueryRow(ctx, "SELECT index_gaps FROM test_runs WHERE id = $1", id).Scan(&gaps); err != nil {
			return err
		}
		if len(gaps) > 0 {
			response.Gaps = &lgtmv1.TestIndexGaps{}
			if err := proto.Unmarshal(gaps, response.Gaps); err != nil {
				return err
			}
		}
		if response.Failed, err = readResults(ctx, tx, id, "outcome = ANY($2)", "suite_key, os, item", notableLimit, 0); err != nil {
			return err
		}
		if response.OverBudget, err = readResults(ctx, tx, id, "duration_ms > budget_ms", "duration_ms DESC, item", notableLimit, 0); err != nil {
			return err
		}
		response.Slowest, err = readResults(ctx, tx, id, "true", "duration_ms DESC, item", slowestLimit, 0)
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}

// ListTestResults reads a page of the results of a run, in the order of suite, system and item.
// The page token names the last result of the page before, so a result that arrives between two reads
// moves no other result to another page.
func (p *Part) ListTestResults(ctx context.Context, req *connect.Request[lgtmv1.ListTestResultsRequest]) (*connect.Response[lgtmv1.ListTestResultsResponse], error) {
	id := req.Msg.GetRunId()
	if !lowerUUID.MatchString(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	size := int(req.Msg.GetPageSize())
	switch {
	case size == 0:
		size = defaultPageSize
	case size > largestPageSize:
		size = largestPageSize
	}
	where, after := "true", []any(nil)
	if token := req.Msg.GetPageToken(); token != "" {
		var last [3]string
		data, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || json.Unmarshal(data, &last) != nil || strings.ContainsRune(strings.Join(last[:], ""), 0) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidPage)
		}
		where, after = "(r.suite_key, r.os, r.item) > ($5, $6, $7)", []any{last[0], last[1], last[2]}
	}
	response := &lgtmv1.ListTestResultsResponse{}
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM test_runs WHERE id = $1 AND class <> 'mutation')`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return errNoRun
		}
		results, err := readResults(ctx, tx, id, where, "r.suite_key, r.os, r.item", size+1, 0, after...)
		if err != nil {
			return err
		}
		if len(results) > size {
			results = results[:size]
			last := results[size-1]
			token, err := json.Marshal([3]string{last.GetSuiteKey(), last.GetOs(), last.GetItem()})
			if err != nil {
				return err
			}
			response.NextPageToken = base64.RawURLEncoding.EncodeToString(token)
		}
		response.Results = results
		return nil
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}

// readResults reads results of a run that match a fixed condition. The condition and the order
// are constants of this package, never input. The condition names its own arguments from $5 on.
func readResults(ctx context.Context, q machines.Querier, runID, where, order string, limit, offset int, args ...any) ([]*lgtmv1.TestResult, error) {
	rows, err := q.Query(ctx, `
SELECT r.suite_key, r.os, r.item, r.outcome, r.duration_ms, r.budget_ms, l.test_budget_ms, r.output, r.machine_id
FROM test_results r JOIN test_legs l USING (run_id, suite_key, os)
WHERE r.run_id = $1 AND (`+where+`) AND $2::integer[] IS NOT NULL
ORDER BY `+order+` LIMIT $3 OFFSET $4`, append([]any{runID, failedOutcomes, limit, offset}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := []*lgtmv1.TestResult{}
	for rows.Next() {
		result := &lgtmv1.TestResult{}
		var outcome, duration, budget, testBudget int32
		if err := rows.Scan(&result.SuiteKey, &result.Os, &result.Item, &outcome, &duration, &budget, &testBudget,
			&result.Output, &result.RunnerId); err != nil {
			return nil, err
		}
		result.Outcome = lgtmv1.TestResultOutcome(outcome)
		result.DurationMilliseconds = uint32(duration)
		if budget != testBudget {
			value := uint32(budget)
			result.BudgetMilliseconds = &value
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

// StopTestRun stops a run: a queued job ends at once, and a runner that holds a job hears StopTestJob
// from the loop. A run that has ended stays as it is.
func (p *Part) StopTestRun(ctx context.Context, req *connect.Request[lgtmv1.StopTestRunRequest]) (*connect.Response[lgtmv1.StopTestRunResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	id := req.Msg.GetRunId()
	if !lowerUUID.MatchString(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	_, err = p.store.WriteOnce(ctx, receipt(key, lgtmv1connect.TestServiceStopTestRunProcedure, id), func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return []byte{}, p.stopRun(ctx, tx, id, "")
	})
	if err != nil {
		return nil, publicError(err)
	}
	p.kick()
	return connect.NewResponse(&lgtmv1.StopTestRunResponse{}), nil
}

// stopRun ends the queued jobs of a run and asks the runners to stop the others. reason is why the server
// itself stops it, and empty for the owner, who does not see the runs of a proof.
func (p *Part) stopRun(ctx context.Context, tx *store.Tx, runID, reason string) error {
	var open bool
	err := tx.QueryRow(ctx, `SELECT finished_at IS NULL FROM test_runs WHERE id = $1 AND (class <> 'mutation' OR $2 <> '') FOR UPDATE`, runID, reason).Scan(&open)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNoRun
	}
	if err != nil || !open {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE test_runs SET selection_error = $2 WHERE id = $1 AND $2 <> ''", runID, reason); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE test_jobs SET stop_requested = true WHERE run_id = $1 AND state = 'sent'`, runID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE test_jobs SET state = 'stopped', ended_at = clock_timestamp() WHERE run_id = $1 AND state = 'queued'`, runID); err != nil {
		return err
	}
	var packingRepository string
	err = tx.QueryRow(ctx, `
UPDATE test_runs SET state = 'stopped', finished_at = clock_timestamp(), started_at = created_at, waits_for = '', packing_machine_id = NULL
WHERE id = $1 AND packing_machine_id IS NOT NULL RETURNING repository_id`, runID).Scan(&packingRepository)
	if err == nil {
		if err := p.compareCompletedRun(ctx, tx, runID, packingRepository, legStopped); err != nil {
			return err
		}
		return recordRun(tx, packingRepository, runID)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	type openLeg struct {
		SuiteKey, OS string
		Held         bool
	}
	rows, err := tx.Query(ctx, `
SELECT l.suite_key, l.os, EXISTS (SELECT FROM test_jobs j WHERE j.run_id = l.run_id AND j.suite_key = l.suite_key
                                  AND j.os = l.os AND j.state = 'sent')
FROM test_legs l WHERE l.run_id = $1 AND l.state IN ('waiting', 'listing', 'running') ORDER BY l.position`, runID)
	if err != nil {
		return err
	}
	legs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[openLeg])
	if err != nil {
		return err
	}
	for _, leg := range legs {
		if leg.Held {
			continue
		}
		if err := p.endLeg(ctx, tx, runID, leg.SuiteKey, leg.OS, legStopped, nil); err != nil {
			return err
		}
	}
	var repositoryID string
	if err := tx.QueryRow(ctx, `SELECT repository_id FROM test_runs WHERE id = $1`, runID).Scan(&repositoryID); err != nil {
		return err
	}
	return recordRun(tx, repositoryID, runID)
}

// GetTestSettings reads the effective definition, the open proposals and the budgets of a
// repository. A suite without a budget of its own shows the default.
func (p *Part) GetTestSettings(ctx context.Context, req *connect.Request[lgtmv1.GetTestSettingsRequest]) (*connect.Response[lgtmv1.GetTestSettingsResponse], error) {
	if !validPlace(req.Msg.GetRepositoryId(), req.Msg.GetProjectId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	response := &lgtmv1.GetTestSettingsResponse{FullRun: "request"}
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		repositoryID, err := placeOf(ctx, tx, req.Msg.GetRepositoryId(), req.Msg.GetProjectId())
		if err != nil {
			return err
		}
		effective, found, err := readApproved(ctx, tx, repositoryID)
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
SELECT count(*) FROM test_base_merges m JOIN repositories r ON r.id = m.repository_id
LEFT JOIN test_full_progress p ON p.repository_id = r.id AND p.branch = r.main_branch
WHERE r.id = $1 AND m.branch = r.main_branch AND (p.through_at IS NULL OR m.merged_at > p.through_at)`, repositoryID).
			Scan(&response.MergesSincePass); err != nil {
			return err
		}
		source := lgtmv1.TestDefinitionSource_TEST_DEFINITION_SOURCE_FILE
		if !found {
			effective, found, err = readRecordedPreset(ctx, tx, repositoryID)
			if err != nil {
				return err
			}
			source = lgtmv1.TestDefinitionSource_TEST_DEFINITION_SOURCE_PRESET
		}
		var keys []string
		byKey := map[string]Suite{}
		if found {
			response.Definition = &effective.Text
			response.Source = source
			response.DefinitionSha256 = hexText(effective.SHA256)
			if definition, err := ParseDefinition(effective.Text); err == nil {
				response.FullRun = definition.FullRun
				response.IntervalHours = uint32(definition.IntervalHours)
				runners, err := p.readRunners(ctx, tx)
				if err != nil {
					return err
				}
				for _, suite := range definition.Suites {
					keys = append(keys, suite.Key)
					byKey[suite.Key] = suite
					for _, os := range suite.OS {
						unmet := closestUnmet(suite, os, runners)
						if len(unmet) == 0 {
							continue
						}
						pending := &lgtmv1.TestPending{SuiteKey: suite.Key, Os: os}
						for _, n := range unmet {
							pending.Needs = append(pending.Needs, &lgtmv1.TestNeed{Kind: lgtmv1.TestNeedKind(n.Kind), Value: n.Value})
						}
						response.Pending = append(response.Pending, pending)
					}
				}
			}
		}
		if response.Proposals, err = readProposals(ctx, tx, repositoryID, ""); err != nil {
			return err
		}
		stored, err := collectStrings(ctx, tx, `SELECT suite_key FROM test_budgets WHERE repository_id = $1 ORDER BY suite_key`, repositoryID)
		if err != nil {
			return err
		}
		for _, key := range stored {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
		for _, key := range keys {
			suite := byKey[key]
			suite.Key = key
			budget, err := readBudget(ctx, tx, repositoryID, suite)
			if err != nil {
				return err
			}
			response.Budgets = append(response.Budgets, budget.project(key))
		}
		return nil
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}

// validPlace checks that a request names a repository, or a project alone.
func validPlace(repositoryID, projectID string) bool {
	if repositoryID != "" {
		return lowerUUID.MatchString(repositoryID)
	}
	return lowerUUID.MatchString(projectID)
}

// placeOf returns the repository that the tests of a request belong to. A project without a
// repository is named by itself, and its tests belong to the row of its private folder.
func placeOf(ctx context.Context, q machines.Querier, repositoryID, projectID string) (string, error) {
	if repositoryID != "" {
		return repositoryID, checkRepository(ctx, q, repositoryID)
	}
	err := q.QueryRow(ctx, `
SELECT r.id FROM projects p JOIN repositories r ON r.id = p.repository_id WHERE p.id = $1 AND r.scratch AND NOT p.deleted`, projectID).Scan(&repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNoRepository
	}
	return repositoryID, err
}

func checkRepository(ctx context.Context, q machines.Querier, repositoryID string) error {
	var exists bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT FROM repositories WHERE id = $1)`, repositoryID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return errNoRepository
	}
	return nil
}

// readProposals reads the open proposals of a repository, or one open proposal by its identifier.
func readProposals(ctx context.Context, q machines.Querier, repositoryID, id string) ([]*lgtmv1.TestProposal, error) {
	rows, err := q.Query(ctx, `
SELECT t.id, t.definition, t.sha256, t.error, t.seen_at, t.run_id
FROM test_proposals t
WHERE t.decision IS NULL AND ($1 = '' OR t.repository_id = $1) AND ($2 = '' OR t.id = $2)
ORDER BY t.seen_at, t.id`, repositoryID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	proposals := []*lgtmv1.TestProposal{}
	for rows.Next() {
		proposal := &lgtmv1.TestProposal{}
		var digest []byte
		var seen time.Time
		if err := rows.Scan(&proposal.Id, &proposal.Definition, &digest, &proposal.Error, &seen, &proposal.RunId); err != nil {
			return nil, err
		}
		proposal.Sha256 = hexText(digest)
		proposal.SeenAt = timestamppb.New(seen)
		proposals = append(proposals, proposal)
	}
	return proposals, rows.Err()
}

// DecideTestProposal approves or rejects a proposal. An approved proposal becomes the definition
// that later runs use. A proposal with an error can only be rejected.
func (p *Part) DecideTestProposal(ctx context.Context, req *connect.Request[lgtmv1.DecideTestProposalRequest]) (*connect.Response[lgtmv1.DecideTestProposalResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	id := req.Msg.GetProposalId()
	if !lowerUUID.MatchString(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	approve := req.Msg.GetApprove()
	write := receipt(key, lgtmv1connect.TestServiceDecideTestProposalProcedure, id, strconv.FormatBool(approve))
	_, err = p.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		var repositoryID, definition string
		var digest []byte
		var problem, decision *string
		// Serialize decisions with agent runs, before locking a proposal row.
		if err := tx.QueryRow(ctx, "SELECT repository_id FROM test_proposals WHERE id=$1", id).Scan(&repositoryID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, errNoProposal
			}
			return nil, err
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-test-runs:' || $1::text, 0))", repositoryID); err != nil {
			return nil, err
		}
		err := tx.QueryRow(ctx, `
SELECT repository_id, definition, sha256, error, decision FROM test_proposals WHERE id = $1 FOR UPDATE`, id).Scan(
			&repositoryID, &definition, &digest, &problem, &decision)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNoProposal
		}
		if err != nil {
			return nil, err
		}
		if decision != nil {
			return nil, errProposalClosed
		}
		outcome := "rejected"
		if approve {
			if sum := sha256.Sum256([]byte(definition)); problem != nil || !slices.Equal(sum[:], digest) {
				return nil, errProposalError
			}
			if _, err := ParseDefinition(definition); err != nil {
				return nil, errProposalError
			}
			outcome = "approved"
			if _, err := tx.Exec(ctx, `
INSERT INTO test_definitions (repository_id, definition, sha256) VALUES ($1, $2, $3)
ON CONFLICT (repository_id) DO UPDATE SET definition = EXCLUDED.definition, sha256 = EXCLUDED.sha256,
    approved_at = clock_timestamp()`, repositoryID, definition, digest); err != nil {
				return nil, err
			}
		}
		if _, err := tx.Exec(ctx, `
UPDATE test_proposals SET decision = $2, decided_at = clock_timestamp() WHERE id = $1`, id, outcome); err != nil {
			return nil, err
		}
		if approve {
			if err := refreshAdditions(ctx, tx, repositoryID, definition, id); err != nil {
				return nil, err
			}
		}
		rows, err := tx.Query(ctx, `DELETE FROM test_agent_waits WHERE proposal_id=$1 RETURNING agent_id`, id)
		if err != nil {
			return nil, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		if p.notice != nil {
			message := "The owner rejected the proposed test settings. Do not retry unchanged."
			if approve {
				message = "The owner approved the requested test settings. Check for an existing run before retrying run_tests."
			}
			for _, agent := range ids {
				if err := p.notice(ctx, tx, "", agent, message); err != nil {
					return nil, err
				}
			}
		}
		return []byte{}, tx.Record(store.ChangeRef{Topic: bellTopic, Key: id, Change: store.Removed})
	})
	if err != nil {
		return nil, publicError(err)
	}
	p.kick()
	return connect.NewResponse(&lgtmv1.DecideTestProposalResponse{}), nil
}

// SetTestBudgets replaces the budgets of one suite of a repository.
func (p *Part) SetTestBudgets(ctx context.Context, req *connect.Request[lgtmv1.SetTestBudgetsRequest]) (*connect.Response[lgtmv1.SetTestBudgetsResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	if !validPlace(req.Msg.GetRepositoryId(), req.Msg.GetProjectId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	budget := req.Msg.GetBudget()
	if !validBudget(budget) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidBudget)
	}
	fields := []string{req.Msg.GetRepositoryId() + req.Msg.GetProjectId(), budget.GetSuiteKey(), strconv.FormatUint(uint64(budget.GetTestBudgetSeconds()), 10)}
	if budget.SuiteBudgetSeconds != nil {
		fields = append(fields, "+"+strconv.FormatUint(uint64(budget.GetSuiteBudgetSeconds()), 10))
	} else {
		fields = append(fields, "-")
	}
	for _, exception := range budget.GetExceptions() {
		fields = append(fields, exception.GetItem(), strconv.FormatUint(uint64(exception.GetBudgetSeconds()), 10))
	}
	_, err = p.store.WriteOnce(ctx, receipt(key, lgtmv1connect.TestServiceSetTestBudgetsProcedure, fields...), func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		repositoryID, err := placeOf(ctx, tx, req.Msg.GetRepositoryId(), req.Msg.GetProjectId())
		if err != nil {
			return nil, err
		}
		return []byte{}, writeBudget(ctx, tx, repositoryID, budget)
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.SetTestBudgetsResponse{}), nil
}

func requestKey(header http.Header) (string, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	return keys[0], nil
}

// receipt describes a keyed change of the owner. Its fingerprint holds the digest of the named
// fields, so that a long list of exceptions stays small.
func receipt(key, procedure string, fields ...string) store.Request {
	digest := sha256.New()
	for _, field := range fields {
		digest.Write(binary.BigEndian.AppendUint64(nil, uint64(len(field))))
		digest.Write([]byte(field))
	}
	const version = 1
	return store.Request{
		Key: key, Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: digest.Sum(nil)},
	}
}
