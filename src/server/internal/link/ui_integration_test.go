package link_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups/mockupstest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
	"google.golang.org/protobuf/proto"
)

const (
	uiMachineID = "019abcde-0001-7000-8000-000000000001"
	uiStart     = "019abcde-0002-7000-8000-000000000002"
	uiRun       = "019abcde-0003-7000-8000-000000000003"
	uiLead      = "019abcde-0004-7000-8000-000000000004"
	uiTeam      = "019abcde-0005-7000-8000-000000000005"
)

type uiPeer struct {
	onCompare     func()
	onEdit        func()
	extraPages    int
	service       *mockups.Service
	afterSave     func()
	sendTool      func(context.Context, string, int, *pb.CallToolRequest) (*pb.CallToolResponse, error)
	transfer      func()
	blockEditor   func(context.Context, time.Time)
	pencil        func(context.Context)
	captures      int
	dropAfterSave bool
	dropOnStat    bool
	reads, plans  int
	staging       mockupstest.Drawing
	mu            sync.Mutex
	comparator    string
	render        []byte
	unavailable   bool
	rejectKey     string
	checkLimit    int
	groups        []int
	compares      int

	offline, fastReconnect, disconnectOnCheck, discrepancy bool
	t                                                      *testing.T
	doc, picture                                           []byte
	during                                                 func()
	writes                                                 int
	refusal                                                string
	loseReply                                              bool
	missing, wrongDestination                              bool
	clicks                                                 int
	proves                                                 int
	edited                                                 map[string]int
	refuseProof                                            bool
	// twin holds the files of a second import. Its checkouts and its preview carry the names of the first one and a 2.
	twin *uiPeer
}

// The state of a page in the sample drawing. A test counts up the pages that a design edit changed.
func (m *uiPeer) proof(node string) string {
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%s %d", node, m.edited[node])))
}

func (m *uiPeer) Online(string) bool { m.mu.Lock(); defer m.mu.Unlock(); return !m.offline }

