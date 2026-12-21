package signins

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestSharedAccountSessionFollowsAuthorizedClients(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "shared_account_session")
	first := f.addMachine(t, "studio", HarnessCodex)
	second := f.addMachine(t, "laptop", HarnessCodex)
	f.link.online[first] = true
	account, err := f.service.AddSignIn(t.Context(), request(f.fixture, &webv1.AddSignInRequest{Harness: HarnessCodex, Name: "Personal", SyncSession: true}))
	if err != nil {
		t.Fatal(err)
	}
	id := account.Msg.SignIn.Id
	attempt, err := f.start(t, id, first, webv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE, nil)
	if err != nil {
		t.Fatal(err)
	}
	capture := &linkv1.PutSignInRequest{SignInId: id, AttemptId: &attempt.Id, Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: codexSession("first")}}
	stored, err := f.receive(t, first, capture)
	if err != nil || !stored.GetStored() {
		t.Fatalf("account session was not saved: %v", err)
	}
	retry, err := f.receive(t, first, capture)
	if err != nil || retry.GetRevision() != stored.GetRevision() {
		t.Fatal("a retried attempt changed its revision")
	}
	f.report(t, first, finished(attempt.Id, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
	_, err = f.handOut(t, second, id)
	requireCode(t, err, connect.CodePermissionDenied)
	renew := &linkv1.PutSignInRequest{SignInId: id, BaseRevision: stored.Revision, Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: codexSession("renewed")}}
	_, err = f.receive(t, second, renew)
	requireCode(t, err, connect.CodeFailedPrecondition)
	f.enqueue(t, second, describe(HarnessCodex, id), "describe_harness")
	got, err := f.handOut(t, second, id)
	if err != nil || !bytes.Equal(got.GetSessionDocument(), capture.GetSessionDocument()) {
		t.Fatalf("new client could not fetch the account session: %v", err)
	}
	update, err := f.receive(t, second, renew)
	if err != nil || !update.GetStored() || update.Revision <= stored.Revision {
		t.Fatalf("renewal failed: %v", err)
	}
	stale, err := f.receive(t, first, renew)
	if err != nil || stale.GetStored() || stale.Revision != update.Revision {
		t.Fatalf("stale writer replaced the session: %v", err)
	}
	_, err = f.service.SignOut(t.Context(), request(f.fixture, &webv1.SignInServiceSignOutRequest{SignInId: id}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.handOut(t, second, id)
	requireCode(t, err, connect.CodeFailedPrecondition)
	login, err := f.start(t, id, first, webv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE, nil)
	if err != nil {
		t.Fatal(err)
	}
	stored, err = f.receive(t, first, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &login.Id,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: codexSession("relocated")}})
	if err != nil || !stored.GetStored() {
		t.Fatalf("the new shared session did not save: %v", err)
	}
	if state := f.machineState(t, id, second).GetState(); state != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT {
		t.Fatalf("the peer's state is %s, want signed out", state)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, usable, err := Usable(ctx, tx, second, HarnessCodex, id); err != nil || usable {
			t.Fatalf("signed-out sign-in is usable=%t, error=%v", usable, err)
		}
		return nil
	})
	_, err = f.handOut(t, second, id)
	requireCode(t, err, connect.CodePermissionDenied)
}

func TestRegistryAccountOnTwoClientsWithEmptyInventories(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "registry_account_two_clients")
	if address := os.Getenv("LGTM_TEST_REGISTRY_BAO"); address != "" {
		secrets, err := vault.Open(address, os.Getenv("LGTM_TEST_REGISTRY_BAO_CREDENTIAL"), false)
		if err != nil {
			t.Fatal(err)
		}
		f.service.secrets = secrets
	}
	first := f.addMachine(t, "first")
	second := f.addMachine(t, "second")
	f.link.online[first], f.link.online[second] = true, true
	const agent = "gemini"
	added, err := f.service.AddSignIn(t.Context(), request(f.fixture, &webv1.AddSignInRequest{Harness: agent, RegistryId: agent, SyncSession: true, Name: "Personal"}))
	if err != nil {
		t.Fatal(err)
	}
	id := added.Msg.GetSignIn().Id
	a, err := f.start(t, id, first, webv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, nil)
	if err != nil {
		t.Fatal(err)
	}
	if begin := f.link.last(t).command.GetBeginSignIn(); begin.GetHarness() != agent || begin.GetRestoreExisting() {
		t.Fatal("new login was not routed to the requested registry entry")
	}
	data := []byte(`{"acpRegistryAccount":"gemini","files":{"session":"` + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("x"), 32<<10)) + `"}}`)
	got, err := f.receive(t, first, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &a.Id, Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: data}})
	if err != nil || !got.GetStored() {
		t.Fatalf("first account write: %v", err)
	}
	f.report(t, first, finished(a.Id, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
	fanout := f.link.last(t)
	if fanout.machineID != second || fanout.command.GetDescribeHarness().GetRegistryId() != agent || fanout.command.GetDescribeHarness().GetSignInId() != id {
		t.Fatal("the second client did not receive a check for this account")
	}
	f.enqueue(t, second, fanout.command, "describe_harness")
	material, err := f.handOut(t, second, id)
	if err != nil || !bytes.Equal(material.GetSessionDocument(), data) {
		t.Fatalf("restoring on client two: %v", err)
	}
	b, err := f.start(t, id, second, webv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !f.link.last(t).command.GetBeginSignIn().GetRestoreExisting() {
		t.Fatal("second client was asked to log in again")
	}
	ack, err := f.receive(t, second, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &b.Id, Document: &linkv1.PutSignInRequest_VerifiedRevision{VerifiedRevision: material.Revision}})
	if err != nil || !ack.GetStored() || ack.GetRevision() != got.GetRevision() {
		t.Fatalf("restore did not preserve the account revision: %v", err)
	}
	// After a rotation, delivery alone must not count as verification. A still-connected
	// client needs another check without a restart or another owner login.
	renewed, err := f.receive(t, first, &linkv1.PutSignInRequest{SignInId: id, BaseRevision: got.Revision, Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: data}})
	if err != nil || !renewed.GetStored() {
		t.Fatalf("renewal: %v", err)
	}
	before := f.link.count()
	if err = f.service.reconcileRegistryAccounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.link.mu.Lock()
	defer f.link.mu.Unlock()
	var rechecked bool
	for _, pending := range f.link.commands[before:] {
		if pending.machineID == second && pending.command.GetDescribeHarness().GetSignInId() == id {
			rechecked = true
		}
	}
	if !rechecked {
		t.Fatal("the connected second client did not get a check for the rotated credential")
	}

}

