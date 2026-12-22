package signins

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The tokens of the tests. Each is long enough to be found in any row or reply that leaks it.
const (
	firstToken  = "sk-ant-oat01-FIRSTtokenThatMustNeverLeave0001"
	secondToken = "sk-ant-oat01-SECONDtokenThatMustNeverLeave002"
)

// memorySecrets is the tests' OpenBao: it keeps each secret by name.
type memorySecrets struct {
	mu     sync.Mutex
	values map[string][]byte
}

func (m *memorySecrets) WriteSecret(_ context.Context, name string, value []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[name] = bytes.Clone(value)
	return nil
}

func (m *memorySecrets) ReadSecret(_ context.Context, name string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[name]
	return bytes.Clone(value), ok, nil
}

func (m *memorySecrets) DeleteSecret(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, name)
	return nil
}

func (m *memorySecrets) get(name string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[name]
	return string(value), ok
}

// noCommands is a link without connected machines.
type noCommands struct{}

func (noCommands) Presence(context.Context, machines.Querier, []string) (map[string]machines.Presence, error) {
	return map[string]machines.Presence{}, nil
}

func (noCommands) EnqueueCommand(context.Context, *store.Tx, string, *linkv1.Command, time.Duration) (string, error) {
	return "", nil
}

type fixture struct {
	store   *store.Store
	service *Service
	secrets *memorySecrets
	keys    int
}

func newFixture(t *testing.T, schema string) *fixture {
	t.Helper()
	config := storetest.NewDatabase(t, schema)
	ctx := t.Context()
	s, err := store.Open(ctx, config, store.ConnectionPolicy{})
	if err != nil {
		t.Fatalf("Opening the fixture store failed: %v", err)
	}
	return fixtureWithStore(t, s)
}

func fixtureWithStore(t *testing.T, s *store.Store) *fixture {
	t.Helper()
	t.Cleanup(s.Close)
	if err := s.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		agents.Migrations(), Migrations()); err != nil {
		t.Fatalf("Applying the migrations failed: %v", err)
	}
	secrets := &memorySecrets{values: map[string][]byte{}}
	service := NewService(Options{Store: s, Secrets: secrets, Registry: machines.NewRegistry(), Commands: noCommands{}})
	return &fixture{store: s, service: service, secrets: secrets}
}

func request[T any](f *fixture, msg *T) *connect.Request[T] {
	f.keys++
	req := connect.NewRequest(msg)
	req.Header().Set(store.RequestKeyHeader, fmt.Sprintf("key-%d", f.keys))
	return req
}

func requireCode(t *testing.T, err error, code connect.Code) {
	t.Helper()
	if connect.CodeOf(err) != code {
		t.Fatalf("The call returned %v, want the code %s.", err, code)
	}
}

// addMachine stores an approved machine on which the named harnesses are installed.
func (f *fixture) addMachine(t *testing.T, name string, harnesses ...string) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	found := &linkv1.HarnessesFound{}
	for _, h := range harnesses {
		version := "1.0.0"
		found.Harnesses = append(found.Harnesses, &linkv1.Harness{Name: h, Version: &version})
	}
	data, err := proto.Marshal(found)
	if err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{byte(len(name))}, 32)
	key[0] = byte(f.keys + 1)
	f.keys++
	err = f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO machines (id, public_key, host_name, name, approval, state_revision, token_id, harnesses, harnesses_scanned)
VALUES ($1, $2, $3, $3, 'approved', 1, $4, $5, true)`, id, key, name, "token-"+id, data)
		return err
	})
	if err != nil {
		t.Fatalf("Storing the machine failed: %v", err)
	}
	return id
}

func (f *fixture) add(t *testing.T, harness, name, token string) *lgtmv1.SignIn {
	t.Helper()
	msg := &lgtmv1.AddSignInRequest{Harness: harness, Name: name}
	if token != "" {
		msg.Secret = &lgtmv1.AddSignInRequest_ClaudeToken{ClaudeToken: token}
	}
	reply, err := f.service.AddSignIn(t.Context(), request(f, msg))
	if err != nil {
		t.Fatalf("AddSignIn(%s) failed: %v", name, err)
	}
	return reply.Msg.GetSignIn()
}

// snapshot reads every sign-in as the watch projects it.
func (f *fixture) snapshot(t *testing.T) []*lgtmv1.SignIn {
	t.Helper()
	var out []*lgtmv1.SignIn
	err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		out, err = readSignIns(ctx, tx, "")
		return err
	})
	if err != nil {
		t.Fatalf("Reading the sign-ins failed: %v", err)
	}
	return out
}

// dump returns every row of the database as text, for a search of a secret.
func (f *fixture) dump(t *testing.T) string {
	t.Helper()
	var text strings.Builder
	err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT format('%I.%I', table_schema, table_name) FROM information_schema.tables
WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'`)
		if err != nil {
			return err
		}
		var tables []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return err
			}
			tables = append(tables, name)
		}
		rows.Close()
		for _, table := range tables {
			var all string
			if err := tx.QueryRow(ctx, `SELECT coalesce(string_agg(t::text, E'\n'), '') FROM `+table+` t`).Scan(&all); err != nil {
				return err
			}
			text.WriteString(all)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Dumping the database failed: %v", err)
	}
	return text.String()
}

