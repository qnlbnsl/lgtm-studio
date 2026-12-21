package agents

import (
	"context"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

func TestSetAgentChoicesKeepsLeadSignIn(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead, signIn := f.leadReport, recordsID(t)
	f.service.SetSignIns(SignInHooks{
		Held: func(context.Context, machines.Querier, string) (bool, error) { return true, nil },
		Usable: func(_ context.Context, _ machines.Querier, machine, harness, id string) (SignInChoice, bool, error) {
			return SignInChoice{ID: id, Revision: 1}, machine == f.connected && harness == "claude" && id == signIn, nil
		},
	})
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: f.service.sessions, Agents: f.service}))
	t.Cleanup(server.Close)
	client := lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL)
	choose := func(id *string, model, effort string) error {
		_, err := callAction(t, f.actionsFixture, client.SetAgentChoices, &webv1.SetAgentChoicesRequest{
			AgentId: lead.agent, ModelId: model, EffortId: proto.String(effort), SignInId: id,
		}, actionKey(t))
		return err
	}
	if err := choose(proto.String(recordsID(t)), "second", "second-effort"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A sign-in that does not work on the lead's machine returned %v.", err)
	}
	if err := choose(&signIn, "second", "second-effort"); err != nil {
		t.Fatal(err)
	}
	record := f.record(t, lead.agent)
	if record.GetSignInId() != signIn || record.GetRequestedModelId() != "second" || record.GetRequestedEffortId() != "second-effort" {
		t.Fatalf("The lead's recorded sign-in, model and effort are %q, %q and %q.", record.GetSignInId(), record.GetRequestedModelId(), record.GetRequestedEffortId())
	}
	if err := choose(nil, "first", "first-effort"); err != nil {
		t.Fatal(err)
	}
	if got := f.record(t, lead.agent).GetSignInId(); got != signIn {
		t.Fatalf("A later model choice replaced the lead's sign-in with %q.", got)
	}
}
