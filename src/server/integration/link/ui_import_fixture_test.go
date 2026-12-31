package linktest

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

type uiArgs = map[string]any

const detailPath = "src/detail/Detail.jsx"
const masterPath = "src/Button.jsx"
const drawing = "design/import-interface.fig"

type uiFixture struct {
	*restAFixture
	scripts         *sprintNineFixture
	t               *testing.T
	project, sprint string
	previews        *restGWatch
}

type uiActor struct {
	*uiFixture
	start, dir string
	seq        int
}

func newUIFixture(t *testing.T) *uiFixture {
	t.Helper()
	if os.Getenv("LGTM_UI_TEST_EDITOR") == "" {
		t.Skip("Run bash deploy/test/ui-import.sh")
	}
	if os.Getenv("LGTM_TEST_POSTGRES") == "" || os.Getenv("LGTM_REVIEW_BROWSER_URL") == "" || os.Getenv("LGTM_OPENPENCIL_TOOLS_URL") == "" {
		t.Fatal("Incomplete UI import fixture")
	}
	f := newScriptedImport(t)
	// Share one bundled face with Chromium so neither renderer needs a network font.
	// The order of a folder differs from one build of the image to the next, so the face has a name.
	font := f.editor(nil, nil, `import {readFileSync} from "node:fs";
 const file="/src/packages/core/assets/InterVariable.ttf";
 await new Promise((done,failed)=>process.stdout.write(readFileSync(file),e=>e?failed(e):done()))`)
	restAWrite(t, f.checkout, "face", font)
	sprintNineCommit(t, f.checkout, "Add the shared font")
	return f
}

// newScriptedImport commits the sample order application, whose import the test drives through the
// tool sockets of its agents. It needs no design editor.
func newScriptedImport(t *testing.T) *uiFixture {
	t.Helper()
	a := newRestAWithOptions(t, true, servertest.Options{EphemeralDisplayPorts: true}, func(opts *runnertest.Options) {
		// Leave room for two active leads, both builders and a reviewer.
		writeItemSevenSettings(t, opts.StateDir, filepath.Join(opts.Getenv("HOME"), "repositories"), 6)
	})
	restAChange(t, "enable previews", a.page.SetRunnerRoles, &web.SetRunnerRolesRequest{Id: a.id, RunsAgents: true, RunsPreviews: true})
	f := &uiFixture{restAFixture: a, t: t}
	scripts := &sprintNineFixture{sprintSevenFixture: a.sprintSevenFixture, starts: make(map[string]int)}
	f.scripts = scripts
	scripts.plan9 = func(id string, start *pb.StartAgent, again bool) sprintNineConfig {
		config := scripts.base(id, start)
		steps := []sprintNineAction{nineWhere("place")}
		if start.ToolSet == pb.AgentToolSet_AGENT_TOOL_SET_WORKER && !start.ImportWorker {
			steps = append(steps, nineWait("edit"), nineWriteFile(detailPath, "export const Detail = () => <h1>Edited order</h1>\n"), nineMark("edited"))
		} else if start.ToolSet == pb.AgentToolSet_AGENT_TOOL_SET_LEAD {
			for i := range 64 {
				steps = append(steps, nineCall(sprintSevenCall{ArgumentsFile: fmt.Sprintf("args%d", i), Result: fmt.Sprintf("result%d", i)}))
			}
		}
		config.Turns = [][]sprintNineAction{steps}
		return config
	}
	a.mu.Lock()
	a.lifecycleFixture.scenario = scripts.scenario
	a.mu.Unlock()
	a.waitChoice(t)
	if err := os.CopyFS(a.checkout, os.DirFS("testdata/ui-import")); err != nil {
		t.Fatal(err)
	}
	sprintNineCommit(t, a.checkout, "Sample order application")
	return f
}