func (m *uiPeer) Call(ctx context.Context, machine string, r machinecalls.Request) (machinecalls.Result, error) {
	if m.twin != nil && (strings.HasSuffix(r.Call.GetCheckoutPath(), "2") || strings.HasSuffix(r.Call.GetHttpExchange().GetPreviewId(), "2")) {
		r.Call = proto.CloneOf(r.Call)
		r.Call.CheckoutPath = strings.TrimSuffix(r.Call.CheckoutPath, "2")
		if ex := r.Call.GetHttpExchange(); ex != nil {
			ex.PreviewId = strings.TrimSuffix(ex.PreviewId, "2")
		}
		return m.twin.Call(ctx, machine, r)
	}
	if op := r.Call.GetPlanImport(); op.GetDrawing() && !op.Apply && m.blockEditor != nil {
		m.blockEditor(ctx, time.UnixMilli(op.ExpiresUnixMs))
		return machinecalls.Result{}, io.ErrUnexpectedEOF
	}
	if r.Call.GetHttpExchange().GetCompareUi() && m.onCompare != nil {
		m.onCompare()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.transfer != nil && (r.Call.GetReadFile() != nil || r.Call.GetWriteFile() != nil || r.Call.GetResolveObjects() != nil) {
		m.transfer()
	}
	if machine != uiMachineID {
		m.t.Fatal("wrong machine")
	}
	if m.dropAfterSave && m.offline {
		return machinecalls.Result{}, machinecalls.NotConnected()
	}
	ans := &pb.CallReply{}
	result := machinecalls.Result{Reply: ans}
	sum := sha256.Sum256(m.doc)
	info := &pb.FileInfo{Size: uint64(len(m.doc)), Sha256: sum[:]}
	switch {
	case r.Call.GetPlanImport().GetDrawing():
		if r.Call.CheckoutPath != "/work" {
			m.t.Fatalf("drawing outside import checkout %s", r.Call.CheckoutPath)
		}
		if m.unavailable {
			return result, io.ErrUnexpectedEOF
		}
		if !r.Call.Changes {
			m.plans++
		}
		result.Data = m.staging.Answer(r.Call, r.Upload, ans, &m.doc, m.renderDrawing)
		if !r.Call.Changes || ans.GetError() != nil {
			break
		}
		return result, m.saved()
	case r.Call.GetHttpExchange() != nil:
		ex := r.Call.GetHttpExchange()
		if m.refusal != "" && !ex.CompareUi {
			ans.Result = &pb.CallReply_Error{Error: &pb.CallError{Detail: m.refusal}}
			break
		}
		ans.Result = &pb.CallReply_HttpExchange{HttpExchange: &pb.HttpResponseHead{Status: 200}}
		if m.comparator != "" {
			ans.GetHttpExchange().Headers = []*pb.HttpHeader{{Name: "X-Studio-Comparator", Value: m.comparator}}
		}
		if ex.CompareUi {
			m.compares++
			if m.disconnectOnCheck {
				m.offline = !m.fastReconnect
				m.fastReconnect = true
				return result, machinecalls.NotConnected()
			}
			if m.discrepancy {
				result.Data, _ = json.Marshal([]any{map[string]any{"element": "Button", "w": 1, "h": 1, "scores": map[string]any{"ssim": 1}, "browser": m.picture, "design": m.picture}})
				break
			}
			result.Data = []byte("[]")
			break
		}
		if ex.PreviewId != "preview" && ex.PreviewId != "integrated" || r.Upload == nil {
			m.t.Fatal("wrong preview")
		}
		if m.during != nil {
			m.during()
		}
		m.captures++
		landed := ex.Capture.Route
		if ex.LinkClick != "" {
			if ex.LinkClick != "button >> nth=0" && ex.LinkClick != "#menu" {
				m.t.Fatal("wrong placement")
			}
			m.clicks++
			if !m.wrongDestination {
				landed = "/next"
				if ex.Capture.Route == "/?page=home#start" {
					landed = "/?page=home#next"
				}
			}
		}
		spec := map[string]any{"t": "frame"}
		if (ex.Capture.Route == "/" || ex.Capture.Route == "/?page=home#start") && ex.Capture.Selector == "" {
			spec["children"] = []any{map[string]any{"t": "frame", "name": "menu", "click": "#menu",
				"children": []any{map[string]any{"t": "text", "name": "Next"}}}}
		}
		if len(ex.Capture.Instances) > 0 {
			spec["children"] = []any{map[string]any{"t": "instance", "of": ex.Capture.Instances[0].Key, "locator": "button >> nth=0"}}
		}
		result.Data, _ = json.Marshal(map[string]any{"script": ex.Capture, "state": []string{"enabled"}, "landed": landed, "spec": spec, "browser": m.picture})
	case len(r.Call.GetResolveObjects().GetDeclarations()) > 0:
		source := r.Call.GetResolveObjects()
		if source.Commit != strings.Repeat("c", 40) {
			m.t.Fatal("wrong source commit")
		}
		got := &pb.ResolvedObjects{}
		for _, d := range source.Declarations {
			got.Objects = append(got.Objects, strings.Repeat("b", 40))
			got.Matches = append(got.Matches, d.Name == "Button" || d.Route == "/" || strings.HasPrefix(d.Route, "/?") || d.Route == "/next" || strings.HasPrefix(d.Route, "/p"))
		}
		ans.Result = &pb.CallReply_ResolveObjects{ResolveObjects: got}
	case r.Call.GetResolveObjects() != nil:
		ans.Result = &pb.CallReply_ResolveObjects{ResolveObjects: &pb.ResolvedObjects{Objects: []string{strings.Repeat("b", 40)}}}
	case r.Call.GetStatFile() != nil:
		if m.dropOnStat {
			m.dropOnStat = false
			return result, machinecalls.NotConnected()
		}
		if r.Call.CheckoutPath == "/main" && r.Call.GetStatFile().GetCommit() != strings.Repeat("a", 40) {
			m.t.Fatal("stat did not use the commit")
		}
		if m.doc == nil {
			ans.Result = &pb.CallReply_Error{Error: &pb.CallError{Kind: pb.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND}}
		} else {
			ans.Result = &pb.CallReply_StatFile{StatFile: info}
		}
	case r.Call.GetReadFile() != nil:
		if read := r.Call.GetReadFile(); read.GetPath() == "design/example.fig" && read.GetCommit() == strings.Repeat("a", 40) && r.Call.CheckoutPath == "/main" {
			ans.Result = &pb.CallReply_ReadFile{ReadFile: info}
			result.Data = m.doc
			break
		}
		if read := r.Call.GetReadFile(); read.GetCommit() != "" {
			if read.GetCommit() != strings.Repeat("c", 40) {
				m.t.Fatal("source read outside import commit")
			}
			result.Data = []byte("export function Button(){}; routes=['/','/next']")
			for i := range m.extraPages {
				result.Data = fmt.Appendf(result.Data, "; route='/p%d'", i)
			}
			ans.Result = &pb.CallReply_ReadFile{ReadFile: &pb.FileInfo{Size: uint64(len(result.Data))}}
			break
		}
		m.reads++
		ans.Result = &pb.CallReply_ReadFile{ReadFile: info}
		result.Data = m.doc
	case r.Call.GetWriteFile() != nil:
		if r.Call.CheckoutPath != "/work" {
			m.t.Fatalf("drawing saved in %s", r.Call.CheckoutPath)
		}
		if !bytes.Equal(r.Call.GetWriteFile().BaseSha256, sum[:]) && m.doc != nil {
			m.t.Fatal("bad base")
		}
		m.doc = r.Upload
		if err := m.saved(); err != nil {
			return result, err
		}
		digest := sha256.Sum256(r.Upload)
		ans.Result = &pb.CallReply_WriteFile{WriteFile: &pb.WriteFileReply{Sha256: digest[:]}}
	default:
		m.t.Fatal("unexpected machine call")
	}
	return result, nil
}

func (m *uiPeer) saved() error {
	m.writes++
	if m.afterSave != nil {
		m.afterSave()
	}
	if m.dropAfterSave {
		m.offline = true
		return machinecalls.NotConnected()
	}
	if m.loseReply {
		return io.ErrUnexpectedEOF
	}
	return nil
}

// Only ordinary editor tools use the HTTP transport.
func (m *uiPeer) RoundTrip(req *http.Request) (*http.Response, error) {
	if m.pencil != nil && !strings.Contains(req.FormValue("request"), `"operation":"ui_import"`) {
		m.pencil(req.Context())
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		w.WriteField("result", `{"pages":[]}`)
		if strings.Contains(req.FormValue("request"), `"canSave":true`) {
			w.WriteField("document", "updated")
		}
		w.Close()
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {w.FormDataContentType()}}, Body: io.NopCloser(&b)}, nil
	}
	return nil, errors.New("unexpected HTTP editor operation")
}

