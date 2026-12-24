package signins

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
)

// heldLink is a command link whose every machine is connected. It keeps the commands it queues.
type heldLink struct {
	mu       sync.Mutex
	commands []*linkv1.Command
}

func (l *heldLink) Presence(_ context.Context, _ machines.Querier, ids []string) (map[string]machines.Presence, error) {
	out := map[string]machines.Presence{}
	for _, id := range ids {
		out[id] = machines.Presence{Held: true}
	}
	return out, nil
}

func (l *heldLink) EnqueueCommand(_ context.Context, _ *store.Tx, _ string, command *linkv1.Command, _ time.Duration) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.commands = append(l.commands, command)
	return store.NewID()
}

// stops returns the agents to which a Stop was queued.
func (l *heldLink) stops() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, command := range l.commands {
		if stop := command.GetStopAgent(); stop != nil {
			out = append(out, stop.GetAgentId())
		}
	}
	return out
}

// write runs fn in one write of the fixture's store.
func (f *fixture) write(t *testing.T, fn func(ctx context.Context, tx *store.Tx) error) {
	t.Helper()
	if err := f.store.Write(t.Context(), fn); err != nil {
		t.Fatalf("The write failed: %v", err)
	}
}

// names returns the names of the choices, in order.
func names(choices []agents.SignInChoice) string {
	var out []string
	for _, c := range choices {
		out = append(out, c.Name)
	}
	return strings.Join(out, ",")
}

// Rules 8, 10 and 43: the candidates of a machine are the enabled sign-ins of the harness that can
// be used there, in the order of the harness; the preferred one is the machine's mark while it can
// be used, and otherwise the first candidate. A token serves every machine, a session only its own.
func TestChoiceFollowsTheOrderTheMarkAndTheMachine(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "signins_choice")
	first := f.addMachine(t, "studio", HarnessClaude, HarnessCodex)
	second := f.addMachine(t, "laptop", HarnessClaude, HarnessCodex)
	a := f.add(t, HarnessClaude, "A", firstToken)
	b := f.add(t, HarnessClaude, "B", secondToken)
	f.add(t, HarnessClaude, "Waiting", "")
	off := f.add(t, HarnessClaude, "Off", firstToken+"x")
	if _, err := f.service.UpdateSignIn(t.Context(), request(f, &lgtmv1.UpdateSignInRequest{
		SignInId: off.GetId(), Enabled: proto.Bool(false),
	})); err != nil {
		t.Fatalf("Turning the sign-in off failed: %v", err)
	}
	codex := f.add(t, HarnessCodex, "Codex", "")
	f.plantSession(t, codex.GetId(), HarnessCodex, first, codexSession("first"), 1)

	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		candidates, err := Candidates(ctx, tx, first, HarnessClaude)
		if err != nil {
			return err
		}
		if got := names(candidates); got != "A,B" {
			t.Errorf("The candidates of Claude Code are %q, want A,B.", got)
		}
		preferred, ok, err := Preferred(ctx, tx, first, HarnessClaude)
		if err != nil || !ok || preferred.ID != a.GetId() {
			t.Errorf("The preferred sign-in is %v %v %v, want A as the first in the order.", preferred, ok, err)
		}
		for _, check := range []struct {
			machine, harness, id string
			want                 bool
		}{
			{first, HarnessCodex, codex.GetId(), true},
			{second, HarnessCodex, codex.GetId(), false},
			{first, HarnessClaude, codex.GetId(), false},
			{first, HarnessClaude, off.GetId(), false},
		} {
			if _, ok, err := Usable(ctx, tx, check.machine, check.harness, check.id); err != nil || ok != check.want {
				t.Errorf("Usable(%s, %s) is %v %v, want %v.", check.harness, check.id, ok, err, check.want)
			}
		}
		return nil
	})

	if _, err := f.service.SetMachinePreferred(t.Context(), request(f, &lgtmv1.SetMachinePreferredRequest{
		SignInId: b.GetId(), RunnerId: second, Preferred: true,
	})); err != nil {
		t.Fatalf("Marking B failed: %v", err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		for machine, want := range map[string]string{first: a.GetId(), second: b.GetId()} {
			preferred, ok, err := Preferred(ctx, tx, machine, HarnessClaude)
			if err != nil || !ok || preferred.ID != want {
				t.Errorf("The preferred sign-in of a machine is %v %v %v, want %s.", preferred, ok, err, want)
			}
		}
		return nil
	})
}