func (f *uiFixture) editor(input []byte, options uiArgs, code string) []byte {
	t := f.t
	t.Helper()
	data, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "docker", "exec", "-i", "-w", "/src/packages/mcp", "-e", "UI_CHECK="+string(data), os.Getenv("LGTM_UI_TEST_EDITOR"), "/usr/local/bin/bun", "-e", code)
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("editor %v: %v", options, err)
	}
	return out
}

func uiRead(t *testing.T, dir, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (f *uiFixture) actor(agent string) *uiActor {
	t := f.t
	t.Helper()
	id := f.scripts.nextStart(t, agent, 0)
	// On resume the previous start is still present in the relay log.
	waitFor(t, 45*time.Second, "the active scripted start", func() bool {
		ids := f.scripts.startsOf(agent)
		id = ids[len(ids)-1]
		return scalar[bool](t, f.db, "SELECT state='working' AND start_id=$2 FROM agents WHERE id=$1", agent, id)
	})
	where := f.where(t, id, "place")
	if where.Error != "" || where.Folder == "" || where.Folder == f.checkout {
		t.Fatal("missing assigned worktree", where)
	}
	return &uiActor{uiFixture: f, start: id, dir: where.Folder}
}

// Drive the stand-in's real tool socket. Capture the typed response at the
// relay, including finish_import, which stops its own caller on success.
// A nonempty wantPrecondition requires that exact server error instead of a tool reply.
func (a *uiActor) invoke(tool string, args uiArgs, wantPrecondition string) *pb.CallToolResponse {
	t := a.t
	t.Helper()
	n := a.seq
	a.seq++
	t.Logf("%s / %d: %s", a.start, n, tool)
	mark := fmt.Sprintf("result%d", n)
	before := len(a.relay.sideCalls())
	a.writeArguments(t, a.start, fmt.Sprintf("args%d", n), uiArgs{"tool": tool, "arguments": args})
	var reply *pb.CallToolResponse
	var loggedFailure bool
	waitFor(t, 95*time.Second, "the scripted "+tool+" reply", func() bool {
		var record sprintSevenRecord
		raw, err := os.ReadFile(a.marker(a.start, mark))
		done := err == nil && json.Unmarshal(raw, &record) == nil
		for _, c := range a.relay.sideCalls()[before:] {
			r, ok := c.request.(*pb.CallToolRequest)
			if !ok || r.StartId != a.start {
				continue
			}
			if !c.failed {
				reply = c.reply.(*pb.CallToolResponse)
				continue
			}
			// The runner intentionally replaces the server's message before the
			// stand-in sees it. Keep it even if the result marker never arrives.
			if !loggedFailure {
				t.Logf("%s on Link: %s, server: %.500q", tool, c.code, c.message)
				loggedFailure = true
			}
			if !done {
				return false
			}
			requireSprintSevenGiven(t, record)
			if wantPrecondition == "" || c.code != connect.CodeFailedPrecondition || c.message != wantPrecondition || !record.refused() {
				t.Fatalf("%s failed on Link: %s, server: %.500q, adapter: %.500s %.500s", tool, c.code, c.message, record.Error, record.Result)
			}
			return true
		}
		if done {
			requireSprintSevenGiven(t, record)
			if wantPrecondition != "" {
				t.Fatalf("%s wanted failed_precondition %q, got %v", tool, wantPrecondition, reply)
			}
			if reply == nil || (reply.GetRefusal() == nil) != record.succeeded() {
				t.Fatalf("%s adapter: %.500s %.500s", tool, record.Error, record.Result)
			}
		}
		return done || tool == "finish_import" && reply != nil
	})
	return reply
}

func (a *uiActor) call(tool string, args uiArgs) *pb.CallToolResponse {
	a.t.Helper()
	r := a.invoke(tool, args, "")
	if why := r.GetRefusal(); why != nil {
		a.t.Fatalf("%s refused: %v", tool, why)
	}
	return r
}

func (a *uiActor) refused(tool string, args uiArgs, contains string) *pb.ToolRefusal {
	a.t.Helper()
	r := a.invoke(tool, args, "").GetRefusal()
	if r == nil || !strings.Contains(r.Sentence, contains) {
		a.t.Fatalf("wanted %s refusal containing %q, got %v", tool, contains, r)
	}
	return r
}

func (f *uiFixture) startImport() *uiActor {
	t := f.t
	t.Helper()
	head := sprintSevenGit(t, f.checkout, "rev-parse", "HEAD")
	msg := &web.RepositorySetupRequest{Checkout: f.main, Action: "start_import", Head: head, ExpectedBranch: proto.String("main"), ResumeImportProjectId: f.project}
	if f.project == "" {
		msg.ImportLead = &web.ImportLeadChoice{Harness: "claude", SignInId: &f.claudeAccount}
	}
	result, err := f.files.RepositorySetup(t.Context(), s1RepoKeyed(msg))
	if err != nil {
		t.Fatal("start import", err)
	}
	project := result.Msg.ActiveImportProjectId
	if project == "" || f.project != "" && project != f.project {
		t.Fatal("wrong import", result.Msg)
	}
	if f.project == "" {
		f.project = project
		// Stand in for discovery and the independent review of the repository guide.
		// No manual writes to interface records, progress, delivery or session status.
		f.sql(`UPDATE import_discovery SET state=CASE WHEN part='architecture' THEN 'mapped' ELSE 'reported' END,
    screen_paths=CASE WHEN part='architecture' THEN '["src/detail/Detail.jsx"]' ELSE '[]' END WHERE project_id=$1`, project)
		streams := copyProjectHTTPClient(f.server.HTTPClient)
		streams.Timeout = 0
		g := &restGFixture{restAFixture: f.restAFixture, streams: streams}
		f.previews = g.watchPreviews(t, &web.WatchPreviewsRequest{ProjectId: project})
	}
	lead := scalar[string](t, f.db, "SELECT lead_agent_id FROM projects WHERE id=$1", project)
	a := f.actor(lead)
	if !f.scripts.command(a.start).ImportLead {
		t.Fatal("missing Import lead tools")
	}
	return a
}

func (f *uiFixture) sql(query string, args ...any) {
	f.t.Helper()
	if tag, err := f.db.Exec(f.t.Context(), query, args...); err != nil || tag.RowsAffected() == 0 {
		f.t.Fatalf("%s: %v (%s)", query, err, tag)
	}
}

func (a *uiActor) chooseExtras() {
	t := a.t
	a.call("set_read_up", uiArgs{"text": "Orders is the only product. Start it with python3 product.py.", "single_product": true})
	const now = web.ImportExtraChoice_TIMING_NOW
	const ui = web.ImportPart_IMPORT_PART_INTERFACE
	extras := &web.ImportExtras{Cells: []*web.ImportExtraChoice{
		{Component: "src", Part: ui, Timing: now}, {Component: "shop", Part: ui, Timing: now},
		{Component: "src/detail", Part: ui, Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO},
		{Component: "skipped", Part: ui, Timing: web.ImportExtraChoice_TIMING_SKIP},
		{Component: "shop", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: now},
	}}
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(a.server.HTTPClient), a.server.URL)
	got, err := requests.FinishImportExtras(t.Context(), s1RepoKeyed(&web.FinishImportExtrasRequest{ProjectId: a.project, Extras: extras}))
	if err != nil {
		t.Fatal("Extras", err, a.call("read_import_extras", nil).GetReadImportExtras().Inventory)
	}
	if !proto.Equal(got.Msg.Extras, extras) || !proto.Equal(a.call("read_import_extras", nil).GetReadImportExtras().Extras, extras) {
		t.Fatal("Extras changed in transit", got.Msg)
	}
	// The owner permits launch with the installed packages.
	permission := a.call("ask_owner", uiArgs{
		"import_choice": "environment", "question": "May the team launch the sample order service?",
	}).GetAskOwner()
	restAChange(t, "allow managed previews", requests.AnswerRequest, &web.AnswerRequestRequest{
		RequestId: permission.RequestId,
		Answer: &web.AnswerRequestRequest_Answers{Answers: &web.QuestionAnswers{
			Answers: []*web.QuestionAnswer{{Options: []uint32{1}}},
		}},
	})
	draft := a.call("write_end_result", uiArgs{
		"import_scope_ready": true, "next_steps": "Import the selected order screens and document the receipt test in the guide.",
		"statements": []uiArgs{{"number": 1, "text": "The guide describes the repository", "scope": uiArgs{"guide": true, "cells": []uiArgs{
			{"component": "src", "part": "interface"}, {"component": "shop", "part": "interface"}, {"component": "shop", "part": "tests"},
		}}}},
	}).GetWriteEndResult()
	if !draft.ApprovedByExtras {
		t.Fatal("the saved Extras did not start the import", draft)
	}
	a.sprint = scalar[string](t, a.db, "SELECT id FROM sprints WHERE project_id=$1 AND number=1", a.project)
}

