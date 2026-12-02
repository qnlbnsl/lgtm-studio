package usage

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	accountTopic      = "usage_accounts"
	accountRefreshKey = "!refresh"

	// SkipBasisPoints is the share of a window, 90 percent, at which a new worker skips the account.
	SkipBasisPoints = 9000
	// exhaustedBasisPoints is a window that is used up.
	exhaustedBasisPoints = 10_000
	// UnreadAfter is how long a percentage or a warning without a reset time applies.
	UnreadAfter = 30 * time.Minute
)

// usageHarnesses are the harnesses whose accounts the server keeps.
var usageHarnesses = []string{"claude", "codex"}

func supportedHarness(harness string) bool {
	return harness == "claude" || harness == "codex"
}

// SlotID is the stable identifier of the account row of one machine and harness pair.
func SlotID(machineID, harness string) string {
	return machineID + "/" + harness
}

// Limit is one stored window of an account's limits.
type Limit struct {
	Key             string
	ModelID         string
	WindowMinutes   *uint32
	UsedBasisPoints *uint32
	ObservedAt      time.Time
	ResetsAt        *time.Time
	Signal          linkv1.LimitSignal
}

// Account is the stored state of the account of one machine and harness pair.
type Account struct {
	ID, MachineID, Harness string
	// AccountID is empty while the account's identity is unknown.
	AccountID            string
	SignedIn             bool
	ObservedAt           *time.Time
	OrdinaryUsageAllowed *bool
	Denied               bool
	Limits               []Limit
}

// ReadAccount reads the account of one machine and harness pair, if the machine described it.
func ReadAccount(ctx context.Context, q machines.Querier, machineID, harness string) (Account, bool, error) {
	accounts, err := readAccounts(ctx, q, "WHERE a.id = $1", SlotID(machineID, harness))
	if err != nil || len(accounts) == 0 {
		return Account{}, false, err
	}
	return accounts[0], true, nil
}

// Blocks reports whether a new start of the model should skip the account at the time now. An
// empty model is a harness default that could not be resolved, which any restricted
// model-specific bucket may apply to. A percentage applies until its reset passes, or for
// UnreadAfter when it has no reset. A rejection without a reset applies until a reading replaces
// it. A warning alone never skips.
func (a Account) Blocks(now time.Time, modelID string) bool {
	if a.Denied || (a.OrdinaryUsageAllowed != nil && !*a.OrdinaryUsageAllowed) {
		return true
	}
	for _, limit := range a.Limits {
		if limit.ModelID != "" && modelID != "" && limit.ModelID != modelID {
			continue
		}
		reset := limit.ResetsAt
		if reset != nil && !now.Before(*reset) {
			// After its reset the reading is history, and the window is unknown.
			continue
		}
		if limit.Signal == linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED {
			return true
		}
		if limit.UsedBasisPoints == nil || *limit.UsedBasisPoints < SkipBasisPoints {
			continue
		}
		if reset != nil || now.Sub(limit.ObservedAt) < UnreadAfter {
			return true
		}
	}
	return false
}

func readAccounts(ctx context.Context, q machines.Querier, where string, args ...any) ([]Account, error) {
	rows, err := q.Query(ctx, `
SELECT a.id, a.machine_id, a.harness, a.account_id, a.signed_in, a.observed_at, a.ordinary_usage_allowed, a.denied
FROM usage_accounts AS a `+where+` ORDER BY a.id COLLATE "C"`, args...)
	if err != nil {
		return nil, err
	}
	accounts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Account, error) {
		var account Account
		err := row.Scan(&account.ID, &account.MachineID, &account.Harness, &account.AccountID, &account.SignedIn,
			&account.ObservedAt, &account.OrdinaryUsageAllowed, &account.Denied)
		return account, err
	})
	if err != nil || len(accounts) == 0 {
		return accounts, err
	}
	index := make(map[string]int, len(accounts))
	ids := make([]string, len(accounts))
	for i, account := range accounts {
		index[account.ID], ids[i] = i, account.ID
	}
	rows, err = q.Query(ctx, `
SELECT account_row, key, model_id, window_minutes, used_basis_points, observed_at, resets_at, signal
FROM usage_limits WHERE account_row = ANY($1) ORDER BY account_row COLLATE "C", key COLLATE "C", model_id COLLATE "C"`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var row string
		var limit Limit
		var window, used *int32
		var signal int16
		if err := rows.Scan(&row, &limit.Key, &limit.ModelID, &window, &used, &limit.ObservedAt, &limit.ResetsAt, &signal); err != nil {
			return nil, err
		}
		limit.WindowMinutes, limit.UsedBasisPoints = unsigned(window), unsigned(used)
		limit.Signal = linkv1.LimitSignal(signal)
		accounts[index[row]].Limits = append(accounts[index[row]].Limits, limit)
	}
	return accounts, rows.Err()
}

