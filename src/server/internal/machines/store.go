// Package machines keeps the server's record of machines and their join tokens.
package machines

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Approval is the standing of a machine.
type Approval string

const (
	ApprovalWaiting  Approval = "waiting"
	ApprovalApproved Approval = "approved"
)

// Errors of the registry. Each crosses the store unwrapped.
var (
	// ErrAgentLimitReached refuses another agent on a machine that runs its most agents. A place
	// becomes free when one of them ends.
	ErrAgentLimitReached = store.NewDomainError("The machine has reached its agent limit.")
	// ErrAccountRefused refuses an agent because its account is signed out or has no usage left, so
	// that no other agent of the account can start either.
	ErrAccountRefused = store.NewDomainError("The account cannot answer.")
	ErrNoMachine      = store.NewDomainError("No machine has that id.")
	ErrNameTaken      = store.NewDomainError("Another machine already has that name.")
	ErrNotWaiting     = store.NewDomainError("This machine does not wait for approval.")
	ErrInvalidName    = store.NewDomainError("A machine needs a name of 1 to 64 characters.")
	// ErrNoRole refuses a machine without a role, stage 2, part 11.
	ErrNoRole = store.NewDomainError("A machine needs at least one role.")
)

// Machine is the stored record of one machine.
type Machine struct {
	ID            string
	PublicKey     []byte
	HostName      string
	Name          string
	Approval      Approval
	StateRevision int64
	HostsServer   bool
	TokenID       string
	JoinedAt      time.Time
	ApprovedAt    *time.Time
	// ReadyAt is when the machine was ready for work for the first time. Absent until then.
	ReadyAt          *time.Time
	Facts            []byte
	Harnesses        []byte
	HarnessesScanned bool
	LastSeenAt       *time.Time
	LastAddress      string
	// Isolation is the encoded link Isolation of the last reported probe, and IsolationAt the time
	// of the event that carried it. Both are absent until the machine reported a probe.
	Isolation   []byte
	IsolationAt *time.Time
	// At least one runner role is enabled. TestSlots is
	// how many test items it runs at a time, where 0 means its number of processors. TestTools is
	// the encoded link TestToolsFound of the last scan, absent until the machine reported one.
	// Stage 2, part 11.
	RunsAgents    bool
	RunsTests     bool
	RunsPreviews  bool
	TestSlots     uint32
	TestTools     []byte
	TestMemoryCap *bool
	// OwnerAgentLimit is the owner's agent limit of the machine, 1 to 8,192, or nil for the machine's
	// own. When it is set, Facts carries it as the agent limit, so that every check of a full
	// machine and the Machines page use it. Stage 2, part 9, sprint B.
	OwnerAgentLimit *uint32
}

// RepositoryRoot returns the saved root when the runner reported one.
func (m Machine) RepositoryRoot() *string {
	var facts linkv1.Facts
	if proto.Unmarshal(m.Facts, &facts) != nil {
		return nil
	}
	return facts.RepositoryRoot
}

// NewMachine is what a join gives the registry.
type NewMachine struct {
	PublicKey   []byte
	HostName    string
	TokenID     string
	HostsServer bool
	HostKey     []byte
}

// Querier provides reads within either a read or a write transaction.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Registry keeps no state. Its writes take the transaction of the caller.
type Registry struct{}

// NewRegistry returns the registry.
func NewRegistry() *Registry { return &Registry{} }

const machineColumns = `id, public_key, host_name, name, approval, state_revision, hosts_server,
token_id, joined_at, approved_at, facts, harnesses, harnesses_scanned, last_seen_at, last_address,
isolation, isolation_at, runs_agents, runs_tests, runs_previews, test_slots, test_tools, test_memory_cap, owner_agent_limit, ready_at`