// The test cell has a discovered command and no supported suite. Studio
// counts it when the guide's independent review has accepted that command.
func (a *uiActor) acceptGuide() {
	t := a.t
	goal := scalar[string](t, a.db, "SELECT goal FROM sprints WHERE id=$1", a.sprint)
	rev := sha256.Sum256([]byte("sprint/" + a.sprint + "\x00" + goal))
	id := fmt.Sprintf("%x-1", rev[:8])
	scope := sha256.Sum256([]byte("\x00" + id))
	if !bytes.Contains(uiRead(t, a.dir, ".lgtm/repository.md"), []byte("node --test shop/receipt.test.js")) {
		t.Fatal("the guide is missing the receipt test command")
	}
	evidence, err := json.Marshal([]*web.AcceptanceCheck{{
		Id: id, ExpectedResult: goal, State: "verified", VerifierAgentId: newPairedID(),
		Evidence: "Checked the order test command in .lgtm/repository.md.",
	}})
	if err != nil {
		t.Fatal(err)
	}
	a.sql("UPDATE sprints SET phase_id='done',lane=$4,accepted_sha256=$2,acceptance_result=$3 WHERE id=$1",
		a.sprint, scope[:], string(evidence), int32(web.SprintLane_SPRINT_LANE_DONE))
}

