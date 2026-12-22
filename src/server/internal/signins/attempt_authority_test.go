package signins

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestMachineSignOutCancelsPendingRestore(t *testing.T) {
	t.Parallel()
	registryBackends(t, "signout_pending_restore", func(t *testing.T, f *registryFixture) {
		id := f.login(t, "Personal")
		start := func() string {
			t.Helper()
			a, err := f.start(t, id, f.peer, webv1.SignInMethod_SIGN_IN_METHOD_REGISTRY, nil)
			if err != nil {
				t.Fatal(err)
			}
			return a.Id
		}
		old := start()
		if _, err := f.service.SendSignInInput(t.Context(), request(f.fixture, &webv1.SendSignInInputRequest{
			AttemptId: old, Sequence: 1, Data: []byte("1\r"), RegistryChoice: 1,
		})); err != nil {
			t.Fatal(err)
		}
		f.report(t, f.peer, output(old, 0, "login prompt"))
		if _, err := f.service.SignOut(t.Context(), request(f.fixture, &webv1.SignInServiceSignOutRequest{
			SignInId: id, ClientId: &f.peer,
		})); err != nil {
			t.Fatal(err)
		}
		f.requireState(t, id, webv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_CANCELLED)
		if f.outputOf(old) != "" {
			t.Fatal("The cancelled attempt retained its output.")
		}
		var pending int
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM link_commands WHERE machine_id=$1
			    AND action IN ('begin_sign_in','sign_in_input') AND outcome IS NULL`, f.peer).Scan(&pending)
		})
		if pending != 0 {
			t.Fatal("The old attempt still has dispatchable commands.")
		}
		_, err := f.handOut(t, f.peer, id)
		requireCode(t, err, connect.CodePermissionDenied)
		verify := func(attempt string, revision uint64) (*linkv1.PutSignInResponse, error) {
			return f.receive(t, f.peer, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &attempt,
				Document: &linkv1.PutSignInRequest_VerifiedRevision{VerifiedRevision: revision}})
		}
		_, err = verify(old, 1)
		requireCode(t, err, connect.CodeFailedPrecondition)
		renew := &linkv1.PutSignInRequest{SignInId: id, BaseRevision: 1, Document: registryDocument("dHdv")}
		_, err = f.receive(t, f.peer, renew)
		requireCode(t, err, connect.CodeFailedPrecondition)
		f.report(t, f.peer, finished(old, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
		if f.machineState(t, id, f.peer).GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT {
			t.Fatal("The old attempt restored the signed-out machine.")
		}
		if f.machineState(t, id, f.writer).GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS {
			t.Fatal("Signing out the peer also signed out the writer.")
		}
		fresh := start()
		got, err := f.handOut(t, f.peer, id)
		if err != nil || got.GetRevision() != 1 {
			t.Fatalf("Restoring the shared document after explicit login failed: %v", err)
		}
		rotated, err := f.receive(t, f.peer, renew)
		if err != nil || !rotated.GetStored() || rotated.GetRevision() != 2 {
			t.Fatalf("Renewal during the new restore failed: %v", err)
		}
		if saved, err := verify(fresh, rotated.Revision); err != nil || !saved.GetStored() ||
			f.machineState(t, id, f.peer).GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS {
			t.Fatalf("Explicit login failed to verify the renewed document: %v", err)
		}
	})
}

func TestMachineSignOutBeforeFirstSession(t *testing.T) {
	t.Parallel()
	registryBackends(t, "signout_first_session", func(t *testing.T, f *registryFixture) {
		machine := f.addMachine(t, "native", HarnessCodex)
		id := f.add(t, HarnessCodex, "Personal", "").Id
		a, err := f.start(t, id, machine, webv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE, nil)
		if err != nil {
			t.Fatal(err)
		}
		signOut := func(target string) {
			t.Helper()
			if _, err := f.service.SignOut(t.Context(), request(f.fixture, &webv1.SignInServiceSignOutRequest{
				SignInId: id, ClientId: &target,
			})); err != nil {
				t.Fatal(err)
			}
		}
		signOut(f.peer)
		f.requireState(t, id, webv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_STARTING)
		signOut(machine)
		f.requireState(t, id, webv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_CANCELLED)
		_, err = f.receive(t, machine, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &a.Id,
			Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: codexSession("late")}})
		requireCode(t, err, connect.CodeFailedPrecondition)
		if f.machineState(t, id, machine).GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_SIGNED_OUT {
			t.Fatal("Signing out before the first session did not leave a signed-out machine.")
		}
	})
}

func TestNativeAttemptReplacementForgetsModels(t *testing.T) {
	t.Parallel()
	registryBackends(t, "native_attempt_models", func(t *testing.T, f *registryFixture) {
		machine := f.addMachine(t, "native", HarnessCodex)
		peer := f.addMachine(t, "other", HarnessCodex)
		data, err := proto.Marshal(&webv1.HarnessDescription{
			SignedIn: true, Models: []*webv1.HarnessModel{{Id: "old-model"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name   string
			shared bool
		}{{"machine session", false}, {"shared session", true}} {
			t.Run(tc.name, func(t *testing.T) {
				// Serial. The cases share the sign-in fixture and its records.
				added, err := f.service.AddSignIn(t.Context(), request(f.fixture, &webv1.AddSignInRequest{
					Harness: HarnessCodex, Name: tc.name, SyncSession: tc.shared,
				}))
				if err != nil {
					t.Fatal(err)
				}
				id := added.Msg.SignIn.Id
				login := func(target, token string) {
					t.Helper()
					a, err := f.start(t, id, target, webv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE, nil)
					if err != nil {
						t.Fatal(err)
					}
					saved, err := f.receive(t, target, &linkv1.PutSignInRequest{SignInId: id, AttemptId: &a.Id,
						Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: codexSession(token)}})
					if err != nil || !saved.GetStored() {
						t.Fatalf("Saving the session failed: %v", err)
					}
					f.report(t, target, finished(a.Id, linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN))
				}
				login(machine, "first")
				if !tc.shared {
					login(peer, "other")
				}
				works := func(target string) {
					t.Helper()
					f.write(t, func(ctx context.Context, tx *store.Tx) error {
						return RecordOutcome(ctx, tx, target, id, true, nil)
					})
				}
				works(machine)
				works(peer)
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					_, err := tx.Exec(ctx, "UPDATE sign_in_machines SET harness_description=$2 WHERE sign_in_id=$1", id, data)
					return err
				})
				if f.machineState(t, id, machine).GetDescription() == nil || f.machineState(t, id, peer).GetDescription() == nil {
					t.Fatal("The original descriptions are missing.")
				}
				login(machine, "replacement")
				works(machine)
				works(peer)
				if m := f.machineState(t, id, machine); m.GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS || m.GetDescription() != nil {
					t.Fatal("A successful start should leave the new credential without a model list.")
				}
				if m := f.machineState(t, id, peer); m.GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS || (m.GetDescription() == nil) != tc.shared {
					t.Fatal("The peer should lose its model list only when its credential changed.")
				}
			})
		}
	})
}