// limited is the usage of an account that blocks every model.
type limited struct{}

func (limited) Blocks(time.Time, string) bool { return true }

// Rules 43 and 44: a worker takes the first offered choice on the first sign-in whose account is not
// near its limit. A harness whose every sign-in is limited counts as limited, and a harness without
// any usable sign-in as well; a description that offers nothing keeps its refusal.
func TestWorkerChoiceSkipsALimitedSignIn(t *testing.T) {
	t.Parallel()
	candidates := []selection.Candidate{{Harness: HarnessClaude, Model: "opus"}, {Harness: HarnessClaude}}
	all := func(selection.Candidate) bool { return true }
	now := time.Now()
	if launch, index, outcome := selection.ChooseSignIn(candidates, now, all, []selection.Usage{limited{}, nil}); outcome != selection.Chosen ||
		index != 1 || launch.Model != "opus" {
		t.Fatalf("The choice is %v on sign-in %d (%v), want opus on the second sign-in.", launch, index, outcome)
	}
	if _, _, outcome := selection.ChooseSignIn(candidates, now, all, []selection.Usage{limited{}, limited{}}); outcome != selection.UsageLimited {
		t.Fatalf("Two limited sign-ins give %v, want UsageLimited.", outcome)
	}
	if _, _, outcome := selection.ChooseSignIn(candidates, now, all, nil); outcome != selection.UsageLimited {
		t.Fatalf("No usable sign-in gives %v, want UsageLimited.", outcome)
	}
	none := func(selection.Candidate) bool { return false }
	if _, _, outcome := selection.ChooseSignIn(candidates, now, none, nil); outcome != selection.Unavailable {
		t.Fatalf("A description that offers nothing gives %v, want Unavailable.", outcome)
	}
}

// machineState returns the state of a sign-in on a machine as the page shows it.
func (f *fixture) machineState(t *testing.T, id, machine string) *lgtmv1.SignInMachine {
	t.Helper()
	for _, s := range f.snapshot(t) {
		if s.GetId() != id {
			continue
		}
		for _, m := range s.GetMachines() {
			if m.GetRunnerId() == machine {
				return m
			}
		}
	}
	return nil
}

// Rule 40: a description or a start records the outcome of its sign-in on its machine, with the
// account that the harness reports. A machine that the owner signed out stays signed out.
func TestOutcomeOfAStartOrDescription(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "signins_outcome")
	machine := f.addMachine(t, "studio", HarnessClaude)
	a := f.add(t, HarnessClaude, "A", firstToken)
	record := func(works bool, account *string) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return RecordOutcome(ctx, tx, machine, a.GetId(), works, account)
		})
	}
	record(true, proto.String("owner@example.com"))
	if m := f.machineState(t, a.GetId(), machine); m.GetState() != lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS ||
		m.GetAccount() != "owner@example.com" || m.GetCheckedAt() == nil {
		t.Fatalf("A on the machine after a working start is %v, want works with its account.", m)
	}
	record(false, nil)
	if m := f.machineState(t, a.GetId(), machine); m.GetState() != lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_REFUSED ||
		m.GetAccount() != "owner@example.com" {
		t.Fatalf("A on the machine after a refused start is %v, want refused with the account kept.", m)
	}
	if _, err := f.service.SignOut(t.Context(), request(f, &lgtmv1.SignInServiceSignOutRequest{SignInId: a.GetId()})); err != nil {
		t.Fatalf("SignOut failed: %v", err)
	}
	record(true, nil)
	if m := f.machineState(t, a.GetId(), machine); m.GetState() != lgtmv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT {
		t.Fatalf("A on the machine after the sign-out is %v, want signed out.", m)
	}
}

// addAgent stores an agent of the machine whose current start received the sign-in at a revision.
func (f *fixture) addAgent(t *testing.T, machine, signInID string, revision int64, state string) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	project, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	var start *string
	if state != "stopped" {
		start = proto.String("start-" + id)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, start_id, holds_folder,
    last_turn, last_item_number, thread_revision, state_thread_revision, sign_in_id, sign_in_revision)
