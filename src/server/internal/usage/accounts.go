package usage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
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

	// warnBasisPoints is the share of a window, 90 percent, at which the bell names the account.
	warnBasisPoints = 9000
	// SkipBasisPoints is the share of a window, 99 percent, at which a new start skips the account. An
	// agent that uses up the rest waits for the reset with its messages kept (usage_hold.go of agents).
	SkipBasisPoints = 9900
	// exhaustedBasisPoints is a window that is used up.
	exhaustedBasisPoints = 10_000
	// UnreadAfter is how long a percentage or a warning without a reset time applies.
	UnreadAfter = 30 * time.Minute
)

// usageHarnesses are the harnesses whose accounts the server keeps.
var usageHarnesses = []string{"claude", "codex", "antigravity", "cursor"}

func supportedHarness(harness string) bool {
	return slices.Contains(usageHarnesses, harness)
}

// SlotID is the stable identifier of the account row of one machine and harness pair.
func SlotID(machineID, harness string) string {
	return machineID + "/" + harness
}

// signInSlotPrefix begins the identifier of the account row of a sign-in. Stage 2, part 6.
const signInSlotPrefix = "sign-in/"

// SignInSlotID is the stable identifier of the account row of a sign-in of the server, which every
// machine that uses the sign-in shares (rule 48 of stage 2, part 6). The row's machine column holds
// the same identifier, because the row belongs to no machine.
func SignInSlotID(signInID string) string {
	return signInSlotPrefix + signInID
}

// signInOfSlot returns the sign-in of an account row, or false for the row of a machine.
func signInOfSlot(id string) (string, bool) {
	return strings.CutPrefix(id, signInSlotPrefix)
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
	ObservationRevision  int64
}

// ReadSignInAccount reads the account row of a sign-in, if a machine described it, with the
// identifier that this machine reported for the sign-in's account. The identifier is empty while
// this machine reported none. The usage of the row counts on every machine.
func ReadSignInAccount(ctx context.Context, q machines.Querier, machineID, signInID string) (Account, string, bool, error) {
	accounts, err := readAccounts(ctx, q, "WHERE a.id = $1", SignInSlotID(signInID))
	if err != nil || len(accounts) == 0 {
		return Account{}, "", false, err
	}
	accountID, err := signInAccountOn(ctx, q, signInID, machineID)
	if accountID == windowlessAccountID(signInID) {
		// This binding belongs to the ledger. A worker has no vendor account to verify.
		accountID = ""
	}
	return accounts[0], accountID, err == nil, err
}

// windowlessAccountID groups token counts across all machines that use a sign-in without readings.
// It has the shape of a usage account identifier and is independent of the secret.
func windowlessAccountID(signInID string) string {
	digest := sha256.Sum256([]byte(SignInSlotID(signInID)))
	return hex.EncodeToString(digest[:])
}

func isWindowlessSignIn(ctx context.Context, q machines.Querier, signInID, harness string) (bool, error) {
	if signInID == "" {
		return false, nil
	}
	var windowless bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT FROM sign_ins
WHERE id = $1 AND harness = $2 AND (kind IN ('key', 'platform') OR harness IN ('antigravity', 'cursor')))`,
		signInID, harness).Scan(&windowless)
	return windowless, err
}

// signInAccountOn returns the identifier that a machine reported for a sign-in's account, or empty.
func signInAccountOn(ctx context.Context, q machines.Querier, signInID, machineID string) (string, error) {
	var accountID string
	err := q.QueryRow(ctx, `
SELECT account_id FROM usage_sign_in_accounts WHERE sign_in_id = $1 AND machine_id = $2`, signInID, machineID).Scan(&accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return accountID, err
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
	return a.blocksAt(now, modelID, SkipBasisPoints)
}

// Warns reports whether the account is close to a limit or restricted, for the bell and for Clear.
func (a Account) Warns(now time.Time, modelID string) bool {
	return a.blocksAt(now, modelID, warnBasisPoints)
}

// BlocksContinuation leaves the remaining allowance available to an existing session.
func (a Account) BlocksContinuation(now time.Time, modelID string) bool {
	return a.blocksAt(now, modelID, exhaustedBasisPoints)
}

func (a Account) blocksAt(now time.Time, modelID string, threshold uint32) bool {
	if a.Denied || (a.OrdinaryUsageAllowed != nil && !*a.OrdinaryUsageAllowed) {
		return true
	}
	for _, limit := range a.Limits {
		if limit.ModelID != "" && modelID != "" && limit.ModelID != modelID {
			continue
		}
		if limit.blocksAt(now, threshold) {
			return true
		}
	}
	return false
}

func (limit Limit) warns(now time.Time) bool {
	return limit.blocksAt(now, warnBasisPoints)
}

func (limit Limit) blocksAt(now time.Time, threshold uint32) bool {
	if limit.ResetsAt != nil && !now.Before(*limit.ResetsAt) {
		return false
	}
	return limit.Signal == linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED ||
		(limit.UsedBasisPoints != nil && *limit.UsedBasisPoints >= threshold &&
			(limit.ResetsAt != nil || now.Sub(limit.ObservedAt) < UnreadAfter))
}

func readAccounts(ctx context.Context, q machines.Querier, where string, args ...any) ([]Account, error) {
	rows, err := q.Query(ctx, `
