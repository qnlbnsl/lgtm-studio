package mockups

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The test only needs an address and the listener's single port reservation.
type editorPort struct{}

func (editorPort) Addr() net.Addr            { return &net.TCPAddr{Port: 8790} }
func (editorPort) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (editorPort) Close() error              { return nil }

func TestEditorRenewalDistinguishesKeptRevisions(t *testing.T) {
	t.Parallel()
	repo := target{repositoryID: "repo"}
	location := place{machine: "runner", checkout: "/checkout", agent: "lead"}
	file := editorFile{name: "design.fig", read: location, commit: "first"}
	first := file.owner(repo)
	file.commit = "second"
	second := file.owner(repo)
	file.writer = location
	writable := file.owner(repo)
	if first == second || second == writable {
		t.Fatal("A kept revision could renew another revision or a writable editor")
	}
	file.commit = "third"
	if writable != file.owner(repo) {
		t.Fatal("A new commit invalidated an unchanged working file")
	}
}

func TestSQLiteEditorRenewalKeepsTheOriginalBinding(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations())
	now := time.Now()
	listener := display.New(display.Options{Ports: []int{8790}, Now: func() time.Time { return now }, Listen: func(string, string) (net.Listener, error) { return editorPort{}, nil }})
	defer listener.Close()
	s := New(Options{Store: db, Display: listener, EditorURL: "http://editor"})
	head := strings.Repeat("a", 40)
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return setupUIImport(ctx, tx, head) }); err != nil {
		t.Fatal(err)
	}
	record := func(checkout string) {
		t.Helper()
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			c := caller{target: target{projectID: "import"}, place: place{machine: "machine", agent: "lead", checkout: checkout}}
			_, err := saveMocks(ctx, tx, c, &link.RecordMocksRequest{DesignFile: "design/example.fig", Commit: head}, nil)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	record("/checkout")
	open := func(id *string) (*web.MockupFrame, error) {
		reply, err := s.OpenDesignEditor(ctx, connect.NewRequest(&web.OpenDesignEditorRequest{ProjectId: "import", RenewFrameId: id}))
		if err != nil {
			return nil, err
		}
		return reply.Msg.Frame, nil
	}
	blank := ""
	if _, err := open(&blank); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatal("Blank renewal opened a new editor", err)
	}
	initial, err := open(nil)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Minute)
	next, err := open(&initial.Id)
	if err != nil || next.Id != initial.Id || next.Url != initial.Url ||
		initial.GetRelayPath() == "" || next.GetRelayPath() != initial.GetRelayPath() || !next.ExpiresAt.AsTime().After(initial.ExpiresAt.AsTime()) {
		t.Fatal("Lost the live editor", err)
	}
	address, _ := url.Parse(next.Url)
	for _, origins := range [][]string{nil, {"https://other.test"}, {"https://studio.test", "https://studio.test"}} {
		req := httptest.NewRequest(http.MethodPut, "https://studio.test"+next.GetRelayPath()+"files/example.fig", nil)
		req.Header.Set("X-Lgtm-Frame", address.Query().Get("lgtm_frame"))
		req.Header.Set(store.RequestKeyHeader, "save")
		req.Header["Origin"] = origins
		reply := httptest.NewRecorder()
		listener.Pages(http.NotFoundHandler()).ServeHTTP(reply, req)
		if reply.Code != http.StatusForbidden {
			t.Fatalf("Save with origins %v returned %d", origins, reply.Code)
		}
	}
	record("/another")
	if _, err := open(&initial.Id); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatal("Renewed an editor bound to a previous checkout", err)
	}
	record("/checkout")
	if _, err := s.ReleaseMockFrame(ctx, connect.NewRequest(&web.ReleaseMockFrameRequest{Id: initial.Id})); err != nil {
		t.Fatal(err)
	}
	if _, err := open(&initial.Id); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatal("Reopened an explicitly released frame", err)
	}
}