func positions(signIns []*lgtmv1.SignIn) map[string]uint32 {
	out := map[string]uint32{}
	for _, s := range signIns {
		out[s.GetName()] = s.GetPosition()
	}
	return out
}

// Rules 2, 3, 4, 9 and the bounds of AddSignIn: the token lives only in OpenBao, a name is unique
// within its harness, a Codex sign-in refuses a token, and a new sign-in goes last.
func TestAddSignInKeepsTheTokenOnlyInOpenBao(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "signins_add")
	machine := f.addMachine(t, "studio", HarnessClaude)

	first := f.add(t, HarnessClaude, "Personal", firstToken)
	if got, ok := f.secrets.get(tokenName(first.GetId())); !ok || got != firstToken {
		t.Fatalf("OpenBao holds %q under the sign-in's name, want the token.", got)
	}
	if strings.Contains(first.String(), firstToken) {
		t.Fatal("The reply of AddSignIn holds the token.")
	}
	if first.GetPosition() != 0 || !first.GetEnabled() || first.GetHarness() != HarnessClaude {
		t.Fatalf("The new sign-in is %v, want an enabled Claude Code sign-in at position 0.", first)
	}
	if len(first.GetMachines()) != 1 || first.GetMachines()[0].GetClientId() != machine ||
		first.GetMachines()[0].GetState() != lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED {
		t.Fatalf("The machines of the new sign-in are %v, want the one machine with Claude Code, not checked.", first.GetMachines())
	}

	second := f.add(t, HarnessClaude, "Work", "")
	if second.GetPosition() != 1 {
		t.Fatalf("The second sign-in is at position %d, want 1.", second.GetPosition())
	}
	if state := second.GetMachines()[0].GetState(); state != lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT {
		t.Fatalf("A Claude Code sign-in without a token shows %v, want signed out.", state)
	}
	codex := f.add(t, HarnessCodex, "Personal", "")
	if codex.GetPosition() != 0 {
		t.Fatalf("The first Codex sign-in is at position %d, want 0, because each harness has its own order.", codex.GetPosition())
	}
	for _, harness := range []string{HarnessAntigravity, HarnessCursor} {
		signIn := f.add(t, harness, "Personal", "")
		if signIn.GetHarness() != harness || signIn.GetPosition() != 0 {
			t.Errorf("The first %s sign-in must have its own position 0, got %v.", harness, signIn)
		}
	}

	_, err := f.service.AddSignIn(t.Context(), request(f, &lgtmv1.AddSignInRequest{Harness: HarnessClaude, Name: "Personal"}))
	requireCode(t, err, connect.CodeAlreadyExists)
	_, err = f.service.AddSignIn(t.Context(), request(f, &lgtmv1.AddSignInRequest{
		Harness: HarnessCodex, Name: "Other", Secret: &lgtmv1.AddSignInRequest_ClaudeToken{ClaudeToken: secondToken},
	}))
	requireCode(t, err, connect.CodeInvalidArgument)
	_, err = f.service.AddSignIn(t.Context(), request(f, &lgtmv1.AddSignInRequest{
		Harness: HarnessClaude, Name: "Spaced", Secret: &lgtmv1.AddSignInRequest_ClaudeToken{ClaudeToken: "has a space"},
	}))
	requireCode(t, err, connect.CodeInvalidArgument)
	_, err = f.service.AddSignIn(t.Context(), request(f, &lgtmv1.AddSignInRequest{Harness: "unknown", Name: "Later"}))
	requireCode(t, err, connect.CodeInvalidArgument)
	_, err = f.service.AddSignIn(t.Context(), request(f, &lgtmv1.AddSignInRequest{Harness: HarnessClaude, Name: strings.Repeat("n", 65)}))
	requireCode(t, err, connect.CodeInvalidArgument)
	_, err = f.service.AddSignIn(t.Context(), connect.NewRequest(&lgtmv1.AddSignInRequest{Harness: HarnessClaude, Name: "Unkeyed"}))
	requireCode(t, err, connect.CodeInvalidArgument)

	replaced, err := f.service.ReplaceSignInSecret(t.Context(), request(f, &lgtmv1.ReplaceSignInSecretRequest{
		SignInId: first.GetId(), Secret: &lgtmv1.ReplaceSignInSecretRequest_ClaudeToken{ClaudeToken: secondToken},
	}))
	if err != nil {
		t.Fatalf("ReplaceSignInSecret failed: %v", err)
	}
	if got, _ := f.secrets.get(tokenName(first.GetId())); got != secondToken {
		t.Fatal("OpenBao does not hold the replaced token.")
	}
	if !replaced.Msg.GetSignIn().GetSecretChangedAt().AsTime().After(first.GetSecretChangedAt().AsTime()) {
		t.Fatal("The replaced token did not move the time of the secret's change.")
	}
	_, err = f.service.ReplaceSignInSecret(t.Context(), request(f, &lgtmv1.ReplaceSignInSecretRequest{
		SignInId: codex.GetId(), Secret: &lgtmv1.ReplaceSignInSecretRequest_ClaudeToken{ClaudeToken: secondToken},
	}))
	requireCode(t, err, connect.CodeInvalidArgument)

	dump := f.dump(t)
	for _, token := range []string{firstToken, secondToken} {
		if strings.Contains(dump, token) {
			t.Fatal("A row of the database holds a token.")
		}
	}
}

