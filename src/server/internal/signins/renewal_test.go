package signins

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func (f *registryFixture) claim(t *testing.T, machine, id, nonce string) *linkv1.GetSignInResponse {
	t.Helper()
	var got *linkv1.GetSignInResponse
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		got, err = f.service.HandOut(ctx, tx, machine, &linkv1.GetSignInRequest{SignInId: id, RenewalId: nonce})
		return err
	})
	return got
}
func TestCoordinatedClaudeRenewal(t *testing.T) {
	t.Parallel()
	registryBackends(t, "coordinated_renewal", func(t *testing.T, f *registryFixture) {
		old := claudeDocument(t, `{"claudeAiOauth":{"accessToken":"before","refreshToken":"rotate","expiresAt":1}}`)
		id := f.loginAccount(t, "First", HarnessClaude, "claude-acp", old)
		f.requestCheck(t, id)
		a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
		got := f.claim(t, f.peer, id, a)
		grant, ok := registryhome.Decode(got.GetSessionDocument())
		if got.GetRenewalId() != a || !ok || len(grant.Files) != 1 || !bytes.Contains(grant.Files[registryhome.ClaudeProfile], []byte("rotate")) {
			t.Fatal("owner did not receive grant")
		}
		if f.claim(t, f.peer, id, a).GetRenewalId() != a {
			t.Fatal("lost grant on retry")
		}
		for _, machine := range []string{f.peer, f.writer} {
			wait := f.claim(t, machine, id, b)
			if !wait.RenewalPending || wait.Material != nil {
				t.Fatal("second caller got material during renewal")
			}
		}
		// Replacing the service instance must not lose the database claim.
		previous := f.service
		f.service = NewService(Options{Store: f.store, Secrets: f.secrets, Registry: previous.registry, Commands: previous.commands})
		if !f.claim(t, f.peer, id, b).RenewalPending {
			t.Fatal("lost claim at restart")
		}
		next := claudeDocument(t, fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"next","refreshToken":"rotated","expiresAt":%d}}`, time.Now().Add(time.Hour).UnixMilli()))
		put := func(machine, nonce string) (*linkv1.PutSignInResponse, error) {
			return f.receive(t, machine, &linkv1.PutSignInRequest{SignInId: id, BaseRevision: 1, Document: next, RenewalId: nonce})
		}
		for _, bad := range []struct{ machine, nonce string }{{f.writer, a}, {f.peer, b}, {f.peer, ""}} {
			if _, err := put(bad.machine, bad.nonce); connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Fatalf("unexpected grant result: %v", err)
			}
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE sign_in_renewals SET expires_ms=1 WHERE sign_in_id=$1", id)
			return err
		})
		if f.claim(t, f.writer, id, b).RenewalId != b {
			t.Fatal("no takeover after expiry")
		}
		if _, err := put(f.peer, a); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatal("old holder still admitted")
		}
		if reply, err := put(f.writer, b); err != nil || !reply.GetStored() || reply.GetRevision() != 2 {
			t.Fatalf("write: %v", err)
		}
		for _, host := range []string{f.writer, f.peer} {
			resp := f.claim(t, host, id, a)
			doc, ok := registryhome.Decode(resp.GetSessionDocument())
			session, valid := registryhome.ReadClaudeSession(doc.Files[registryhome.ClaudeProfile])
			if !ok || !valid || session.AccessToken != "next" || session.RefreshToken != "" || resp.Revision != 2 || resp.LoginRevision != 1 || resp.RenewalId != "" {
				t.Fatal("client did not get the rotated access-only profile")
			}
		}
	})
}

func TestClaudeSimultaneousRenewal(t *testing.T) {
	t.Parallel()
	registryBackends(t, "simultaneous_renewal", func(t *testing.T, f *registryFixture) {
		id := f.loginAccount(t, "Race", HarnessClaude, "claude-acp", claudeDocument(t, `{"claudeAiOauth":{"accessToken":"old","refreshToken":"single-use","expiresAt":1}}`))
		f.requestCheck(t, id)
		type result struct {
			reply *linkv1.GetSignInResponse
			err   error
		}
		results := make(chan result, 2)
		start := make(chan struct{})
		for machine, nonce := range map[string]string{f.peer: strings.Repeat("a", 32), f.writer: strings.Repeat("b", 32)} {
			go func() {
				<-start
				var got *linkv1.GetSignInResponse
				err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					var err error
					got, err = f.service.HandOut(ctx, tx, machine, &linkv1.GetSignInRequest{SignInId: id, RenewalId: nonce})
					return err
				})
				results <- result{got, err}
			}()
		}
		close(start)
		holders, waiters := 0, 0
		for range 2 {
			got := <-results
			switch {
			case got.err != nil:
				t.Error(got.err)
			case got.reply.RenewalId != "" && got.reply.Material != nil:
				holders++
			case got.reply.RenewalPending && got.reply.Material == nil:
				waiters++
			}
		}
		if holders != 1 || waiters != 1 {
			t.Fatalf("holders %d waiters %d", holders, waiters)
		}
	})
}