func (m *uiPeer) renderDrawing(args []byte) (result, document []byte, err error) {
	var meta struct {
		Action, Kind, Node string
		Jobs               []struct{ Key, Kind, Node string }
		Capture            struct{ Script *pb.UiPageScript }
		Proofs             map[string]string
	}
	if err := json.Unmarshal(args, &meta); err != nil {
		return nil, nil, err
	}

	if meta.Action == "prove" {
		m.proves++
		if m.refuseProof {
			return nil, nil, errors.New("The drawing operation took too long.")
		}
		same := []string{}
		for node, saw := range meta.Proofs {
			if saw == m.proof(node) {
				same = append(same, node)
			}
		}
		slices.Sort(same)
		result, err = json.Marshal(map[string]any{"unchanged": same})
	} else if jobs := meta.Jobs; meta.Action == "flow" {
		if m.onEdit != nil {
			m.onEdit()
		}
		unchanged := []string{"1:4"}
		for i := range m.extraPages {
			unchanged = append(unchanged, fmt.Sprintf("9:%d", i))
		}
		var drawings []any
		for _, job := range jobs {
			// Simulate a page captured before the layer index existed.
			layers := map[string][]string{"menu": {"1:6"}, "Next": {"1:7"}}
			drawings = append(drawings, map[string]any{"node": job.Node, "snapshot": "saved", "layers": layers})
		}
		result, err = json.Marshal(map[string]any{"drawings": drawings, "unchanged": unchanged})
		document = fmt.Appendf(nil, "drawing-%d", m.writes)
	} else if len(jobs) > 0 {
		m.groups = append(m.groups, len(jobs))
		var drawings, checks []any
		var nextError string
		for i, job := range jobs {
			if job.Key == m.rejectKey {
				nextError = "Cannot reach this selector."
				break
			}
			nodes := []any{}
			renders := [][]byte{m.picture}
			if m.render != nil {
				renders[0] = m.render
			}
			node := "1:2"
			if job.Kind == "component" {
				renders = append(renders, m.picture)
			} else {
				node = "1:3"
			}
			if i > 0 {
				node = fmt.Sprintf("1:%d", 10+i)
			}
			if m.missing {
				node = "2:7"
			}
			drawings = append(drawings, map[string]any{"node": node, "snapshot": "saved", "instances": nodes, "recreated": m.missing})
			checks = append(checks, map[string]any{"placement": true, "interaction": true, "renders": renders, "proof": m.proof(job.Node)})
		}
		if m.checkLimit > 0 && len(checks) > m.checkLimit {
			checks = checks[:m.checkLimit]
		}
		result, err = json.Marshal(map[string]any{"unchanged": []string{"1:2"}, "drawings": drawings, "checks": checks, "nextError": nextError})
		if meta.Action != "check" && len(drawings) > 0 {
			document = fmt.Appendf(nil, "drawing-%d", m.writes)
		}
	} else if meta.Action == "check" {
		renders := [][]byte{m.picture}
		if m.render != nil {
			renders[0] = m.render
		}
		if meta.Kind == "component" {
			renders = append(renders, m.picture)
		}
		result, err = json.Marshal(map[string]any{"placement": true, "interaction": true, "renders": renders, "missing": m.missing, "proof": m.proof(meta.Node)})
	} else {
		node := "1:2"
		var placements []*pb.UiInstanceNode
		if meta.Kind == "screen" {
			node = "1:3"
			if route := meta.Capture.Script.Route; m.extraPages > 0 && strings.HasPrefix(route, "/p") {
				node = "9:" + route[2:]
			} else if meta.Capture.Script.Route == "/next" || meta.Capture.Script.Route == "/?page=receipt#next" {
				node = "1:4"
			} else if len(meta.Capture.Script.Instances) > 0 {
				placements = []*pb.UiInstanceNode{{Key: meta.Capture.Script.Instances[0].Key, NodeId: "1:5"}}
			}
		}
		if m.missing {
			node = "2:7"
		}
		result, err = json.Marshal(map[string]any{"recreated": m.missing, "node": node, "snapshot": "saved", "instances": placements})
		document = fmt.Appendf(nil, "drawing-%d", m.writes)
	}
	return result, document, err
}

type uiCall func(string, int, *pb.CallToolRequest) *pb.CallToolResponse

