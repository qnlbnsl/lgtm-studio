package link

import (
	"net/http"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestCallToolWaitsForInventoryAfterRestart covers issue 1870. A restarted client relays a tool call
// that its keeper held, with the new run, before the server applied the client's inventory. The
// agent still names the run of the older client until that inventory adopts it, so the call is
// answered as not yet possible, which the client tries again. After the inventory, a start that
// still names another run is refused for good.
func TestCallToolWaitsForInventoryAfterRestart(t *testing.T) {
	f := newHandshakeFixture(t, handshakeFixtureOptions{})
	unary := f.route()
	client := f.wire(t, handshakeWireOptions{wrap: func(open http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == linkv1connect.LinkServiceOpenProcedure {
				open.ServeHTTP(w, req)
				return
			}
			unary.ServeHTTP(w, req)
		})
	}})
	machine, key := f.register(t, "restart fixture")
	f.approve(t, machine.ID)
	registerSprintFiveTestParts(t, f.state, PartHooks{})

	peer := startHandshake(t, client, nil)
	hello := helloFrame(machine.ID, LinkRevision, 1)
	sendHandshake(t, peer, hello)
	challenge := requireChallenge(t, peer, f.serverKey, hello.GetHello())
	sendHandshake(t, peer, proofFrame(key, hello.GetHello(), challenge))
	token := requireWelcome(t, peer).GetConnectionToken()
	run := storetest.Scalar[string](t, f.obs, "SELECT admitted_run_id FROM link_machines WHERE machine_id = $1", machine.ID)
	if run == revisionFourRun {
		t.Fatal("The fixture's older run equals the admitted run.")
	}

	// The agent works under the run of the client before the restart.
	storetest.Exec(t, f.obs, "CREATE TABLE agents (id text PRIMARY KEY, machine_id text, state text, start_id text, run_id text)")
	storetest.Exec(t, f.obs, "INSERT INTO agents VALUES ($1, $2, 'working', $3, $4)", revisionFourAgent, machine.ID, revisionFourStart, revisionFourRun)
	tool := func() error {
		req := connect.NewRequest(&linkv1.CallToolRequest{
			AgentId: revisionFourAgent, StartId: revisionFourStart, RunId: run, CallId: revisionFourItem,
			Tool: &linkv1.CallToolRequest_ListWorkers{ListWorkers: &linkv1.ListWorkersRequest{}},
		})
		req.Header().Set("Lgtm-Link-Token", token)
		_, err := client.CallTool(t.Context(), req)
		return err
	}
	requireCode := func(err error, want connect.Code, when string) {
		t.Helper()
		if got := connect.CodeOf(err); got != want {
			t.Errorf("%s, the tool call returned %v. Want %v.", when, err, want)
		}
	}

	if storetest.Scalar[bool](t, f.obs, "SELECT agent_starts_received FROM link_connections WHERE machine_id = $1", machine.ID) {
		t.Fatal("The fresh connection already holds an inventory.")
	}
	requireCode(tool(), connect.CodeUnavailable, "Before the restarted client's inventory")

	// The inventory adopted the start, so the call reaches the tools.
	storetest.Exec(t, f.obs, "UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1", machine.ID)
	storetest.Exec(t, f.obs, "UPDATE agents SET run_id = $1", run)
	requireCode(tool(), connect.CodeUnimplemented, "After the inventory adopted the start")

	// A start that the inventory did not adopt is refused for good.
	storetest.Exec(t, f.obs, "UPDATE agents SET run_id = $1", revisionFourRun)
	requireCode(tool(), connect.CodeFailedPrecondition, "After an inventory that did not adopt the start")
}
