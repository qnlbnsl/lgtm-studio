package mockups

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protodelim"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// serveDrawings connects the stream to a real drawing service of the runner. It is a
// program of its own, because the server's tests must not import the runner.
func serveDrawings(t *testing.T, stream *drawingRunner, workspace, state, worker string) (stop func()) {
	t.Helper()
	program := filepath.Join(t.TempDir(), "drawings")
	if out, err := exec.Command("go", "build", "-o", program, "../../../runner/runnertest/drawings").CombinedOutput(); err != nil {
		t.Fatalf("Could not build the drawing service: %s", out)
	}
	run := exec.Command(program, workspace, state, worker)
	run.Stderr = t.Output()
	in, err := run.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := run.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	read := make(chan struct{})
	go func() {
		defer close(read)
		for r := bufio.NewReader(out); ; {
			v := new(pb.ServeRequest)
			if protodelim.UnmarshalFrom(r, v) != nil {
				return
			}
			select {
			case stream.up <- v:
			case <-stream.ctx.Done():
				_, _ = io.Copy(io.Discard, r)
				return
			}
		}
	}()
	go func() {
		defer in.Close()
		for {
			select {
			case v := <-stream.down:
				if _, err := protodelim.MarshalTo(in, v); err != nil {
					return
				}
			case <-stream.ctx.Done():
				return
			}
		}
	}()
	return func() { <-read; _ = run.Wait() }
}

type captureMachine struct {
	*machinecalls.Hub
	capture  []byte
	rendered func()
	before   *bool
}

func (m captureMachine) Call(ctx context.Context, id string, r machinecalls.Request) (machinecalls.Result, error) {
	if r.Call.GetHttpExchange().GetCapture() != nil {
		return machinecalls.Result{Data: m.capture, Reply: &pb.CallReply{Result: &pb.CallReply_HttpExchange{HttpExchange: &pb.HttpResponseHead{Status: 200}}}}, nil
	}
	// Simulate an edit after reading the base but before the first render.
	if op := r.Call.GetPlanImport(); op.GetDrawing() && !op.Apply && m.before != nil && !*m.before {
		*m.before = true
		return machinecalls.Result{Reply: &pb.CallReply{Result: &pb.CallReply_Error{Error: &pb.CallError{Kind: pb.CallErrorKind_CALL_ERROR_KIND_CHANGED}}}}, nil
	}
	result, err := m.Hub.Call(ctx, id, r)
	if op := r.Call.GetPlanImport(); op.GetDrawing() && !op.Apply && err == nil && result.Reply.GetError() == nil {
		m.rendered()
	}
	return result, err
}

