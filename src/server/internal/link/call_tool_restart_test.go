package link

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestCallToolWaitsForInventoryAfterRestart covers issue 1870. A restarted runner relays a tool call
// that its keeper held, with the new run, before the server applied the runner's inventory. The
// agent still names the run of the older runner until that inventory adopts it, so the call is
// answered as not yet possible, which the runner tries again. After the inventory, a start that
// still names another run is refused for good.
func TestCallToolWaitsForInventoryAfterRestart(t *testing.T) {
	t.Parallel()
	f, client, token, run, machineID := toolFixture(t, PartHooks{})
	if run == revisionFourRun {
		t.Fatal("The fixture's older run equals the admitted run.")
	}

	// The agent works under the run of the runner before the restart.
	storetest.Exec(t, f.obs, "CREATE TABLE agents (id text PRIMARY KEY, machine_id text, state text, start_id text, run_id text)")
	storetest.Exec(t, f.obs, "INSERT INTO agents VALUES ($1, $2, 'working', $3, $4)", revisionFourAgent, machineID, revisionFourStart, revisionFourRun)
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

	if storetest.Scalar[bool](t, f.obs, "SELECT agent_starts_received FROM link_connections WHERE machine_id = $1", machineID) {
		t.Fatal("The fresh connection already holds an inventory.")
	}
	requireCode(tool(), connect.CodeUnavailable, "Before the restarted runner's inventory")

	// The inventory adopted the start, so the call reaches the tools.
	storetest.Exec(t, f.obs, "UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1", machineID)
	storetest.Exec(t, f.obs, "UPDATE agents SET run_id = $1", run)
	requireCode(tool(), connect.CodeUnimplemented, "After the inventory adopted the start")

	// A start that the inventory did not adopt is refused for good.
	storetest.Exec(t, f.obs, "UPDATE agents SET run_id = $1", revisionFourRun)
	requireCode(tool(), connect.CodeFailedPrecondition, "After an inventory that did not adopt the start")
}

func toolFixture(t *testing.T, hooks PartHooks) (*handshakeFixture, linkv1connect.LinkServiceClient, string, string, string) {
	t.Helper()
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
	registerSprintFiveTestParts(t, f.state, hooks)

	peer := startHandshake(t, client, nil)
	hello := helloFrame(machine.ID, LinkRevision, 1)
	sendHandshake(t, peer, hello)
	challenge := requireChallenge(t, peer, f.serverKey, hello.GetHello())
	sendHandshake(t, peer, proofFrame(key, hello.GetHello(), challenge))
	token := requireWelcome(t, peer).GetConnectionToken()
	run := storetest.Scalar[string](t, f.obs, "SELECT admitted_run_id FROM link_machines WHERE machine_id = $1", machine.ID)

	return f, client, token, run, machine.ID
}

func TestBrowserPreviewReleasesMachineBeforeInspection(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	inspect := func(ctx context.Context, tx *store.Tx, id string, msg *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
		return PreparePreview(ctx, func(ctx context.Context) (*linkv1.CallToolResponse, error) {
			text := "Ready"
			if msg.GetReadDesignRecord().GetScreenId() == "large" {
				text = strings.Repeat("x", unaryLinkLimit+1)
			} else {
				entered <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordResult{Fragment: text}}}, nil
		})
	}
	f, client, token, run, machineID := toolFixture(t, PartHooks{CallTool: inspect})
	storetest.Exec(t, f.obs, "CREATE TABLE agents (id text PRIMARY KEY, machine_id text, state text, start_id text, run_id text)")
	storetest.Exec(t, f.obs, "INSERT INTO agents VALUES ($1, $2, 'working', $3, $4)", revisionFourAgent, machineID, revisionFourStart, run)
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	call := func(id string) error {
		req := connect.NewRequest(&linkv1.CallToolRequest{AgentId: revisionFourAgent, StartId: revisionFourStart, RunId: run, CallId: revisionFourItem,
			Tool: &linkv1.CallToolRequest_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordRequest{Kind: "preview", ScreenId: &id}}})
		req.Header().Set("Lgtm-Link-Token", token)
		res, err := client.CallTool(ctx, req)
		if err == nil && res.Msg.GetReadDesignRecord().GetFragment() != "Ready" {
			t.Error("wrong preview result")
		}
		return err
	}
	done := make(chan error, 1)
	go func() { done <- call("inbox") }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal("no inspection", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// A second connection must be able to lock this machine while the browser waits.
	_, err := f.obs.Exec(ctx, "SELECT id FROM machines WHERE id=$1 FOR UPDATE NOWAIT", machineID)
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := call("large"); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatal("missing response limit", err)
	}
}

// A question to a machine waits until the write of the tool call has ended, because that write holds the
// machine of the caller. The call then runs once more, and only that run may change anything.
func TestToolQuestionReleasesMachine(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var runs atomic.Int32
	f, client, token, run, machineID := toolFixture(t, PartHooks{CallTool: func(ctx context.Context, tx *store.Tx, _ string, _ *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
		runs.Add(1)
		if _, err := tx.Exec(ctx, "INSERT INTO answered VALUES (1)"); err != nil {
			return nil, err
		}
		text, _ := Ask(ctx, "file", func(ctx context.Context) any {
			entered <- struct{}{}
			select {
			case <-release:
				return "Known"
			case <-ctx.Done():
				return nil
			}
		}).(string)
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordResult{Fragment: text}}}, nil
	}})
	storetest.Exec(t, f.obs, "CREATE TABLE answered (n int); CREATE TABLE agents (id text PRIMARY KEY, machine_id text, state text, start_id text, run_id text)")
	storetest.Exec(t, f.obs, "INSERT INTO agents VALUES ($1, $2, 'working', $3, $4)", revisionFourAgent, machineID, revisionFourStart, run)
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	type result struct {
		text string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		req := connect.NewRequest(&linkv1.CallToolRequest{AgentId: revisionFourAgent, StartId: revisionFourStart, RunId: run, CallId: revisionFourItem,
			Tool: &linkv1.CallToolRequest_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordRequest{Kind: "mocks"}}})
		req.Header().Set("Lgtm-Link-Token", token)
		res, err := client.CallTool(ctx, req)
		if err != nil {
			done <- result{err: err}
			return
		}
		done <- result{text: res.Msg.GetReadDesignRecord().GetFragment()}
	}()
	select {
	case <-entered:
	case got := <-done:
		t.Fatal("The call ended without its question.", got)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_, err := f.obs.Exec(ctx, "SELECT id FROM machines WHERE id=$1 FOR UPDATE NOWAIT", machineID)
	close(release)
	if err != nil {
		t.Fatal("The question holds the machine.", err)
	}
	if got := <-done; got.err != nil || got.text != "Known" {
		t.Fatalf("The call answers %q (%v).", got.text, got.err)
	}
	if n := storetest.Scalar[int](t, f.obs, "SELECT count(*) FROM answered"); n != 1 || runs.Load() != 2 {
		t.Fatalf("The call ran %d times and changed %d rows, want 2 and 1.", runs.Load(), n)
	}
}