func scanMachine(row pgx.Row) (Machine, error) {
	var m Machine
	var ownerLimit *int32
	if err := row.Scan(&m.ID, &m.PublicKey, &m.HostName, &m.Name, &m.Approval, &m.StateRevision,
		&m.HostsServer, &m.TokenID, &m.JoinedAt, &m.ApprovedAt, &m.Facts, &m.Harnesses,
		&m.HarnessesScanned, &m.LastSeenAt, &m.LastAddress, &m.Isolation, &m.IsolationAt,
		&m.RunsAgents, &m.RunsTests, &m.RunsPreviews, &m.TestSlots, &m.TestTools, &m.TestMemoryCap, &ownerLimit, &m.ReadyAt); err != nil {
		return Machine{}, err
	}
	if ownerLimit != nil {
		limit := uint32(*ownerLimit)
		m.OwnerAgentLimit = &limit
		m.Facts = withAgentLimit(m.Facts, limit)
	}
	return m, nil
}

// withAgentLimit returns the encoded facts with the owner's agent limit in place of the machine's.
func withAgentLimit(encoded []byte, limit uint32) []byte {
	var facts linkv1.Facts
	if proto.Unmarshal(encoded, &facts) != nil {
		return encoded
	}
	facts.AgentLimit = limit
	data, err := proto.Marshal(&facts)
	if err != nil {
		return encoded
	}
	return data
}

// The bounds of the owner's agent limit of a machine. Stage 2, part 9, sprint B.
const (
	minOwnerAgentLimit = 1
	maxOwnerAgentLimit = agentcapacity.Max
)

// ErrInvalidAgentLimit refuses an agent limit outside 1 to 8,192.
var ErrInvalidAgentLimit = store.NewDomainError("The agent limit must be 1 to 8,192, or cleared.")

// SetAgentLimit sets the owner's agent limit of a machine, or clears it with 0, raises the
// revision of an approved machine when it changed, and reports whether it changed. The machine
// receives the limit in its state. An agent above a lowered limit keeps running.
func (r *Registry) SetAgentLimit(ctx context.Context, tx *store.Tx, id string, limit uint32) (bool, error) {
	if limit != 0 && (limit < minOwnerAgentLimit || limit > maxOwnerAgentLimit) {
		return false, ErrInvalidAgentLimit
	}
	var stored *int32
	if limit != 0 {
		value := int32(limit)
		stored = &value
	}
	tag, err := tx.Exec(ctx, `
UPDATE machines SET owner_agent_limit = $2,
    state_revision = state_revision + CASE WHEN approval = 'approved' THEN 1 ELSE 0 END
WHERE id = $1 AND owner_agent_limit IS DISTINCT FROM $2`, id, stored)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	return true, recordMachineChange(tx, id, store.Saved)
}

// CreateWaiting inserts a waiting machine at revision 1 and records the change.
func (r *Registry) CreateWaiting(ctx context.Context, tx *store.Tx, in NewMachine) (Machine, error) {
	id, err := store.NewID()
	if err != nil {
		return Machine{}, err
	}
	var hostKey []byte
	if len(in.HostKey) != 0 {
		hostKey = in.HostKey
	}
	m, err := scanMachine(tx.QueryRow(ctx, `
INSERT INTO machines (id, public_key, host_name, approval, state_revision, hosts_server, token_id, host_key)
VALUES ($1, $2, $3, 'waiting', 1, $4, $5, $6)
RETURNING `+machineColumns, id, in.PublicKey, in.HostName, in.HostsServer, in.TokenID, hostKey))
	if err != nil {
		return Machine{}, err
	}
	if err := recordMachineChange(tx, id, store.Saved); err != nil {
		return Machine{}, err
	}
	return m, nil
}

// Get returns the machine or ErrNoMachine.
func (r *Registry) Get(ctx context.Context, q Querier, id string) (Machine, error) {
	m, err := scanMachine(q.QueryRow(ctx, `SELECT `+machineColumns+` FROM machines WHERE id = $1`, id))
	if err == pgx.ErrNoRows {
		return Machine{}, ErrNoMachine
	}
	return m, err
}