func unsigned(value *int32) *uint32 {
	if value == nil {
		return nil
	}
	converted := uint32(*value)
	return &converted
}

// ApplyHarnessDescribed binds the machine's harness slot to the described account and stores the
// description's first reading. It reads the report before Agents applies it, and acts only on the
// newest description command of a present pair, as Agents does.
func (s *Service) ApplyHarnessDescribed(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.HarnessDescribed) error {
	harness := report.GetHarness()
	if !supportedHarness(harness) {
		return nil
	}
	var newest bool
	err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM harness_choices
               WHERE machine_id = $1 AND harness = $2 AND describe_command_id = $3 AND present)`,
		machineID, harness, report.GetCommandId()).Scan(&newest)
	if err != nil || !newest {
		return err
	}
	description := report.GetDescription()
	switch {
	case description != nil && description.GetSignedIn():
		if err := bindAccount(ctx, tx, machineID, harness, description.AccountId); err != nil {
			return err
		}
		// The description's reading counts only for the account that the same description names.
		if reading := description.GetAccountUsage(); reading != nil && reading.GetAccountId() != "" &&
			reading.GetAccountId() == description.GetAccountId() {
			return applyReading(ctx, tx, machineID, reading)
		}
		return nil
	case description != nil,
		report.GetFailure() == linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT:
		return signOut(ctx, tx, machineID, harness)
	default:
		// A failed description keeps the last good reading and the sign-in decision.
		return nil
	}
}

// ApplyHarnessesFound removes the account row of a harness that the machine no longer reports.
func (s *Service) ApplyHarnessesFound(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.HarnessesFound) error {
	for _, harness := range usageHarnesses {
		found := false
		for _, reported := range report.GetHarnesses() {
			found = found || (reported.GetName() == harness && reported.GetVersion() != "")
		}
		if found {
			continue
		}
		tag, err := tx.Exec(ctx, "DELETE FROM usage_accounts WHERE id = $1", SlotID(machineID, harness))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 0 {
			if err := recordAccount(ctx, tx, SlotID(machineID, harness), store.Removed); err != nil {
				return err
			}
		}
	}
	return nil
}

// ApplyAccountUsageObserved stores a reading that the machine sent while the harness worked. A
// reading of another account than the slot's current binding changes nothing.
func (s *Service) ApplyAccountUsageObserved(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	reading := event.GetAccountUsageObserved()
	if !supportedHarness(reading.GetHarness()) || reading.GetAccountId() == "" {
		return nil
	}
	return applyReading(ctx, tx, machineID, reading)
}

// RemoveMachine removes the current account rows of a removed machine. Recorded turns stay.
func (s *Service) RemoveMachine(ctx context.Context, tx *store.Tx, machineID string) error {
	rows, err := tx.Query(ctx, "DELETE FROM usage_accounts WHERE machine_id = $1 RETURNING id", machineID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := recordAccount(ctx, tx, id, store.Removed); err != nil {
			return err
		}
	}
	return nil
}

// PrepareAgentStart sets the account that an agent start expects, unless its caller chose one. A
// resume of a session keeps the known binding of the agent's latest start, and the client checks
// nothing for it. Any other start takes the slot's current binding, also a restart of an existing
// agent that opens a new session: the client checks that start like a new one, so the earlier
// binding would fail it after every sign-in change. An unknown account leaves the start without
// one, and nothing is checked.
func (s *Service) PrepareAgentStart(ctx context.Context, tx *store.Tx, machineID string, start *linkv1.StartAgent) error {
	if start.AccountId != nil {
		return nil
	}
	var accountID string
	if start.ResumeSessionId != nil {
		err := tx.QueryRow(ctx, `
