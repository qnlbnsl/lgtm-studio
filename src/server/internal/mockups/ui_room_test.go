package mockups

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

type drawingStream struct{ *drawingRunner }

func (drawingStream) Roles() (bool, bool)  { return true, false }
func (drawingStream) CloseRequest() error  { return nil }
func (drawingStream) CloseResponse() error { return nil }
func (r drawingStream) Send(v *pb.ServeRequest) error {
	select {
	case r.up <- v:
		return nil
	case <-r.ctx.Done():
		return r.ctx.Err()
	}
}
func (r drawingStream) Receive() (*pb.ServeResponse, error) {
	select {
	case v := <-r.down:
		return v, nil
	case <-r.ctx.Done():
		return nil, r.ctx.Err()
	}
}

type captureMachine struct {
	*machinecalls.Hub
	capture []byte
}

func (m captureMachine) Call(ctx context.Context, id string, r machinecalls.Request) (machinecalls.Result, error) {
	if r.Call.GetHttpExchange().GetCapture() != nil {
		return machinecalls.Result{Data: m.capture, Reply: &pb.CallReply{Result: &pb.CallReply_HttpExchange{HttpExchange: &pb.HttpResponseHead{Status: 200}}}}, nil
	}
	return m.Hub.Call(ctx, id, r)
}

// Only the preview pixels and the import renderer are substitutes. The
// server sends all drawing commands and file transfers over the service stream.
func TestCaptureOverLiveEdit(t *testing.T) {
	worker := os.Getenv("LGTM_TEST_OPENPENCIL_WORKER")
	if worker == "" {
		t.Skip("requires the drawing worker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	workspace, state := t.TempDir(), t.TempDir()
	repo := filepath.Join(workspace, "repo")
	must(exec.Command("git", "init", "-q", repo).Run())
	const file = "design/import-interface.fig"
	must(os.Mkdir(filepath.Join(repo, "design"), 0700))
	original, err := os.ReadFile("../../../../design/lgtm.fig")
	must(err)
	must(os.WriteFile(filepath.Join(repo, file), original, 0600))
	stream := &drawingRunner{ctx, make(chan *pb.ServeRequest, 16), make(chan *pb.ServeResponse, 16)}
	hub := machinecalls.NewHub(machinecalls.Limits{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = runnertest.ServeDrawings(ctx, workspace, state, worker, drawingStream{stream})
	}()
	defer func() { cancel(); <-done }()
	go func() { _ = hub.Serve(ctx, "machine", stream) }()
	must(hub.WaitOnline(ctx, "machine"))
	db := migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations())
	capture := redrawCapture(t, "Cart", 10)
	pixels, err := json.Marshal(capture)
	must(err)
	var s *Service
	var c caller
	var work uiWork
	renders := 0
	tool := func(name, args, base string) *pencilOutput {
		out, err := s.prepareDesign(ctx, c, file, openPencilInput{Operation: "call", Tool: name, Arguments: json.RawMessage(args), CanSave: base != ""}, base)
		must(err)
		if out == nil {
			t.Fatal("missing room")
		}
		return out
	}
	editor := flowEditor(func(r *http.Request) (*http.Response, error) {
		part, _, err := r.FormFile("document")
		if err != nil {
			return nil, err
		}
		defer part.Close()
		doc, err := io.ReadAll(part)
		if err != nil {
			return nil, err
		}
		renders++
		if renders == 1 {
			base := tool("list_pages", "{}", "").answer.Sha256
			edit := tool("create_page", `{"name":"Live edit"}`, base)
			if _, status := s.commitDesign(ctx, c.place, "", edit); status != 204 {
				t.Fatal("edit", status)
			}
			disk, err := os.ReadFile(filepath.Join(repo, file))
			must(err)
			if !bytes.Equal(disk, original) {
				t.Fatal("edit already exported")
			}
		} else if bytes.Equal(doc, original) {
			t.Fatal("retry rendered the stale document")
		}
		var b bytes.Buffer
		form := multipart.NewWriter(&b)
		must(form.WriteField("result", `{"node":"1:1","snapshot":"import"}`))
		must(form.WriteField("document", string(append(doc, 0))))
		must(form.Close())
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {form.FormDataContentType()}}, Body: io.NopCloser(&b)}, nil
	})
	s = New(Options{Store: db, Machines: captureMachine{hub, pixels}, EditorToolsURL: "http://editor", EditorTransport: editor})
	must(db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		commit := strings.Repeat("a", 40)
		if err := setupUIImport(ctx, tx, commit); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE tool_call_receipts(agent_id text,start_id text,call_id text,request_sha256 bytea,reply bytea,PRIMARY KEY(agent_id,start_id,call_id));
 UPDATE agents SET permission_level=3;
 INSERT INTO previews(id,project_id,name,command,port,machine_id,state) VALUES ('`+runningPreview+`','import','App','npm run dev',3100,'machine','running');
 INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,source_commit) VALUES ('`+runningPreview+`','lead','/import','launch','`+commit+`');`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET worktree_path=$1 WHERE id='lead'", repo); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE import_preview_launches SET checkout=$1", repo); err != nil {
			return err
		}
		c, err = toolCaller(ctx, tx, "machine", "lead")
		if err != nil {
			return err
		}
		item := &pb.UiItem{Key: "key", SourcePath: "web/router.ts", Route: capture.Landed, State: "Ready"}
		if err := saveUIItems(ctx, tx, "repo", "import", "web", "first", commit, []*pb.UiItem{item}, nil); err != nil {
			return err
		}
		req := &pb.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", CallId: "capture", Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: &pb.CaptureUiPageRequest{PreviewId: runningPreview, Key: item.Key, Script: capture.Script}}}
		reply, e := s.prepareUI(ctx, tx, c, "lead", req, func(_ context.Context, w uiWork) (*pb.CallToolResponse, error) { work = w; return nil, nil })
		if reply != nil {
			t.Fatal(reply)
		}
		return e
	}))
	reply, err := work(ctx)
	must(err)
	if renders != 2 || reply.GetCaptureUiPage().GetNodeId() != "1:1" {
		t.Fatal(renders, reply)
	}
	if _, err := s.prepareDesign(ctx, c, file, openPencilInput{Operation: "save", CanSave: true}, ""); err == nil || err.Error() != "The drawing was replaced." {
		t.Fatal("save after import", err)
	}
	if pages := tool("list_pages", "{}", "").answer.ResultJson; !strings.Contains(pages, "Live edit") {
		t.Fatal(pages)
	}
}
