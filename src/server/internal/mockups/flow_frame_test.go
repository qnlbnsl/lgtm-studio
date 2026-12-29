package mockups

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

type flowMachine struct{}

func (flowMachine) Call(_ context.Context, machine string, req machinecalls.Request) (machinecalls.Result, error) {
	file := req.Call.GetReadFile()
	if machine != "flow-machine" || req.Call.GetCheckoutPath() != "/checkout" || file.GetCommit() != strings.Repeat("a", 40) ||
		file.GetPath() != "flows/empty.html" || file.GetOffset() != 0 {
		return machinecalls.Result{}, errMachineReply
	}
	body := []byte("<h1>Recorded empty inbox</h1>")
	return machinecalls.Result{Data: body, Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ReadFile{
		ReadFile: &linkv1.FileInfo{Size: uint64(len(body))},
	}}}, nil
}

func TestDesignFlowFrameServesOnlyTheRecordedPageAtItsCommit(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "flow_frame", projects.Migrations(), Migrations())
	commit := strings.Repeat("a", 40)
	data, err := proto.Marshal(&linkv1.RecordDesignRequest{
		Commit: commit, File: "main.pen",
		Flows: []*linkv1.DesignFlowRecord{{Screen: "Inbox", State: "Empty", Path: "flows/empty.html"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repo', 'Repo', 'main', true)"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO design_file_revisions (repository_id, revision, agent_id, machine_id, checkout_path, record)
VALUES ('repo', 1, 'lead', 'flow-machine', '/checkout', $1)`, data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	listener := display.New(display.Options{})
	t.Cleanup(listener.Close)
	server := httptest.NewServer(listener.Pages(http.NotFoundHandler()))
	t.Cleanup(server.Close)
	svc := New(Options{Store: db, Display: listener, Machines: flowMachine{}})
	req := &webv1.OpenDesignFlowFrameRequest{RepositoryId: "repo", Commit: commit, Screen: "Inbox", State: "Empty", Path: "flows/other.html"}
	if _, err := svc.OpenDesignFlowFrame(t.Context(), connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("An unrecorded page returned %v.", err)
	}
	req.Path = "flows/empty.html"
	req.Commit = strings.Repeat("b", 40)
	if _, err := svc.OpenDesignFlowFrame(t.Context(), connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("The stale record returned %v.", err)
	}
	req.Commit = commit
	reply, err := svc.OpenDesignFlowFrame(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	frame := reply.Msg.GetFrame()
	httpReq, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+frame.GetUrl(), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || !strings.HasPrefix(string(body), "<h1>Recorded empty inbox</h1>") {
		t.Fatalf("The frame returned %d with %q and %v.", res.StatusCode, body, err)
	}
	if policy := res.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "sandbox allow-scripts allow-popups") {
		t.Fatalf("The frame's Content Security Policy is %q.", policy)
	}
}

// A flow and a preview of the same page can be open together. They serve its folder at different
// paths, so each needs an address of its own.
func TestAFlowAndAPreviewOfOnePageAnswerSideBySide(t *testing.T) {
	t.Parallel()
	listener := display.New(display.Options{})
	t.Cleanup(listener.Close)
	server := httptest.NewServer(listener.Pages(http.NotFoundHandler()))
	t.Cleanup(server.Close)
	s := New(Options{Display: listener})
	const entry = "design/mockups/inbox/index.html"
	p, commit := place{machine: "one", checkout: "/checkout"}, strings.Repeat("a", 40)
	read := func(context.Context, string) ([]byte, error) { return []byte("<h1>Inbox</h1>"), nil }
	s.saved.put(savedFileKey{p.machine, p.checkout, commit, entry}, []byte("<h1>Inbox</h1>"))
	t.Cleanup(s.saved.drop)
	bundle, suffix := bundlePage(entry, read)
	var addresses []string
	for range 4 {
		for _, open := range []struct {
			handler http.Handler
			suffix  string
		}{{display.CommitPage(entry, read), ""}, {bundle, suffix}} {
			frame, err := s.openPage(t.Context(), target{repositoryID: "repo"}, open.handler, p, commit, entry, open.suffix)
			if err != nil {
				t.Fatal(err)
			}
			addresses = append(addresses, frame.GetUrl())
		}
	}
	for range 10 {
		for _, address := range addresses {
			res, err := http.Get(server.URL + address)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode != http.StatusOK {
				t.Fatalf("The page at %s answered %d.", address, res.StatusCode)
			}
		}
	}
	if addresses[0] != addresses[2] || addresses[1] != addresses[3] || addresses[0] == addresses[1] {
		t.Fatal("the pages do not share the addresses they should", addresses[:4])
	}
}

func TestMockupFrameOutlivesTeamWorktree(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "mock_frame_team", projects.Migrations(), Migrations())
	ctx := t.Context()
	if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		for _, q := range []string{
			"INSERT INTO repositories (id,name,main_branch,remote_omitted) VALUES ('repo','Repo','main',true)",
			"INSERT INTO repository_folders (id,repository_id,machine_id,resolved_path) VALUES ('folder','repo','flow-machine','/checkout')",
			"INSERT INTO projects (id,repository_id,folder_id,machine_id,lead_agent_id,name,goal) VALUES ('project','repo','folder','flow-machine','lead','Project','Goal')",
		} {
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
		}
		c := caller{target: target{projectID: "project"}, place: place{machine: "flow-machine", agent: "team", checkout: "/removed/worktree"}}
		different := place{machine: "other-machine", checkout: "/other"}
		if got, err := previewCheckout(ctx, tx, c.projectID, different); err != nil || got != different {
			t.Fatal("The preview crossed machines.")
		}
		req := &linkv1.RecordMocksRequest{Commit: strings.Repeat("a", 40), Screens: []*linkv1.MockScreenRecord{{Id: "inbox", Name: "Inbox", Kind: linkv1.ScreenKind_SCREEN_KIND_DESKTOP, Path: "flows/empty.html"}}}
		_, err := saveMocks(ctx, tx, c, req, map[string]string{"flows/empty.html": "first"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	listener := display.New(display.Options{})
	t.Cleanup(listener.Close)
	server := httptest.NewServer(listener.Pages(http.NotFoundHandler()))
	t.Cleanup(server.Close)
	svc := New(Options{Store: db, Display: listener, Machines: flowMachine{}})
	reply, err := svc.OpenMockFrame(ctx, connect.NewRequest(&webv1.OpenMockFrameRequest{ProjectId: "project", ScreenId: "inbox"}))
	if err != nil {
		t.Fatal(err)
	}
	again, err := svc.OpenMockFrame(ctx, connect.NewRequest(&webv1.OpenMockFrameRequest{ProjectId: "project", ScreenId: "inbox"}))
	if err != nil || again.Msg.GetFrame().GetUrl() != reply.Msg.GetFrame().GetUrl() || !strings.HasSuffix(again.Msg.GetFrame().GetUrl(), "/empty.html") {
		t.Fatalf("The second frame of the folder is %v with %v.", again.Msg.GetFrame(), err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+reply.Msg.GetFrame().GetUrl(), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || !strings.HasPrefix(string(body), "<h1>Recorded empty inbox</h1>") {
		t.Fatalf("preview after cleanup: %d %v", res.StatusCode, err)
	}
}
