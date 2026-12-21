package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/sessionrecovery"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestConfirmedTransferSettlesOfflineAnswer(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"disconnected", "released after restart"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			f := newInventoryFixture(t)
			src := f.lead(t, f.machine(t), "working", true)
			dst := f.lead(t, f.machine(t), "starting", true)
			account, backup, question := recordsID(t), recordsID(t), recordsID(t)
			storetest.Exec(t, f.observer, "UPDATE agents SET sign_in_id=$1,sign_in_revision=1", account)
			storetest.Exec(t, f.observer, `INSERT INTO native_session_backups
				(id,agent_id,session_id,harness,sign_in_id,filename,digest,ciphertext)
				VALUES ($1,$2,'scripted-session','claude',$3,'example',$4,'example')`, backup, src.agent, account, make([]byte, 32))
			storetest.Exec(t, f.observer, "INSERT INTO native_session_heads VALUES ($1,$2)", src.agent, backup)

			// Use real presence until the machines reconnect.
			f.service.commands = f.commands.State
			const answer = "Keep the original name."
			f.apply(t, src.machine, func(ctx context.Context, tx *store.Tx) error {
				if _, err := AppendRequestItem(ctx, tx, src.agent, 1, question); err != nil {
					return err
				}
				return f.service.SendOwnerAnswer(ctx, tx, src.machine, src.agent, question, answer)
			})
			disconnected := src.start
			if path == "released after restart" {
				disconnected = ""
				f.apply(t, src.machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.ApplyAgentEnded(ctx, tx, src.machine, src.ended(src.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
				})
			}
			f.apply(t, dst.machine, func(ctx context.Context, tx *store.Tx) error {
				if _, err := f.registry.Lock(ctx, tx, src.machine); err != nil {
					return err
				}
				_, err := sessionrecovery.ClaimSelected(ctx, tx, src.agent, src.repository, account, "claude", dst.agent, backup, disconnected, f.service)
				return err
			})
			if !storetest.Scalar[bool](t, f.observer, `SELECT count(*)=1 FROM agent_waiting_notices
				WHERE lead_id=$1 AND answered_request_id=$2`, src.agent, question) {
				t.Fatal("The reservation consumed the offline answer before the destination confirmed its session.")
			}

			// A restart can also leave other questions open for a later answer.
			closed := 0
			f.service.RegisterRequestHooks(RequestHooks{StartEnded: func(_ context.Context, _ *store.Tx, agent, start, reason string) error {
				if agent != src.agent || start != src.start || reason != "agent_ended" {
					t.Fatal("The transfer closed questions on the wrong start.")
				}
				closed++
				return nil
			}})
			started := dst.started(recordsID(t))
			for range 2 {
				f.apply(t, dst.machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.ApplyAgentStarted(ctx, tx, dst.machine, started)
				})
			}
			if path == "released after restart" && closed != 1 {
				t.Fatal("The transfer did not close the interrupted start's questions exactly once.")
			}
			f.service.commands = f.commands
			for _, machine := range []string{src.machine, dst.machine} {
				f.admitRun(t, machine, recordsID(t))
				f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.StreamAdmitted(ctx, tx, link.Admission{MachineID: machine, Ready: true})
				})
			}
			if !storetest.Scalar[bool](t, f.observer, `
SELECT count(*)=1 AND bool_and(agent_id=$1 AND start_id=$2 AND turn=1 AND text=$3 AND origin='owner' AND delivery='not_delivered')
    AND NOT EXISTS (SELECT FROM agent_waiting_notices WHERE answered_request_id=$4)
    AND NOT EXISTS (SELECT FROM link_commands WHERE action IN ('prompt','steer'))
FROM thread_items WHERE answered_request_id=$4`, src.agent, src.start, answer, question) {
				t.Fatal("Expected one undelivered answer on the original thread and no retry on either machine.")
			}
		})
	}
}
