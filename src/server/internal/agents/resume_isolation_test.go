package agents

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestResumeReportsRefusedIsolation(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	f.service.commands = resumeCommandFixture{f.commands}
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: f.service.sessions, Agents: f.service}))
	t.Cleanup(server.Close)
	client := lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL)
	lead := f.lead(t, f.connected, "stopped", false)
	f.signedInChoice(t, lead)

	probe := &linkv1.Isolation{
		Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS,
	}
	signIn := storetest.Scalar[string](t, f.observer, "SELECT sign_in_id FROM agents WHERE id=$1", lead.agent)
	choice, err := proto.Marshal(&webv1.HarnessChoice{Harness: "claude", SignInId: &signIn, Result: &webv1.HarnessChoice_Failure{
		Failure: webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER,
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if err := f.registry.ApplyIsolation(ctx, tx, lead.machine, probe, time.Now()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1", lead.machine); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE harness_choices SET result = $2 WHERE machine_id = $1 AND harness = 'claude'", lead.machine, choice)
		return err
	})
	resume := func() (*webv1.ResumeAgentResponse, error) {
		return callAction(t, f, client.ResumeAgent, &webv1.ResumeAgentRequest{AgentId: lead.agent}, actionKey(t))
	}
	_, err = resume()
	requireActionRefusal(t, err, connect.CodeFailedPrecondition, "The harness is not signed in on the machine.")

	probe.State = linkv1.IsolationState_ISOLATION_STATE_REFUSED
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.registry.ApplyIsolation(ctx, tx, lead.machine, probe, time.Now())
	})
	readAgent := func() *webv1.Agent {
		t.Helper()
		record, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", lead.agent))
		if err != nil {
			t.Fatal(err)
		}
		if err := f.service.loadCanResume(t.Context(), f.observer, record); err != nil {
			t.Fatal(err)
		}
		return record
	}
	if !readAgent().GetCanResume() {
		t.Error("The refused probe left Resume disabled on the agent record.")
	}
	reply, err := resume()
	if err != nil {
		t.Fatalf("Resume refused before queuing a start: %v.", err)
	}
	starts := f.resumeStarts(t, lead.machine)
	if len(starts) != 1 || starts[0].GetStartAgent().GetResumeSessionId() != "scripted-session" {
		t.Fatal("Resume did not queue the saved conversation on the runner.")
	}
	startID := storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, &linkv1.AgentStartFailed{
			AgentId: lead.agent, StartId: startID, RunId: recordsID(t),
			Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE,
		})
	})
	record := readAgent()
	if record.GetState() != webv1.AgentState_AGENT_STATE_FAILED ||
		record.GetFailure().GetReason() != webv1.AgentFailureReason_AGENT_FAILURE_REASON_ISOLATION_UNAVAILABLE {
		t.Fatalf("Resume published state %s and failure %s.", record.GetState(), record.GetFailure().GetReason())
	}
	item := int64(reply.GetTurn()) + 1
	f.requireNote(t, lead, item, int64(reply.GetTurn()), item, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
}
