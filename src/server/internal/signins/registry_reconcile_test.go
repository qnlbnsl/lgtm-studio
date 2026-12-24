package signins

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// Use the real outbox so pending commands and late reports have distinct identities.
type registryLink struct{ *link.State }

func (l registryLink) Presence(ctx context.Context, q machines.Querier, ids []string) (map[string]machines.Presence, error) {
	return (&heldLink{}).Presence(ctx, q, ids)
}

type registryFixture struct {
	*attemptFixture
	writer, peer string
	agents       *agents.Service
}

func newRegistryFixture(t *testing.T, schema string) *registryFixture {
	t.Helper()
	return registryFixtureWithStore(t, newFixture(t, schema))
}

func registryFixtureWithStore(t *testing.T, base *fixture) *registryFixture {
	t.Helper()
	f := &attemptFixture{fixture: base}
	queue := registryLink{link.NewState(f.store, f.service.registry, link.NewHub())}
	f.service.commands = queue
	a := agents.NewService(f.store, nil, f.service.registry, queue, nil, nil, t.Context())
	a.SetSignIns(AgentHooks(nil))
	return &registryFixture{f, f.addMachine(t, "writer"), f.addMachine(t, "peer"), a}
}

func registryBackends(t *testing.T, schema string, test func(*testing.T, *registryFixture)) {
	t.Helper()
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "signins.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		test(t, registryFixtureWithStore(t, fixtureWithStore(t, db)))
	})
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		test(t, newRegistryFixture(t, schema))
	})
}

func registryDocument(value string) *linkv1.PutSignInRequest_SessionDocument {
	return &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(`{"acpRegistryAccount":"gemini","files":{"session":"` + value + `"}}`)}
}

func (f *registryFixture) login(t *testing.T, name string) string {
	t.Helper()
	return f.loginAccount(t, name, "gemini", "gemini", registryDocument("b25l"))
}

func (f *registryFixture) loginAccount(t *testing.T, name, harness, registryID string, doc *linkv1.PutSignInRequest_SessionDocument) string {
	t.Helper()
	added, err := f.service.AddSignIn(t.Context(), request(f.fixture, &webv1.AddSignInRequest{
		Harness: harness, RegistryId: registryID, SyncSession: true, Name: name,
	}))
	if err != nil {
		t.Fatal(err)
	}
	id := added.Msg.SignIn.Id
	a, err := f.start(t, id, f.writer, webv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, nil)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := f.receive(t, f.writer, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &a.Id, Document: doc})
	if err != nil || !saved.GetStored() || saved.GetRevision() != 1 {
		t.Fatalf("saving the first revision: %v", err)
	}
	f.report(t, f.writer, finished(a.Id, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
	want := doc.SessionDocument
	if registryID == "claude-acp" {
		account, _ := registryhome.Decode(want)
		want, _ = account.ClaudeDelivery(false)
	}
	if got, err := f.handOut(t, f.peer, id); err != nil || got.GetRevision() != 1 || len(want) == 0 || !bytes.Equal(got.GetSessionDocument(), want) {
		t.Fatalf("delivering the first revision: %v", err)
	}
	return id
}

func (f *registryFixture) checkID(t *testing.T, machine, id string) string {
	t.Helper()
	var command string
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT coalesce(registry_check_id,'') FROM sign_in_machines WHERE sign_in_id=$1 AND machine_id=$2", id, machine).Scan(&command)
	})
	return command
}

func (f *registryFixture) requestCheck(t *testing.T, id string) {
	t.Helper()
	if _, err := f.service.CheckSignIn(t.Context(), request(f.fixture, &webv1.CheckSignInRequest{SignInId: id})); err != nil {
		t.Fatal(err)
	}
}

func (f *registryFixture) result(t *testing.T, machine, command string, revision uint64, failure webv1.RegistryCheckFailure) {
	t.Helper()
	f.accountResult(t, "gemini", machine, command, revision, failure)
}

func (f *registryFixture) accountResult(t *testing.T, harness, machine, command string, revision uint64, failure webv1.RegistryCheckFailure) {
	t.Helper()
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
		return f.agents.ApplyHarnessDescribed(ctx, tx, machine, &linkv1.HarnessDescribed{
			CommandId: command, Harness: harness,
			Result: &linkv1.HarnessDescribed_RegistryAccount{RegistryAccount: &linkv1.RegistryAccountCheck{
				Revision: revision, Works: failure == 0, Failure: failure,
			}},
		})
	})
	f.settle(t, command)
}