SELECT account_id FROM usage_starts WHERE agent_id = $1 AND machine_id = $2 AND harness = $3
ORDER BY bound_at DESC LIMIT 1`, start.GetAgentId(), machineID, start.GetHarness()).Scan(&accountID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	if accountID == "" {
		err := tx.QueryRow(ctx, "SELECT account_id FROM usage_accounts WHERE id = $1 AND signed_in",
			SlotID(machineID, start.GetHarness())).Scan(&accountID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	if accountID != "" {
		start.AccountId = &accountID
	}
	return nil
}

// AgentStartEnqueued records the account that the stored start command carries.
func (s *Service) AgentStartEnqueued(ctx context.Context, tx *store.Tx, machineID, startID string, start *linkv1.StartAgent) error {
	_, err := tx.Exec(ctx, `
INSERT INTO usage_starts (start_id, agent_id, machine_id, harness, account_id)
VALUES ($1, $2, $3, $4, $5) ON CONFLICT (start_id) DO NOTHING`,
		startID, start.GetAgentId(), machineID, start.GetHarness(), start.GetAccountId())
	return err
}

// bindAccount points the slot at the described account. A changed account starts with no reading,
// no provider decision and no denial; the same account keeps them. An empty identifier says that
// the read succeeded and found no identity, so the slot's earlier binding ends and the slot becomes
// an unknown account. A signed-in description without an identifier is a failed read of the
// account, so a slot that is bound to a known account keeps its binding, its readings, the
// provider's decision and its denial, as the design's rules for a failed read require.
func bindAccount(ctx context.Context, tx *store.Tx, machineID, harness string, described *string) error {
	id := SlotID(machineID, harness)
	var current string
	var signedIn bool
	err := tx.QueryRow(ctx, "SELECT account_id, signed_in FROM usage_accounts WHERE id = $1", id).Scan(&current, &signedIn)
	switch {
	case err == nil && signedIn && current != "" && (described == nil || current == *described):
		return nil
	case err == nil && signedIn && current == "" && (described == nil || *described == ""):
		// The slot is already an unknown account of a signed-in harness.
		return nil
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	accountID := ""
	if described != nil {
		accountID = *described
	}
	return resetAccount(ctx, tx, machineID, harness, accountID, true)
}

// signOut keeps the slot as a signed-out row without an account or reading.
func signOut(ctx context.Context, tx *store.Tx, machineID, harness string) error {
	var signedIn bool
	err := tx.QueryRow(ctx, "SELECT signed_in FROM usage_accounts WHERE id = $1", SlotID(machineID, harness)).Scan(&signedIn)
	switch {
	case err == nil && !signedIn:
		return nil
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	return resetAccount(ctx, tx, machineID, harness, "", false)
}

func resetAccount(ctx context.Context, tx *store.Tx, machineID, harness, accountID string, signedIn bool) error {
	id := SlotID(machineID, harness)
	if _, err := tx.Exec(ctx, "DELETE FROM usage_limits WHERE account_row = $1", id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
INSERT INTO usage_accounts (id, machine_id, harness, account_id, signed_in) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (id) DO UPDATE SET account_id = EXCLUDED.account_id, signed_in = EXCLUDED.signed_in,
    observed_at = NULL, ordinary_usage_allowed = NULL, denied = false`,
		id, machineID, harness, accountID, signedIn)
	if err != nil {
		return err
	}
	return recordAccount(ctx, tx, id, store.Saved)
}