func (a *uiActor) launch(name string, failFirst bool) string {
	t := a.t
	t.Helper()
	probeLog := filepath.Join(t.TempDir(), "readiness.log")
	command := "exec /usr/bin/python3 product.py " + restGQuote(probeLog)
	if failFirst {
		command = "test -f ready && " + command
	}
	args := uiArgs{"name": name, "component": "shop", "command": command, "port": restGFreePort(t)}
	start := func() *pb.StartImportPreviewResult {
		return a.call("start_import_preview", args).GetStartImportPreview()
	}
	id := start().PreviewId
	if id == "" {
		t.Fatal("missing preview ID")
	}
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		probe, err := os.ReadFile(probeLog)
		if err != nil || len(probe) == 0 {
			probe = []byte("no HEAD / response recorded")
		}
		var messages []string
		logs := a.opts.Stderr.(*diagnostics)
		logs.mu.Lock()
		for _, entry := range logs.entries {
			if entry.PreviewID == id || entry.PreviewID == "" && (strings.Contains(entry.Message, "preview") || strings.Contains(entry.Code, "preview")) {
				messages = append(messages, strings.TrimSpace(entry.Message+" "+entry.Code+" "+entry.Remedy))
			}
		}
		logs.mu.Unlock()
		t.Logf("Preview %q (%s) on port %d: %v, %s. Runner diagnostics: %q", name, id, args["port"], a.previews.states(id), probe, messages)
	})
	if failFirst {
		failure := a.previews.state(t, 25*time.Second, id, web.PreviewState_PREVIEW_STATE_FAILED).ImportFailure
		if failure.GetPreviewId() != id || failure.SprintId != a.sprint || failure.Reason == 0 || failure.Sentence == "" || !proto.Equal(failure, start().PreviewFailure) {
			t.Fatal("missing assignment failure", failure)
		}
		return id
	}
	a.running(id)
	return id
}

