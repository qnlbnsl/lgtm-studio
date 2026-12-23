package agents

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/sessionrecovery"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestNativeSessionSingleWriter(t *testing.T) {
	t.Parallel()
	storetest.SkipWithoutDatabase(t)
	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			t.Parallel()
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
			// Opening a fresh session is a failed restore, even if the harness
			// reported a successful start. Keep the claim until cleanup.
			run := recordsID(t)
			f.apply(t, winner.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStarted(ctx, tx, winner.machine, winner.started(run))
			})
			if !storetest.Scalar[bool](t, f.observer, `SELECT state='failed' AND failure_before_start
				AND failure_reason='session_missing' AND holds_folder AND session_id IS NULL FROM agents WHERE id=$1`, winner.agent) {
				t.Fatal("accepted the wrong native session")
			}
			list(0)
			f.apply(t, winner.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, winner.machine, winner.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
			})
			list(1)
			err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				_, err := f.service.resumeLocked(ctx, tx, winner.machine, winner.agent, resumeRequest{automatic: true})
				return err
			})
			if !errors.Is(err, errResumeSessionChanged) {
				t.Fatalf("unexpected automatic retry after failed restore: %v", err)
			}
			if err := claim(loser.agent); err != nil {
				t.Fatal(err)
			}
			retry := loser.started(recordsID(t))
			retry.SessionId = session
			f.apply(t, loser.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStarted(ctx, tx, loser.machine, retry)
			})
			if !storetest.Scalar[bool](t, f.observer, "SELECT transferred FROM native_session_backups WHERE id=$1", backup) {
				t.Fatal("the confirmed restore did not retire its source")
			}
			// Removing the destination's restore record must not revive this writer.
			storetest.Exec(t, f.observer, "DELETE FROM native_session_restores WHERE agent_id=$1", loser.agent)
			list(0)
		})
	}
}

func TestAutomaticResumeKeepsActiveAccount(t *testing.T) {
	t.Parallel()
	f, _ := newSurvivalFixture(t)
	lead := f.leadReport
	saved := recordsID(t)
	storetest.Exec(t, f.observer, "UPDATE agents SET sign_in_id=$2,sign_in_revision=1 WHERE id=$1", lead.agent, saved)
	_, run := f.restartRunner(t)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.connected, lead.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
	})
	if f.resumeMark(t, lead) != "with_turn" {
		t.Fatal("the interrupted turn was not marked for recovery")
	}
	before := len(f.resumeStarts(t, f.connected))
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{})
	})
	if len(f.resumeStarts(t, f.connected)) != before || !storetest.Scalar[bool](t, f.observer,
		"SELECT state='failed' AND resume_mark IS NULL AND sign_in_id=$2 AND session_id='scripted-session' FROM agents WHERE id=$1", lead.agent, saved) {
		t.Fatal("restarted an interrupted turn under a different account or lost the saved session")
	}
}

func TestDisconnectedSessionRecovery(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"working", "idle"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			f := newLeadReportsFixture(t)
			src := f.lead(t, f.machine(t), state, true)
			dst := f.lead(t, f.machine(t), "starting", true)
			account, session, backup := recordsID(t), recordsID(t), recordsID(t)
			storetest.Exec(t, f.observer, "UPDATE agents SET sign_in_id=$1,sign_in_revision=1", account)
			storetest.Exec(t, f.observer, "UPDATE agents SET session_id=$1 WHERE id=$2", session, src.agent)
			storetest.Exec(t, f.observer, `INSERT INTO native_session_backups
				(id,agent_id,session_id,harness,sign_in_id,filename,digest,ciphertext)
				VALUES ($1,$2,$3,'claude',$4,'example',$5,'example')`, backup, src.agent, session, account, make([]byte, 32))
			storetest.Exec(t, f.observer, "INSERT INTO native_session_heads VALUES($1,$2)", src.agent, backup)
			list := func(include bool, want int) {
				t.Helper()
				reply, err := f.projects.ListSessionBackups(t.Context(), connect.NewRequest(&webv1.ListSessionBackupsRequest{RepositoryId: src.repository, SignInId: account, Harness: "claude", IncludeDisconnected: include}))
				if err != nil || len(reply.Msg.Backups) != want {
					t.Fatalf("want %d snapshots, got %v, %v", want, reply, err)
				}
				if want == 1 && (reply.Msg.Backups[0].BackupId != backup || reply.Msg.Backups[0].DisconnectedStartId != src.start) {
					t.Fatal("unbound takeover option")
				}
			}
			claim := func(snapshot, start string, rollback bool) error {
				return f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					if _, err := f.registry.Lock(ctx, tx, src.machine); err != nil {
						return err
					}
					got, err := sessionrecovery.ClaimSelected(ctx, tx, src.agent, src.repository, account, "claude", dst.agent, snapshot, start, f.service)
					if err == nil && got != session {
						t.Fatal("wrong session")
					}
					if err == nil && rollback {
						return errResumeNotReady
					}
					return err
				})
			}
			list(false, 0)
			list(true, 1)
			for _, pair := range [][2]string{{backup, ""}, {recordsID(t), src.start}, {backup, recordsID(t)}} {
				if err := claim(pair[0], pair[1], false); !errors.Is(err, sessionrecovery.ErrUnavailable) {
					t.Fatalf("stale selection: %v", err)
				}
			}
			storetest.Exec(t, f.observer, `INSERT INTO link_connections(machine_id,stream_id,generation,connected_at,last_heard_at) VALUES($1,$2,1,now(),now())`, src.machine, recordsID(t))
			list(true, 0)
			if err := claim(backup, src.start, false); !errors.Is(err, sessionrecovery.ErrUnavailable) {
				t.Fatalf("source reconnected: %v", err)
			}
			storetest.Exec(t, f.observer, "DELETE FROM link_connections WHERE machine_id=$1", src.machine)
			if err := claim(backup, src.start, true); !errors.Is(err, errResumeNotReady) {
				t.Fatalf("rollback: %v", err)
			}
			if storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id=$1", src.agent) != state {
				t.Fatal("source stopped on rollback")
			}
			if err := claim(backup, src.start, false); err != nil {
				t.Fatal(err)
			}
			list(true, 0)
			if !storetest.Scalar[bool](t, f.observer, `SELECT state='stopped' AND holds_folder AND active_turn IS NULL AND resume_mark IS NULL AND EXISTS(SELECT FROM agent_stop_intents WHERE agent_id=$1 AND start_id=$2) FROM agents WHERE id=$1`, src.agent, src.start) {
				t.Fatal("former writer was not fenced with cleanup pending")
			}
			storetest.Exec(t, f.observer, `UPDATE agents SET state='failed',failure_reason='session_missing',failure_before_start=true,holds_folder=false WHERE id=$1`, dst.agent)
			list(true, 1)
		})
	}
}