func TestRegistryHarnessUpdateRefreshesAccountModels(t *testing.T) {
	t.Parallel()
	registryBackends(t, "registry_harness_update", func(t *testing.T, f *registryFixture) {
		id := f.loginAccount(t, "Personal", HarnessClaude, "claude-acp", claudeDocument(t, `{"claudeAiOauth":{"accessToken":"fixture"}}`))
		f.accountResult(t, HarnessClaude, f.peer, f.checkID(t, f.peer, id), 1, 0)
		previous := f.checkID(t, f.peer, id)
		describe := func(command, version string) {
			f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
				return f.agents.ApplyHarnessDescribed(ctx, tx, f.peer, &linkv1.HarnessDescribed{
					Harness: HarnessClaude, CommandId: command,
					Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{
						SignedIn: true, AdapterVersion: version, Modes: []*linkv1.HarnessOption{{Id: "auto", Label: "auto"}},
					}},
				})
			})
			f.settle(t, command)
		}
		describe(previous, "0.113.0")
		var update string
		f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
			var err error
			update, err = f.agents.QueueHarnessInstall(ctx, tx, f.peer, HarnessClaude, "")
			return err
		})
		if update == previous || f.checkID(t, f.peer, id) != update {
			t.Fatal("The new install command must own the account profile check.")
		}
		describe(update, "0.119.2")
		if got := f.machineState(t, id, f.peer).GetDescription().GetAdapterVersion(); got != "0.119.2" {
			t.Fatalf("The saved account still reports %q after the harness update.", got)
		}
	})
}

func TestRegistryAccountAndProfileOnSecondMachine(t *testing.T) {
	t.Parallel()
	f := newRegistryFixture(t, "registry_peer_profiles")
	for _, tc := range []struct{ harness, registry, mode string }{
		{HarnessClaude, "claude-acp", "auto"},
		{HarnessCodex, "codex-acp", "agent"},
		{HarnessCursor, "cursor", "agent"},
		{HarnessAntigravity, "antigravity-acp", "accept-edits"},
	} {
		t.Run(tc.harness, func(t *testing.T) {
			// Serial. The cases share the sign-in fixture and its records.
			doc := &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(`{"acpRegistryAccount":"` + tc.registry + `","files":{"session":"b25l"}}`)}
			if tc.registry == "claude-acp" {
				doc = claudeDocument(t, `{"claudeAiOauth":{"accessToken":"fixture"}}`)
			}
			id := f.loginAccount(t, "Personal", tc.harness, tc.registry, doc)
			accountCheck := f.checkID(t, f.peer, id)
			f.accountResult(t, tc.harness, f.peer, accountCheck, 1, 0)
			profileCheck := f.checkID(t, f.peer, id)
			if machine := f.machineState(t, id, f.peer); profileCheck == accountCheck || machine.GetDescription() != nil || !machine.GetProfilePending() {
				t.Fatal("The peer needs a separate description using its delivered login")
			}
			f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
				inventory := &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: tc.harness, Version: proto.String("1.0")}}}
				if err := f.agents.ApplyHarnessesFound(ctx, tx, f.peer, inventory); err != nil {
					return err
				}
				var current string
				if err := tx.QueryRow(ctx, "SELECT describe_command_id FROM harness_choices WHERE machine_id=$1 AND harness=$2", f.peer, tc.harness).Scan(&current); err != nil {
					return err
				}
				if current != profileCheck {
					t.Fatal("A scan displaced the pending account profile")
				}
				cmd, err := link.PendingHarnessDescription(ctx, tx, f.peer, tc.harness, profileCheck)
				if err != nil || cmd.GetAccountRevision() != 1 || cmd.GetSignInId() != id || !cmd.GetInstall() {
					t.Fatalf("The profile request was not bound to the delivered revision: %v", err)
				}
				return f.agents.ApplyHarnessDescribed(ctx, tx, f.peer, &linkv1.HarnessDescribed{
					Harness: tc.harness, CommandId: profileCheck,
					Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{
						SignedIn: true, AdapterVersion: "fixture", Modes: []*linkv1.HarnessOption{{Id: tc.mode, Label: tc.mode}},
					}},
				})
			})
			f.settle(t, profileCheck)
			if machine := f.machineState(t, id, f.peer); !machine.GetDescription().GetSignedIn() || machine.GetProfilePending() {
				t.Fatal("A verified account and profile did not become available on the second machine")
			}
			if tc.registry == "claude-acp" {
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					_, err := tx.Exec(ctx, "UPDATE sign_ins SET renew_after_ms=1 WHERE id=$1", id)
					return err
				})
				if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
					t.Fatal(err)
				}
				check := f.checkID(t, f.peer, id)
				if check == "" || check == profileCheck {
					t.Fatal("a complete profile prevented scheduled renewal")
				}
			} else {
				f.requestCheck(t, id)
			}
			f.accountResult(t, tc.harness, f.peer, f.checkID(t, f.peer, id), 1, webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_INITIALIZE)
			f.requestCheck(t, id)
			f.accountResult(t, tc.harness, f.peer, f.checkID(t, f.peer, id), 1, 0)
			if f.machineState(t, id, f.peer).GetDescription() != nil {
				t.Fatal("A rechecked account advertised its old profile before the new check finished")
			}
		})
	}
}

