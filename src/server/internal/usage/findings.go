package usage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The review steps that a guardrail names. A review step is the plan review or the product review
// of one sprint, which the Reviews part keeps as a review series.
const (
	ReviewStepPlan    = "plan_review"
	ReviewStepProduct = "product_review"
)

// findingRounds is the count of completed automated review rounds of one review step at which the
// finding is recorded. proposedMaxRounds is the rounds that its guardrail allows before the lead
// decides, so the lead decides before the third.
const (
	findingRounds     = 3
	proposedMaxRounds = 2
)

// The stored values of UsageFindingState.
const (
	findingOpen      = int16(webv1.UsageFindingState_USAGE_FINDING_STATE_OPEN)
	findingDismissed = int16(webv1.UsageFindingState_USAGE_FINDING_STATE_DISMISSED)
	findingApplied   = int16(webv1.UsageFindingState_USAGE_FINDING_STATE_APPLIED)
)

var (
	errFindingAction   = store.NewDomainError("The action on the finding is not valid.")
	errFindingScope    = store.NewDomainError("Only applying a guardrail takes a scope, and it needs one.")
	errFindingID       = store.NewDomainError("The identifier of the finding is not valid.")
	errFindingDismissd = store.NewDomainError("The finding is dismissed, so its guardrail is not applied.")
	errFindingApplied  = store.NewDomainError("The finding's guardrail is applied, so the finding is not dismissed.")
	errFindingsToken   = store.NewDomainError("The page token does not belong to this list.")
)

// ReviewStep returns the step key of a review series' kind, or empty for another kind.
func ReviewStep(kind linkv1.ReviewSeriesKind) string {
	switch kind {
	case linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PLAN:
		return ReviewStepPlan
	case linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PRODUCT:
		return ReviewStepProduct
	}
	return ""
}

// Querier reads rows. Both a write and a read transaction of the store are one.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ReviewRoundLimit returns the automated review rounds of a review step that the owner's applied
// guardrail allows in a repository, and found false when no rule holds there. A rule of the
// repository wins over the rule of all repositories. The build loop reads it before it opens a
// round: a round beyond the limit waits, and the lead decides. The rule approves nothing and skips
// no review.
func ReviewRoundLimit(ctx context.Context, q Querier, repositoryID, stepKey string) (uint32, bool, error) {
	var limit int32
	err := q.QueryRow(ctx, `
SELECT max_automated_review_rounds FROM usage_review_guardrails
WHERE workflow_step_key = $2 AND (repository_id = $1 OR repository_id = '')
ORDER BY repository_id = '' LIMIT 1`, repositoryID, stepKey).Scan(&limit)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return uint32(limit), true, nil
}

// evidenceTurn is a recorded turn that a finding measures.
type evidenceTurn struct {
	agentID, startID string
	turn             int64
	stageKey         string
	recordedAt       time.Time
}