// List returns every machine ordered by joined_at, then id.
func (r *Registry) List(ctx context.Context, q Querier) ([]Machine, error) {
	rows, err := q.Query(ctx, `SELECT `+machineColumns+` FROM machines ORDER BY joined_at, id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Machine, error) {
		return scanMachine(row)
	})
}

// SetApproved approves a waiting machine under a normalized name.
func (r *Registry) SetApproved(ctx context.Context, tx *store.Tx, id, name string) error {
	name, err := NormalizeName(name)
	if err != nil {
		return err
	}
	var approval Approval
	err = tx.QueryRow(ctx, `SELECT approval FROM machines WHERE id = $1 FOR NO KEY UPDATE`, id).Scan(&approval)
	if err == pgx.ErrNoRows {
		return ErrNoMachine
	}
	if err != nil {
		return err
	}
	if approval != ApprovalWaiting {
		return ErrNotWaiting
	}
	_, err = tx.Exec(ctx, `
UPDATE machines
SET name = $2, approval = 'approved', approved_at = clock_timestamp(), state_revision = state_revision + 1
WHERE id = $1`, id, name)
	if err != nil {
		return nameWriteError(err)
	}
	return recordMachineChange(tx, id, store.Saved)
}

// SetName renames a machine and reports whether anything changed.
func (r *Registry) SetName(ctx context.Context, tx *store.Tx, id, name string) (bool, error) {
	name, err := NormalizeName(name)
	if err != nil {
		return false, err
	}
	var current string
	err = tx.QueryRow(ctx, `SELECT name FROM machines WHERE id = $1 FOR NO KEY UPDATE`, id).Scan(&current)
	if err == pgx.ErrNoRows {
		return false, ErrNoMachine
	}
	if err != nil || current == name {
		return false, err
	}
	_, err = tx.Exec(ctx, `UPDATE machines SET name = $2, state_revision = state_revision + 1 WHERE id = $1`, id, name)
	if err != nil {
		return false, nameWriteError(err)
	}
	if err := recordMachineChange(tx, id, store.Saved); err != nil {
		return false, err
	}
	return true, nil
}

// Delete removes a machine of any standing, or returns ErrNoMachine.
func (r *Registry) Delete(ctx context.Context, tx *store.Tx, id string) error {
	tag, err := tx.Exec(ctx, `DELETE FROM machines WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNoMachine
	}
	if err := cancelInvited(ctx, tx, id); err != nil {
		return err
	}
	return recordMachineChange(tx, id, store.Removed)
}

// DeleteWaiting removes the machine only if it still waits, and reports whether it did.
func (r *Registry) DeleteWaiting(ctx context.Context, tx *store.Tx, id string) (bool, error) {
	tag, err := tx.Exec(ctx, `DELETE FROM machines WHERE id = $1 AND approval = 'waiting'`, id)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if err := cancelInvited(ctx, tx, id); err != nil {
		return false, err
	}
	if err := recordMachineChange(tx, id, store.Removed); err != nil {
		return false, err
	}
	return true, nil
}

// NormalizeName trims spaces, composes the name in Unicode normalization form C and checks the
// rules of a machine's name. The composition makes a name written with a combining accent and the
// same name written with a precomposed letter one name.
func NormalizeName(name string) (string, error) {
	if !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return "", ErrInvalidName
	}
	name = norm.NFC.String(strings.TrimSpace(name))
	if name == "" || len(name) > 64 {
		return "", ErrInvalidName
	}
	return name, nil
}

func nameWriteError(err error) error {
	var dbErr *store.Error
	if errors.As(err, &dbErr) && dbErr.SQLState == "23505" && dbErr.Constraint == "machines_approved_name" {
		return ErrNameTaken
	}
	return err
}

func recordMachineChange(tx *store.Tx, id string, change store.Change) error {
	return tx.Record(store.ChangeRef{Topic: "machines", Key: id, Change: change})
}

// Lock serializes machine changes for the remainder of the write.
func (r *Registry) Lock(ctx context.Context, tx *store.Tx, id string) (Machine, error) {
	return lockMachine(ctx, tx, id, ` FOR NO KEY UPDATE`)
}

// TryLock returns a retryable store error if another write holds the machine.
func (r *Registry) TryLock(ctx context.Context, tx *store.Tx, id string) (Machine, error) {
	return lockMachine(ctx, tx, id, ` FOR NO KEY UPDATE NOWAIT`)
}

func lockMachine(ctx context.Context, tx *store.Tx, id, lock string) (Machine, error) {
	m, err := scanMachine(tx.QueryRow(ctx, `SELECT `+machineColumns+` FROM machines WHERE id = $1`+lock, id))
	if err == pgx.ErrNoRows {
		return Machine{}, ErrNoMachine
	}
	return m, err
}