func TestRegistryIdentityFailureRechecksTheCurrentAccount(t *testing.T) {
	t.Parallel()
	registryBackends(t, "registry_identity", func(t *testing.T, f *registryFixture) {
		f.service.prepareProfile = f.agents.PrepareRegistryProfile
		doc := &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(`{"acpRegistryAccount":"codex-acp","files":{"session":"b25l"}}`)}
		id := f.loginAccount(t, "Personal", HarnessCodex, "codex-acp", doc)
		f.accountResult(t, HarnessCodex, f.peer, f.checkID(t, f.peer, id), 1, 0)
		writerCheck := f.checkID(t, f.writer, id)
		recheck := func(revision int64) string {
			t.Helper()
			f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
				handled, err := AgentHooks(nil).RecheckRegistry(ctx, tx, f.service.commands.(agents.CommandLink), f.peer, id, revision)
				if !handled {
					t.Fatal("Fell back to generic harness discovery for a registry account.")
				}
				return err
			})
			return f.checkID(t, f.peer, id)
		}
		profile := func(failure linkv1.HarnessDescriptionFailure) {
			t.Helper()
			cmd := f.checkID(t, f.peer, id)
			r := &linkv1.HarnessDescribed{Harness: HarnessCodex, CommandId: cmd,
				Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{
					SignedIn: true, AdapterVersion: "fixture", Modes: []*linkv1.HarnessOption{{Id: "agent", Label: "agent"}},
				}},
			}
			if failure != 0 {
				r.Result = &linkv1.HarnessDescribed_Failure{Failure: failure}
			}
			f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
				return f.agents.ApplyHarnessDescribed(ctx, tx, f.peer, r)
			})
			if f.machineState(t, id, f.peer).GetProfilePending() {
				t.Fatal("The profile result must end preparation before the command receipt arrives.")
			}
			f.settle(t, cmd)
		}
		first := f.checkID(t, f.peer, id)
		profile(0)
		if recheck(2) != first || !f.machineState(t, id, f.peer).GetDescription().GetSignedIn() {
			t.Fatal("A launch from a different revision invalidated a verified profile.")
		}
		check := recheck(1)
		if check == first || recheck(1) != check || f.checkID(t, f.writer, id) != writerCheck {
			t.Fatal("An identity failure must schedule one check on the affected machine.")
		}
		if m := f.machineState(t, id, f.peer); m.GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED || m.Description != nil {
			t.Fatal("The unconfirmed profile remained eligible during verification.")
		}
		f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
			cmd, err := link.PendingHarnessDescription(ctx, tx, f.peer, HarnessCodex, check)
			if err != nil || cmd.GetSignInId() != id || cmd.GetRegistryId() != "codex-acp" {
				t.Fatalf("The check did not verify the selected registry account: %v", err)
			}
			return nil
		})
		f.accountResult(t, HarnessCodex, f.peer, check, 1, 0)
		pending := f.checkID(t, f.peer, id)
		if pending == check || recheck(1) != pending {
			t.Fatal("A duplicate failure displaced the ongoing profile check.")
		}
		profile(linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER)
		if m := f.machineState(t, id, f.peer); m.GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS || m.GetDescription() != nil || m.GetCheckFailure() != 0 || m.GetProfilePending() || m.GetCheckedAt() == nil {
			t.Fatal("A temporary profile error must leave the account verified without offering a chat profile.")
		}
		if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
			t.Fatal(err)
		}
		if pending == f.checkID(t, f.peer, id) {
			t.Fatal("A missing profile did not recover on the next sweep.")
		}
		profile(0)
		if machine := f.machineState(t, id, f.peer); !machine.GetDescription().GetSignedIn() || machine.GetProfilePending() {
			t.Fatal("A valid replacement profile did not restore chat readiness.")
		}
		check = recheck(1)
		f.accountResult(t, HarnessCodex, f.peer, check, 1, webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED)
		if recheck(1) != check || f.machineState(t, id, f.peer).GetCheckFailure() != webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED {
			t.Fatal("Another start retried a definitive authentication failure.")
		}
		if _, err := f.service.SignOut(t.Context(), request(f.fixture, &webv1.SignInServiceSignOutRequest{SignInId: id, RunnerId: &f.peer})); err != nil {
			t.Fatal(err)
		}
		signedOut := f.checkID(t, f.peer, id)
		if recheck(1) != signedOut || f.machineState(t, id, f.peer).GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT {
			t.Fatal("A late launch failure reopened the account after an explicit sign-out.")
		}
	})
}

func TestRegistryReconnectRetriesOnlyDueTransientChecks(t *testing.T) {
	t.Parallel()
	f := newRegistryFixture(t, "registry_reconnect")
	transient := f.login(t, "Transient")
	auth := f.login(t, "Needs login")
	old, refused := f.checkID(t, f.peer, transient), f.checkID(t, f.peer, auth)
	f.result(t, f.peer, old, 1, webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_OPEN_SESSION)
	f.result(t, f.peer, refused, 1, webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED)
	reconnect := func(run string) {
		f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.AttemptsRunChanged(ctx, tx, link.RunChange{MachineID: f.peer, PreviousRunID: "previous", RunID: run})
		})
	}
	reconnect("second")
	retry := f.checkID(t, f.peer, transient)
	if retry == "" || retry == old {
		t.Fatal("the transient failure did not get another check")
	}
	if f.checkID(t, f.peer, auth) != refused {
		t.Error("reconnected machine retried an explicit request to log in")
	}
	reconnect("third")
	if f.checkID(t, f.peer, transient) != retry {
		t.Error("reconnect superseded a pending retry")
	}
	f.result(t, f.peer, retry, 1, webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_INITIALIZE)
	reconnect("fourth")
	if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.checkID(t, f.peer, transient) != retry {
		t.Error("retried before the deadline")
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE sign_in_machines SET retry_after=now() WHERE sign_in_id=$1 AND machine_id=$2", transient, f.peer)
		return err
	})
	if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	next := f.checkID(t, f.peer, transient)
	if next == retry || f.checkID(t, f.peer, auth) != refused {
		t.Fatal("the sweep did not retry just the due account")
	}
	f.result(t, f.peer, next, 1, 0)
	if f.machineState(t, transient, f.peer).GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS {
		t.Fatal("the successful retry did not restore the account")
	}
}

