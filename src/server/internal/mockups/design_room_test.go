package mockups

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

type drawingRunner struct {
	ctx  context.Context
	up   chan *link.ServeRequest
	down chan *link.ServeResponse
}

func (r *drawingRunner) Receive() (*link.ServeRequest, error) {
	select {
	case req := <-r.up:
		return req, nil
	case <-r.ctx.Done():
		return nil, r.ctx.Err()
	}
}

func (r *drawingRunner) Send(msg *link.ServeResponse) error {
	select {
	case r.down <- msg:
		return nil
	case <-r.ctx.Done():
		return r.ctx.Err()
	}
}

func (r *drawingRunner) next(t *testing.T) *link.ServeResponse {
	t.Helper()
	select {
	case msg := <-r.down:
		return msg
	case <-time.After(5 * time.Second):
		t.Fatal("No machine message.")
		return nil
	}
}

func TestDesignRoom(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db := migrated.NewStore(t, "drawing", auth.Migrations(), machines.Migrations(), agents.Migrations(), projects.Migrations(), board.Migrations(), Migrations())
	registry := machines.NewRegistry()
	var machine string
	head := strings.Repeat("a", 40)
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		m, err := registry.CreateWaiting(ctx, tx, machines.NewMachine{PublicKey: make([]byte, 32), HostName: "Runner", TokenID: "token"})
		if err != nil {
			return err
		}
		machine = m.ID
		if err := registry.SetApproved(ctx, tx, machine, "Runner"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ('repo','Repo','main',true);
INSERT INTO projects (id,repository_id,folder_id,machine_id,lead_agent_id,name,goal) VALUES ('project','repo','folder','machine','lead','Project','Goal')`); err != nil {
			return err
		}
		c := caller{target: target{projectID: "project"}, place: place{machine: machine, agent: "lead", checkout: "/drawing"}}
		if _, err := saveMocks(ctx, tx, c, &link.RecordMocksRequest{Commit: head, DesignFile: "design.fig"}, nil); err != nil {
			return err
		}
		c.target = target{repositoryID: "repo"}
		_, err = saveDesign(ctx, tx, c, &link.RecordDesignRequest{File: "kept.fig", Commit: head}, make([]byte, 32), false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	feed, err := store.StartFollower(ctx, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()
	password, _ := auth.NewPassword("test")
	sessions := auth.NewSessions(db, password)
	issue := func() string {
		token, err := sessions.Issue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	token, other := issue(), issue()
	hub := machinecalls.NewHub(machinecalls.Limits{})
	life, lose := context.WithCancel(ctx)
	defer lose()
	r := &drawingRunner{life, make(chan *link.ServeRequest, 16), make(chan *link.ServeResponse, 32)}
	go func() { _ = hub.Serve(life, machine, r) }()
	r.up <- &link.ServeRequest{Up: &link.ServeRequest_Open{Open: &link.ServeOpen{DesignRoom: true}}}
	if r.next(t).GetReady() == nil || hub.WaitOnline(ctx, machine) != nil {
		t.Fatal("Runner unavailable.")
	}
	s := New(Options{Store: db, Sessions: sessions, Follower: feed, Shutdown: ctx, Machines: hub})
	server := httptest.NewServer(api.NewHandler(api.Options{Sessions: sessions, DesignRooms: s,
		CheckOrigin: func(*http.Request) (auth.CookieMode, error) { return auth.CookieMode{Name: auth.CookieName}, nil }}))
	defer server.Close()
	defer cancel()
	client := lgtmv1connect.NewDesignRoomServiceClient(server.Client(), server.URL)
	open := func(who string, repo bool) (*connect.ServerStreamForClient[web.OpenDesignRoomResponse], error) {
		msg := &web.OpenDesignRoomRequest{ProjectId: "project"}
		if repo {
			msg = &web.OpenDesignRoomRequest{RepositoryId: "repo"}
		}
		req := connect.NewRequest(msg)
		if who != "" {
			req.Header().Set("Cookie", auth.CookieName+"="+who)
		}
		return client.OpenDesignRoom(ctx, req)
	}
	refused := func(who string, repo bool, want connect.Code) {
		t.Helper()
		st, err := open(who, repo)
		if err == nil {
			if st.Receive() {
				t.Fatal("Unexpected drawing join.")
			}
			err = st.Err()
		}
		if connect.CodeOf(err) != want {
			t.Fatalf("Wanted %v, got %v", want, err)
		}
	}
	refused("", false, connect.CodeUnauthenticated)
	refused(token, true, connect.CodeUnimplemented)
	var id, call string
	join := func(who string) *connect.ServerStreamForClient[web.OpenDesignRoomResponse] {
		var stream *connect.ServerStreamForClient[web.OpenDesignRoomResponse]
		var err error
		done := make(chan struct{})
		go func() { stream, err = open(who, false); close(done) }()
		request := r.next(t).GetCall()
		call = request.GetCallId()
		room := request.GetJoinDesignRoom()
		if room == nil || room.ReadOnly || request.CheckoutPath != "/drawing" || room.Path != "design.fig" {
			t.Fatal(request)
		}
		r.up <- &link.ServeRequest{Up: &link.ServeRequest_Reply{Reply: &link.CallReply{CallId: call, Result: &link.CallReply_JoinDesignRoom{JoinDesignRoom: &link.DesignRoomJoined{}}}}}
		<-done
		if err != nil {
			t.Fatal(err)
		}
		if !stream.Receive() {
			t.Fatal(stream.Err())
		}
		id = stream.Msg().GetJoinId()
		if len(id) != 36 || len(room.MemberId) != 36 {
			t.Fatal("Missing identifiers.")
		}
		return stream
	}
	send := func(who string, seq uint64, data []byte, want connect.Code) {
		t.Helper()
		req := connect.NewRequest(&web.SendDesignRoomRequest{JoinId: id, Sequence: seq, Data: data})
		req.Header().Set("Cookie", auth.CookieName+"="+who)
		_, err := client.SendDesignRoom(ctx, req)
		if want == 0 && err != nil || want != 0 && connect.CodeOf(err) != want {
			t.Fatalf("Piece %d, wanted %v, got %v", seq, want, err)
		}
	}
	stream := join(token)
	payload := bytes.Repeat([]byte{0xfe}, 256<<10)
	send(other, 1, payload, connect.CodeNotFound)
	send(token, 2, payload, connect.CodeFailedPrecondition)
	send(token, 1, nil, connect.CodeInvalidArgument)
	send(token, 1, payload, 0)
	send(token, 1, []byte{9}, 0)
	for i := 0; i < 8; i++ {
		piece := r.next(t).GetBytes()
		if piece.GetOffset() != uint64(i*machinecalls.ChunkBytes) || !bytes.Equal(piece.GetData(), payload[:machinecalls.ChunkBytes]) {
			t.Fatal("Wrong piece or order.")
		}
	}
	r.up <- &link.ServeRequest{Up: &link.ServeRequest_Credit{Credit: &link.CallCredit{CallId: call, Chunks: 1}}}
	send(token, 2, []byte{7}, 0)
	if piece := r.next(t).GetBytes(); piece.GetOffset() != uint64(len(payload)) || !bytes.Equal(piece.GetData(), []byte{7}) {
		t.Fatal("Repeated a piece.")
	}
	for i := 0; i < 4; i++ {
		r.up <- &link.ServeRequest{Up: &link.ServeRequest_Bytes{Bytes: &link.CallBytes{CallId: call, Offset: uint64(i), Data: []byte{byte(i)}}}}
		if !stream.Receive() || !bytes.Equal(stream.Msg().GetData(), []byte{byte(i)}) {
			t.Fatal("Lost runner output.", stream.Err())
		}
	}
	if r.next(t).GetCredit().GetChunks() != 4 {
		t.Fatal("Missing credit.")
	}
	v, _ := auth.TokenVerifier(token)
	if err := sessions.Revoke(ctx, v); err != nil {
		t.Fatal(err)
	}
	if stream.Receive() || connect.CodeOf(stream.Err()) != connect.CodeUnauthenticated || r.next(t).GetEnd().GetCallId() != call {
		t.Fatal("Revoked session stayed open.", stream.Err())
	}
	stream = join(other)
	archive := func(archived bool) {
		t.Helper()
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE projects SET archived=$1 WHERE id='project'", archived); err != nil {
				return err
			}
			return tx.Record(store.ChangeRef{Topic: "projects", Key: "project", Change: store.Saved})
		}); err != nil {
			t.Fatal(err)
		}
	}
	archive(true)
	if stream.Receive() || connect.CodeOf(stream.Err()) != connect.CodeNotFound || r.next(t).GetEnd().GetCallId() != call {
		t.Fatal("Archived project stayed open.", stream.Err())
	}
	send(other, 3, payload, connect.CodeNotFound)
	archive(false)
	stream = join(other)
	role := func(agents bool) {
		t.Helper()
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, err := registry.SetRoles(ctx, tx, machine, agents, true, false, 1)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	role(false)
	if stream.Receive() || connect.CodeOf(stream.Err()) != connect.CodeUnavailable || r.next(t).GetEnd().GetCallId() != call {
		t.Fatal("The join survived loss of the runner role.", stream.Err())
	}
	role(true)
	stream = join(other)
	lose()
	if stream.Receive() || connect.CodeOf(stream.Err()) != connect.CodeUnavailable {
		t.Fatal("Runner loss did not end the join.", stream.Err())
	}
}

func TestDesignRoomFailures(t *testing.T) {
	t.Parallel()
	for kind, want := range map[link.CallErrorKind]connect.Code{
		link.CallErrorKind_CALL_ERROR_KIND_BUSY:        connect.CodeResourceExhausted,
		link.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE:   connect.CodeResourceExhausted,
		link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND:   connect.CodeNotFound,
		link.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED: connect.CodeUnimplemented,
		link.CallErrorKind_CALL_ERROR_KIND_OTHER:       connect.CodeUnavailable,
	} {
		err := roomFailure(&link.CallError{Kind: kind, Detail: "runner detail"})
		if connect.CodeOf(err) != want || strings.Contains(err.Error(), "runner detail") {
			t.Fatalf("Mapping %v returned %v.", kind, err)
		}
	}
}