func uiFixture(t *testing.T, postgres bool) (*store.Store, *uiPeer, uiCall, func(string, ...any)) {
	ctx, cancel := context.WithCancelCause(t.Context())
	t.Cleanup(func() { cancel(nil) })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	parts := []store.Migrations{machines.Migrations(), projects.Migrations(), mockups.Migrations(), workflow.Migrations()}
	var db *store.Store
	if postgres {
		db = migrated.NewStore(t, "ui_lists", parts...)
	} else {
		db = migrated.OpenSQLite(t, parts...)
	}
	workflowtest.RoleTexts(t, db)
	exec := func(sql string, args ...any) {
		t.Helper()
		must(db.Write(ctx, func(ctx context.Context, tx *store.Tx) error { _, err := tx.Exec(ctx, sql, args...); return err }))
	}
	exec("INSERT INTO machines(id,public_key,host_name,name,approval,state_revision,token_id,approved_at) VALUES ($1,$2,'host','host','approved',1,'token',clock_timestamp())", uiMachineID, make([]byte, 32))
	exec(`CREATE TABLE link_machines(machine_id text,admitted_run_id text);
 CREATE TABLE link_connections(machine_id text,stream_id text);
 CREATE TABLE agents(id text,project_id text,machine_id text,state text,role text,start_id text,run_id text,worktree_path text,branch text,started_by_agent_id text,permission_level integer,requested_level integer,failure_reason text,resume_mark text,name text NOT NULL,idle_release text,sign_in_renewal text, writer_closed boolean NOT NULL DEFAULT false,writer_fence bigint NOT NULL DEFAULT 0);
 CREATE TABLE project_stages(project_id text,phase_id text,end_result_agreed boolean);
 CREATE TABLE teams(id text,project_id text,deleted boolean,sprint_ids text[]);
 CREATE TABLE sprints(id text,project_id text,phase_id text);
 CREATE TABLE tasks(id text,holder_agent_id text,sprint_id text,state text,last_event_number integer);
 CREATE TABLE import_reviews(worker_id text,sprint_id text);
 CREATE TABLE agent_stop_intents(machine_id text,agent_id text,start_id text,owner_requested_by text,requested_at timestamptz,unknown_start boolean,command_id text,keep_checkout boolean);
 CREATE TABLE previews(id text,state text,project_id text,machine_id text,port integer);
 CREATE TABLE import_preview_launches(preview_id text,agent_id text,checkout text,launch_id text,superseded boolean,failure_reason integer,sprint_id text,source_commit text,builder_assignment text,team_cleanup_at timestamptz,owner_started boolean NOT NULL DEFAULT false,team_retiring boolean NOT NULL DEFAULT false);
 CREATE TABLE import_empty_cells(project_id text,cell text,sprint_id text,source_commit text,reason text,PRIMARY KEY(project_id,cell));
 CREATE TABLE tool_call_receipts(agent_id text,start_id text,call_id text,request_sha256 bytea,reply bytea,PRIMARY KEY(agent_id,start_id,call_id));
 INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES('r','Repo','main',true);
 INSERT INTO project_stages VALUES ('p','import',true);
 INSERT INTO sprints VALUES ('s','p','build')`)
	exec("INSERT INTO link_machines VALUES ($1,$2)", uiMachineID, uiRun)
	exec("INSERT INTO link_connections VALUES ($1,'stream')", uiMachineID)
	exec(`INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,branch,kind,merge_target,import_request_id,import_extras)
 VALUES ('p','r','f',$1,$2,'Project','Import','work','import','main','request','{"cells":[{"component":"web","part":"IMPORT_PART_INTERFACE","timing":1}]}')`, uiMachineID, uiLead)
	exec("UPDATE projects SET import_status=1,import_start_commit=$1", strings.Repeat("c", 40))
	exec("INSERT INTO repository_folders(id,repository_id,machine_id,resolved_path) VALUES('f','r',$1,'/main')", uiMachineID)
	exec("INSERT INTO import_options(project_id,setup_policy) VALUES ('p','prepare')")
	exec(`INSERT INTO agents(id,project_id,machine_id,state,role,start_id,run_id,worktree_path,branch,started_by_agent_id,permission_level,requested_level,failure_reason,resume_mark,name,idle_release,sign_in_renewal) VALUES($1,'p',$2,'working','lead',$3,$4,'/work','work',NULL,3,NULL,NULL,NULL,'Lead',NULL,NULL),($5,'p',$2,'working','team_lead',$3,$4,'/team','team',$1,3,NULL,NULL,NULL,'Team lead',NULL,NULL)`, uiLead, uiMachineID, uiStart, uiRun, uiTeam)
	exec(`INSERT INTO teams VALUES($1,'p',false,$2)`, uiTeam, []string{"s"})
	exec("INSERT INTO previews VALUES ('preview','running','p',$1,5000)", uiMachineID)
	exec("INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,superseded,failure_reason,sprint_id,source_commit) VALUES('preview',$1,'/work','launch',false,0,NULL,'"+strings.Repeat("c", 40)+"')", uiLead)
	original, err := proto.Marshal(&pb.RecordDesignRequest{File: "original.pen", Commit: strings.Repeat("c", 40)})
	must(err)
	exec("INSERT INTO design_file_revisions(repository_id,revision,agent_id,machine_id,checkout_path,record) VALUES('r',1,$1,$2,'/work',$3)", uiLead, uiMachineID, original)
	hub := link.NewHub()
	handle := hub.Track(uiMachineID, "stream", ctx, cancel)
	t.Cleanup(func() { hub.Unregister(handle) })
	token := strings.Repeat("a", 43)
	must(hub.Admit(handle, func() (int64, bool, error) { return 1, false, nil }))
	must(hub.WelcomeForTest(handle, token))
	hub.FinishWelcome(handle)
	reg := machines.NewRegistry()
	state := link.NewState(db, reg, hub)
	var b bytes.Buffer
	must(png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	peer := &uiPeer{t: t, picture: b.Bytes()}
	svc := mockups.New(mockups.Options{Store: db, Machines: peer, EditorToolsURL: "http://editor", EditorTransport: peer})
	peer.service = svc
	part := teams.NewWithWorkers(nil)
	part.SetMockups(svc.CallTool)
	must(state.RegisterPart(link.PartHooks{CallTool: part.CallTool}))
	server := link.NewStreamingService(ctx, db, nil, reg, state, hub, make(ed25519.PrivateKey, 64), link.Options{})
	peer.sendTool = func(ctx context.Context, agent string, n int, msg *pb.CallToolRequest) (*pb.CallToolResponse, error) {
		msg.AgentId = agent
		msg.StartId = uiStart
		msg.RunId = uiRun
		msg.CallId = fmt.Sprintf("019abcde-0006-7000-8000-%012d", n)
		req := connect.NewRequest(msg)
		req.Header().Set("Lgtm-Link-Token", token)
		reply, err := server.CallTool(ctx, req)
		if err != nil {
			return nil, err
		}
		return reply.Msg, nil
	}
	call := func(agent string, n int, msg *pb.CallToolRequest) *pb.CallToolResponse {
		t.Helper()
		reply, err := peer.sendTool(ctx, agent, n, msg)
		if err != nil {
			t.Fatalf("call %d: %v", n, err)
		}
		return reply
	}
	workflowtest.Caller(t, db, uiLead)
	workflowtest.Caller(t, db, uiTeam)
	return db, peer, call, exec
}

func TestSQLiteUIDeferredTools(t *testing.T) {
	db, peer, call, exec := uiFixture(t, false)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	inventory := &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: &pb.RecordUiInventoryRequest{Cell: "web", Components: []*pb.UiComponent{{Name: "Button", SourcePath: "web/button.ts", States: []string{"Default"}}}}}}
	inventory.GetRecordUiInventory().Components[0].Name = "Missing"
	if reply := call(uiLead, 112, inventory); reply.GetRefusal() == nil {
		t.Fatal("missing component accepted")
	}
	inventory.GetRecordUiInventory().Components[0].Name = "Button"
	first := call(uiTeam, 1, inventory)
	if len(first.GetRecordUiInventory().GetItems()) != 1 || !proto.Equal(first, call(uiTeam, 2, inventory)) {
		t.Fatal(first)
	}
	key := first.GetRecordUiInventory().Items[0].Key
	capture := &pb.CallToolRequest{Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: &pb.CaptureUiPageRequest{Key: key, PreviewId: "preview", Script: &pb.UiPageScript{Route: "/", Selector: "button"}}}}
	peer.refusal = "Install Chromium."
	if got := call(uiLead, 103, capture).GetRefusal().GetSentence(); got != peer.refusal {
		t.Fatal(got)
	}
	peer.refusal = ""
	peer.during = func() { exec("UPDATE import_preview_launches SET launch_id='replacement'") }
	if reply := call(uiLead, 3, capture); reply.GetRefusal() == nil || peer.writes != 0 {
		t.Fatal(reply)
	}
	exec("UPDATE import_preview_launches SET launch_id='launch'")
	stop := func() {
		exec("INSERT INTO agent_stop_intents VALUES ($1,$2,$3,'owner',clock_timestamp(),false,NULL,false)", uiMachineID, uiLead, uiStart)
	}
	const stopping = "This agent is stopping. No further tool call is accepted."
	peer.during = stop
	if reply := call(uiLead, 120, capture); reply.GetRefusal().GetSentence() != stopping || peer.writes != 0 {
		t.Fatal("a stop during the capture", reply)
	}
	exec("DELETE FROM agent_stop_intents")
	exec("UPDATE import_preview_launches SET agent_id=$1,checkout='/team'", uiTeam)
	peer.during = func() { exec("UPDATE agents SET permission_level=1") }
	if reply := call(uiTeam, 4, capture); reply.GetRefusal() == nil || peer.writes != 0 {
		t.Fatal(reply)
	}
	exec("UPDATE agents SET permission_level=3")
	peer.during = nil
	exec("INSERT INTO previews VALUES ('failed','failed','p',$1,5002)", uiMachineID)
	exec("INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,superseded,failure_reason,sprint_id,source_commit) VALUES ('failed',$1,'/team','bad',false,1,'s','"+strings.Repeat("c", 40)+"')", uiTeam)
	if blocked := call(uiTeam, 106, capture).GetRefusal().GetPreviewFailure(); blocked == nil {
		t.Fatal("missing typed preview failure")
	}
	peer.during = func() { exec("UPDATE import_preview_launches SET superseded=false WHERE preview_id='failed'") }
	exec("UPDATE import_preview_launches SET superseded=true WHERE preview_id='failed'")
	if blocked := call(uiTeam, 107, capture).GetRefusal().GetPreviewFailure(); blocked == nil {
		t.Fatal("missing late preview failure")
	}
	peer.during = nil
	peer.loseReply = true
	if result := call(uiLead, 5, capture); result.GetRefusal() == nil || peer.writes != 1 {
		t.Fatal(result, peer.writes)
	}
	peer.loseReply = false
	stop()
	if reply := call(uiLead, 121, capture); reply.GetRefusal().GetSentence() != stopping {
		t.Fatal("a stop before the save is confirmed", reply)
	}
	exec("DELETE FROM agent_stop_intents")
	saved := call(uiLead, 5, capture)
	if !saved.GetCaptureUiPage().GetUsedFallback() || saved.GetCaptureUiPage().GetDesignPath() != "design/import-interface.fig" || saved.GetCaptureUiPage().GetNodeId() != "1:2" || !proto.Equal(saved, call(uiLead, 5, capture)) || peer.writes != 1 {
		t.Fatal(saved, peer.writes)
	}
	check := &pb.CallToolRequest{Tool: &pb.CallToolRequest_CheckUiItem{CheckUiItem: &pb.CheckUiItemRequest{Key: key}}}
	if reply := call(uiLead, 6, check); !reply.GetCheckUiItem().GetInteractionOk() {
		t.Fatal(reply)
	}

	exec("UPDATE import_preview_launches SET superseded=true WHERE preview_id='failed'")
	if reply := call(uiTeam, 7, capture); reply.GetCaptureUiPage() == nil || peer.writes != 2 {
		t.Fatal(reply)
	}
	peer.during = func() { exec("UPDATE agents SET start_id='next' WHERE id=$1", uiTeam) }
	if reply := call(uiTeam, 8, capture); reply.GetRefusal() == nil || peer.writes != 2 {
		t.Fatal(reply)
	}

	peer.during = nil
	exec("UPDATE sprints SET phase_id='done'")
	exec("INSERT INTO previews VALUES ('integrated','running','p',$1,5001)", uiMachineID)
	exec("INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,superseded,failure_reason,sprint_id,source_commit) VALUES('integrated',$1,'/work','integrated-launch',false,0,NULL,'"+strings.Repeat("c", 40)+"')", uiLead)
	if reply := call(uiLead, 101, check); reply.GetRefusal() == nil {
		t.Fatal("expired team preview", reply)
	}
	check.GetCheckUiItem().PreviewId = "integrated"
	peer.refusal = "The preview did not start."
	if got := call(uiLead, 104, check).GetRefusal().GetSentence(); got != peer.refusal {
		t.Fatal(got)
	}
	peer.refusal = ""
	if reply := call(uiLead, 102, check); !reply.GetCheckUiItem().GetInteractionOk() {
		t.Fatal("lead recheck", reply)
	}
	inv := &pb.RecordUiInventoryRequest{Cell: "web", Screens: []*pb.UiScreen{{SourcePath: "web/routes.ts", Route: "/", States: []string{"Home"}}, {SourcePath: "web/routes.ts", Route: "/next", States: []string{"Next"}}}}
	pages := call(uiLead, 9, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: inv}}).GetRecordUiInventory().GetItems()
	if len(pages) != 2 {
		t.Fatal("screen inventory")
	}
	for i, page := range pages {
		script := &pb.UiPageScript{Route: page.Route}
		if i == 0 {
			script.Instances = []*pb.UiInstance{{Selector: "button", Key: key}}
		}
		request := &pb.CallToolRequest{Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: &pb.CaptureUiPageRequest{Key: page.Key, PreviewId: "integrated", Script: script}}}
		if reply := call(uiLead, 10+i, request); reply.GetCaptureUiPage() == nil {
			t.Fatal(reply)
		}
	}
	flow := &pb.CallToolRequest{Tool: &pb.CallToolRequest_AddUiFlow{AddUiFlow: &pb.AddUiFlowRequest{ScreenKey: pages[0].Key, Links: []*pb.UiFlow{{InstanceId: "1:5", DestinationKey: pages[1].Key}}}}}
	if reply := call(uiLead, 12, flow); len(reply.GetAddUiFlow().GetLinks()) != 1 || reply.GetAddUiFlow().Links[0].DestinationNodeId != "1:4" {
		t.Fatal(reply)
	}
	checkScreen := &pb.CallToolRequest{Tool: &pb.CallToolRequest_CheckUiItem{CheckUiItem: &pb.CheckUiItemRequest{Key: pages[0].Key}}}
	if reply := call(uiLead, 13, checkScreen); reply.GetRefusal() == nil {
		t.Fatal("unchecked master", reply)
	}
	if reply := call(uiLead, 14, check); !reply.GetCheckUiItem().GetVisualOk() {
		t.Fatal(reply)
	}
	peer.wrongDestination = true
	if reply := call(uiLead, 15, checkScreen); reply.GetCheckUiItem().GetInteractionOk() || !reply.GetCheckUiItem().GetVisualOk() {
		t.Fatal("independent click", reply)
	}
	peer.wrongDestination = false
	if reply := call(uiLead, 16, checkScreen); !reply.GetCheckUiItem().GetInteractionOk() || peer.clicks != 2 {
		t.Fatal("click", reply, peer.clicks)
	}
	exec("UPDATE ui_items SET inventory_project='previous' WHERE item_key=$1", pages[1].Key)
	if reply := call(uiLead, 108, checkScreen); !reply.GetCheckUiItem().GetInteractionOk() || peer.clicks != 2 {
		t.Fatal("deferred destination", reply)
	}
	// A source recapture must keep the recorded click until the other
	// screen is declared again or explicitly retired in this import.
	recapture := &pb.CallToolRequest{Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: &pb.CaptureUiPageRequest{
		Key: pages[0].Key, PreviewId: "integrated", Script: &pb.UiPageScript{Route: "/", Instances: []*pb.UiInstance{{Selector: "button", Key: key}}},
	}}}
	if reply := call(uiLead, 118, recapture); reply.GetCaptureUiPage() == nil {
		t.Fatal(reply)
	}
	flow.GetAddUiFlow().Links[0].Remove = true
	if reply := call(uiLead, 109, flow); reply.GetRefusal() == nil {
		t.Fatal("ambiguous deletion", reply)
	}
	flow.GetAddUiFlow().Links[0].DestinationKey = ""
	if reply := call(uiLead, 110, flow); reply.GetAddUiFlow() == nil {
		t.Fatal("delete", reply)
	}
	if reply := call(uiLead, 111, flow); reply.GetAddUiFlow() == nil {
		t.Fatal("repeated removal failed", reply)
	}
	register := &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordDesign{RecordDesign: &pb.RecordDesignRequest{File: "design/import-interface.fig", Commit: strings.Repeat("a", 40)}}}
	exec("UPDATE sprints SET phase_id='build'")
	exec("UPDATE agents SET start_id=$1 WHERE id=$2", uiStart, uiTeam)
	capture.GetCaptureUiPage().Key = pages[0].Key
	capture.GetCaptureUiPage().Script = &pb.UiPageScript{Route: "/", Instances: []*pb.UiInstance{{Key: key, Selector: "button"}}}
	if reply := call(uiTeam, 117, capture); reply.GetRefusal() == nil {
		t.Fatal("team drew an unassigned state", reply)
	}
	capture.GetCaptureUiPage().Key = key
	capture.GetCaptureUiPage().Script = &pb.UiPageScript{Route: "/", Selector: "button"}
	if reply := call(uiTeam, 116, checkScreen); reply.GetRefusal() == nil {
		t.Fatal("team checked an unassigned state", reply)
	}
	if reply := call(uiTeam, 115, register); reply.GetRefusal() == nil {
		t.Fatal("team registered shared drawing", reply)
	}
	if reply := call(uiLead, 17, register); reply.GetRecordDesign() == nil {
		t.Fatal(reply)
	}
	peer.doc = []byte("changed by editor")
	peer.missing = true
	if reply := call(uiLead, 18, check); reply.GetCheckUiItem() == nil || reply.GetCheckUiItem().GetPlacementOk() || reply.GetCheckUiItem().GetVisualOk() {
		t.Fatal("missing master", reply)
	}
	if reply := call(uiLead, 19, checkScreen); reply.GetRefusal() == nil {
		t.Fatal("missing master accepted", reply)
	}
	must(db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var stale bool
		var digest []byte
		err := tx.QueryRow(ctx, `SELECT i.checked,d.content_digest FROM ui_items i JOIN design_file_revisions d ON d.repository_id=i.repository_id WHERE i.item_key=$1 ORDER BY d.revision DESC LIMIT 1`, pages[0].Key).Scan(&stale, &digest)
		want := sha256.Sum256([]byte(fmt.Sprintf("drawing-%d", peer.writes-1)))
		if stale || !bytes.Equal(digest, want[:]) {
			t.Fatal("stale screen or incorrect committed file digest", stale, digest)
		}
		return err
	}))
	peer.missing = false
	capture.GetCaptureUiPage().PreviewId = "integrated"
	peer.loseReply = true
	if reply := call(uiLead, 113, capture); reply.GetRefusal() == nil {
		t.Fatal("lost reply", reply)
	}
	peer.loseReply = false
	exec("UPDATE import_preview_launches SET launch_id='restarted' WHERE preview_id='integrated'")
	capture.GetCaptureUiPage().Script.Selector = "button.primary"
	if reply := call(uiLead, 114, capture); reply.GetCaptureUiPage() == nil {
		t.Fatal("changed retry", reply)
	}
	peer.missing = true
	peer.doc = nil
	capture.GetCaptureUiPage().PreviewId = "integrated"
	recreated := call(uiLead, 105, capture).GetCaptureUiPage()
	if !recreated.GetRecreated() || recreated.NodeId != "2:7" {
		t.Fatal("missing drawing", recreated)
	}
}

