package usage

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ApplyTurnEnded records the tokens of a turn once, and denies the account after an account-wide
// exhaustion. It reads the report before Agents applies it, and counts only the active turn of the
// agent's bound producer, which is the turn that Agents closes. The project, repository and account
// come from the server's own records of the start, never from the machine.
func (s *Service) ApplyTurnEnded(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.TurnEnded) error {
	if report.GetTurn() == 0 || report.GetTurn() > math.MaxInt64 ||
		report.GetOutcome() < linkv1.TurnOutcome_TURN_OUTCOME_FINISHED || report.GetOutcome() > linkv1.TurnOutcome_TURN_OUTCOME_FAILED {
		return nil
	}
	// The stage is the one that was current when the turn began. A turn whose opening was not
	// reported counts as outside a known stage.
	var harness, projectID, repositoryID, accountID, stageKey, signInID string
	err := tx.QueryRow(ctx, `
SELECT a.harness, a.project_id, coalesce(p.repository_id, ''), coalesce(b.account_id, ''), coalesce(o.stage_key, ''),
       coalesce(a.sign_in_id, '')
FROM agents AS a
LEFT JOIN projects AS p ON p.id = a.project_id
LEFT JOIN usage_starts AS b ON b.start_id = a.start_id AND b.agent_id = a.id
LEFT JOIN usage_open_turns AS o ON o.agent_id = a.id AND o.start_id = a.start_id AND o.turn = a.active_turn
WHERE a.machine_id = $1 AND a.id = $2 AND a.start_id = $3 AND a.run_id = $4 AND a.active_turn = $5`,
		machineID, report.GetAgentId(), report.GetStartId(), report.GetRunId(), int64(report.GetTurn())).
		Scan(&harness, &projectID, &repositoryID, &accountID, &stageKey, &signInID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	inserted, err := recordTurn(ctx, tx, machineID, harness, projectID, repositoryID, accountID, stageKey, report)
	if err != nil || !inserted {
		return err
	}
	if signInID != "" && accountID == windowlessAccountID(signInID) {
		switch report.GetOutcome() {
		case linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT:
			return setWindowlessQuota(ctx, tx, signInID, harness, true)
		case linkv1.TurnOutcome_TURN_OUTCOME_FINISHED:
			return setWindowlessQuota(ctx, tx, signInID, harness, false)
		}
		return nil
	}
	if report.GetOutcome() == linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT {
		return markExhausted(ctx, tx, machineID, harness, accountID)
	}
	return nil
}

func recordTurn(ctx context.Context, tx *store.Tx, machineID, harness, projectID, repositoryID, accountID, stageKey string, report *linkv1.TurnEnded) (bool, error) {
	var rows []priceRow
	// Counts that break the link's bounds are not trusted, and the turn counts as one without counts.
	if link.ValidTurnUsage(report.GetUsage()) {
		for _, reported := range report.GetUsage() {
			if row := prices.price(reported); row.hasCounts() {
				rows = append(rows, row)
			}
		}
	}
	var tokens, priced uint64
	var cost *big.Int
	for _, row := range rows {
		tokens += row.tokens
		if row.priced {
			priced += row.tokens
			if cost == nil {
				cost = new(big.Int)
			}
			cost.Add(cost, row.costPico)
		}
	}
	accountKey := accountID
	if accountKey == "" {
		accountKey = SlotID(machineID, harness)
	}
	agentID, startID, turn := report.GetAgentId(), report.GetStartId(), int64(report.GetTurn())
	// Writers of turns take this lock before the sequence gives the turn its number, and hold it
	// until they commit. Turns therefore become visible in the order of their numbers, so a page's
	// cutoff names exactly the turns that its first page saw. The lock does not block readers.
	if _, err := tx.Exec(ctx, "LOCK TABLE usage_turns IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO usage_turns (agent_id, start_id, turn, machine_id, harness, project_id, repository_id, account_id,
    account_key, stage_key, recorded_at, price_version, has_counts, tokens, priced_tokens, cost_pico_usd)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, clock_timestamp(), $11, $12, $13, $14, $15::numeric)
ON CONFLICT (agent_id, start_id, turn) DO NOTHING`,
		agentID, startID, turn, machineID, harness, projectID, repositoryID, accountID, accountKey, stageKey,
		prices.Version, len(rows) != 0, int64(tokens), int64(priced), numericText(cost))
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	for _, row := range rows {
		var rowCost *big.Int
		if row.priced {
			rowCost = row.costPico
		}
		_, err := tx.Exec(ctx, `
INSERT INTO usage_turn_models (agent_id, start_id, turn, model_id, input_tokens, cache_read_tokens,
    cache_write_tokens, output_tokens, tokens, priced, cost_pico_usd)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::numeric)`,
			agentID, startID, turn, row.modelID, signed64(row.input), signed64(row.cacheRead),
			signed64(row.cacheWrite), signed64(row.output), int64(row.tokens), row.priced, numericText(rowCost))
		if err != nil {
			return false, err
		}
	}
	return true, nil
}

func signed64(value *uint64) *int64 {
	if value == nil {
		return nil
	}
	converted := int64(*value)
	return &converted
}

func numericText(value *big.Int) *string {
	if value == nil {
		return nil
	}
	text := value.String()
	return &text
}

const (
	defaultPageSize = 50
	maxPageSize     = 100
	maxPeriod       = 32 * 24 * time.Hour
)

var (
	errUsagePeriod    = store.NewDomainError("The usage period is missing or invalid.")
	errUsageFilter    = store.NewDomainError("A usage filter is invalid.")
	errUsagePageToken = store.NewDomainError("The page token does not belong to this query.")
	errUsagePageSize  = store.NewDomainError("The page size is larger than 100.")
)

// dimensionColumns names the column of each dimension in usage_turns.
var dimensionColumns = map[webv1.UsageDimension]string{
	webv1.UsageDimension_USAGE_DIMENSION_PROJECT: "project_id",
	webv1.UsageDimension_USAGE_DIMENSION_STAGE:   "stage_key",
	webv1.UsageDimension_USAGE_DIMENSION_ACCOUNT: "account_key",
	webv1.UsageDimension_USAGE_DIMENSION_AGENT:   "agent_id",
}

// usageQuery is a checked GetUsage request.
type usageQuery struct {
	from, until time.Time
	groupBy     webv1.UsageDimension
	filters     []*webv1.UsageFilter
	findingID   *string
	pageSize    int
	cutoff      int64
	offset      int
}

// pageToken is the state of a continued page. It binds the query, the order and the cutoff.
type pageToken struct {
	Query  string `json:"q"`
	Cutoff int64  `json:"c"`
	Offset int    `json:"o"`
}

func checkUsageRequest(req *webv1.GetUsageRequest) (usageQuery, error) {
	query := usageQuery{groupBy: req.GetGroupBy(), findingID: req.FindingId, pageSize: int(req.GetPageSize())}
	if req.GetFrom() == nil || req.GetUntil() == nil || req.GetFrom().CheckValid() != nil || req.GetUntil().CheckValid() != nil {
		return usageQuery{}, errUsagePeriod
	}
	query.from, query.until = req.GetFrom().AsTime(), req.GetUntil().AsTime()
	if !query.from.Before(query.until) || (query.findingID == nil && query.until.Sub(query.from) > maxPeriod) {
		return usageQuery{}, errUsagePeriod
	}
	if query.groupBy != webv1.UsageDimension_USAGE_DIMENSION_UNSPECIFIED && dimensionColumns[query.groupBy] == "" {
		return usageQuery{}, errUsageFilter
	}
	seen := make(map[webv1.UsageDimension]bool)
	for _, filter := range req.GetFilters() {
		dimension := filter.GetDimension()
		key := filter.GetKey()
		// Only the stage dimension has an empty key: the turns outside a known stage.
		if dimensionColumns[dimension] == "" || seen[dimension] || len(key) > 256 ||
			(key == "" && dimension != webv1.UsageDimension_USAGE_DIMENSION_STAGE) {
			return usageQuery{}, errUsageFilter
		}
		seen[dimension] = true
		query.filters = append(query.filters, filter)
	}
	slices.SortFunc(query.filters, func(a, b *webv1.UsageFilter) int { return int(a.GetDimension() - b.GetDimension()) })
	switch {
	case query.pageSize == 0:
		query.pageSize = defaultPageSize
	case query.pageSize > maxPageSize:
		return usageQuery{}, errUsagePageSize
	}
	if text := req.GetPageToken(); text != "" {
		token, ok := decodePageToken(text)
		if !ok || token.Query != query.fingerprint() || token.Cutoff < 0 || token.Offset < 0 {
			return usageQuery{}, errUsagePageToken
		}
		query.cutoff, query.offset = token.Cutoff, token.Offset
	}
	return query, nil
}

// fingerprint names everything about the query that a page token must keep.
func (q usageQuery) fingerprint() string {
	hash := sha256.New()
	var buffer []byte
	buffer = binary.BigEndian.AppendUint64(buffer, uint64(q.from.UnixNano()))
	buffer = binary.BigEndian.AppendUint64(buffer, uint64(q.until.UnixNano()))
	buffer = binary.BigEndian.AppendUint32(buffer, uint32(q.groupBy))
	buffer = binary.BigEndian.AppendUint32(buffer, uint32(q.pageSize))
	for _, filter := range q.filters {
		buffer = binary.BigEndian.AppendUint32(buffer, uint32(filter.GetDimension()))
		buffer = binary.BigEndian.AppendUint32(buffer, uint32(len(filter.GetKey())))
		buffer = append(buffer, filter.GetKey()...)
	}
	if q.findingID != nil {
		buffer = append(buffer, 1)
		buffer = append(buffer, *q.findingID...)
	}
	hash.Write(buffer)
	return hex.EncodeToString(hash.Sum(nil))
}

func decodePageToken(text string) (pageToken, bool) {
	data, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		return pageToken{}, false
	}
	var token pageToken
	return token, json.Unmarshal(data, &token) == nil
}

func encodePageToken(token pageToken) string {
	data, _ := json.Marshal(token)
	return base64.RawURLEncoding.EncodeToString(data)
}

// readUsage answers a checked query in one read. The first page takes the newest ingested turn as
// its cutoff, so a turn recorded later never moves a continued page. recordTurn makes turns visible
// in the order of their numbers, so no turn below the cutoff commits after the first page.
func readUsage(ctx context.Context, tx *store.ReadTx, query usageQuery, finding *findingScope) (*webv1.GetUsageResponse, error) {
	if query.cutoff == 0 {
		if err := tx.QueryRow(ctx, "SELECT coalesce(max(seq), 0) FROM usage_turns").Scan(&query.cutoff); err != nil {
			return nil, err
		}
	}
	base := []string{"recorded_at >= $1", "recorded_at < $2", "seq <= $3"}
	args := []any{query.from, query.until, query.cutoff}
	if finding != nil {
		args = append(args, finding.turnKeys)
		base = append(base, "agent_id || '/' || start_id || '/' || turn::text = ANY($"+strconv.Itoa(len(args))+")")
	}
	periodWhere, periodArgs := strings.Join(base, " AND "), slices.Clone(args)
	filtered := slices.Clone(base)
	for _, filter := range query.filters {
		args = append(args, filter.GetKey())
		filtered = append(filtered, dimensionColumns[filter.GetDimension()]+" = $"+strconv.Itoa(len(args)))
	}
	parentWhere := strings.Join(filtered, " AND ")

	response := &webv1.GetUsageResponse{}
	var err error
	if response.PeriodTotal, err = readAmount(ctx, tx, periodWhere, periodArgs...); err != nil {
		return nil, err
	}
	if response.ParentTotal, err = readAmount(ctx, tx, parentWhere, args...); err != nil {
		return nil, err
	}
	if query.groupBy == webv1.UsageDimension_USAGE_DIMENSION_UNSPECIFIED {
		return response, nil
	}

	column := dimensionColumns[query.groupBy]
	args = append(args, query.pageSize+1, query.offset)
	rows, err := tx.Query(ctx, `
