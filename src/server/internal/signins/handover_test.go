package signins

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func codexSession(access string) []byte {
	return []byte(`{"auth_mode":"chatgpt","tokens":{"access_token":"` + access + `","refresh_token":"refresh-` + access + `"}}`)
}

// plantSession stores a machine's session of a sign-in, as a finished attempt of sprint B does.
func (f *fixture) plantSession(t *testing.T, id, harness, machineID string, document []byte, revision int64) {
	t.Helper()
	if err := f.secrets.WriteSecret(t.Context(), sessionName(id, machineID), document); err != nil {
		t.Fatal(err)
	}
	err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO sign_in_machines (sign_in_id, harness, machine_id, has_session, session_revision)
VALUES ($1, $2, $3, true, $4)`, id, harness, machineID, revision)
		return err
	})
	if err != nil {
		t.Fatalf("Planting the session failed: %v", err)
	}
}

// enqueue stores an unsettled command of a machine, as the link's queue does, and returns its
// identifier.
func (f *fixture) enqueue(t *testing.T, machineID string, command *linkv1.Command, action string) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := proto.Marshal(command)
	if err != nil {
		t.Fatal(err)
	}
	err = f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
VALUES ($1, $2, $3, $4, clock_timestamp(), clock_timestamp() + interval '5 minutes')`, id, machineID, action, payload)
		return err
	})
	if err != nil {
		t.Fatalf("Storing the command failed: %v", err)
	}
	return id
}