func TestOpenPencilReleasesMachine(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
			peer.doc = []byte("original")
			register := &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordDesign{RecordDesign: &pb.RecordDesignRequest{File: "design/example.fig", Commit: strings.Repeat("a", 40)}}}
			if r := call(uiLead, 1, register); r.GetRecordDesign() == nil {
				t.Fatal(r)
			}
			exec(`CREATE TABLE link_commands(machine_id text, seq bigint, action text, outcome text, staged_outcome text, expires_at timestamptz, finished_at timestamptz)`)
			exec("INSERT INTO link_commands(machine_id,seq,outcome,finished_at) VALUES($1,1,'done',$2)", uiMachineID, time.Now().Add(-2*link.CommandRetention))
			state := link.NewState(db, machines.NewRegistry(), link.NewHub())
			waiting, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			peer.pencil = func(ctx context.Context) {
				close(waiting)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			go func() {
				defer close(done)
				r, err := peer.sendTool(t.Context(), uiLead, 2, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "list_pages"}}})
				if err != nil || r.GetOpenpencil() == nil {
					t.Error(r, err)
				}
			}()
			select {
			case <-waiting:
			case <-done:
				t.Fatal("the editor was never called")
			}
			other := make(chan struct{})
			go func() {
				defer close(other)
				if r, err := peer.sendTool(t.Context(), uiLead, 3, &pb.CallToolRequest{Tool: &pb.CallToolRequest_ReadDesignRecord{ReadDesignRecord: &pb.ReadDesignRecordRequest{Kind: "design"}}}); err != nil || r.GetReadDesignRecord() == nil {
					t.Error(r, err)
				}
				if err := state.SweepCommands(t.Context()); err != nil {
					t.Error(err)
				}
				var n int
				if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
					return tx.QueryRow(ctx, "SELECT count(*) FROM link_commands").Scan(&n)
				}); err != nil || n != 0 {
					t.Errorf("sweep left %d commands, %v", n, err)
				}
			}()
			select {
			case <-other:
			case <-time.After(2 * time.Second):
				t.Error("the editor blocked another tool or the machine sweep")
			}
			close(release)
			<-done
			<-other
		})
	}
}