// ApplyFacts stores the declared facts of a validated report.
func (r *Registry) ApplyFacts(ctx context.Context, tx *store.Tx, id string, facts *linkv1.Facts) error {
	saved := &linkv1.Facts{
		Os: facts.GetOs(), Cores: facts.GetCores(), MemoryBytes: facts.GetMemoryBytes(),
		RunnerVersion: facts.GetRunnerVersion(), Workspace: facts.GetWorkspace(), AgentLimit: min(facts.GetAgentLimit(), agentcapacity.Max),
	}
	if facts != nil {
		saved.RepositoryRoot = facts.RepositoryRoot
		// The processor type of a runner, stage 2, part 11.
		saved.Arch = facts.Arch
	}
	data, err := proto.Marshal(saved)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE machines SET facts = $2 WHERE id = $1`, id, data)
	return err
}

// ApplyIsolation stores the probe of a validated Facts report and the time of its event. A report
// without a probe keeps the last one, because the machine's last reported isolation decides.
// Stage 2, part 12.
func (r *Registry) ApplyIsolation(ctx context.Context, tx *store.Tx, id string, isolation *linkv1.Isolation, at time.Time) error {
	if isolation == nil {
		return nil
	}
	saved := &linkv1.Isolation{
		Kind: isolation.GetKind(), State: isolation.GetState(), Version: isolation.Version,
		NestedHarnesses:      isolation.GetNestedHarnesses(),
		CodexExternalSandbox: isolation.GetCodexExternalSandbox(),
		// The private network of sprint B; unspecified from a runner that has none to report.
		PrivateNetwork: isolation.GetPrivateNetwork(),
	}
	if limits := isolation.GetLimits(); limits != nil {
		saved.Limits = &linkv1.IsolationLimits{
			MemoryMax: limits.GetMemoryMax(), MemoryHigh: limits.GetMemoryHigh(), CpuQuotaPercent: limits.GetCpuQuotaPercent(),
		}
	}
	data, err := proto.Marshal(saved)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE machines SET isolation = $2, isolation_at = $3 WHERE id = $1`, id, data, at)
	return err
}

// LastIsolation returns the machine's last reported probe, or nil when it reported none.
func (m Machine) LastIsolation() *linkv1.Isolation {
	if m.Isolation == nil {
		return nil
	}
	var isolation linkv1.Isolation
	if proto.Unmarshal(m.Isolation, &isolation) != nil {
		return nil
	}
	return &isolation
}

// IsolationWorks reports whether the machine's last reported probe passed. A machine without a
// working sandbox runs no agent (rules 37 and 38 of part 12).
func (m Machine) IsolationWorks() bool {
	return m.LastIsolation().GetState() == linkv1.IsolationState_ISOLATION_STATE_WORKS
}

