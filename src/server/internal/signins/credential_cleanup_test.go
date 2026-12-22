package signins

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestPlatformSignOutAndRemovalQueueCredentialDeletion(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "platform_cleanup")
	machine := f.addMachine(t, "Offline machine", HarnessClaude)
	f.service.commands = link.NewState(f.store, f.service.registry, link.NewHub())
	f.service.platformFields = []*lgtmv1.PlatformFields{{Platform: "vertex", CredentialsFile: true}}
	platform := &lgtmv1.PlatformSecret{Platform: "vertex", CredentialsFile: []byte("{}")}
	added, err := f.service.AddSignIn(t.Context(), request(f, &lgtmv1.AddSignInRequest{
		Harness: HarnessClaude, Name: "Vertex",
		Secret: &lgtmv1.AddSignInRequest_Platform{Platform: platform},
	}))
	if err != nil {
		t.Fatal(err)
	}
	id := added.Msg.GetSignIn().GetId()
	check := func(count int, revision uint64) {
		t.Helper()
		var got int
		var payload []byte
		err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, `
SELECT count(*) OVER (), payload FROM link_commands
WHERE machine_id = $1 AND action = 'delete_sign_in_credentials' AND outcome IS NULL
ORDER BY seq DESC LIMIT 1`, machine).Scan(&got, &payload)
		})
		if err != nil || got != count {
			t.Fatalf("Queued %d cleanup commands, with error %v. Want %d.", got, err, count)
		}
		command := &linkv1.Command{}
		if err := proto.Unmarshal(payload, command); err != nil {
			t.Fatal(err)
		}
		cleanup := command.GetDeleteSignInCredentials()
		if cleanup.GetSignInId() != id ||
			cleanup.GetHarness() != HarnessClaude || cleanup.GetThroughRevision() != revision {
			t.Fatalf("Queued the wrong credential cleanup: %v", cleanup)
		}
	}
	replace := func() {
		t.Helper()
		if _, err := f.service.ReplaceSignInSecret(t.Context(), request(f, &lgtmv1.ReplaceSignInSecretRequest{
			SignInId: id, Secret: &lgtmv1.ReplaceSignInSecretRequest_Platform{Platform: platform},
		})); err != nil {
			t.Fatal(err)
		}
	}
	replace()
	check(1, 1)
	if _, err := f.service.SignOut(t.Context(), request(f, &lgtmv1.SignInServiceSignOutRequest{SignInId: id})); err != nil {
		t.Fatal(err)
	}
	check(2, 2)
	replace()
	if _, err := f.service.RemoveSignIn(t.Context(), request(f, &lgtmv1.RemoveSignInRequest{SignInId: id})); err != nil {
		t.Fatal(err)
	}
	check(3, 4)
}