// applyReading stores a reading of the slot's current account. The machine's sample time is bounded
// by the server's receipt time, and a reading older than the newest accepted one changes nothing.
// A complete reading replaces the windows; a sparse one changes only the windows that it names and
// cannot clear a denial.
func applyReading(ctx context.Context, tx *store.Tx, machineID string, reading *linkv1.AccountUsageObserved) error {
	id := SlotID(machineID, reading.GetHarness())
	var current string
	var signedIn, denied bool
	var newest *time.Time
	var allowed *bool
	err := tx.QueryRow(ctx, `
SELECT account_id, signed_in, observed_at, ordinary_usage_allowed, denied FROM usage_accounts WHERE id = $1`, id).
		Scan(&current, &signedIn, &newest, &allowed, &denied)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !signedIn || current == "" || current != reading.GetAccountId() {
		return nil
	}
	var observedAt time.Time
	if err := tx.QueryRow(ctx, "SELECT least($1::timestamptz, clock_timestamp())",
		reading.GetObservedAt().AsTime()).Scan(&observedAt); err != nil {
		return err
	}
	if newest != nil && observedAt.Before(*newest) {
		return nil
	}

	complete := reading.GetComplete()
	if complete {
		if _, err := tx.Exec(ctx, "DELETE FROM usage_limits WHERE account_row = $1", id); err != nil {
			return err
		}
	}
	for _, limit := range reading.GetLimits() {
		var resets *time.Time
		if limit.ResetsAt != nil {
			value := limit.ResetsAt.AsTime()
			resets = &value
		}
		_, err := tx.Exec(ctx, `
INSERT INTO usage_limits (account_row, key, model_id, window_minutes, used_basis_points, observed_at, resets_at, signal)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (account_row, key, model_id) DO UPDATE SET window_minutes = EXCLUDED.window_minutes,
    used_basis_points = EXCLUDED.used_basis_points, observed_at = EXCLUDED.observed_at,
    resets_at = EXCLUDED.resets_at, signal = EXCLUDED.signal`,
			id, limit.GetKey(), limit.GetModelId(), signed(limit.WindowMinutes), signed(limit.UsedBasisPoints),
			observedAt, resets, int16(limit.GetSignal()))
		if err != nil {
			return err
		}
	}

	switch {
	case reading.OrdinaryUsageAllowed != nil:
		allowed = reading.OrdinaryUsageAllowed
	case complete && (allowed == nil || *allowed):
		// A complete reading without the decision leaves it unknown. An explicit refusal of the
		// provider clears only on its explicit allowance.
		allowed = nil
	}
	if denied && complete && confirmsAvailability(reading) {
		denied = false
	}
	_, err = tx.Exec(ctx, `
UPDATE usage_accounts SET observed_at = $2, ordinary_usage_allowed = $3, denied = $4 WHERE id = $1`,
		id, observedAt, allowed, denied)
	if err != nil {
		return err
	}
	return recordAccount(ctx, tx, id, store.Saved)
}

// confirmsAvailability reports whether a complete reading is affirmative evidence that the account
// can work again: the provider allows ordinary usage, or every reported window is below its
// exhaustion point.
func confirmsAvailability(reading *linkv1.AccountUsageObserved) bool {
	if reading.OrdinaryUsageAllowed != nil {
		return *reading.OrdinaryUsageAllowed
	}
	if len(reading.GetLimits()) == 0 {
		return false
	}
	for _, limit := range reading.GetLimits() {
		switch {
		case limit.GetSignal() == linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED:
			return false
		case limit.UsedBasisPoints == nil && limit.GetSignal() != linkv1.LimitSignal_LIMIT_SIGNAL_ALLOWED:
			return false
		case limit.UsedBasisPoints != nil && *limit.UsedBasisPoints >= exhaustedBasisPoints:
			return false
		}
	}
	return true
}

// markExhausted denies the slot's account after an account-wide exhaustion at a turn end, when the
// start's account is still the slot's binding and no stored window explains the exhaustion.
func markExhausted(ctx context.Context, tx *store.Tx, machineID, harness, accountID string) error {
	if accountID == "" {
		return nil
	}
	id := SlotID(machineID, harness)
	tag, err := tx.Exec(ctx, `
UPDATE usage_accounts AS a SET denied = true
WHERE a.id = $1 AND a.account_id = $2 AND a.signed_in AND NOT a.denied AND NOT EXISTS (
    SELECT FROM usage_limits AS l
    WHERE l.account_row = a.id AND (l.signal = $3 OR l.used_basis_points >= $4)
      AND (l.resets_at IS NULL OR l.resets_at > clock_timestamp())
)`, id, accountID, int16(linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED), exhaustedBasisPoints)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return recordAccount(ctx, tx, id, store.Saved)
}

func signed(value *uint32) *int32 {
	if value == nil {
		return nil
	}
	converted := int32(*value)
	return &converted
}

func recordAccount(ctx context.Context, tx *store.Tx, id string, change store.Change) error {
	if link.UseFeedRefresh(ctx) {
		id, change = accountRefreshKey, store.Saved
	}
	return tx.RecordOnce(store.ChangeRef{Topic: accountTopic, Key: id, Change: change})
}