SELECT `+column+` AS key, min(machine_id), min(harness), `+amountColumns+`
FROM usage_turns WHERE `+parentWhere+`
GROUP BY `+column+`
ORDER BY sum(tokens) DESC, `+column+` COLLATE "C"
LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	type groupRow struct {
		key, machineID, harness string
		amount                  *webv1.UsageAmount
	}
	groups, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (groupRow, error) {
		var group groupRow
		amount, err := scanAmount(row, &group.key, &group.machineID, &group.harness)
		group.amount = amount
		return group, err
	})
	if err != nil {
		return nil, err
	}
	if len(groups) > query.pageSize {
		groups = groups[:query.pageSize]
		response.NextPageToken = encodePageToken(pageToken{
			Query: query.fingerprint(), Cutoff: query.cutoff, Offset: query.offset + query.pageSize,
		})
	}
	for _, group := range groups {
		label, err := groupLabel(ctx, tx, query.groupBy, group.key, group.machineID, group.harness)
		if err != nil {
			return nil, err
		}
		response.Groups = append(response.Groups, &webv1.UsageGroup{Key: group.key, Label: label, Amount: group.amount})
	}
	return response, nil
}

// findingScope limits a query to the turns that a finding references. The findings of usage fill it.
type findingScope struct {
	turnKeys []string
}