// RecordReviewRound records the usage finding of a review series after one of its rounds closed,
// in the write that closed the round. The Reviews part calls it. From the third completed automated
// round of the series on, the series has one finding. A round that the owner approved is not
// automated, so a series that an applied guardrail held records no new finding. The first call
// records it as open, and each later call updates its rounds and its evidence, never its state. The
// evidence is the recorded turns of the agents that worked the series' review tasks, from the
// opening of its first round or the addition of its first review task, whichever came first. A
// lead's turns are not part of it.
func RecordReviewRound(ctx context.Context, tx *store.Tx, seriesID string) error {
	var projectID, repositoryID string
	var kind int32
	var sprint int
	err := tx.QueryRow(ctx, `
SELECT s.project_id, s.kind, sp.repository_id, sp.number FROM review_series s JOIN sprints sp ON sp.id = s.sprint_id
WHERE s.id = $1`, seriesID).Scan(&projectID, &kind, &repositoryID, &sprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	step := ReviewStep(linkv1.ReviewSeriesKind(kind))
	if step == "" {
		return nil
	}
	// The review tasks that the lead added before the first round opened joined that round, so the
	// evidence starts at the earlier of the round's opening and the first task's first event.
	var rounds int
	var evidenceFrom *time.Time
	if err := tx.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE NOT approved_by_owner),
    least(min(opened_at), (SELECT min(e.at) FROM task_events e JOIN tasks t ON t.id = e.task_id WHERE t.series_id = $1))
FROM review_rounds WHERE series_id = $1 AND closed_at IS NOT NULL`, seriesID).
		Scan(&rounds, &evidenceFrom); err != nil {
		return err
	}
	if rounds < findingRounds || evidenceFrom == nil {
		return nil
	}
	rows, err := tx.Query(ctx, `
SELECT u.agent_id, u.start_id, u.turn, u.stage_key, u.recorded_at FROM usage_turns u
LEFT JOIN agents a ON a.id = u.agent_id
WHERE u.project_id = $2 AND u.recorded_at >= $3 AND coalesce(a.role, '') NOT IN ('lead', 'team_lead')
  AND u.agent_id IN (
      SELECT e.agent_id FROM task_events e JOIN tasks t ON t.id = e.task_id
      WHERE t.series_id = $1 AND e.agent_id IS NOT NULL
      UNION SELECT t.completed_by_agent_id FROM tasks t WHERE t.series_id = $1 AND t.completed_by_agent_id IS NOT NULL
      UNION SELECT t.holder_agent_id FROM tasks t WHERE t.series_id = $1 AND t.holder_agent_id IS NOT NULL)
ORDER BY u.seq`, seriesID, projectID, *evidenceFrom)
	if err != nil {
		return err
	}
	turns, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (evidenceTurn, error) {
		var e evidenceTurn
		err := row.Scan(&e.agentID, &e.startID, &e.turn, &e.stageKey, &e.recordedAt)
		return e, err
	})
	if err != nil {
		return err
	}
	var now time.Time
	if err := tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&now); err != nil {
		return err
	}
	from, until := *evidenceFrom, now
	for _, e := range turns {
		if !e.recordedAt.Before(until) {
			until = e.recordedAt.Add(time.Microsecond)
		}
	}
	if !from.Before(until) {
		until = from.Add(time.Microsecond)
	}
	kindWords := "plan review"
	if step == ReviewStepProduct {
		kindWords = "product review"
	}
	title := fmt.Sprintf("Sprint %d: %d rounds of the %s", sprint, rounds, kindWords)
	cause := fmt.Sprintf("The %s of sprint %d completed %d automated review rounds, and each round ran its reviewers again.",
		kindWords, sprint, rounds)
	id, err := store.NewID()
	if err != nil {
		return err
	}
	err = tx.QueryRow(ctx, `
INSERT INTO usage_findings (id, series_id, repository_id, project_id, stage_key, workflow_step_key, title, cause,
    completed_review_rounds, proposed_max_rounds, from_at, until_at, state)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
ON CONFLICT (series_id) DO UPDATE SET stage_key = EXCLUDED.stage_key, title = EXCLUDED.title, cause = EXCLUDED.cause,
    completed_review_rounds = EXCLUDED.completed_review_rounds, from_at = EXCLUDED.from_at, until_at = EXCLUDED.until_at
RETURNING id`, id, seriesID, repositoryID, projectID, mainStage(turns), step, title, cause, rounds, proposedMaxRounds,
		from, until, findingOpen).Scan(&id)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM usage_finding_turns WHERE finding_id = $1", id); err != nil {
		return err
	}
	if len(turns) == 0 {
		return nil
	}
	agentIDs, startIDs, numbers := make([]string, len(turns)), make([]string, len(turns)), make([]int64, len(turns))
	for i, e := range turns {
		agentIDs[i], startIDs[i], numbers[i] = e.agentID, e.startID, e.turn
	}
	_, err = tx.Exec(ctx, `
INSERT INTO usage_finding_turns (finding_id, agent_id, start_id, turn)
SELECT $1, a, s, n FROM unnest($2::text[], $3::text[], $4::bigint[]) AS t (a, s, n)
ON CONFLICT DO NOTHING`, id, agentIDs, startIDs, numbers)
	return err
}

// mainStage returns the stage that most of the turns began in, the newer stage on a tie, so that
// the finding's stage filter opens its breakdown. It is empty without turns.
func mainStage(turns []evidenceTurn) string {
	counts := map[string]int{}
	stage, best := "", 0
	for _, e := range turns {
		counts[e.stageKey]++
		if counts[e.stageKey] >= best {
			stage, best = e.stageKey, counts[e.stageKey]
		}
	}
	return stage
}

// findingTurns returns the turns that a finding references, for a drill-down from the finding.
func (s *Service) findingTurns(ctx context.Context, tx *store.ReadTx, findingID string) (*findingScope, error) {
	var found bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM usage_findings WHERE id = $1)", findingID).Scan(&found); err != nil {
		return nil, err
	}
	if !found {
		return nil, errFindingMissing
	}
	rows, err := tx.Query(ctx, `
SELECT agent_id || '/' || start_id || '/' || turn::text FROM usage_finding_turns WHERE finding_id = $1`, findingID)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if keys == nil {
		keys = []string{}
	}
	return &findingScope{turnKeys: keys}, nil
}

// findingsPage is a checked ListUsageFindings request.
type findingsPage struct {
	handled  bool
	pageSize int
	after    *findingsToken
}

// findingsToken is the state of a continued list: the list and the last finding of the page before.
type findingsToken struct {
	Handled bool   `json:"h"`
	At      string `json:"t"`
	ID      string `json:"i"`
}

func checkFindingsRequest(req *webv1.ListUsageFindingsRequest) (findingsPage, error) {
	page := findingsPage{handled: req.GetHandled(), pageSize: int(req.GetPageSize())}
	switch {
	case page.pageSize == 0:
		page.pageSize = defaultPageSize
	case page.pageSize > maxPageSize:
		return findingsPage{}, errUsagePageSize
	}
	if text := req.GetPageToken(); text != "" {
		data, err := base64.RawURLEncoding.DecodeString(text)
		var token findingsToken
		if err != nil || json.Unmarshal(data, &token) != nil || token.Handled != page.handled || token.ID == "" {
			return findingsPage{}, errFindingsToken
		}
		if _, err := time.Parse(time.RFC3339Nano, token.At); err != nil {
			return findingsPage{}, errFindingsToken
		}
		page.after = &token
	}
	return page, nil
}

// ListUsageFindings returns the open findings, or the handled ones, newest first.
func (s *Service) ListUsageFindings(ctx context.Context, req *connect.Request[webv1.ListUsageFindingsRequest]) (*connect.Response[webv1.ListUsageFindingsResponse], error) {
	page, err := checkFindingsRequest(req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	var response *webv1.ListUsageFindingsResponse
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		response, err = listFindings(ctx, tx, page)
		return err
	})
	if err != nil {
		return nil, usageReadError(err)
	}
	return connect.NewResponse(response), nil
}

func listFindings(ctx context.Context, tx *store.ReadTx, page findingsPage) (*webv1.ListUsageFindingsResponse, error) {
	args := []any{page.handled, page.pageSize + 1}
	after := ""
	if page.after != nil {
		at, _ := time.Parse(time.RFC3339Nano, page.after.At)
		args = append(args, at, page.after.ID)
		after = " AND (recorded_at, id) < ($3, $4)"
	}
	rows, err := tx.Query(ctx, `
SELECT id, recorded_at FROM usage_findings WHERE (state <> 1) = $1`+after+`
ORDER BY recorded_at DESC, id DESC LIMIT $2`, args...)
	if err != nil {
		return nil, err
	}
	type listed struct {
		id string
		at time.Time
	}
	ids, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (listed, error) {
		var l listed
		err := row.Scan(&l.id, &l.at)
		return l, err
	})
	if err != nil {
		return nil, err
	}
	response := &webv1.ListUsageFindingsResponse{}
	if len(ids) > page.pageSize {
		ids = ids[:page.pageSize]
		last := ids[len(ids)-1]
		data, _ := json.Marshal(findingsToken{Handled: page.handled, At: last.at.Format(time.RFC3339Nano), ID: last.id})
		response.NextPageToken = base64.RawURLEncoding.EncodeToString(data)
	}
	for _, l := range ids {
		finding, found, err := loadFinding(ctx, tx, l.id)
		if err != nil {
			return nil, err
		}
		if found {
			response.Findings = append(response.Findings, finding)
		}
	}
	return response, nil
}

// loadFinding reads one finding with the recorded usage of its evidence.
func loadFinding(ctx context.Context, tx *store.ReadTx, id string) (*webv1.UsageFinding, bool, error) {
	f := &webv1.UsageFinding{Id: id, Guardrail: &webv1.UsageGuardrail{}}
	var rounds, maxRounds int32
	var state int16
	var from, until time.Time
	err := tx.QueryRow(ctx, `
SELECT repository_id, project_id, stage_key, title, cause, completed_review_rounds, from_at, until_at, state,
    workflow_step_key, proposed_max_rounds
FROM usage_findings WHERE id = $1`, id).Scan(&f.RepositoryId, &f.ProjectId, &f.StageKey, &f.Title, &f.Cause, &rounds,
		&from, &until, &state, &f.Guardrail.WorkflowStepKey, &maxRounds)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	f.CompletedReviewRounds, f.Guardrail.MaxAutomatedReviewRounds = uint32(rounds), uint32(maxRounds)
	f.From, f.Until, f.State = timestamppb.New(from), timestamppb.New(until), webv1.UsageFindingState(state)
	f.Amount, err = readAmount(ctx, tx, `(agent_id, start_id, turn) IN (
    SELECT agent_id, start_id, turn FROM usage_finding_turns WHERE finding_id = $1)`, id)
	if err != nil {
		return nil, false, err
	}
	return f, true, nil
}

// checkAction checks an owner's action on a finding before the write.
func checkAction(req *webv1.ActOnUsageFindingRequest) error {
	id := req.GetFindingId()
	if id == "" || len(id) > 128 || !utf8.ValidString(id) || strings.ContainsFunc(id, func(r rune) bool { return r < 0x21 || r == 0x7f }) {
		return errFindingID
	}
	switch req.GetAction() {
	case webv1.UsageFindingAction_USAGE_FINDING_ACTION_APPLY:
		if scope := req.GetScope(); scope != webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_REPOSITORY &&
			scope != webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_ALL_REPOSITORIES {
			return errFindingScope
		}
	case webv1.UsageFindingAction_USAGE_FINDING_ACTION_DISMISS, webv1.UsageFindingAction_USAGE_FINDING_ACTION_REOPEN:
		if req.GetScope() != webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_UNSPECIFIED {
			return errFindingScope
		}
	default:
		return errFindingAction
	}
	return nil
}

// ActOnUsageFinding applies a finding's guardrail to its repository or to all repositories,
// dismisses the finding, or reopens it. The rule and the finding's state change in one write. A
// retry with the same request key changes nothing. Repeating an action on a finding that is in its
// state already changes nothing, so reapplying the same rule is idempotent.
func (s *Service) ActOnUsageFinding(ctx context.Context, req *connect.Request[webv1.ActOnUsageFindingRequest]) (*connect.Response[webv1.ActOnUsageFindingResponse], error) {
	if err := checkAction(req.Msg); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	fingerprint, err := proto.MarshalOptions{Deterministic: true}.Marshal(req.Msg)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errFindingAction)
	}
	const version = 1
	receipt := store.Request{
		Key: keys[0], Caller: "owner", Procedure: lgtmv1connect.UsageServiceActOnUsageFindingProcedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
	_, err = s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return nil, actOnFinding(ctx, tx, req.Msg)
	})
	if err != nil {
		return nil, findingWriteError(err)
	}
	var finding *webv1.UsageFinding
	var found bool
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		finding, found, err = loadFinding(ctx, tx, req.Msg.GetFindingId())
		return err
	})
	if err != nil {
		return nil, usageReadError(err)
	}
	if !found {
		return nil, connect.NewError(connect.CodeNotFound, errFindingMissing)
	}
	return connect.NewResponse(&webv1.ActOnUsageFindingResponse{Finding: finding}), nil
}

// actOnFinding changes a finding's state, and installs its rule when the owner applies it.
func actOnFinding(ctx context.Context, tx *store.Tx, req *webv1.ActOnUsageFindingRequest) error {
	var state int16
	var repositoryID, step string
	var maxRounds int32
	err := tx.QueryRow(ctx, `
SELECT state, repository_id, workflow_step_key, proposed_max_rounds FROM usage_findings WHERE id = $1 FOR UPDATE`,
		req.GetFindingId()).Scan(&state, &repositoryID, &step, &maxRounds)
	if errors.Is(err, pgx.ErrNoRows) {
		return errFindingMissing
	}
	if err != nil {
		return err
	}
	switch req.GetAction() {
	case webv1.UsageFindingAction_USAGE_FINDING_ACTION_APPLY:
		if state == findingDismissed {
			return errFindingDismissd
		}
		ruleRepository := repositoryID
		if req.GetScope() == webv1.UsageGuardrailScope_USAGE_GUARDRAIL_SCOPE_ALL_REPOSITORIES {
			ruleRepository = ""
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO usage_review_guardrails (repository_id, workflow_step_key, max_automated_review_rounds, finding_id)
VALUES ($1, $2, $3, $4)
ON CONFLICT (repository_id, workflow_step_key) DO UPDATE
    SET max_automated_review_rounds = EXCLUDED.max_automated_review_rounds, finding_id = EXCLUDED.finding_id,
        applied_at = transaction_timestamp()
    WHERE usage_review_guardrails.max_automated_review_rounds <> EXCLUDED.max_automated_review_rounds`,
			ruleRepository, step, maxRounds, req.GetFindingId()); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE usage_findings SET state = $2, applied_scope = $3 WHERE id = $1",
			req.GetFindingId(), findingApplied, int16(req.GetScope()))
		return err
	case webv1.UsageFindingAction_USAGE_FINDING_ACTION_DISMISS:
		switch state {
		case findingDismissed:
			return nil
		case findingApplied:
			return errFindingApplied
		}
		_, err = tx.Exec(ctx, "UPDATE usage_findings SET state = $2 WHERE id = $1", req.GetFindingId(), findingDismissed)
		return err
	default:
		// Reopening keeps an applied rule in force.
		if state == findingOpen {
			return nil
		}
		_, err = tx.Exec(ctx, "UPDATE usage_findings SET state = $2 WHERE id = $1", req.GetFindingId(), findingOpen)
		return err
	}
}

// findingWriteError maps the error of an owner's action to its public error.
func findingWriteError(err error) error {
	switch {
	case errors.Is(err, errFindingDismissd), errors.Is(err, errFindingApplied):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, store.ErrRequestKeyConflict)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, store.ErrRequestFingerprintUnavailable)
	}
	return usageReadError(err)
}
