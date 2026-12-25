package signins

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

// The provider refuses a shared sign-in on one machine. The other machine, which checked it earlier,
// is in doubt until it checks the sign-in itself.
func TestRefusedSignInIsKnownBeforeAStart(t *testing.T) {
	t.Parallel()
	const refused = webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED
	registryBackends(t, "refused_before_start", func(t *testing.T, f *registryFixture) {
		id := f.login(t, "Work")
		known := func(machine, harness, id string) (there agents.StartStanding) {
			t.Helper()
			f.write(t, func(ctx context.Context, tx *store.Tx) (err error) {
				there, err = StartStanding(ctx, tx, machine, harness, id)
				return err
			})
			return there
		}
		reason := func(machine, harness, id string) string { return known(machine, harness, id).Refused }
		check := func(machine string) (string, error) {
			t.Helper()
			_, err := f.service.CheckSignIn(t.Context(), request(f.fixture, &webv1.CheckSignInRequest{SignInId: id, RunnerId: proto.String(machine)}))
			if err != nil {
				return "", err
			}
			return f.checkID(t, machine, id), nil
		}
		if got := known(f.peer, "gemini", ""); got.Refused != "" || got.SignInID != id || !strings.HasPrefix(got.Waits, "The sign-in Work is being checked on ") {
			t.Fatalf("before the first check: %+v", got)
		}
		f.result(t, f.writer, f.checkID(t, f.writer, id), 1, 0)
		if got := reason(f.writer, "", id); got != "" {
			t.Fatalf("the working sign-in is refused: %q", got)
		}
		f.result(t, f.peer, f.checkID(t, f.peer, id), 1, webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_OPEN_SESSION)
		if f.machineState(t, id, f.writer).GetRefusedElsewhere() {
			t.Fatal("a check that errored counts as a refusal of the provider")
		}
		if got := known(f.peer, "", id); got.Refused != "" || !strings.Contains(got.Waits, "The check of the sign-in Work errored on") {
			t.Fatalf("after a check that errored: %+v", got)
		}
		again, err := check(f.peer)
		if err != nil {
			t.Fatal(err)
		}
		f.result(t, f.peer, again, 1, refused)
		if got := reason(f.peer, "gemini", ""); !strings.Contains(got, "gemini is signed out on") || !strings.Contains(got, "The provider refused the sign-in Work.") {
			t.Fatalf("after the refusal: %q", got)
		}
		if there := f.machineState(t, id, f.writer); !there.GetRefusedElsewhere() || there.GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS || reason(f.writer, "gemini", "") != "" {
			t.Fatalf("the other machine must be in doubt and stay usable: %v", there)
		}

		// The doubt asks only the chosen machine.
		onPeer := f.checkID(t, f.peer, id)
		first, err := check(f.writer)
		if err != nil {
			t.Fatal(err)
		}
		if f.checkID(t, f.peer, id) != onPeer {
			t.Fatal("the check of one machine asked the other one")
		}
		f.result(t, f.writer, first, 1, 0)
		if there := f.machineState(t, id, f.writer); there.GetRefusedElsewhere() || there.GetState() != webv1.SignInMachineState_SIGN_IN_MACHINE_STATE_WORKS {
			t.Fatalf("a successful check left the doubt: %v", there)
		}
		second, err := check(f.writer)
		if err != nil {
			t.Fatal(err)
		}
		f.result(t, f.writer, second, 1, refused)
		if there := f.machineState(t, id, f.writer); there.GetRefusedElsewhere() || there.GetCheckFailure() != refused || reason(f.writer, "gemini", "") == "" {
			t.Fatalf("a refused check left the sign-in usable: %v", there)
		}
		// Another account of the harness that is not refused keeps a start possible.
		f.login(t, "Spare")
		if got := reason(f.writer, "gemini", ""); got != "" || reason(f.writer, "", id) == "" {
			t.Fatalf("the second account does not count: %q", got)
		}
		if _, err := check("01990000-0000-7000-8000-00000000abcd"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("a machine that does not hold the sign-in was asked: %v", err)
		}
	})
}
