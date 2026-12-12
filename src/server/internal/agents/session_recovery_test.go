package agents

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/sessionrecovery"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestNativeSessionSingleWriter(t *testing.T) {
	storetest.SkipWithoutDatabase(t)
	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			f := newLeadReportsFixture(t)
			source := f.lead(t, f.machine(t), "idle", true)
			one := f.lead(t, f.machine(t), "starting", true)
			two := f.lead(t, f.machine(t), "starting", true)
			account, session, backup := recordsID(t), recordsID(t), recordsID(t)
			storetest.Exec(t, f.observer, `UPDATE agents SET harness=$1,sign_in_id=$2,sign_in_revision=1`, harness, account)
			storetest.Exec(t, f.observer, `UPDATE agents SET session_id=$1 WHERE id=$2`, session, source.agent)
			storetest.Exec(t, f.observer, `INSERT INTO native_session_backups
            (id,agent_id,session_id,harness,sign_in_id,filename,digest,ciphertext)
            VALUES ($1,$2,$3,$4,$5,'example',$6,'example')`, backup, source.agent, session, harness, account, make([]byte, 32))
			storetest.Exec(t, f.observer, `INSERT INTO native_session_heads VALUES($1,$2)`, source.agent, backup)
			list := func(want int) {
				t.Helper()
				reply, err := f.projects.ListSessionBackups(t.Context(), connect.NewRequest(&webv1.ListSessionBackupsRequest{RepositoryId: source.repository, SignInId: account, Harness: harness}))
				if err != nil || len(reply.Msg.Backups) != want {
					t.Fatalf("expected %d recovery options, got %v, %v", want, reply, err)
				}
			}
			claim := func(dest string) error {
				return f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					got, err := sessionrecovery.Claim(ctx, tx, source.agent, source.repository, account, harness, dest)
					if err == nil && got != session {
						return errors.New("wrong session")
					}
					return err
				})
			}
			refused := func() {
				t.Helper()
				list(0)
				if err := claim(one.agent); !errors.Is(err, sessionrecovery.ErrUnavailable) {
					t.Fatalf("unexpected handoff result: %v", err)
				}
			}
			refused()
			storetest.Exec(t, f.observer, `UPDATE agents SET state='stopped' WHERE id=$1`, source.agent)
			refused()
			storetest.Exec(t, f.observer, `UPDATE agents SET holds_folder=false,session_id=$2 WHERE id=$1`, source.agent, recordsID(t))
			refused()
			storetest.Exec(t, f.observer, `UPDATE agents SET session_id=$2 WHERE id=$1`, source.agent, session)
			list(1)
			first := storetest.Start(t, func() error { return claim(one.agent) })
			second := claim(two.agent)
			winner, loser := one, two
			a, b := first.Wait(t), second
			if b == nil {
				a, b = b, a
				winner, loser = loser, winner
			}
			if a != nil || !errors.Is(b, sessionrecovery.ErrUnavailable) {
				t.Fatalf("expected one claim, got %v and %v", a, b)
			}
			list(0)
			for _, automatic := range []bool{false, true} {
				err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					_, err := f.service.resumeLocked(ctx, tx, source.machine, source.agent, resumeRequest{automatic: automatic})
					return err
				})
				if !errors.Is(err, errResumeTransferred) || !automaticResumeRefused(err) || connect.CodeOf(resumeWriteError(err)) != connect.CodeFailedPrecondition {
					t.Fatalf("source resume (automatic=%v): %v", automatic, err)
				}
			}
			// A failed destination releases its claim only after cleanup.
			storetest.Exec(t, f.observer, `UPDATE agents SET state='failed',failure_before_start=true,failure_reason='session_missing' WHERE id=$1`, winner.agent)
			list(0)
			storetest.Exec(t, f.observer, `UPDATE agents SET holds_folder=false WHERE id=$1`, winner.agent)
			list(1)
			if err := claim(loser.agent); err != nil {
				t.Fatal(err)
			}
			storetest.Exec(t, f.observer, `UPDATE agents SET state='stopped',holds_folder=false,session_id=$2 WHERE id=$1`, loser.agent, session)
			list(0)
		})
	}
}