func TestOpenPencilRechecksBeforeSave(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
			peer.transfer = func() {
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				defer cancel()
				if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
					_, err := machines.NewRegistry().Lock(ctx, tx, uiMachineID)
					return err
				}); err != nil {
					t.Errorf("file transfer held the machine: %v", err)
				}
			}
			peer.doc = []byte("original")
			register := &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordDesign{RecordDesign: &pb.RecordDesignRequest{File: "design/example.fig", Commit: strings.Repeat("a", 40)}}}
			if r := call(uiLead, 1, register); r.GetRecordDesign() == nil {
				t.Fatal(r)
			}
			peer.pencil = func(context.Context) {}
			verify := &pb.CallToolRequest{Tool: &pb.CallToolRequest_ReadDesignRecord{ReadDesignRecord: &pb.ReadDesignRecordRequest{Kind: "verify_design"}}}
			if r := call(uiLead, 8, verify); !strings.Contains(r.GetReadDesignRecord().GetFragment(), "listed pages") {
				t.Fatal(r)
			}
			edit := &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "create_page", BaseSha256: fmt.Sprintf("%x", sha256.Sum256(peer.doc))}}}
			refused := func(n int, during func(context.Context)) {
				t.Helper()
				called := false
				peer.pencil = func(ctx context.Context) { called = true; during(ctx) }
				if r := call(uiLead, n, edit); !called || r.GetRefusal() == nil || peer.writes != 0 {
					t.Fatalf("edit %d: %v, editor called %v, writes %d", n, r, called, peer.writes)
				}
			}
			refused(2, func(context.Context) { exec("UPDATE agents SET requested_level=2") })
			exec("UPDATE agents SET requested_level=NULL")
			refused(3, func(context.Context) { exec("UPDATE agents SET worktree_path='/elsewhere'") })
			exec("UPDATE agents SET worktree_path='/work' WHERE id=$1", uiLead)
			// A new registration of the very same path still supersedes the old revision.
			refused(4, func(context.Context) {
				if r := call(uiLead, 5, register); r.GetRecordDesign() == nil {
					t.Fatal(r)
				}
			})
			refused(6, func(ctx context.Context) {
				exec("INSERT INTO agent_stop_intents VALUES ($1,$2,$3,'owner',clock_timestamp(),false,NULL,false)", uiMachineID, uiLead, uiStart)
				select {
				case <-ctx.Done():
				case <-time.After(4 * time.Second):
					t.Error("the stop did not cancel the editor")
				}
			})
			exec("DELETE FROM agent_stop_intents")
			ctx, cancel := context.WithCancel(t.Context())
			peer.pencil = func(editor context.Context) {
				cancel()
				select {
				case <-editor.Done():
				case <-time.After(time.Second):
					t.Error("the cancelled call left the editor running")
				}
			}
			if _, err := peer.sendTool(ctx, uiLead, 7, edit); err == nil || peer.writes != 0 {
				t.Fatal("cancelled edit", err, peer.writes)
			}
			// A cancelled attempt must not leave a receipt or a held file lock.
			calls := 0
			peer.pencil = func(context.Context) { calls++ }
			result := call(uiLead, 7, edit)
			if !result.GetOpenpencil().GetSaved() || !proto.Equal(result, call(uiLead, 7, edit)) || peer.writes != 1 || calls != 1 {
				t.Fatalf("replayed edit: %v, %d calls and %d writes", result, calls, peer.writes)
			}
		})
	}
}

