package signins

import (
	"context"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// record is one row of sign_ins.
type record struct {
	id, harness, name string
	registryID        string
	kind              string
	platform          *string
	position          int32
	enabled           bool
	hasToken          bool
	syncSession       bool
	documentRevision  int64
	revision          int64
	addedAt           time.Time
	secretChangedAt   time.Time
	renewAfter        *int64
}

// machineRow is one row of sign_in_machines.
type machineRow struct {
	signInID, machineID, state string
	description                []byte
	descriptionRevision        int64
	checkPending               bool
	checkedAt                  *time.Time
	account                    *string
	preferred, hasSession      bool
	sessionRevision            int64
	checkFailure               lgtmv1.RegistryCheckFailure
}

const recordColumns = `id, harness, name, position, enabled, has_token, revision, added_at, secret_changed_at,
    kind, platform, sync_session, document_revision, registry_id, renew_after_ms`

const machineColumns = `sign_in_id, machine_id, state, checked_at, account, preferred, has_session, session_revision, check_failure, harness_description, description_revision,
    EXISTS (SELECT 1 FROM link_commands cmd
            WHERE cmd.id=sign_in_machines.registry_check_id AND cmd.machine_id=sign_in_machines.machine_id
            AND cmd.outcome IS NULL AND cmd.expires_at>now())`

func scanRecord(row interface{ Scan(...any) error }) (record, error) {
	var r record
	err := row.Scan(&r.id, &r.harness, &r.name, &r.position, &r.enabled, &r.hasToken,
		&r.revision, &r.addedAt, &r.secretChangedAt, &r.kind, &r.platform, &r.syncSession, &r.documentRevision, &r.registryID, &r.renewAfter)
	return r, err
}

func scanMachineRow(row interface{ Scan(...any) error }) (machineRow, error) {
	var m machineRow
	err := row.Scan(&m.signInID, &m.machineID, &m.state, &m.checkedAt, &m.account, &m.preferred, &m.hasSession,
		&m.sessionRevision, &m.checkFailure, &m.description, &m.descriptionRevision, &m.checkPending)
	return m, err
}

// lockRecord reads a sign-in and locks its row until the write ends.
func lockRecord(ctx context.Context, tx *store.Tx, id string) (record, error) {
	r, err := scanRecord(tx.QueryRow(ctx, `SELECT `+recordColumns+` FROM sign_ins WHERE id = $1 FOR UPDATE`, id))
	if isNoRows(err) {
		return record{}, errNoSignIn
	}
	return r, err
}

// readRecord reads a sign-in without a lock.
func readRecord(ctx context.Context, q machines.Querier, id string) (record, error) {
	r, err := scanRecord(q.QueryRow(ctx, `SELECT `+recordColumns+` FROM sign_ins WHERE id = $1`, id))
	if isNoRows(err) {
		return record{}, errNoSignIn
	}
	return r, err
}

// lockMachineRow reads and locks the row of a sign-in on a machine. It reports false without one.
func lockMachineRow(ctx context.Context, tx *store.Tx, id, machineID string) (machineRow, bool, error) {
	m, err := scanMachineRow(tx.QueryRow(ctx, `
SELECT `+machineColumns+` FROM sign_in_machines WHERE sign_in_id = $1 AND machine_id = $2 FOR UPDATE`, id, machineID))
	if isNoRows(err) {
		return machineRow{}, false, nil
	}
	return m, err == nil, err
}

// lockHarness takes the lock of a harness's order until the write ends. Every change of the order
// or of the names of a harness holds it.
func lockHarness(ctx context.Context, tx *store.Tx, harness string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-sign-ins:' || $1, 0))", harness)
	return err
}

// recordStanding records a sign-in whose standing on a machine changed, and the ended agents that can or
// cannot resume because of it.
func recordStanding(ctx context.Context, tx *store.Tx, id string, change store.Change) error {
	if err := recordChange(tx, id, change); err != nil {
		return err
	}
	return agents.RecordSignInLeads(ctx, tx, id)
}

// recordChange records a saved or removed sign-in for the watch.
func recordChange(tx *store.Tx, id string, change store.Change) error {
	return tx.RecordOnce(store.ChangeRef{Topic: topic, Key: id, Change: change})
}

// recordChanges records each identifier as saved.
func recordChanges(tx *store.Tx, ids []string) error {
	for _, id := range ids {
		if err := recordChange(tx, id, store.Saved); err != nil {
			return err
		}
	}
	return nil
}

// collectIDs reads the first column of each row as an identifier.
func collectIDs(ctx context.Context, tx *store.Tx, sql string, args ...any) ([]string, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Account delivery and verification require the agent role even if the command
// was queued before the owner changed the machine to a dedicated test runner.
func agentMachine(ctx context.Context, q machines.Querier, id string) (bool, error) {
	var eligible bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT FROM machines WHERE id=$1 AND approval='approved' AND runs_agents)`, id).Scan(&eligible)
	return eligible, err
}

const agentMachineIDs = "SELECT id FROM machines WHERE approval='approved' AND runs_agents ORDER BY id"

// installedMachines returns the approved agent machines on which the harness is installed, in the order
// in which they joined.
func installedMachines(ctx context.Context, q machines.Querier, harness string) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT id, harnesses FROM machines WHERE approval = 'approved' AND runs_agents ORDER BY joined_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		if hasHarness(data, harness) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// hasHarness reports whether a stored harness inventory holds an installed harness of this slug.
func hasHarness(data []byte, harness string) bool {
	var found linkv1.HarnessesFound
	if len(data) == 0 || proto.Unmarshal(data, &found) != nil {
		return false
	}
	for _, h := range found.GetHarnesses() {
		if h.GetName() == harness && h.GetVersion() != "" {
			return true
		}
	}
	return false
}

// readSignIns projects every sign-in, or only the one of onlyID, in the order of each harness.
func readSignIns(ctx context.Context, q machines.Querier, onlyID string) ([]*lgtmv1.SignIn, error) {
	rows, err := q.Query(ctx, `SELECT `+recordColumns+` FROM sign_ins
WHERE $1 = '' OR id = $1 ORDER BY harness, position`, onlyID)
	if err != nil {
		return nil, err
	}
	var records []record
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		records = append(records, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, nil
	}

	machineRows, err := q.Query(ctx, `SELECT `+machineColumns+` FROM sign_in_machines
WHERE ($1 = '' OR sign_in_id = $1) AND machine_id IN (SELECT id FROM machines WHERE approval='approved' AND runs_agents)
ORDER BY sign_in_id, machine_id`, onlyID)
	if err != nil {
		return nil, err
	}
	bySignIn := map[string]map[string]machineRow{}
	for machineRows.Next() {
		m, err := scanMachineRow(machineRows)
		if err != nil {
			machineRows.Close()
			return nil, err
		}
		if bySignIn[m.signInID] == nil {
			bySignIn[m.signInID] = map[string]machineRow{}
		}
		bySignIn[m.signInID][m.machineID] = m
	}
	machineRows.Close()
	if err := machineRows.Err(); err != nil {
		return nil, err
	}

	attempts, err := readShownAttempts(ctx, q, onlyID)
	if err != nil {
		return nil, err
	}

	installed := map[string][]string{}
	out := make([]*lgtmv1.SignIn, 0, len(records))
	for _, r := range records {
		ids, ok := installed[r.harness]
		if !ok {
			if ids, err = installedMachines(ctx, q, r.harness); err != nil {
				return nil, err
			}
			installed[r.harness] = ids
		}
		signIn := publicSignIn(r, ids, bySignIn[r.id])
		if a, shown := attempts[r.id]; shown {
			signIn.Attempt = publicAttempt(a)
		}
		out = append(out, signIn)
	}
	return out, nil
}

// publicSignIn projects a sign-in for the website. Its machines are the approved machines that
// have its harness, then every other machine that has a row of it.
func publicSignIn(r record, installed []string, rows map[string]machineRow) *lgtmv1.SignIn {
	out := &lgtmv1.SignIn{
		Id: r.id, Harness: r.harness, RegistryId: r.registryID, Name: r.name, Enabled: r.enabled, Position: uint32(r.position),
		AddedAt:         timestamppb.New(r.addedAt),
		SecretChangedAt: timestamppb.New(r.secretChangedAt), Kind: methodKind(r.kind), Platform: r.platform,
	}
	hasSessions := false
	for _, row := range rows {
		hasSessions = hasSessions || row.hasSession
	}
	seen := map[string]bool{}
	add := func(machineID string) {
		if seen[machineID] {
			return
		}
		seen[machineID] = true
		row, found := rows[machineID]
		machine := &lgtmv1.SignInMachine{RunnerId: machineID, State: machineState(r, row, found, hasSessions)}
		if found {
			currentDescription := r.registryID == "" || r.documentRevision > 0 && row.descriptionRevision == r.documentRevision
			if machine.State == lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS && currentDescription && len(row.description) > 0 {
				var d lgtmv1.HarnessDescription
				if proto.Unmarshal(row.description, &d) == nil && d.SignedIn {
					machine.Description = &d
				}
			}
			machine.ProfilePending = row.checkPending && !currentDescription &&
				machine.State == lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS
			if machine.State == lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_REFUSED {
				machine.CheckFailure = row.checkFailure
			}
			machine.RefusedElsewhere = machine.State == lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS && refusedElsewhere(r, row, rows)
			machine.Preferred = row.preferred
			machine.Account = row.account
			if row.checkedAt != nil {
				machine.CheckedAt = timestamppb.New(*row.checkedAt)
			}
		}
		out.Machines = append(out.Machines, machine)
	}
	for _, id := range installed {
		add(id)
	}
	extra := make([]string, 0, len(rows))
	for id := range rows {
		extra = append(extra, id)
	}
	slices.Sort(extra)
	for _, id := range extra {
		add(id)
	}
	return out
}

// refusedElsewhere reports whether the provider refused the secret that works on this machine on
// another machine after the last check here. The machines of a sign-in that each hold a session of
// their own share no secret. A refusal of an earlier revision, and a check that errored at another
// step, say nothing about this machine.
func refusedElsewhere(r record, here machineRow, rows map[string]machineRow) bool {
	registry := r.registryID != ""
	if !registry && !r.hasToken {
		return false
	}
	for id, there := range rows {
		if id == here.machineID || there.state != "refused" || there.checkedAt == nil {
			continue
		}
		if registry && (there.checkFailure != lgtmv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED || there.sessionRevision != r.documentRevision) {
			continue
		}
		if here.checkedAt == nil || there.checkedAt.After(*here.checkedAt) {
			return true
		}
	}
	return false
}

// machineState is the state of a sign-in on one machine. A machine that the owner signed out shows
// signed out. A machine where the sign-in has neither a token nor a session shows no session for a
// sign-in with sessions, and signed out for a sign-in that waits for its first secret.
func machineState(r record, row machineRow, found, hasSessions bool) lgtmv1.SignInMachineState {
	if found && row.state == "signed_out" {
		return lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT
	}
	if r.registryID != "" && r.documentRevision > 0 {
		if !found || row.sessionRevision != r.documentRevision {
			return lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED
		}
	} else if !r.hasToken && !(found && row.hasSession) {
		if r.kind == subscriptionKind && (r.harness == HarnessCodex || r.harness == HarnessAntigravity || r.harness == HarnessCursor || hasSessions) {
			return lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NO_SESSION
		}
		return lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT
	}
	if !found {
		return lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED
	}
	switch row.state {
	case "works":
		return lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS
	case "refused":
		return lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_REFUSED
	default:
		return lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED
	}
}

// Keep the preference check in step with choiceColumns. Receiving a registry
// document only establishes which revision this machine can check.
func usableOn(r record, row machineRow, found bool) bool {
	if r.registryID != "" {
		return found && r.documentRevision > 0 && row.state == "works" && row.sessionRevision == r.documentRevision
	}
	return r.hasToken || (found && row.hasSession)
}