// Rules 8, 9, 10 and 71 and UpdateSignIn: a move shifts the sign-ins between, a name stays unique,
// a turned-off sign-in loses its mark for new agents, and an empty model clears it.
func TestUpdateSignInMovesRenamesAndTurnsOff(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "signins_update")
	machine := f.addMachine(t, "studio", HarnessClaude)
	a := f.add(t, HarnessClaude, "A", firstToken)
	f.add(t, HarnessClaude, "B", secondToken)
	c := f.add(t, HarnessClaude, "C", firstToken+"c")

	position := uint32(0)
	if _, err := f.service.UpdateSignIn(t.Context(), request(f, &lgtmv1.UpdateSignInRequest{SignInId: c.GetId(), Position: &position})); err != nil {
		t.Fatalf("Moving C first failed: %v", err)
	}
	if got := positions(f.snapshot(t)); got["C"] != 0 || got["A"] != 1 || got["B"] != 2 {
		t.Fatalf("The order after moving C first is %v, want C 0, A 1, B 2.", got)
	}
	far := uint32(99)
	if _, err := f.service.UpdateSignIn(t.Context(), request(f, &lgtmv1.UpdateSignInRequest{SignInId: c.GetId(), Position: &far})); err != nil {
		t.Fatalf("Moving C past the end failed: %v", err)
	}
	if got := positions(f.snapshot(t)); got["A"] != 0 || got["B"] != 1 || got["C"] != 2 {
		t.Fatalf("The order after moving C past the end is %v, want A 0, B 1, C 2.", got)
	}

	taken := "B"
	_, err := f.service.UpdateSignIn(t.Context(), request(f, &lgtmv1.UpdateSignInRequest{SignInId: a.GetId(), Name: &taken}))
	requireCode(t, err, connect.CodeAlreadyExists)

	model := "claude-opus-5-5"
	reply, err := f.service.UpdateSignIn(t.Context(), request(f, &lgtmv1.UpdateSignInRequest{SignInId: a.GetId(), DefaultModelId: &model}))
	if err != nil || reply.Msg.GetSignIn().GetDefaultModelId() != model {
		t.Fatalf("Setting the model returned %v, %v.", reply, err)
	}
	empty := ""
	reply, err = f.service.UpdateSignIn(t.Context(), request(f, &lgtmv1.UpdateSignInRequest{SignInId: a.GetId(), DefaultModelId: &empty}))
	if err != nil || reply.Msg.GetSignIn().DefaultModelId != nil {
		t.Fatalf("Clearing the model returned %v, %v.", reply, err)
	}

	if _, err := f.service.SetMachinePreferred(t.Context(), request(f, &lgtmv1.SetMachinePreferredRequest{
		SignInId: a.GetId(), ClientId: machine, Preferred: true,
	})); err != nil {
		t.Fatalf("Marking A for new agents failed: %v", err)
	}
	off := false
	reply, err = f.service.UpdateSignIn(t.Context(), request(f, &lgtmv1.UpdateSignInRequest{SignInId: a.GetId(), Enabled: &off}))
	if err != nil {
		t.Fatalf("Turning A off failed: %v", err)
	}
	if reply.Msg.GetSignIn().GetEnabled() || reply.Msg.GetSignIn().GetMachines()[0].GetPreferred() {
		t.Fatalf("A after it was turned off is %v, want turned off and unmarked.", reply.Msg.GetSignIn())
	}
	_, err = f.service.SetMachinePreferred(t.Context(), request(f, &lgtmv1.SetMachinePreferredRequest{
		SignInId: a.GetId(), ClientId: machine, Preferred: true,
	}))
	requireCode(t, err, connect.CodeFailedPrecondition)
}