const amountColumns = `coalesce(sum(tokens), 0)::text, coalesce(sum(priced_tokens), 0)::text,
    round(sum(cost_pico_usd) / 1000000)::text, count(*) FILTER (WHERE NOT has_counts)`

func readAmount(ctx context.Context, tx *store.ReadTx, where string, args ...any) (*webv1.UsageAmount, error) {
	return scanAmount(tx.QueryRow(ctx, "SELECT "+amountColumns+" FROM usage_turns WHERE "+where, args...))
}

// scanAmount reads the four amount columns after any leading columns. A sum beyond the range of the
// contract's numbers is shown as the largest number.
func scanAmount(row pgx.Row, leading ...any) (*webv1.UsageAmount, error) {
	var tokens, priced string
	var cost *string
	var withoutCounts int64
	if err := row.Scan(append(leading, &tokens, &priced, &cost, &withoutCounts)...); err != nil {
		return nil, err
	}
	amount := &webv1.UsageAmount{
		Tokens: saturate(tokens), PricedTokens: saturate(priced), TurnsWithoutTokenCounts: uint64(withoutCounts),
	}
	if cost != nil && amount.PricedTokens != 0 {
		micros := saturate(*cost)
		amount.EstimatedUsdMicros = &micros
	}
	return amount, nil
}