VALUES ($1, $2, $3, 'Project lead', 'claude', 3, $4, $5, $6, 1, 1, 1, 1, $7, $8)`,
			id, project, machine, state, start, state != "stopped", signInID, revision)
		return err
	})
	return id
}

// stopOwner returns who asked for the stop of the agent's current start, or empty.
func (f *fixture) stopOwner(t *testing.T, agentID string) string {
	t.Helper()
	var owner string
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, `
SELECT coalesce((SELECT owner_requested_by FROM agent_stop_intents WHERE agent_id = $1), '')`, agentID).Scan(&owner)
	})
	return owner
}

// renewal returns the agent's mark of a changed secret, or empty.
func (f *fixture) renewal(t *testing.T, agentID string) string {
	t.Helper()
	var renewal string
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, `SELECT coalesce(sign_in_renewal, '') FROM agents WHERE id = $1`, agentID).Scan(&renewal)
	})
	return renewal
}

// Rules 12, 16 and 21: a machine may fetch the sign-in of its agent's current start after the start
// command settled; a new secret stops an idle agent at once and marks a starting one until its turn
// ends; and a removal stops every living agent of the sign-in, keeping a stop already asked for.
func TestSignInAgentsRenewAndStop(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "signins_agents")
	machine := f.addMachine(t, "studio", HarnessClaude)
	a := f.add(t, HarnessClaude, "A", firstToken)
	b := f.add(t, HarnessClaude, "B", secondToken)
	commands := &heldLink{}
	service := agents.NewService(f.store, nil, machines.NewRegistry(), commands, nil, nil, t.Context())
	service.SetSignIns(AgentHooks(nil))
	f.service.ConnectAgents(service)

	var revision int64
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		revision, _, err = Revision(ctx, tx, a.GetId())
		return err
	})
	idle := f.addAgent(t, machine, a.GetId(), revision, "idle")
	starting := f.addAgent(t, machine, a.GetId(), revision, "starting")
	stopped := f.addAgent(t, machine, a.GetId(), revision, "stopped")

	if _, err := f.handOut(t, machine, a.GetId()); err != nil {
		t.Fatalf("The machine of a living agent of A could not fetch A: %v", err)
	}
	if _, err := f.handOut(t, machine, b.GetId()); err == nil {
		t.Fatal("The machine fetched B, which no start and no command of it names.")
	}

	if _, err := f.service.ReplaceSignInSecret(t.Context(), request(f, &lgtmv1.ReplaceSignInSecretRequest{
		SignInId: a.GetId(), Secret: &lgtmv1.ReplaceSignInSecretRequest_ClaudeToken{ClaudeToken: secondToken + "new"},
	})); err != nil {
		t.Fatalf("ReplaceSignInSecret failed: %v", err)
	}
	if got := f.renewal(t, idle); got != "stopping" || f.stopOwner(t, idle) != "sign_in_renewal" {
		t.Fatalf("The idle agent after the new secret is marked %q with the stop of %q, want stopping for the renewal.",
			got, f.stopOwner(t, idle))
	}
	if got := f.renewal(t, starting); got != "waiting" || f.stopOwner(t, starting) != "" {
		t.Fatalf("The starting agent after the new secret is marked %q with the stop of %q, want waiting and no stop.",
			got, f.stopOwner(t, starting))
	}
	if got := f.renewal(t, stopped); got != "" {
		t.Fatalf("The stopped agent after the new secret is marked %q, want nothing.", got)
	}
	if stops := commands.stops(); len(stops) != 1 || stops[0] != idle {
		t.Fatalf("The new secret queued the stops of %v, want the idle agent alone.", stops)
	}

	if _, err := f.service.RemoveSignIn(t.Context(), request(f, &lgtmv1.RemoveSignInRequest{SignInId: a.GetId()})); err != nil {
		t.Fatalf("RemoveSignIn failed: %v", err)
	}
	if owner := f.stopOwner(t, starting); owner != "sign_in_removed" {
		t.Fatalf("The starting agent after the removal has the stop of %q, want the removal's.", owner)
	}
	if owner := f.stopOwner(t, idle); owner != "sign_in_renewal" {
		t.Fatalf("The idle agent after the removal has the stop of %q, want the renewal's that was asked first.", owner)
	}
	if stops := commands.stops(); len(stops) != 2 || stops[1] != starting {
		t.Fatalf("The stops queued are %v, want the starting agent's after the idle agent's.", stops)
	}
}

// newUsageFixture is newFixture with the tables of the Usage part.
func newUsageFixture(t *testing.T, schema string) *fixture {
	t.Helper()
	config := storetest.NewDatabase(t, schema)
	s, err := store.Open(t.Context(), config, store.ConnectionPolicy{})
	if err != nil {
		t.Fatalf("Opening the fixture store failed: %v", err)
	}
	t.Cleanup(s.Close)
	if err := s.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		agents.Migrations(), usage.Migrations(), Migrations()); err != nil {
		t.Fatalf("Applying the migrations failed: %v", err)
	}
	secrets := &memorySecrets{values: map[string][]byte{}}
	service := NewService(Options{Store: s, Secrets: secrets, Registry: machines.NewRegistry(), Commands: noCommands{}})
	return &fixture{store: s, service: service, secrets: secrets}
}

// describedReport is a signed-in description of Claude Code for a command, with an account.
func describedReport(commandID, account string) *linkv1.HarnessDescribed {
	return &linkv1.HarnessDescribed{CommandId: commandID, Harness: HarnessClaude, Result: &linkv1.HarnessDescribed_Description{
		Description: &linkv1.HarnessDescription{SignedIn: true, AccountId: proto.String(account)},
	}}
}

// Rules 47 to 49: the usage of a sign-in's account is one row that every machine using the sign-in
// shares. Each machine's reading is compared with the account that the same machine reported, and a
// machine that reports another account under the sign-in drops the readings of the old one.
func TestUsageOfASignInIsCountedOnce(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "signins_usage")
	first := f.addMachine(t, "studio", HarnessClaude)
	second := f.addMachine(t, "laptop", HarnessClaude)
	a := f.add(t, HarnessClaude, "A", firstToken)
	service := usage.NewService(f.store, nil, nil, t.Context())
	firstAccount, secondAccount, other := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)

	describe := func(machine, account string) {
		t.Helper()
		command, err := store.NewID()
		if err != nil {
			t.Fatal(err)
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			choice, err := store.NewID()
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO harness_choices (id, machine_id, harness, present, describe_command_id, sign_in_id)
VALUES ($1, $2, 'claude', true, $3, $4)
ON CONFLICT (machine_id, harness) DO UPDATE SET describe_command_id = EXCLUDED.describe_command_id`,
				choice, machine, command, a.GetId()); err != nil {
				return err
			}
			return service.ApplyHarnessDescribed(ctx, tx, machine, describedReport(command, account))
		})
	}
	observe := func(machine, account string, allowed bool) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return service.ApplyAccountUsageObserved(ctx, tx, machine, &linkv1.Event{
				Report: &linkv1.Event_AccountUsageObserved{AccountUsageObserved: &linkv1.AccountUsageObserved{
					Harness: HarnessClaude, AccountId: account, SignInId: proto.String(a.GetId()),
					OrdinaryUsageAllowed: proto.Bool(allowed), ObservedAt: timestamppb.Now(),
				}},
			})
		})
	}
	read := func(machine string) (usage.Account, string, int) {
		t.Helper()
		var account usage.Account
		var accountID string
		var rows int
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var err error
			if account, accountID, _, err = usage.ReadSignInAccount(ctx, tx, machine, a.GetId()); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT count(*) FROM usage_accounts`).Scan(&rows)
		})
		return account, accountID, rows
	}

	describe(first, firstAccount)
	describe(second, secondAccount)
	observe(second, secondAccount, false)
	account, accountID, rows := read(first)
	if rows != 1 || account.ID != usage.SignInSlotID(a.GetId()) || accountID != firstAccount ||
		account.OrdinaryUsageAllowed == nil || *account.OrdinaryUsageAllowed {
		t.Fatalf("The first machine reads %d rows, %v and its account %q, want one row of A with the second machine's denial.",
			rows, account, accountID)
	}
	observe(second, firstAccount, true)
	if account, _, _ := read(first); account.OrdinaryUsageAllowed == nil || *account.OrdinaryUsageAllowed {
		t.Fatalf("A reading of an account that the second machine did not report changed the row: %v.", account)
	}
	describe(first, other)
	if account, accountID, _ := read(first); accountID != other || account.OrdinaryUsageAllowed != nil {
		t.Fatalf("After the first machine reported another account, it reads %v with %q, want the readings dropped.",
			account, accountID)
	}
}

func (*heldLink) ReplaceCommand(context.Context, *store.Tx, string, string, bool) error { return nil }