func TestDedicatedTestRunnerSkipsAccountSync(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "test_only_account")
	runner := f.addMachine(t, "runner", "gemini")
	f.link.online[runner] = true
	added, err := f.service.AddSignIn(t.Context(), request(f.fixture, &webv1.AddSignInRequest{
		Harness: "gemini", RegistryId: "gemini", SyncSession: true, Name: "Personal",
	}))
	if err != nil {
		t.Fatal(err)
	}
	id := added.Msg.SignIn.Id
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE sign_ins SET document_revision=2, has_token=true WHERE id=$1", id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO sign_in_machines (sign_in_id, harness, machine_id, state, session_revision)
			VALUES ($1, 'gemini', $2, 'works', 1)`, id, runner)
		return err
	})
	// A command queued before the role change must no longer grant access.
	f.enqueue(t, runner, describe("gemini", id), "describe_harness")
	setAgent := func(enabled bool) {
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE machines SET runs_agents=$2, runs_tests=true WHERE id=$1", runner, enabled)
			return err
		})
	}
	setAgent(false)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		accounts, err := readSignIns(ctx, tx, id)
		if err != nil {
			return err
		}
		if len(accounts) != 1 || len(accounts[0].Machines) != 0 {
			t.Fatal("a historical verification still advertises the dedicated test runner")
		}
		return nil
	})
	before := f.link.count()
	if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.inLink(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AttemptsRunChanged(ctx, tx, link.RunChange{MachineID: runner, RunID: "new"})
	})
	if _, err := f.service.CheckSignIn(t.Context(), request(f.fixture, &webv1.CheckSignInRequest{SignInId: id})); err != nil {
		t.Fatal(err)
	}
	if f.link.count() != before {
		t.Fatal("sent a sign-in check to a test-only runner")
	}
	_, err = f.handOut(t, runner, id)
	requireCode(t, err, connect.CodePermissionDenied)
	_, err = f.receive(t, runner, &linkv1.PutSignInRequest{SignInId: id})
	requireCode(t, err, connect.CodePermissionDenied)
	_, err = f.start(t, id, runner, webv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, nil)
	requireCode(t, err, connect.CodeFailedPrecondition)
	setAgent(true)
	if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.link.count() != before+1 || f.link.last(t).command.GetDescribeHarness().GetSignInId() != id {
		t.Fatal("restoring the agent role did not resume verification")
	}
}

func TestRegistryReconciliationRecoversEachMachineIndependently(t *testing.T) {
	t.Parallel()
	f := newAttemptFixture(t, "registry_recovery")
	mac := f.addMachine(t, "first")
	remote := f.addMachine(t, "second")
	f.link.online[mac], f.link.online[remote] = true, true
	added, err := f.service.AddSignIn(t.Context(), request(f.fixture, &webv1.AddSignInRequest{Harness: HarnessCursor, RegistryId: HarnessCursor, SyncSession: true, Name: "Personal"}))
	if err != nil {
		t.Fatal(err)
	}
	id := added.Msg.SignIn.Id
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE sign_ins SET document_revision=1, has_token=true WHERE id=$1", id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO sign_in_machines (sign_in_id,harness,machine_id,session_revision,state,description_revision,check_failure)
		VALUES ($1,'cursor',$2,1,'works',1,0),($1,'cursor',$3,1,'refused',1,3)`, id, mac, remote)
		return err
	})
	var profiles []string
	f.service.prepareProfile = func(_ context.Context, _ *store.Tx, machine, harness, registry, account string, revision uint64) error {
		if account != id || revision != 1 || harness != HarnessCursor || registry != HarnessCursor {
			t.Fatal("wrong account profile")
		}
		profiles = append(profiles, machine)
		return nil
	}
	sweep := func() {
		t.Helper()
		if err := f.service.reconcileRegistryAccounts(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	before := f.link.count()
	sweep()
	if len(profiles) != 1 || profiles[0] != mac || f.link.count() != before+1 || f.link.last(t).machineID != remote {
		t.Fatal("did not repair the missing profile and refused check independently")
	}
	sweep()
	if len(profiles) != 1 || f.link.count() != before+1 {
		t.Fatal("retried within the backoff")
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE sign_in_machines SET retry_after=now()-interval '1 minute',
		  check_failure=CASE WHEN machine_id=$2 THEN $3 ELSE 0 END,
		  harness_description=CASE WHEN machine_id=$2 THEN NULL ELSE decode('0801','hex') END WHERE sign_in_id=$1`, id, remote, int32(webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED))
		return err
	})
	sweep()
	if len(profiles) != 1 || f.link.count() != before+1 {
		t.Fatal("retried a complete profile or an explicit authentication refusal")
	}
}