SELECT a.id, a.machine_id, a.harness, a.account_id, a.signed_in, a.observed_at,
       CASE WHEN NOT a.ordinary_restriction_cleared THEN a.ordinary_usage_allowed END,
       a.denied, a.observation_revision
FROM usage_accounts AS a `+where+` ORDER BY a.id COLLATE "C"`, args...)
	if err != nil {
		return nil, err
	}
	accounts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Account, error) {
		var account Account
		err := row.Scan(&account.ID, &account.MachineID, &account.Harness, &account.AccountID, &account.SignedIn,
			&account.ObservedAt, &account.OrdinaryUsageAllowed, &account.Denied, &account.ObservationRevision)
		if signInID, ok := signInOfSlot(account.ID); ok && account.Denied && account.ObservedAt != nil &&
			account.AccountID == windowlessAccountID(signInID) && time.Since(*account.ObservedAt) >= windowlessQuotaPeriod {
			account.Denied = false
		}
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
FROM usage_limits WHERE account_row = ANY($1) AND NOT restriction_cleared
ORDER BY account_row COLLATE "C", key COLLATE "C", model_id COLLATE "C"`, ids)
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
// description's first reading. The newest description of a present pair owns the machine slot.
// A pending description that names a server sign-in, including Check sign-in, owns a reading of
// that sign-in's account.
func (s *Service) ApplyHarnessDescribed(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.HarnessDescribed) error {
	harness := report.GetHarness()
	if !supportedHarness(harness) || report.GetRegistryAccount() != nil {
		return nil
	}
	// The newest description of the pair may run with a sign-in of the server, whose account row
	// the sign-in keys (rule 48 of stage 2, part 6).
	var signInID *string
	err := tx.QueryRow(ctx, `
SELECT sign_in_id FROM harness_choices
WHERE machine_id = $1 AND harness = $2 AND describe_command_id = $3 AND present`,
		machineID, harness, report.GetCommandId()).Scan(&signInID)
	if errors.Is(err, pgx.ErrNoRows) {
		command, err := link.PendingHarnessDescription(ctx, tx, machineID, harness, report.GetCommandId())
		if err != nil || command.GetSignInId() == "" {
			return err
		}
		return applySignInDescribed(ctx, tx, machineID, harness, command.GetSignInId(), report)
	}
	if err != nil {
		return err
	}
	description := report.GetDescription()
	if signInID != nil {
		return applySignInDescribed(ctx, tx, machineID, harness, *signInID, report)
	}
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
// reading of another account than the slot's current binding changes nothing. A reading that names
// a sign-in of the server goes to the sign-in's row (rule 47 of stage 2, part 6).
func (s *Service) ApplyAccountUsageObserved(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	reading := event.GetAccountUsageObserved()
	if !supportedHarness(reading.GetHarness()) || reading.GetAccountId() == "" {
		return nil
	}
	if reading.SignInId != nil {
		// A standalone reading has no command or start identifier. Hold the
		// account revision until its usage write completes. Older runners can
		// still supply a registry reading through a bound profile description.
		var current bool
		err := tx.QueryRow(ctx, `SELECT true FROM sign_ins s
JOIN machines host ON host.id=$2 AND host.approval='approved' AND host.runs_agents
LEFT JOIN sign_in_machines m ON m.sign_in_id=s.id AND m.machine_id=host.id
WHERE s.id=$1 AND s.harness=$3 AND s.enabled AND (s.registry_id='' OR
    (s.document_revision=$4 AND $4>0 AND m.session_revision=$4 AND m.state='works'))
FOR SHARE OF s`, reading.GetSignInId(), machineID, reading.Harness, reading.CredentialRevision).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return applySignInReading(ctx, tx, machineID, reading.GetSignInId(), reading)
	}
	return applyReading(ctx, tx, machineID, reading)
}

// applySignInDescribed binds a sign-in's row to the account that a description with the sign-in
// names on the machine, and stores the description's first reading. The machine's own row of the
// harness goes, because its agents now run with the server's sign-ins. A description that reports
// signed out forgets the machine's account of the sign-in, and the row keeps the readings of the
// other machines.
func applySignInDescribed(ctx context.Context, tx *store.Tx, machineID, harness, signInID string, report *linkv1.HarnessDescribed) error {
	var registry bool
	err := tx.QueryRow(ctx, "SELECT registry_id<>'' FROM sign_ins WHERE id=$1 AND harness=$2", signInID, harness).Scan(&registry)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if registry {
		// Usage observes reports before Agents records their sign-in outcome.
		// Generic discovery cannot establish the revision of a registry login.
		cmd, err := link.PendingHarnessDescription(ctx, tx, machineID, harness, report.CommandId)
		if err != nil || cmd.GetAccountRevision() == 0 || cmd.GetSignInId() != signInID {
			return err
		}
		if current, err := link.CurrentRegistryCheck(ctx, tx, machineID, report.CommandId, cmd, cmd.AccountRevision); err != nil || !current {
			return err
		}
	}
	if err := RemoveMachineHarnessAccount(ctx, tx, machineID, harness); err != nil {
		return err
	}
	description := report.GetDescription()
	switch {
	case description != nil && description.GetSignedIn():
		windowless, err := isWindowlessSignIn(ctx, tx, signInID, harness)
		if err != nil {
			return err
		}
		if windowless {
			accountID := windowlessAccountID(signInID)
			return bindSignInAccount(ctx, tx, signInID, machineID, harness, &accountID)
		}
		if err := bindSignInAccount(ctx, tx, signInID, machineID, harness, description.AccountId); err != nil {
			return err
		}
		if reading := description.GetAccountUsage(); reading != nil && reading.GetAccountId() != "" &&
			reading.GetAccountId() == description.GetAccountId() {
			return applySignInReading(ctx, tx, machineID, signInID, reading)
		}
		return nil
	case description != nil,
		report.GetFailure() == linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT:
		_, err := tx.Exec(ctx, `DELETE FROM usage_sign_in_accounts WHERE sign_in_id = $1 AND machine_id = $2`, signInID, machineID)
		return err
	default:
		return nil
	}
}

// RemoveMachineHarnessAccount retires the machine's own usage row when a server sign-in covers it.
func RemoveMachineHarnessAccount(ctx context.Context, tx *store.Tx, machineID, harness string) error {
	return removeSlot(ctx, tx, SlotID(machineID, harness))
}

// bindSignInAccount records the account that a machine reports for a sign-in. The runner derives
// the account's identifier with a key of its own machine, so each machine's identifier is kept
// apart, and a reading is compared with the identifier of the machine that sent it. When a machine
// reports another account than it reported before under the same sign-in, the readings of the old
// account are dropped (rule 49). A failed read of the account keeps everything; a read without an
// identity forgets the machine's account.
func bindSignInAccount(ctx context.Context, tx *store.Tx, signInID, machineID, harness string, described *string) error {
	id := SignInSlotID(signInID)
	if described == nil {
		return ensureSignInSlot(ctx, tx, id, harness, nil, false)
	}
	if *described == "" {
		if _, err := tx.Exec(ctx, `DELETE FROM usage_sign_in_accounts WHERE sign_in_id = $1 AND machine_id = $2`,
			signInID, machineID); err != nil {
			return err
		}
		return ensureSignInSlot(ctx, tx, id, harness, nil, false)
	}
	previous, err := signInAccountOn(ctx, tx, signInID, machineID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO usage_sign_in_accounts (sign_in_id, machine_id, account_id) VALUES ($1, $2, $3)
ON CONFLICT (sign_in_id, machine_id) DO UPDATE SET account_id = EXCLUDED.account_id`, signInID, machineID, *described); err != nil {
		return err
	}
	return ensureSignInSlot(ctx, tx, id, harness, described, previous != "" && previous != *described)
}

// ensureSignInSlot keeps the row of a sign-in as a signed-in account. The row shows the identifier
// of the first machine that reported the account, or of the machine whose change of account reset
// it; the identifiers of every machine are in usage_sign_in_accounts. reset drops the readings, the
// provider's decision and a denial, as for a changed account.
func ensureSignInSlot(ctx context.Context, tx *store.Tx, id, harness string, accountID *string, reset bool) error {
	initial := ""
	if accountID != nil {
		initial = *accountID
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO usage_accounts (id, machine_id, harness, account_id, signed_in) VALUES ($1, $1, $2, $3, true)
ON CONFLICT (id) DO UPDATE SET
    account_id = CASE WHEN $4 AND ($5 OR usage_accounts.account_id = '') THEN EXCLUDED.account_id
        ELSE usage_accounts.account_id END,
    signed_in = true,
    observed_at = CASE WHEN $5 THEN NULL ELSE usage_accounts.observed_at END,
    ordinary_usage_allowed = CASE WHEN $5 THEN NULL ELSE usage_accounts.ordinary_usage_allowed END,
    ordinary_restriction_cleared = CASE WHEN $5 THEN false ELSE usage_accounts.ordinary_restriction_cleared END,
    denied = CASE WHEN $5 THEN false ELSE usage_accounts.denied END
WHERE NOT usage_accounts.signed_in OR $5 OR ($4 AND usage_accounts.account_id = '')`,
		id, harness, initial, accountID != nil, reset)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if reset {
		if _, err := tx.Exec(ctx, "DELETE FROM usage_limits WHERE account_row = $1", id); err != nil {
			return err
		}
	}
	return recordAccount(ctx, tx, id, store.Saved)
}

// applySignInReading stores a reading of a sign-in's account that a machine sent. A reading of
// another account than the one that the same machine reported for the sign-in changes nothing.
// The newest reading of each window wins, whichever machine sent it (rule 48).
func applySignInReading(ctx context.Context, tx *store.Tx, machineID, signInID string, reading *linkv1.AccountUsageObserved) error {
	accountID, err := signInAccountOn(ctx, tx, signInID, machineID)
	if err != nil || accountID == "" || accountID != reading.GetAccountId() {
		return err
	}
	if accountID == windowlessAccountID(signInID) {
		if reading.GetHarness() == "antigravity" && len(reading.GetLimits()) == 1 {
			limit := reading.GetLimits()[0]
			if limit.GetSignal() == linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED &&
				limit.ModelId == nil && limit.WindowMinutes == nil && limit.UsedBasisPoints == nil && limit.ResetsAt == nil {
				return setWindowlessQuota(ctx, tx, signInID, reading.GetHarness(), true)
			}
		}
		return nil
	}
	return storeReading(ctx, tx, SignInSlotID(signInID), reading)
}

// removeSlot removes an account row and its readings.
func removeSlot(ctx context.Context, tx *store.Tx, id string) error {
	tag, err := tx.Exec(ctx, "DELETE FROM usage_accounts WHERE id = $1", id)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return recordAccount(ctx, tx, id, store.Removed)
}

// RemoveMachine removes the current account rows of a removed machine and the accounts that it
// reported for sign-ins. The rows of the sign-ins stay. Recorded turns stay.
func (s *Service) RemoveMachine(ctx context.Context, tx *store.Tx, machineID string) error {
	if _, err := tx.Exec(ctx, "DELETE FROM usage_sign_in_accounts WHERE machine_id = $1", machineID); err != nil {
		return err
	}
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
// resume of a session keeps the known binding of the agent's latest start, and the runner checks
// nothing for it. Any other start takes the slot's current binding, also a restart of an existing
// agent that opens a new session: the runner checks that start like a new one, so the earlier
// binding would fail it after every sign-in change. An unknown account leaves the start without
// one, and nothing is checked.
func (s *Service) PrepareAgentStart(ctx context.Context, tx *store.Tx, machineID string, start *linkv1.StartAgent) error {
	windowless, err := isWindowlessSignIn(ctx, tx, start.GetSignInId(), start.GetHarness())
	if err != nil {
		return err
	}
	if windowless {
		start.AccountId = nil
		return nil
	}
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
	if accountID == "" && start.SignInId != nil {
		// A start with a sign-in of the server expects the account that the machine reported for
		// the sign-in. Stage 2, part 6.
		var err error
		if accountID, err = signInAccountOn(ctx, tx, start.GetSignInId(), machineID); err != nil {
			return err
		}
	} else if accountID == "" {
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

// AgentStartEnqueued records the account of the stored start. Keys and platforms use a shared
// ledger binding that stays on the server.
func (s *Service) AgentStartEnqueued(ctx context.Context, tx *store.Tx, machineID, startID string, start *linkv1.StartAgent) error {
	accountID := start.GetAccountId()
	windowless, err := isWindowlessSignIn(ctx, tx, start.GetSignInId(), start.GetHarness())
	if err != nil {
		return err
	}
	if windowless {
		accountID = windowlessAccountID(start.GetSignInId())
		if err := bindSignInAccount(ctx, tx, start.GetSignInId(), machineID, start.GetHarness(), &accountID); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `
INSERT INTO usage_starts (start_id, agent_id, machine_id, harness, account_id)
VALUES ($1, $2, $3, $4, $5) ON CONFLICT (start_id) DO NOTHING`,
		startID, start.GetAgentId(), machineID, start.GetHarness(), accountID)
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
	_, err := tx.Exec(ctx, `
INSERT INTO usage_accounts (id, machine_id, harness, account_id, signed_in) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (id) DO UPDATE SET account_id = EXCLUDED.account_id, signed_in = EXCLUDED.signed_in,
    observed_at = NULL, ordinary_usage_allowed = NULL, ordinary_restriction_cleared = false, denied = false`,
		id, machineID, harness, accountID, signedIn)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM usage_limits WHERE account_row = $1", id); err != nil {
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
	var signedIn bool
	err := tx.QueryRow(ctx, `SELECT account_id, signed_in FROM usage_accounts WHERE id = $1`, id).Scan(&current, &signedIn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !signedIn || current == "" || current != reading.GetAccountId() {
		return nil
	}
	return storeReading(ctx, tx, id, reading)
}

// storeReading stores a reading of the account of a row whose binding the caller checked.
func storeReading(ctx context.Context, tx *store.Tx, id string, reading *linkv1.AccountUsageObserved) error {
	var signedIn, denied bool
	var newest *time.Time
	var allowed *bool
	err := tx.QueryRow(ctx, `
SELECT signed_in, observed_at, ordinary_usage_allowed, denied FROM usage_accounts WHERE id = $1 FOR NO KEY UPDATE`, id).
		Scan(&signedIn, &newest, &allowed, &denied)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !signedIn) {
		return nil
	}
	if err != nil {
		return err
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
		// A sparse status event can omit utilization. Keep the last measurement
		// and its original timestamp only within the same unexpired window.
		_, err := tx.Exec(ctx, `
INSERT INTO usage_limits (account_row, key, model_id, window_minutes, used_basis_points, observed_at, resets_at, signal)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (account_row, key, model_id) DO UPDATE SET window_minutes = EXCLUDED.window_minutes,
    used_basis_points = CASE WHEN EXCLUDED.used_basis_points IS NULL
        AND usage_limits.resets_at = EXCLUDED.resets_at AND EXCLUDED.resets_at > EXCLUDED.observed_at
        THEN usage_limits.used_basis_points ELSE EXCLUDED.used_basis_points END,
    observed_at = CASE WHEN EXCLUDED.used_basis_points IS NULL AND usage_limits.used_basis_points IS NOT NULL
        AND usage_limits.resets_at = EXCLUDED.resets_at AND EXCLUDED.resets_at > EXCLUDED.observed_at
        THEN usage_limits.observed_at ELSE EXCLUDED.observed_at END,
    resets_at = EXCLUDED.resets_at, signal = EXCLUDED.signal, restriction_cleared = false`,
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
UPDATE usage_accounts SET observed_at = $2, ordinary_usage_allowed = $3, denied = $4,
    ordinary_restriction_cleared = ordinary_restriction_cleared AND NOT $5 WHERE id = $1`,
		id, observedAt, allowed, denied, reading.OrdinaryUsageAllowed != nil)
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
	// An account that the machine reported for a sign-in of the server is the sign-in's row, which
	// any machine's identifier of the account may name. Stage 2, part 6.
	var signInID string
	err := tx.QueryRow(ctx, `
SELECT sign_in_id FROM usage_sign_in_accounts WHERE machine_id = $1 AND account_id = $2 LIMIT 1`, machineID, accountID).Scan(&signInID)
	switch {
	case err == nil:
		id = SignInSlotID(signInID)
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	// Take the account lock before reading its windows. A concurrent clear can change them.
	err = tx.QueryRow(ctx, "SELECT id FROM usage_accounts WHERE id = $1 FOR NO KEY UPDATE", id).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
UPDATE usage_accounts AS a SET denied = a.denied OR NOT EXISTS (
    SELECT FROM usage_limits AS l
    WHERE l.account_row = a.id AND NOT l.restriction_cleared
      AND (l.signal = $3 OR l.used_basis_points >= $4)
      AND (l.resets_at IS NULL OR l.resets_at > clock_timestamp())
)
WHERE a.id = $1 AND (a.account_id = $2 OR a.id <> a.machine_id) AND a.signed_in`,
		id, accountID, int16(linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED), exhaustedBasisPoints)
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