func (a *uiActor) running(id string) {
	t := a.t
	p := a.previews.state(t, 30*time.Second, id, web.PreviewState_PREVIEW_STATE_RUNNING)
	if p.ImportFailure != nil || scalar[string](t, a.db, "SELECT checkout FROM import_preview_launches WHERE preview_id=$1", id) != a.dir {
		t.Fatal("preview or checkout", p)
	}
}

func (f *uiFixture) session(status web.ImportStatus) *pb.ImportRemainder {
	t := f.t
	t.Helper()
	waitFor(t, 82*time.Second, status.String(), func() bool {
		return scalar[int32](t, f.db, "SELECT import_status FROM projects WHERE id=$1", f.project) == int32(status)
	})
	session := new(pb.ImportSession)
	if err := proto.Unmarshal(scalar[[]byte](t, f.db, "SELECT import_session FROM projects WHERE id=$1", f.project), session); err != nil || !session.Archived || session.Remaining == nil {
		t.Fatal("invalid archived session", err, session)
	}
	waitFor(t, 40*time.Second, "the Import lead to stop", func() bool {
		return scalar[bool](t, f.db, "SELECT a.state='stopped' FROM agents a JOIN projects p ON p.lead_agent_id=a.id WHERE p.id=$1", f.project)
	})
	waitFor(t, 40*time.Second, "the previews of the ended import to stop", func() bool {
		return !scalar[bool](t, f.db, "SELECT EXISTS(SELECT 1 FROM previews WHERE project_id=$1 AND state IN ('starting','running'))", f.project)
	})
	return session.Remaining
}

// end lets the owner confirm the end of an unfinished import. The page names the open work first, and
// it must be the work that the session keeps. Until then the lead cannot finish.
func (a *uiActor) end(left *pb.ImportRemainder) {
	t := a.t
	t.Helper()
	a.refused("finish_import", uiArgs{"session_report": "The order drawing is registered."}, "Only the owner can end an unfinished import.")
	if status := scalar[int32](t, a.db, "SELECT import_status FROM projects WHERE id=$1", a.project); status != int32(web.ImportStatus_IMPORT_STATUS_IN_PROGRESS) {
		t.Fatal("the refused finish changed the import", status)
	}
	open := restAChange(t, "read the open work", a.work.work.EndImport, &web.EndImportRequest{ProjectId: a.project})
	want := &web.EndImportResponse{Architecture: left.Architecture, Delivery: left.Delivery, Confirmation: open.Confirmation,
		Assignments: []string{scalar[string](t, a.db, "SELECT name FROM sprints WHERE id=$1", a.sprint)}}
	for _, cell := range left.Cells {
		if cell.Part == web.ImportPart_IMPORT_PART_TESTS {
			want.Tests = append(want.Tests, cell.Component)
		} else {
			want.Interfaces = append(want.Interfaces, cell.Component)
		}
	}
	if open.Confirmation == "" || !proto.Equal(open, want) {
		t.Fatalf("the owner sees %v, wanted %v", open, want)
	}
	restAChange(t, "end the unfinished import", a.work.work.EndImport, &web.EndImportRequest{ProjectId: a.project, Confirmation: open.Confirmation})
}

func (a *uiActor) finish(want web.ImportStatus) *pb.ImportRemainder {
	a.t.Helper()
	r := a.call("finish_import", uiArgs{"session_report": "The owner ended this pass. Check the saved remaining cells and delivery."})
	if r.GetFinishImport().GetStatus() != want {
		a.t.Fatalf("finish_import wanted %v, got %v", want, r)
	}
	return a.session(want)
}