func saturate(text string) uint64 {
	value, ok := new(big.Int).SetString(text, 10)
	switch {
	case !ok || value.Sign() < 0:
		return 0
	case !value.IsUint64():
		return math.MaxUint64
	default:
		return value.Uint64()
	}
}

// groupLabel names a group for the website: a project's or an agent's name, a stage's key, or the
// harness and machine name of an account. A group whose record is gone keeps an empty label.
func groupLabel(ctx context.Context, tx *store.ReadTx, dimension webv1.UsageDimension, key, machineID, harness string) (string, error) {
	var label string
	var err error
	switch dimension {
	case webv1.UsageDimension_USAGE_DIMENSION_PROJECT:
		err = tx.QueryRow(ctx, "SELECT name FROM projects WHERE id = $1", key).Scan(&label)
	case webv1.UsageDimension_USAGE_DIMENSION_AGENT:
		err = tx.QueryRow(ctx, "SELECT name FROM agents WHERE id = $1", key).Scan(&label)
	case webv1.UsageDimension_USAGE_DIMENSION_ACCOUNT:
		var machine string
		err = tx.QueryRow(ctx, "SELECT name FROM machines WHERE id = $1", machineID).Scan(&machine)
		label = harness
		if machine != "" {
			label = harness + " · " + machine
		}
	default:
		label = key
	}
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
		if dimension == webv1.UsageDimension_USAGE_DIMENSION_ACCOUNT {
			label = harness
		}
	}
	return label, err
}