func (f *fixture) settle(t *testing.T, commandID string) {
	t.Helper()
	err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE link_commands SET outcome = 'removed', finished_at = clock_timestamp(), payload = NULL WHERE id = $1`, commandID)
		return err
	})
	if err != nil {
		t.Fatalf("Settling the command failed: %v", err)
	}
}

func (f *fixture) handOut(t *testing.T, machineID, id string) (*linkv1.GetSignInResponse, error) {
	t.Helper()
	var reply *linkv1.GetSignInResponse
	var refusal *connect.Error
	err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		reply, err = f.service.HandOut(ctx, tx, machineID, &linkv1.GetSignInRequest{SignInId: id})
		if c, ok := err.(*connect.Error); ok {
			refusal = c
		}
		return err
	})
	if refusal != nil {
		return nil, refusal
	}
	return reply, err
}

func (f *fixture) receive(t *testing.T, machineID string, req *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
	t.Helper()
	var reply *linkv1.PutSignInResponse
	var refusal *connect.Error
	err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		reply, err = f.service.Receive(ctx, tx, machineID, req)
		if c, ok := err.(*connect.Error); ok {
			refusal = c
		}
		return err
	})
	if refusal != nil {
		return nil, refusal
	}
	return reply, err
}

func describe(harness, id string) *linkv1.Command {
	return &linkv1.Command{Action: &linkv1.Command_DescribeHarness{
		DescribeHarness: &linkv1.DescribeHarness{Harness: harness, SignInId: &id},
	}}
}

// Rules 14 to 16: a machine gets a secret only for an enabled sign-in that one of its unsettled
// commands names. A token serves every machine, and a session only its own machine.
func TestHandOutOnlyForASignInThatACommandNames(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "signins_hand_out")
	studio := f.addMachine(t, "studio", HarnessClaude, HarnessCodex)
	laptop := f.addMachine(t, "laptop", HarnessClaude, HarnessCodex)
	claude := f.add(t, HarnessClaude, "Personal", firstToken)
	other := f.add(t, HarnessClaude, "Other", secondToken)
	codex := f.add(t, HarnessCodex, "Codex", "")
	f.plantSession(t, codex.GetId(), HarnessCodex, studio, codexSession("studio"), 3)

	_, err := f.handOut(t, studio, claude.GetId())
	requireCode(t, err, connect.CodePermissionDenied)

	command := f.enqueue(t, studio, describe(HarnessClaude, claude.GetId()), "describe_harness")
	reply, err := f.handOut(t, studio, claude.GetId())
	if err != nil {
		t.Fatalf("GetSignIn for a sign-in that a command names failed: %v", err)
	}
	if reply.GetClaudeToken() != firstToken || reply.GetRevision() != 1 {
		t.Fatalf("GetSignIn returned the revision %d and another secret, want the token at revision 1.", reply.GetRevision())
	}
	_, err = f.handOut(t, studio, other.GetId())
	requireCode(t, err, connect.CodePermissionDenied)
	_, err = f.handOut(t, laptop, claude.GetId())
	requireCode(t, err, connect.CodePermissionDenied)

	off := false
	if _, err := f.service.UpdateSignIn(t.Context(), request(f, &lgtmv1.UpdateSignInRequest{SignInId: claude.GetId(), Enabled: &off})); err != nil {
		t.Fatal(err)
	}
	_, err = f.handOut(t, studio, claude.GetId())
	requireCode(t, err, connect.CodePermissionDenied)
	on := true
	if _, err := f.service.UpdateSignIn(t.Context(), request(f, &lgtmv1.UpdateSignInRequest{SignInId: claude.GetId(), Enabled: &on})); err != nil {
		t.Fatal(err)
	}
	f.settle(t, command)
	_, err = f.handOut(t, studio, claude.GetId())
	requireCode(t, err, connect.CodePermissionDenied)
	f.service.SetCurrentStart(func(_ context.Context, _ *store.Tx, machineID, signInID string) (bool, error) {
		return machineID == studio && signInID == claude.GetId(), nil
	})
	if _, err := f.handOut(t, studio, claude.GetId()); err != nil {
		t.Fatalf("GetSignIn for the sign-in of a current start failed: %v", err)
	}
	f.service.SetCurrentStart(nil)
	f.service.SetGeneration(func(_ context.Context, _ *store.Tx, machineID, signInID string) (bool, error) {
		return machineID == studio && signInID == claude.GetId(), nil
	})
	if _, err := f.handOut(t, studio, claude.GetId()); err != nil {
		t.Fatalf("GetSignIn for the sign-in of a running generation failed: %v", err)
	}
	_, err = f.handOut(t, laptop, claude.GetId())
	requireCode(t, err, connect.CodePermissionDenied)
	f.service.SetGeneration(nil)

	f.enqueue(t, studio, describe(HarnessCodex, codex.GetId()), "describe_harness")
	f.enqueue(t, laptop, describe(HarnessCodex, codex.GetId()), "describe_harness")
	reply, err = f.handOut(t, studio, codex.GetId())
	if err != nil {
		t.Fatalf("GetSignIn for the machine's session failed: %v", err)
	}
	if string(reply.GetSessionDocument()) != string(codexSession("studio")) || reply.GetRevision() != 3 {
		t.Fatalf("GetSignIn returned the revision %d and another document, want the machine's session at revision 3.", reply.GetRevision())
	}
	_, err = f.handOut(t, laptop, codex.GetId())
	requireCode(t, err, connect.CodeFailedPrecondition)
}

// Rules 19 and 20 and the bounds of PutSignIn: a renewal is stored only from the current revision
// and raises it by one, a machine without a session is refused, and an attempt waits for sprint B.
func TestReceiveStoresARenewalFromTheCurrentRevision(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "signins_receive")
	studio := f.addMachine(t, "studio", HarnessCodex)
	laptop := f.addMachine(t, "laptop", HarnessCodex)
	codex := f.add(t, HarnessCodex, "Codex", "")
	f.plantSession(t, codex.GetId(), HarnessCodex, studio, codexSession("old"), 1)

	put := func(machineID string, base uint64, document []byte) (*linkv1.PutSignInResponse, error) {
		return f.receive(t, machineID, &linkv1.PutSignInRequest{
			SignInId: codex.GetId(), BaseRevision: base,
			Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: document},
		})
	}
	reply, err := put(studio, 1, codexSession("renewed"))
	if err != nil || !reply.GetStored() || reply.GetRevision() != 2 {
		t.Fatalf("A renewal from the current revision returned %v, %v, want stored at revision 2.", reply, err)
	}
	if got, _ := f.secrets.get(sessionName(codex.GetId(), studio)); got != string(codexSession("renewed")) {
		t.Fatal("OpenBao does not hold the renewed session.")
	}
	reply, err = put(studio, 1, codexSession("stale"))
	if err != nil || reply.GetStored() || reply.GetRevision() != 2 {
		t.Fatalf("A renewal from an old revision returned %v, %v, want not stored and the revision 2.", reply, err)
	}
	if got, _ := f.secrets.get(sessionName(codex.GetId(), studio)); got != string(codexSession("renewed")) {
		t.Fatal("A renewal from an old revision replaced the session.")
	}

	_, err = put(laptop, 0, codexSession("laptop"))
	requireCode(t, err, connect.CodeFailedPrecondition)
	_, err = put(studio, 2, []byte(`{"tokens":{"access_token":"only"}}`))
	requireCode(t, err, connect.CodeInvalidArgument)
	attempt := "0190a000-0000-7000-8000-000000000001"
	_, err = f.receive(t, studio, &linkv1.PutSignInRequest{
		SignInId: codex.GetId(), BaseRevision: 2, AttemptId: &attempt,
		Document: &linkv1.PutSignInRequest_SessionDocument{SessionDocument: codexSession("attempt")},
	})
	requireCode(t, err, connect.CodeFailedPrecondition)
}

// Rule 13: the removal of a machine deletes that machine's sessions from OpenBao and its rows, and
// keeps the sessions of the other machines.
func TestMachineRemovedDeletesItsSessions(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "signins_machine_removed")
	studio := f.addMachine(t, "studio", HarnessCodex)
	laptop := f.addMachine(t, "laptop", HarnessCodex)
	codex := f.add(t, HarnessCodex, "Codex", "")
	f.plantSession(t, codex.GetId(), HarnessCodex, studio, codexSession("studio"), 1)
	f.plantSession(t, codex.GetId(), HarnessCodex, laptop, codexSession("laptop"), 1)

	err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.MachineRemoved(ctx, tx, studio)
	})
	if err != nil {
		t.Fatalf("MachineRemoved failed: %v", err)
	}
	if _, ok := f.secrets.get(sessionName(codex.GetId(), studio)); ok {
		t.Fatal("OpenBao still holds the session of the removed machine.")
	}
	if _, ok := f.secrets.get(sessionName(codex.GetId(), laptop)); !ok {
		t.Fatal("The removal of one machine deleted the session of another.")
	}
	var rows int
	err = f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM sign_in_machines WHERE machine_id = $1`, studio).Scan(&rows)
	})
	if err != nil || rows != 0 {
		t.Fatalf("The removed machine keeps %d rows (%v), want none.", rows, err)
	}
}