func TestOpenPencilConfirmedSave(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
			notices := func() int {
				t.Helper()
				var n int
				if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
					return tx.QueryRow(ctx, "SELECT count(*) FROM feed WHERE topic='design_files' AND scope='repository:r' AND change='saved'").Scan(&n)
				}); err != nil {
					t.Fatal(err)
				}
				return n
			}
			peer.pencil = func(context.Context) {}
			register := &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordDesign{RecordDesign: &pb.RecordDesignRequest{File: "design/example.fig", Commit: strings.Repeat("a", 40)}}}
			if r := call(uiLead, 1, register); r.GetRecordDesign() == nil {
				t.Fatal(r)
			}
			for i, change := range []func(){
				func() { exec("UPDATE agents SET requested_level=2") },
				func() {
					exec("INSERT INTO agent_stop_intents VALUES ($1,$2,$3,'owner',clock_timestamp(),false,NULL,false)", uiMachineID, uiLead, uiStart)
				},
				func() { exec("UPDATE design_file_revisions SET revision=3 WHERE revision=2") },
			} {
				peer.doc = []byte("original")
				peer.afterSave = change
				before := notices()
				edit := &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{Operation: "call", Tool: "create_page", BaseSha256: fmt.Sprintf("%x", sha256.Sum256(peer.doc))}}}
				reply := call(uiLead, 2+i, edit)
				if !reply.GetOpenpencil().GetSaved() || reply.GetOpenpencil().GetSha256() != fmt.Sprintf("%x", sha256.Sum256(peer.doc)) || !proto.Equal(reply, call(uiLead, 2+i, edit)) || peer.writes != i+1 {
					t.Errorf("save %d returned %v after %d writes", i, reply, peer.writes)
				}
				if got := notices() - before; got != 1 {
					t.Errorf("save %d published %d notices", i, got)
				}
				exec("UPDATE agents SET requested_level=NULL")
				exec("DELETE FROM agent_stop_intents")
			}
		})
	}
}