// Only the preview is substituted. The installed runner renders, stages and applies the drawing.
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
	// A fresh import starts with the same pinned writer as subsequent saves.
	stage := t.TempDir()
	must(os.WriteFile(filepath.Join(stage, "arguments.json"), []byte(`{"Action":"capture","Jobs":[{"Action":"capture","Kind":"component","Key":"prior","Name":"Prior","Masters":{},"Links":{},"Capture":{"script":{},"spec":{"t":"frame","name":"Prior","x":0,"y":0,"w":40,"h":20,"bg":"#ff0000","picture":{"x":0,"y":0,"w":40,"h":20,"backdrop":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}}}}]}`), 0600))
	init := exec.Command("node", filepath.Join(filepath.Dir(worker), "ui-worker.mjs"))
	init.Dir = stage
	init.Stdin = strings.NewReader("new\nrun\n")
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	original, err := os.ReadFile(filepath.Join(stage, "edited.fig"))
	must(err)
	must(os.WriteFile(filepath.Join(repo, file), original, 0600))
	must(os.Mkdir(filepath.Join(repo, "web"), 0700))
	must(os.WriteFile(filepath.Join(repo, "web", "router.ts"), []byte("export function Button() {}"), 0600))
	must(exec.Command("git", "-C", repo, "add", file, "web/router.ts").Run())
	must(exec.Command("git", "-C", repo, "-c", "user.name=Tester", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture").Run())
	head, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	must(err)
	stream := &drawingRunner{ctx, make(chan *pb.ServeRequest, 16), make(chan *pb.ServeResponse, 16)}
	hub := machinecalls.NewHub(machinecalls.Limits{})
	stopped := serveDrawings(t, stream, workspace, state, worker)
	defer func() { cancel(); stopped() }()
	go func() { _ = hub.Serve(ctx, "machine", stream) }()
	must(hub.WaitOnline(ctx, "machine"))
	db := migrated.OpenSQLite(t, projects.Migrations(), workflow.Migrations(), agents.Migrations(), board.Migrations(), previews.Migrations(), Migrations())
	capture := redrawCapture(t, "Cart", 10)
	capture.Spec = json.RawMessage(`{"t":"frame","name":"Cart","x":0,"y":0,"w":300,"h":200,"bg":"#ff9900","picture":{"x":0,"y":0,"w":300,"h":200,"backdrop":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}}`)
	pixels, err := json.Marshal(capture)
	must(err)
	var s *Service
	var c caller
	var work uiWork
	var blocked *uiJob
	var request *pb.CallToolRequest
	renders := 0
	tool := func(name, args, base string) *pencilOutput {
		out, err := s.prepareDesign(ctx, c, file, openPencilInput{Operation: "call", Tool: name, Arguments: json.RawMessage(args), CanSave: base != ""}, base)
		must(err)
		if out == nil {
			t.Fatal("missing room")
		}
		return out
	}
	rendered := func() {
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
		}
	}
	s = New(Options{Store: db, Machines: captureMachine{hub, pixels, rendered, new(bool)}})
	must(db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		commit := strings.TrimSpace(string(head))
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
		item := &pb.UiItem{Key: "key", SourcePath: "web/router.ts", Route: capture.Landed, State: "default"}
		if err := saveUIItems(ctx, tx, "repo", "import", "web", "first", commit, []*pb.UiItem{item}, nil); err != nil {
			return err
		}
		req := &pb.CallToolRequest{AgentId: "lead", StartId: "start", RunId: "run", CallId: "capture", Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: &pb.CaptureUiPageRequest{PreviewId: runningPreview, Key: item.Key, Script: capture.Script}}}
		request = req
		blocked, err = uiPlan(ctx, tx, c, "lead", req)
		if err != nil {
			return err
		}
		reply, e := s.prepareUI(ctx, tx, c, "lead", req, func(_ context.Context, w uiWork) (*pb.CallToolResponse, error) { work = w; return nil, nil })
		if reply != nil {
			t.Fatal(reply)
		}
		return e
	}))
	// A key-only capture obtains its navigation from the assigned checkout.
	// Exercise the real coordinator and restore the queued operation after a restart.
	requested := agentactions.UIList{Preview: runningPreview, States: []agentactions.UIState{{Key: "key"}}}
	list := &uiList{project: "import", machine: "machine", agent: "lead", start: "start", role: "lead", tool: "capture_ui_page", input: requested}
	planned, err := s.automaticList(ctx, list)
	must(err)
	if !planned || !list.progress.Planned {
		t.Fatal("missing plan")
	}
	restarted := &uiList{input: agentactions.UIList{States: []agentactions.UIState{{Key: "key"}}}}
	raw, err := json.Marshal(list.progress)
	must(err)
	must(json.Unmarshal(raw, &restarted.progress))
	restarted.applyOrder()
	if got := restarted.input.States[0].Script.GetRoute(); got != capture.Landed {
		t.Fatalf("restored route %q, expected %q", got, capture.Landed)
	}
	progress := func(want int) {
		t.Helper()
		var report web.GetImportProgressResponse
		must(db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			return CompositionProgress(ctx, tx, "import", &report)
		}))
		if len(report.UnresolvedFamilies) != want {
			t.Fatal(report.UnresolvedFamilies)
		}
	}
	must(s.recordMappingQuestions(ctx, c, "lead", request, blocked, &uiCapture{Blocked: true,
		Questions:    json.RawMessage(`[{"id":"ambiguous","reason":"mapping","occurrences":[{"item":"key","path":"0"}]}]`),
		Observations: json.RawMessage(`[{"path":"0","source":"web/router.ts#Button"}]`)}))
	progress(1)
	reply, err := work(ctx)
	must(err)
	progress(0)
	if renders != 2 || reply.GetCaptureUiPage().GetNodeId() == "" {
		t.Fatal(renders, reply)
	}
	if _, err := s.prepareDesign(ctx, c, file, openPencilInput{Operation: "save", CanSave: true}, ""); err == nil || err.Error() != "The drawing was replaced." {
		t.Fatal("save after import", err)
	}
	if pages := tool("list_pages", "{}", "").answer.ResultJson; !strings.Contains(pages, "Live edit") {
		t.Fatal(pages)
	}
}