// Rules 8, 70 and 71: one sign-in of a harness is marked on a machine, and a sign-out removes the
// token, shows signed out, and drops the mark.
func TestPreferredMarkAndSignOut(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "signins_sign_out")
	machine := f.addMachine(t, "studio", HarnessClaude)
	a := f.add(t, HarnessClaude, "A", firstToken)
	b := f.add(t, HarnessClaude, "B", secondToken)
	waiting := f.add(t, HarnessClaude, "Waiting", "")

	mark := func(id string) {
		t.Helper()
		if _, err := f.service.SetMachinePreferred(t.Context(), request(f, &lgtmv1.SetMachinePreferredRequest{
			SignInId: id, ClientId: machine, Preferred: true,
		})); err != nil {
			t.Fatalf("Marking a sign-in for new agents failed: %v", err)
		}
	}
	mark(a.GetId())
	mark(b.GetId())
	preferred := map[string]bool{}
	for _, s := range f.snapshot(t) {
		preferred[s.GetName()] = s.GetMachines()[0].GetPreferred()
	}
	if preferred["A"] || !preferred["B"] {
		t.Fatalf("The marks after marking B are %v, want only B.", preferred)
	}
	_, err := f.service.SetMachinePreferred(t.Context(), request(f, &lgtmv1.SetMachinePreferredRequest{
		SignInId: waiting.GetId(), ClientId: machine, Preferred: true,
	}))
	requireCode(t, err, connect.CodeFailedPrecondition)
	_, err = f.service.SetMachinePreferred(t.Context(), request(f, &lgtmv1.SetMachinePreferredRequest{
		SignInId: a.GetId(), ClientId: "0190a000-0000-7000-8000-000000000000", Preferred: true,
	}))
	requireCode(t, err, connect.CodeNotFound)

	if _, err := f.service.SignOut(t.Context(), request(f, &lgtmv1.SignInServiceSignOutRequest{SignInId: b.GetId()})); err != nil {
		t.Fatalf("SignOut failed: %v", err)
	}
	if _, ok := f.secrets.get(tokenName(b.GetId())); ok {
		t.Fatal("OpenBao still holds the token after the sign-out.")
	}
	for _, s := range f.snapshot(t) {
		if s.GetName() != "B" {
			continue
		}
		m := s.GetMachines()[0]
		if m.GetState() != lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT || m.GetPreferred() {
			t.Fatalf("B on the machine after the sign-out is %v, want signed out and unmarked.", m)
		}
	}
	_, err = f.service.SetMachinePreferred(t.Context(), request(f, &lgtmv1.SetMachinePreferredRequest{
		SignInId: b.GetId(), ClientId: machine, Preferred: true,
	}))
	requireCode(t, err, connect.CodeFailedPrecondition)
}

// Rule 12: a removal stops the sign-in's agents first, deletes its secrets from OpenBao, removes
// its records, and closes the gap in the order.
func TestRemoveSignInStopsAgentsAndDeletesSecrets(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "signins_remove")
	machine := f.addMachine(t, "studio", HarnessCodex)
	a := f.add(t, HarnessClaude, "A", firstToken)
	f.add(t, HarnessClaude, "B", secondToken)
	codex := f.add(t, HarnessCodex, "Codex", "")
	f.plantSession(t, codex.GetId(), HarnessCodex, machine, codexSession("old"), 1)

	var stopped []string
	f.service.SetStopAgents(func(_ context.Context, _ *store.Tx, id string) error {
		stopped = append(stopped, id)
		return nil
	})
	for _, id := range []string{a.GetId(), codex.GetId()} {
		if _, err := f.service.RemoveSignIn(t.Context(), request(f, &lgtmv1.RemoveSignInRequest{SignInId: id})); err != nil {
			t.Fatalf("RemoveSignIn failed: %v", err)
		}
	}
	if len(stopped) != 2 || stopped[0] != a.GetId() || stopped[1] != codex.GetId() {
		t.Fatalf("The removal stopped the agents of %v, want both removed sign-ins.", stopped)
	}
	if _, ok := f.secrets.get(tokenName(a.GetId())); ok {
		t.Fatal("OpenBao still holds the token of the removed sign-in.")
	}
	if _, ok := f.secrets.get(sessionName(codex.GetId(), machine)); ok {
		t.Fatal("OpenBao still holds the session of the removed sign-in.")
	}
	signIns := f.snapshot(t)
	if len(signIns) != 1 || signIns[0].GetName() != "B" || signIns[0].GetPosition() != 0 {
		t.Fatalf("The sign-ins after the removals are %v, want B alone at position 0.", signIns)
	}
	_, err := f.service.RemoveSignIn(t.Context(), request(f, &lgtmv1.RemoveSignInRequest{SignInId: a.GetId()}))
	requireCode(t, err, connect.CodeNotFound)
}