func TestUIPageFlows(t *testing.T) {
	for _, backend := range []string{"SQLite", "PostgreSQL"} {
		t.Run(backend, func(t *testing.T) {
			db, peer, call, exec := uiFixture(t, backend == "PostgreSQL")
			inv := &pb.RecordUiInventoryRequest{Cell: "web", Screens: []*pb.UiScreen{
				{SourcePath: "web/routes.ts", Route: "/", States: []string{"Home"}},
				{SourcePath: "web/routes.ts", Route: "/next", States: []string{"Next"}},
			}}
			pages := call(uiLead, 1, &pb.CallToolRequest{Tool: &pb.CallToolRequest_RecordUiInventory{RecordUiInventory: inv}}).GetRecordUiInventory().GetItems()
			if len(pages) != 2 {
				t.Fatal("screen inventory")
			}
			for i, page := range pages {
				cap := &pb.CaptureUiPageRequest{Key: page.Key, PreviewId: "preview", Script: &pb.UiPageScript{Route: page.Route}}
				if r := call(uiLead, 2+i, &pb.CallToolRequest{Tool: &pb.CallToolRequest_CaptureUiPage{CaptureUiPage: cap}}); r.GetCaptureUiPage() == nil {
					t.Fatal(r)
				}
			}
			edit := func(n int, entries ...*pb.UiFlow) *pb.CallToolResponse {
				return call(uiLead, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_AddUiFlow{AddUiFlow: &pb.AddUiFlowRequest{
					ScreenKey: pages[0].Key, Links: entries,
				}}})
			}
			if r := edit(8, &pb.UiFlow{LayerName: "men", DestinationKey: pages[1].Key}); !strings.Contains(r.GetRefusal().GetSentence(), "menu") || strings.Contains(r.GetRefusal().GetSentence(), "recapture") {
				t.Error("no close name", r)
			}
			menu := &pb.UiFlow{LayerName: "menu", DestinationKey: pages[1].Key}
			next := &pb.UiFlow{LayerName: "Next", DestinationKey: pages[1].Key}
			for i, invalid := range []*pb.UiFlow{menu, {LayerName: "Next", InstanceId: "1:5", DestinationKey: pages[1].Key}, {LayerName: "missing", DestinationKey: pages[1].Key}, {LayerName: "Next", DestinationKey: "unknown"}} {
				if r := edit(10+i, menu, invalid); !strings.Contains(r.GetRefusal().GetSentence(), "link 2") || peer.writes != 2 {
					t.Fatal("invalid batch", r, peer.writes)
				}
			}
			if r := edit(20, menu, next).GetAddUiFlow(); len(r.GetLinks()) != 2 || r.Links[0].SourceNodeId != "1:6" || r.Links[1].SourceNodeId != "1:7" || peer.writes != 3 {
				t.Fatal("batch", r, peer.writes)
			}
			check := &pb.CallToolRequest{Tool: &pb.CallToolRequest_CheckUiItem{CheckUiItem: &pb.CheckUiItemRequest{Key: pages[0].Key}}}
			if r := call(uiLead, 21, check); !r.GetCheckUiItem().GetInteractionOk() || peer.clicks != 2 {
				t.Fatal("each link must reach its own destination", r, peer.clicks)
			}
			if r := call(uiLead, 30, check); !r.GetCheckUiItem().GetInteractionOk() || peer.clicks != 2 {
				t.Error("unchanged links replayed", r, peer.clicks)
			}
			peer.wrongDestination = true
			exec("UPDATE import_preview_launches SET launch_id='restarted' WHERE preview_id='preview'")
			if r := call(uiLead, 22, check); r.GetCheckUiItem() == nil || r.GetCheckUiItem().GetInteractionOk() {
				t.Fatal("accepted wrong page", r)
			} else if detail := strings.Join(r.GetCheckUiItem().Problems, " "); !strings.Contains(detail, "menu") || !strings.Contains(detail, "/next") || !strings.Contains(detail, "landed") {
				t.Error("missing click detail", detail)
			}
			if r := edit(23, &pb.UiFlow{LayerName: "menu", Remove: true}, &pb.UiFlow{LayerName: "Next", Remove: true}); len(r.GetAddUiFlow().GetLinks()) != 2 {
				t.Fatal("remove", r)
			}
			if r := call(uiLead, 24, check); !r.GetCheckUiItem().GetInteractionOk() || peer.clicks != 4 {
				t.Fatal("removed clicks still replay", r, peer.clicks)
			}
			if r := edit(25, menu, next); r.GetAddUiFlow() == nil {
				t.Fatal(r)
			}
			peer.missing = true
			list := func(n int, args string) string {
				r := call(uiLead, n, &pb.CallToolRequest{Tool: &pb.CallToolRequest_Openpencil{Openpencil: &pb.OpenPencilRequest{
					Operation: "call", Tool: "capture_ui_page", ArgumentsJson: args,
				}}})
				if r.GetRefusal() != nil {
					t.Fatal(r)
				}
				return r.GetOpenpencil().GetResultJson()
			}
			list(26, fmt.Sprintf(`{"list_id":"restore","preview_id":"preview","states":[{"key":%q,"script":{"route":"/"}}]}`, pages[0].Key))
			svc := mockups.New(mockups.Options{Store: db, Machines: peer, EditorToolsURL: "http://editor", EditorTransport: peer})
			if _, err := svc.StepUILists(t.Context()); err != nil {
				t.Fatal(err)
			}
			if r := list(27, `{"list_id":"restore"}`); !strings.Contains(r, "menu") || !strings.Contains(r, "Next") || !strings.Contains(r, "add_ui_flow") {
				t.Fatal("lost sources were not named", r)
			}
		})
	}
}