// ApplyHarnesses stores a validated inventory and marks even an empty scan as complete.
func (r *Registry) ApplyHarnesses(ctx context.Context, tx *store.Tx, id string, report *linkv1.HarnessesFound) error {
	inventory := &linkv1.HarnessesFound{}
	for _, harness := range report.GetHarnesses() {
		entry := &linkv1.Harness{Name: harness.GetName(), Interactive: harness.GetInteractive()}
		if harness != nil && harness.Version != nil {
			entry.Version = proto.String(harness.GetVersion())
		}
		if found := harness.GetPath(); found != "" && len(found) <= 1024 && utf8.ValidString(found) && !strings.ContainsRune(found, 0) {
			entry.Path = proto.String(found)
		}
		inventory.Harnesses = append(inventory.Harnesses, entry)
	}
	data, err := proto.Marshal(inventory)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE machines SET harnesses = $2, harnesses_scanned = true WHERE id = $1`, id, data)
	return err
}

// Starting reports whether an approved machine has not finished its first start.
func (m Machine) Starting() bool {
	return m.Approval == ApprovalApproved && m.ApprovedAt != nil && m.ReadyAt == nil
}

// NoteReady ends the first start of a machine.
func (r *Registry) NoteReady(ctx context.Context, tx *store.Tx, id string) error {
	_, err := tx.Exec(ctx, `UPDATE machines SET ready_at = clock_timestamp() WHERE id = $1`, id)
	return err
}

// NoteSeen saves the last contact of a disconnected stream on the machine.
func (r *Registry) NoteSeen(ctx context.Context, tx *store.Tx, id string, at time.Time, address string) error {
	_, err := tx.Exec(ctx, `UPDATE machines SET last_seen_at = $2, last_address = $3 WHERE id = $1`, id, at, address)
	return err
}

// Touch records a saved reference after a set of changes to one machine.
func (r *Registry) Touch(_ context.Context, tx *store.Tx, id string) error {
	return recordMachineChange(tx, id, store.Saved)
}

// Standing returns the link's view of the machine's stored approval and revision.
func Standing(machine Machine) *linkv1.MachineState {
	standing := &linkv1.MachineState{Approval: linkv1.Approval_APPROVAL_WAITING, Revision: uint64(machine.StateRevision)}
	if machine.Approval == ApprovalApproved {
		standing.Approval = linkv1.Approval_APPROVAL_APPROVED
		standing.Name = machine.Name
		// The roles and the test slots of an approved machine, stage 2, part 11. A waiting machine
		// receives no work, so its standing carries none.
		standing.RunsAgents = machine.RunsAgents
		standing.RunsTests = machine.RunsTests
		standing.RunsPreviews = machine.RunsPreviews
		standing.TestSlots = machine.TestSlots
		// The owner's agent limit, which the runner uses for new starts. Stage 2, part 9, sprint B.
		standing.AgentLimit = machine.OwnerAgentLimit
	}
	return standing
}

// ApplyTestTools stores the test tools of a validated TestToolsFound report and whether the
// machine reported the memory cap of its test runs. Stage 2, part 11.
func (r *Registry) ApplyTestTools(ctx context.Context, tx *store.Tx, id string, report *linkv1.TestToolsFound) error {
	saved := &linkv1.TestToolsFound{}
	for _, tool := range report.GetTools() {
		entry := &linkv1.TestTool{Name: tool.GetName()}
		if tool.Version != nil {
			entry.Version = proto.String(tool.GetVersion())
		}
		saved.Tools = append(saved.Tools, entry)
	}
	data, err := proto.Marshal(saved)
	if err != nil {
		return err
	}
	if data == nil {
		data = []byte{}
	}
	_, err = tx.Exec(ctx, `UPDATE machines SET test_tools = $2, test_memory_cap = $3 WHERE id = $1`,
		id, data, report.GetMemoryCap())
	if err != nil {
		return err
	}
	return recordMachineChange(tx, id, store.Saved)
}

// SetRoles sets the roles and the test slots of a machine, raises its revision when anything
// changed, and reports whether anything changed. At least one role is on. Stage 2, part 11.
func (r *Registry) SetRoles(ctx context.Context, tx *store.Tx, id string, runsAgents, runsTests, runsPreviews bool, testSlots uint32) (bool, error) {
	if !runsAgents && !runsTests && !runsPreviews {
		return false, ErrNoRole
	}
	tag, err := tx.Exec(ctx, `
UPDATE machines SET runs_agents = $2, runs_tests = $3, runs_previews = $4, test_slots = $5,
    state_revision = state_revision + CASE WHEN approval = 'approved' THEN 1 ELSE 0 END
WHERE id = $1 AND (runs_agents, runs_tests, runs_previews, test_slots) IS DISTINCT FROM ($2, $3, $4, $5)`,
		id, runsAgents, runsTests, runsPreviews, int64(testSlots))
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	return true, recordMachineChange(tx, id, store.Saved)
}

// Processors returns the number of processors that the machine reported, or 0 before its facts.
func (m Machine) Processors() uint32 {
	var facts linkv1.Facts
	if proto.Unmarshal(m.Facts, &facts) != nil {
		return 0
	}
	return facts.GetCores()
}

// TestToolsFound returns the test tools that the machine reported, or nil before its first scan.
func (m Machine) TestToolsFound() *linkv1.TestToolsFound {
	if m.TestTools == nil {
		return nil
	}
	var found linkv1.TestToolsFound
	if proto.Unmarshal(m.TestTools, &found) != nil {
		return nil
	}
	found.MemoryCap = m.TestMemoryCap != nil && *m.TestMemoryCap
	return &found
}