func TestRegistryReconciliationIsolatesFailedEnqueue(t *testing.T) {
	t.Parallel()
	registryBackends(t, "registry_isolated_enqueue", func(t *testing.T, f *registryFixture) {
		add := func(name string) string {
			t.Helper()
			added, err := f.service.AddSignIn(t.Context(), request(f.fixture, &webv1.AddSignInRequest{
				Harness: "gemini", RegistryId: "gemini", SyncSession: true, Name: name,
			}))
			if err != nil {
				t.Fatal(err)
			}
			return added.Msg.GetSignIn().GetId()
		}
		one, two := add("One"), add("Two")
		bad, good := min(one, two), max(one, two)
		first, second := min(f.writer, f.peer), max(f.writer, f.peer)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE sign_ins SET document_revision=1, has_token=true WHERE id IN ($1,$2)", bad, good)
			return err
		})
		queue := &failingRegistryQueue{Commands: f.service.commands, machine: first, account: bad}
		f.service.commands = queue
		if err := f.service.reconcileRegistryAccounts(t.Context()); err == nil {
			t.Fatal("the sweep did not report the failed enqueue")
		}
		if f.checkID(t, first, bad) != "" || f.checkID(t, first, good) == "" ||
			f.checkID(t, second, bad) == "" || f.checkID(t, second, good) == "" {
			t.Fatal("the failed check was retained or another check was starved")
		}
		assertBackoff := func(want int) {
			t.Helper()
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				var revision, count, commands int
				var waiting bool
				if err := tx.QueryRow(ctx, `SELECT retry_revision, retry_count, retry_after>now()
FROM sign_in_machines WHERE sign_in_id=$1 AND machine_id=$2`, bad, first).Scan(&revision, &count, &waiting); err != nil {
					return err
				}
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM link_commands
WHERE machine_id=$1 AND action='describe_harness'`, first).Scan(&commands); err != nil {
					return err
				}
				if revision != 1 || count != want || !waiting || commands != 1 || queue.failures != want {
					t.Fatalf("retry revision=%d count=%d waiting=%t commands=%d failures=%d, want count and failures %d", revision, count, waiting, commands, queue.failures, want)
				}
				return nil
			})
		}
		assertBackoff(1)
		if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
			t.Fatal(err)
		}
		assertBackoff(1)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE sign_in_machines SET retry_after=now() WHERE sign_in_id=$1 AND machine_id=$2", bad, first)
			return err
		})
		f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.AttemptsRunChanged(ctx, tx, link.RunChange{MachineID: first, RunID: "next"})
		})
		assertBackoff(2)
	})
}

type failingRegistryQueue struct {
	Commands
	machine, account string
	failures         int
}

func (q *failingRegistryQueue) EnqueueCommand(ctx context.Context, tx *store.Tx, machine string, command *linkv1.Command, ttl time.Duration) (string, error) {
	id, err := q.Commands.EnqueueCommand(ctx, tx, machine, command, ttl)
	if err != nil || machine != q.machine || command.GetDescribeHarness().GetSignInId() != q.account {
		return id, err
	}
	q.failures++
	// Fail after the outbox row and its feed wake have been written.
	_, err = tx.Exec(ctx, "INSERT INTO link_commands (id) VALUES ($1)", id)
	return "", err
}

func TestRegistryPreferenceRequiresCurrentCheckOnAgentMachine(t *testing.T) {
	t.Parallel()
	f := newRegistryFixture(t, "registry_preference")
	id := f.login(t, "Personal")
	prefer := func() error {
		_, err := f.service.SetMachinePreferred(t.Context(), request(f.fixture, &webv1.SetMachinePreferredRequest{
			SignInId: id, RunnerId: f.peer, Preferred: true,
		}))
		return err
	}
	requireCode(t, prefer(), connect.CodeFailedPrecondition)
	setRole := func(agents bool) {
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE machines SET runs_agents=$2,runs_tests=true WHERE id=$1", f.peer, agents)
			return err
		})
	}
	setRole(false)
	f.result(t, f.peer, f.checkID(t, f.peer, id), 1, 0)
	setRole(true)
	requireCode(t, prefer(), connect.CodeFailedPrecondition)
	f.requestCheck(t, id)
	cmd := f.checkID(t, f.peer, id)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE link_commands SET expires_at=clock_timestamp() WHERE id=$1", cmd)
		return err
	})
	_, err := f.handOut(t, f.peer, id)
	requireCode(t, err, connect.CodePermissionDenied)
	f.result(t, f.peer, cmd, 1, 0)
	requireCode(t, prefer(), connect.CodeFailedPrecondition)
	f.requestCheck(t, id)
	f.result(t, f.peer, f.checkID(t, f.peer, id), 1, webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_INITIALIZE)
	requireCode(t, prefer(), connect.CodeFailedPrecondition)
	f.requestCheck(t, id)
	f.result(t, f.peer, f.checkID(t, f.peer, id), 1, 0)
	if err := prefer(); err != nil {
		t.Fatalf("Could not prefer a verified registry account: %v", err)
	}
}

func TestRegistryVerifiedLoginSupersedesEarlierCheck(t *testing.T) {
	t.Parallel()
	f := newRegistryFixture(t, "registry_late_check")
	id := f.login(t, "Personal")
	old := f.checkID(t, f.peer, id)
	a, err := f.start(t, id, f.peer, webv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, nil)
	if err != nil {
		t.Fatal(err)
	}
	verified := &linkv1.PutSignInRequest{SignInId: id, AttemptId: &a.Id, Document: &linkv1.PutSignInRequest_VerifiedRevision{VerifiedRevision: 1}}
	if got, err := f.receive(t, f.peer, verified); err != nil || !got.GetStored() {
		t.Fatalf("verifying the restored revision: %v", err)
	}
	f.result(t, f.peer, old, 1, webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED)
	if f.machineState(t, id, f.peer).GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS {
		t.Fatal("a late check undid a newer verified login")
	}
	f.requestCheck(t, id)
	newer := f.checkID(t, f.peer, id)
	if got, err := f.receive(t, f.peer, verified); err != nil || !got.GetStored() {
		t.Fatalf("replaying a verified login: %v", err)
	}
	f.result(t, f.peer, newer, 1, webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED)
	if f.machineState(t, id, f.peer).GetCheckFailure() != webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED {
		t.Fatal("a replayed login displaced a newer explicit check")
	}
}

func TestRegistryRefreshPropagatesPastPendingCheck(t *testing.T) {
	t.Parallel()
	f := newRegistryFixture(t, "registry_refresh")
	id, other := f.login(t, "Personal"), f.login(t, "Work")
	f.result(t, f.peer, f.checkID(t, f.peer, id), 1, 0)
	f.requestCheck(t, id)
	old, unrelated := f.checkID(t, f.peer, id), f.checkID(t, f.peer, other)
	writerCheck := f.checkID(t, f.writer, id)
	a, err := f.start(t, id, f.peer, webv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, nil)
	if err != nil {
		t.Fatal(err)
	}
	changes := func() int {
		var n int
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM feed WHERE topic=$1 AND key=$2 AND change='saved'", topic, id).Scan(&n)
		})
		return n
	}
	before := changes()
	update := &linkv1.PutSignInRequest{SignInId: id, BaseRevision: 1, Document: registryDocument("dHdv")}
	if saved, err := f.receive(t, f.writer, update); err != nil || !saved.GetStored() || saved.GetRevision() != 2 {
		t.Fatalf("refreshing the saved revision: %v", err)
	}
	stale := &linkv1.PutSignInRequest{SignInId: id, BaseRevision: 1, Document: registryDocument("b25l")}
	if saved, err := f.receive(t, f.peer, stale); err != nil || saved.GetStored() || saved.GetRevision() != 2 {
		t.Fatalf("a stale writer did not get the current revision: %v", err)
	}
	if changes() != before+1 {
		t.Error("the accepted refresh and stale write should produce one watch update")
	}
	if m := f.machineState(t, id, f.peer); m.GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED || m.CheckedAt != nil {
		t.Fatal("the peer still showed a check of the previous revision")
	}
	f.result(t, f.writer, writerCheck, 2, 0)
	if f.machineState(t, id, f.writer).GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS {
		t.Fatal("the writer could not finish the check that renewed the revision")
	}
	verify := func(revision uint64) error {
		_, err := f.receive(t, f.peer, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &a.Id, Document: &linkv1.PutSignInRequest_VerifiedRevision{VerifiedRevision: revision}})
		return err
	}
	requireCode(t, verify(1), connect.CodeFailedPrecondition)
	requireCode(t, verify(2), connect.CodeFailedPrecondition)
	if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	current := f.checkID(t, f.peer, id)
	if current == old || current == "" || f.checkID(t, f.peer, other) != unrelated {
		t.Fatal("the new revision did not get its own check while the old check was pending")
	}
	got, err := f.handOut(t, f.peer, id)
	if err != nil || got.GetRevision() != 2 || !bytes.Equal(got.GetSessionDocument(), update.GetSessionDocument()) {
		t.Fatalf("delivering the refreshed revision: %v", err)
	}
	requireCode(t, verify(1), connect.CodeFailedPrecondition)
	f.result(t, f.peer, old, 1, 0)
	if f.machineState(t, id, f.peer).GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED {
		t.Fatal("delivery or a stale result verified the refreshed revision")
	}
	f.result(t, f.peer, current, 2, 0)
	if f.machineState(t, id, f.peer).GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS {
		t.Fatal("the refreshed revision did not become usable after verification")
	}
}

func TestRegistryReauthenticationRequiresSameRefusedRevision(t *testing.T) {
	t.Parallel()
	f := newRegistryFixture(t, "registry_reauth")
	id := f.login(t, "Personal")
	f.result(t, f.peer, f.checkID(t, f.peer, id), 1, webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED)
	a, err := f.start(t, id, f.peer, webv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, nil)
	if err != nil {
		t.Fatal(err)
	}
	var payload []byte
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT payload FROM link_commands WHERE machine_id=$1 AND action='begin_sign_in' ORDER BY seq DESC LIMIT 1", f.peer).Scan(&payload)
	})
	var cmd linkv1.Command
	if err := proto.Unmarshal(payload, &cmd); err != nil || cmd.GetBeginSignIn().GetAttemptId() != a.Id || cmd.GetBeginSignIn().GetRestoreExisting() {
		t.Fatalf("Expected a fresh provider login: %v", err)
	}
	_, err = f.receive(t, f.peer, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &a.Id, Document: &linkv1.PutSignInRequest_VerifiedRevision{VerifiedRevision: 1}})
	requireCode(t, err, connect.CodeFailedPrecondition)
	retry := &linkv1.PutSignInRequest{SignInId: id, AttemptId: &a.Id, Document: registryDocument("dHdv")}
	got, err := f.receive(t, f.peer, retry)
	if err != nil || !got.GetStored() || got.GetRevision() != 2 {
		t.Fatalf("Replacing the rejected session: %v", err)
	}
	if m := f.machineState(t, id, f.writer); m.GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_NOT_CHECKED {
		t.Fatal("Writer retained a stale verification")
	}
	if m := f.machineState(t, id, f.peer); m.GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS {
		t.Fatal("New sign-in was not verified")
	}
}

func TestRegistrySharedSignInPreservesSignedOutMachine(t *testing.T) {
	t.Parallel()
	registryBackends(t, "registry_signed_out_peer", func(t *testing.T, f *registryFixture) {
		id := f.login(t, "Personal")
		oldCheck := f.checkID(t, f.peer, id)
		f.result(t, f.peer, oldCheck, 1, 0)
		if _, err := f.service.SignOut(t.Context(), request(f.fixture, &webv1.SignInServiceSignOutRequest{SignInId: id})); err != nil {
			t.Fatal(err)
		}
		newPeer := f.addMachine(t, "new peer")
		a, err := f.start(t, id, f.writer, webv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, nil)
		if err != nil {
			t.Fatal(err)
		}
		doc := registryDocument("dHdv")
		saved, err := f.receive(t, f.writer, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &a.Id, Document: doc})
		if err != nil || !saved.GetStored() || saved.GetRevision() <= 1 {
			t.Fatalf("saving the new revision: %v", err)
		}
		f.report(t, f.writer, finished(a.Id, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
		if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.requestCheck(t, id)
		assertSignedOut := func() {
			t.Helper()
			if state := f.machineState(t, id, f.peer).GetState(); state != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT {
				t.Fatalf("the peer's state is %s, want signed out", state)
			}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if _, usable, err := Usable(ctx, tx, f.peer, "gemini", id); err != nil || usable {
					t.Fatalf("signed-out sign-in is usable=%t, error=%v", usable, err)
				}
				return nil
			})
		}
		assertSignedOut()
		if f.checkID(t, f.peer, id) != oldCheck {
			t.Fatal("the signed-out peer received another check")
		}
		if got, err := f.handOut(t, newPeer, id); err != nil || got.GetRevision() != saved.GetRevision() {
			t.Fatalf("a new peer did not get the shared sign-in: %v", err)
		}
		// A command that is still pending must honor the sign-out too.
		f.enqueue(t, f.peer, describe("gemini", id), "describe_harness")
		_, err = f.handOut(t, f.peer, id)
		requireCode(t, err, connect.CodePermissionDenied)
		_, err = f.receive(t, f.peer, &linkv1.PutSignInRequest{SignInId: id, BaseRevision: saved.Revision, Document: doc})
		requireCode(t, err, connect.CodeFailedPrecondition)

		restore, err := f.start(t, id, f.peer, webv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := f.handOut(t, f.peer, id)
		if err != nil || got.GetRevision() != saved.GetRevision() || !bytes.Equal(got.GetSessionDocument(), doc.SessionDocument) {
			t.Fatalf("the owner's sign-in could not restore the current revision: %v", err)
		}
		assertSignedOut()
		verified, err := f.receive(t, f.peer, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &restore.Id,
			Document: &linkv1.PutSignInRequest_VerifiedRevision{VerifiedRevision: got.Revision}})
		if err != nil || !verified.GetStored() || f.machineState(t, id, f.peer).GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS {
			t.Fatalf("the owner's sign-in did not restore the peer: %v", err)
		}
	})
}

func TestRegistryReauthenticationCannotOverwriteRotation(t *testing.T) {
	t.Parallel()
	f := newRegistryFixture(t, "registry_reauth_race")
	id := f.login(t, "Personal")
	f.result(t, f.peer, f.checkID(t, f.peer, id), 1, webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED)
	a, err := f.start(t, id, f.peer, webv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := f.receive(t, f.writer, &linkv1.PutSignInRequest{SignInId: id, BaseRevision: 1, Document: registryDocument("dHdv")}); err != nil || !got.GetStored() {
		t.Fatalf("Rotating the session: %v", err)
	}
	_, err = f.receive(t, f.peer, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &a.Id, Document: registryDocument("b25l")})
	requireCode(t, err, connect.CodeFailedPrecondition)
}

func TestRegistryProfileAuthenticationRefusal(t *testing.T) {
	t.Parallel()
	f := newRegistryFixture(t, "registry_profile_refusal")
	id := f.add(t, HarnessClaude, "Personal", firstToken).GetId()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE sign_ins SET registry_id='claude-acp',sync_session=true,document_revision=1 WHERE id=$1", id); err != nil {
			return err
		}
		if err := RecordOutcome(ctx, tx, f.writer, id, true, nil); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE sign_in_machines SET session_revision=1 WHERE sign_in_id=$1", id); err != nil {
			return err
		}
		return f.agents.PrepareRegistryProfile(ctx, tx, f.writer, HarnessClaude, "claude-acp", id, 1)
	})
	cmd := f.checkID(t, f.writer, id)
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
		return f.agents.ApplyHarnessDescribed(ctx, tx, f.writer, &linkv1.HarnessDescribed{
			CommandId: cmd, Harness: HarnessClaude,
			Result: &linkv1.HarnessDescribed_Failure{Failure: linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT},
		})
	})
	if m := f.machineState(t, id, f.writer); m.GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_REFUSED || m.GetCheckFailure() != webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED {
		t.Fatal("A profile bound to this account revision reported signed out but the sign-in still appeared usable")
	}
}

func TestRegistryReconnectResumesInterruptedProfile(t *testing.T) {
	t.Parallel()
	f := newRegistryFixture(t, "interrupted_profile")
	f.service.prepareProfile = f.agents.PrepareRegistryProfile
	doc := &linkv1.PutSignInRequest_SessionDocument{SessionDocument: []byte(`{"acpRegistryAccount":"codex-acp","files":{"session":"b25l"}}`)}
	id := f.loginAccount(t, "Personal", HarnessCodex, "codex-acp", doc)
	f.accountResult(t, HarnessCodex, f.peer, f.checkID(t, f.peer, id), 1, 0)
	first := f.checkID(t, f.peer, id)
	interrupt := func(command string) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE link_commands SET sent_stream_id='previous', dispatched=true, outcome='interrupted',
				finished_at=clock_timestamp(), payload=NULL WHERE id=$1`, command)
			return err
		})
	}
	interrupt(first)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE sign_in_machines SET retry_revision=1,retry_count=2,
			retry_after=now()+interval '5 minutes' WHERE sign_in_id=$1 AND machine_id=$2`, id, f.peer)
		return err
	})
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AttemptsRunChanged(ctx, tx, link.RunChange{MachineID: f.peer, PreviousRunID: "previous", RunID: "next"})
	})
	retry := f.checkID(t, f.peer, id)
	if retry == "" || retry == first {
		t.Fatal("An interrupted installation waited for the failure retry deadline after a restart.")
	}
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
		cmd, err := link.PendingHarnessDescription(ctx, tx, f.peer, HarnessCodex, retry)
		if err != nil || cmd.GetAccountRevision() != 1 || cmd.GetSignInId() != id || !cmd.GetInstall() {
			t.Fatalf("The retry did not install the verified account revision: %v", err)
		}
		return nil
	})
	if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.checkID(t, f.peer, id) != retry {
		t.Fatal("The next sweep duplicated a running installation.")
	}
	// A second interruption now reaches the retry ceiling. Neither a new
	// run nor a periodic sweep may start an unbounded installation loop.
	interrupt(retry)
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AttemptsRunChanged(ctx, tx, link.RunChange{MachineID: f.peer, PreviousRunID: "next", RunID: "third"})
	})
	if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.checkID(t, f.peer, id) != retry {
		t.Fatal("Repeated interruptions bypassed the maximum retry delay.")
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE sign_in_machines SET retry_after=now() WHERE sign_in_id=$1 AND machine_id=$2", id, f.peer)
		return err
	})
	if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if next := f.checkID(t, f.peer, id); next == "" || next == retry {
		t.Fatal("The interrupted installation never resumed after the delay.")
	}
}

func TestDesktopRechecksSavedAccountsOnOneRunner(t *testing.T) {
	t.Parallel()
	registryBackends(t, "desktop_checks", func(t *testing.T, f *registryFixture) {
		first, second := f.login(t, "First"), f.login(t, "Second")
		disabled, removed := f.login(t, "Off"), f.login(t, "Signed out")
		blank := f.add(t, HarnessClaude, "Empty", "")
		native := f.add(t, HarnessClaude, "Native", firstToken)
		data, err := proto.Marshal(&linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: HarnessClaude, Version: proto.String("1.0")}}})
		if err != nil {
			t.Fatal(err)
		}
		peerChecks := map[string]string{first: f.checkID(t, f.peer, first), second: f.checkID(t, f.peer, second)}
		machine := machines.Machine{ID: f.writer, HostsServer: true, RunsAgents: true, Harnesses: data}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE sign_ins SET enabled=false WHERE id=$1", disabled); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE sign_in_machines SET state='signed_out' WHERE sign_in_id=$1 AND machine_id=$2", removed, f.writer); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE sign_in_machines SET state='refused',check_failure=8 WHERE sign_in_id=$1 AND machine_id=$2", second, f.writer); err != nil {
				return err
			}
			return f.service.CheckLocalAccounts(ctx, tx, machine)
		})
		commands := map[string]string{}
		for _, id := range []string{first, second} {
			commands[id] = f.checkID(t, f.writer, id)
			if commands[id] == "" || f.checkID(t, f.peer, id) != peerChecks[id] {
				t.Fatal("wrong target or missing recheck")
			}
		}
		for _, id := range []string{disabled, removed} {
			if f.checkID(t, f.writer, id) != "" {
				t.Fatal("retried disabled or signed-out subscription")
			}
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if err := f.service.CheckLocalAccounts(ctx, tx, machine); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, "SELECT payload FROM link_commands WHERE machine_id=$1 AND action='describe_harness' AND outcome IS NULL", f.writer)
			if err != nil {
				return err
			}
			defer rows.Close()
			count := 0
			for rows.Next() {
				var data []byte
				if err := rows.Scan(&data); err != nil {
					return err
				}
				if commandNames(data, blank.Id) {
					t.Fatal("checked an empty account")
				}
				if commandNames(data, native.Id) {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("native checks = %d", count)
			}
			return rows.Err()
		})
		for id, cmd := range commands {
			if f.checkID(t, f.writer, id) != cmd {
				t.Fatal("duplicate pass superseded a live account check")
			}
		}
	})
}

func TestDesktopRecheckIsolatesOneFailedCommand(t *testing.T) {
	t.Parallel()
	registryBackends(t, "desktop_queue_failure", func(t *testing.T, f *registryFixture) {
		failed, working := f.login(t, "Broken"), f.login(t, "Working")
		queue := &failingRegistryQueue{Commands: f.service.commands, machine: f.writer, account: failed}
		f.service.commands = queue
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.CheckLocalAccounts(ctx, tx, machines.Machine{ID: f.writer, HostsServer: true, RunsAgents: true})
		})
		if queue.failures != 1 || f.checkID(t, f.writer, failed) != "" || f.checkID(t, f.writer, working) == "" {
			t.Fatal("failed check affected another account")
		}
	})
}

func claudeDocument(t *testing.T, profile string) *linkv1.PutSignInRequest_SessionDocument {
	t.Helper()
	doc := registryhome.Document{Agent: "claude-acp", Files: map[string][]byte{"other": []byte("metadata")}}
	if profile != "" {
		doc.Files[".claude/.credentials.json"] = []byte(profile)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return &linkv1.PutSignInRequest_SessionDocument{SessionDocument: data}
}

func TestClaudeEmptyRenewalCannotReplaceSavedSession(t *testing.T) {
	t.Parallel()
	f := newRegistryFixture(t, "registry_claude_renewal")
	saved := claudeDocument(t, `{"claudeAiOauth":{"accessToken":"old","refreshToken":"renew","expiresAt":1}}`)
	id := f.loginAccount(t, "Personal", HarnessClaude, "claude-acp", saved)
	nonce := "0123456789abcdef0123456789abcdef"
	if f.claim(t, f.peer, id, nonce).RenewalId != nonce {
		t.Fatal("no renewal claim")
	}
	for _, profile := range []string{"{}", "", "{", `{"claudeAiOauth":{"accessToken":""}}`} {
		_, err := f.receive(t, f.peer, &linkv1.PutSignInRequest{SignInId: id, BaseRevision: 1, Document: claudeDocument(t, profile)})
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("expected rejection, got %v", err)
		}
	}
	before, _ := registryhome.Decode(saved.SessionDocument)
	want, _ := before.ClaudeDelivery(true)
	if got := f.claim(t, f.peer, id, nonce); got.GetRevision() != 1 || !bytes.Equal(got.GetSessionDocument(), want) {
		t.Fatal("failed renewal changed saved sign-in")
	}
	updated := claudeDocument(t, `{"claudeAiOauth":{"accessToken":"new","refreshToken":"fresh","expiresAt":4102444800000}}`)
	got, err := f.receive(t, f.peer, &linkv1.PutSignInRequest{SignInId: id, BaseRevision: 1, Document: updated, RenewalId: nonce})
	if err != nil || !got.GetStored() || got.GetRevision() != 2 {
		t.Fatalf("valid replacement failed: %v", err)
	}
}
