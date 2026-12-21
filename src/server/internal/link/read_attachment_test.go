package link

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestReadAttachmentCall covers the machine's ReadAttachment beside the stream: the current
// connection token, the bounds of the request, a current start of the machine, the part that
// answers, and a reply of one mebibyte, above the 64 kibibytes of the other unary calls. Stage 2,
// part 8.
func TestReadAttachmentCall(t *testing.T) {
	t.Parallel()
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
	machine, key := f.register(t, "attachment fixture")
	f.approve(t, machine.ID)
	peer := startHandshake(t, client, nil)
	hello := helloFrame(machine.ID, LinkRevision, 1)
	sendHandshake(t, peer, hello)
	challenge := requireChallenge(t, peer, f.serverKey, hello.GetHello())
	sendHandshake(t, peer, proofFrame(key, hello.GetHello(), challenge))
	token := requireWelcome(t, peer).GetConnectionToken()

	const attachment = revisionFourItem
	data := bytes.Repeat([]byte{7}, 1<<20)
	var asked *linkv1.ReadAttachmentRequest
	read := func(token string, request *linkv1.ReadAttachmentRequest) (*linkv1.ReadAttachmentResponse, error) {
		req := connect.NewRequest(request)
		req.Header().Set("Lgtm-Link-Token", token)
		reply, err := client.ReadAttachment(t.Context(), req)
		if err != nil {
			return nil, err
		}
		return reply.Msg, nil
	}
	valid := &linkv1.ReadAttachmentRequest{AgentId: revisionFourAgent, StartId: revisionFourStart, AttachmentId: attachment, Offset: 5}
	requireCode := func(err error, want connect.Code) {
		t.Helper()
		if got := connect.CodeOf(err); got != want {
			t.Errorf("ReadAttachment returned %v. Want %v.", err, want)
		}
	}

	storetest.Exec(t, f.obs, "CREATE TABLE agents (id text PRIMARY KEY, machine_id text, state text, start_id text, run_id text)")
	storetest.Exec(t, f.obs, "INSERT INTO agents VALUES ($1, $2, 'stopped', $3, NULL)", revisionFourAgent, machine.ID, revisionFourStart)
	_, err := read("", valid)
	requireCode(err, connect.CodeUnauthenticated)
	_, err = read(token, &linkv1.ReadAttachmentRequest{AgentId: revisionFourAgent, StartId: revisionFourStart, AttachmentId: "../a"})
	requireCode(err, connect.CodeInvalidArgument)
	_, err = read(token, valid)
	requireCode(err, connect.CodeFailedPrecondition)

	// A restarted client reads with a newer run, so the call names no run.
	storetest.Exec(t, f.obs, "UPDATE agents SET state = 'working', run_id = $1", revisionFourRun)
	_, err = read(token, valid)
	requireCode(err, connect.CodeUnimplemented)

	reply := data
	f.svc.SetReadAttachment(func(_ context.Context, _ *store.Tx, machineID string, req *linkv1.ReadAttachmentRequest) (*linkv1.ReadAttachmentResponse, error) {
		if machineID != machine.ID {
			return nil, connect.NewError(connect.CodeInternal, errors.New("The part received another machine."))
		}
		asked = req
		return &linkv1.ReadAttachmentResponse{Data: reply, Size: uint64(len(data))}, nil
	})
	got, err := read(token, valid)
	if err != nil || !bytes.Equal(got.GetData(), data) || got.GetSize() != uint64(len(data)) {
		t.Fatalf("A read of one mebibyte returned %d bytes and %v.", len(got.GetData()), err)
	}
	if asked.GetAttachmentId() != attachment || asked.GetOffset() != 5 {
		t.Errorf("The part received %v.", asked)
	}
	reply = append(bytes.Clone(data), 0)
	_, err = read(token, valid)
	requireCode(err, connect.CodeInternal)
}
