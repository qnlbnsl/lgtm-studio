package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link/machinetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// importRunner plays the runner of an import against the whole server. The link of the server carries
// the commands, and its service stream carries the calls of the scan.
type importRunner struct {
	t       *testing.T
	f       *projectApp
	db      *store.Store
	machine *machinetest.Machine
	stream  *projectLinkStream
	token   string
	head    string
	scan    []byte
	// checkouts answers for the folders of a whole import. Without it the folder has no setup and
	// takes none.
	checkouts *importCheckouts
	// gitHub, when set, makes the import end on GitHub. A repository in it chooses the automatic
	// delivery, and without one the owner delivers by the button.
	gitHub *linkv1.VerifiedImportPush
	// objects answers a question about the files of a commit. The checkout has no such file without it.
	objects func(*linkv1.ResolveObjects) *linkv1.CallReply

	mark     uint64
	acks     chan uint64
	commands chan *linkv1.Command
}

func (r *importRunner) write(sql string, args ...any) {
	r.t.Helper()
	sqliteCheck(r.t, r.db.Write(r.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}))
}

func (r *importRunner) read(sql string, args []any, into ...any) {
	r.t.Helper()
	sqliteCheck(r.t, r.db.Read(r.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, sql, args...).Scan(into...)
	}))
}

// event reports one event and waits for its acknowledgement.
func (r *importRunner) event(event *linkv1.Event) {
	r.t.Helper()
	event.Number = r.mark + 1
	sqliteCheck(r.t, r.stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}}))
	select {
	case through, ok := <-r.acks:
		if !ok {
			r.t.Fatal("The runner stream ended before the server acknowledged the event.")
		}
		if through != event.Number {
			r.t.Fatalf("The event %d was acknowledged through %d.", event.Number, through)
		}
	case <-time.After(testtime.Wait(r.t, 20*time.Second)):
		r.t.Fatal("The server did not acknowledge an event.")
	}
	r.mark = event.Number
}

func (r *importRunner) done(command *linkv1.Command) {
	r.t.Helper()
	sqliteCheck(r.t, r.stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_CommandResult{CommandResult: &linkv1.CommandResult{
		CommandId: command.GetId(), Attempt: command.GetAttempt(), Outcome: linkv1.CommandOutcome_COMMAND_OUTCOME_DONE, LastEventNumber: r.mark,
	}}}))
}

// next returns the next command that the test handles. The others end at once.
func (r *importRunner) next(wanted func(*linkv1.Command) bool) *linkv1.Command {
	r.t.Helper()
	limit := time.After(testtime.Wait(r.t, 30*time.Second))
	for {
		select {
		case command, ok := <-r.commands:
			if !ok {
				r.t.Fatal("The runner stream ended before the expected command arrived.")
			}
			if wanted(command) {
				return command
			}
			r.done(command)
		case <-limit:
			r.t.Fatal("The expected command did not arrive.")
		}
	}
}

// start returns the next start of an agent.
func (r *importRunner) start() *linkv1.Command {
	r.t.Helper()
	return r.next(func(c *linkv1.Command) bool { return c.GetStartAgent() != nil })
}

// started reports that an agent runs.
func (r *importRunner) started(command *linkv1.Command, worktree *string) {
	r.t.Helper()
	start := command.GetStartAgent()
	report := &linkv1.AgentStarted{AgentId: start.AgentId, StartId: command.Id, RunId: r.machine.RunID, SessionId: "session-" + start.AgentId, WorktreePath: worktree}
	if policy := start.GetLaunchPolicy(); policy != nil {
		report.ObservedSelection = &webv1.ModelObservedSelection{ResolutionId: policy.GetResolutionId(), Selection: policy.GetApprovedModel().GetModel(), Placement: policy.GetPlacement()}
	}
	r.event(&linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: report}})
	r.done(command)
}

// serve answers the calls of the checkout and of the scan.
func (r *importRunner) serve(ctx context.Context) {
	calls := r.f.link.Serve(ctx)
	calls.RequestHeader().Set("Lgtm-Link-Token", r.token)
	r.t.Cleanup(func() { _ = calls.CloseRequest(); _ = calls.CloseResponse() })
	sqliteCheck(r.t, calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Open{Open: &linkv1.ServeOpen{}}}))
	if ready, err := calls.Receive(); err != nil || ready.GetReady() == nil {
		r.t.Fatalf("The service stream did not open: %v", err)
	}
	go func() {
		// An interface call is answered after the bytes that the server sends with it.
		waiting, uploads := map[string]*linkv1.MachineCall{}, map[string][]byte{}
		var sending sync.Mutex
		send := func(call *linkv1.MachineCall, reply *linkv1.CallReply, part []byte, offset uint64) bool {
			sending.Lock()
			defer sending.Unlock()
			if calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: reply}}) != nil {
				return false
			}
			for at := uint64(0); at < uint64(len(part)); {
				piece := part[at:min(at+32<<10, uint64(len(part)))]
				if calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Bytes{Bytes: &linkv1.CallBytes{CallId: call.CallId, Offset: offset + at, Data: piece}}}) != nil {
					return false
				}
				at += uint64(len(piece))
			}
			return part == nil || calls.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_End{End: &linkv1.CallEnd{CallId: call.CallId}}}) == nil
		}
		for {
			frame, err := calls.Receive()
			if err != nil {
				return
			}
			call, upload := frame.GetCall(), []byte(nil)
			if bytes := frame.GetBytes(); bytes != nil {
				uploads[bytes.CallId] = append(uploads[bytes.CallId], bytes.Data...)
			}
			if end := frame.GetEnd(); end != nil {
				call, upload = waiting[end.CallId], uploads[end.CallId]
				delete(waiting, end.CallId)
				delete(uploads, end.CallId)
			} else if call.GetHttpExchange() != nil || call.GetWriteFile() != nil || call.GetPlanImport().GetDrawing() || call.GetCheckImportAnswer() != nil || call.GetPlanImport().GetReview() {
				waiting[call.CallId] = call
				continue
			}
			if call == nil {
				continue
			}
			reply := &linkv1.CallReply{CallId: call.GetCallId()}
			var part []byte
			var offset uint64
			switch {
			case call.GetCheckImportAnswer() != nil:
				r.checkAnswerReply(call, upload, reply)
			case call.GetPlanImport().GetReview():
				part = r.reviewReply(call.GetPlanImport(), upload, reply)
			case r.gitHub != nil && call.GetGitStatus() != nil:
				r.checkouts.mu.Lock()
				reply.Result = &linkv1.CallReply_GitStatus{GitStatus: &linkv1.GitStatusReply{Branch: proto.String(r.branch()), Head: r.checkouts.work.Head}}
				r.checkouts.mu.Unlock()
			case r.checkouts != nil && (call.GetRepositoryScan() != nil || call.GetCommitSetup() != nil):
				r.checkouts.answer(call, reply)
			case r.checkouts != nil && r.checkouts.site.answers(call) && call.GetHttpExchange().GetCapture() != nil:
				// The browser captures of a machine run beside each other.
				go func() { send(call, reply, r.checkouts.site.answer(call, upload, reply), 0) }()
				continue
			case r.checkouts != nil && r.checkouts.site.answers(call):
				part = r.checkouts.site.answer(call, upload, reply)
			case call.GetResolveObjects() != nil && r.objects != nil:
				reply = r.objects(call.GetResolveObjects())
				reply.CallId = call.GetCallId()
			case call.GetRepositoryScan() != nil:
				discovery := &webv1.ImportDiscovery{}
				for _, part := range []string{"products", "dependencies", "interface", "tests", "architecture"} {
					discovery.Assignments = append(discovery.Assignments, &webv1.ImportDiscoveryAssignment{Part: part, State: "pending"})
				}
				reply.Result = &linkv1.CallReply_RepositoryScan{RepositoryScan: &webv1.RepositoryInventory{Head: r.head, Branch: "main", IsolatedSetup: true, Discovery: discovery,
					SetupRead: webv1.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING}}
			case call.GetArchitecture() != nil:
				answer := &linkv1.ArchitectureCallReply{}
				sum := sha256.Sum256(r.scan)
				status := &linkv1.ArchitectureScanStatus{State: linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_DONE, Revision: r.head,
					FilesDone: 1, FilesTotal: 1, ResultBytes: uint64(len(r.scan)), ResultSha256: sum[:]}
				switch action := call.GetArchitecture().GetAction().(type) {
				case *linkv1.ArchitectureCall_Start:
					status.JobId = action.Start.JobId
					answer.Result = &linkv1.ArchitectureCallReply_Start{Start: status}
				case *linkv1.ArchitectureCall_Poll:
					status.JobId = action.Poll.JobId
					answer.Result = &linkv1.ArchitectureCallReply_Poll{Poll: status}
				case *linkv1.ArchitectureCall_Read:
					offset = action.Read.Offset
					part = r.scan[min(offset, uint64(len(r.scan))):min(offset+action.Read.Length, uint64(len(r.scan)))]
					answer.Result = &linkv1.ArchitectureCallReply_Read{Read: &linkv1.ArchitectureScanPart{Size: uint64(len(r.scan))}}
				case *linkv1.ArchitectureCall_Probe:
					answer.Result = &linkv1.ArchitectureCallReply_Probe{Probe: &linkv1.ArchitectureProbeReply{Revision: r.head, Fingerprint: "scan"}}
				}
				reply.Result = &linkv1.CallReply_Architecture{Architecture: answer}
			default:
				reply.Result = &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, Detail: "The checkout has no such file."}}
			}
			if !send(call, reply, part, offset) {
				return
			}
		}
	}()
}

// importScan packs the scan of a large repository.
func importScan(t *testing.T, head string, files int) []byte {
	t.Helper()
	scan := &linkv1.ArchitectureScan{Version: 1, Revision: head, Branch: "main", Fingerprint: "scan"}
	for i := range files {
		scan.Files = append(scan.Files, &linkv1.ArchitectureScanFile{Path: fmt.Sprintf("part%02d/file%04d.go", i%40, i), Language: "go", Hash: fmt.Sprint(i), Lines: 10, Bytes: 100})
	}
	raw, err := proto.Marshal(scan)
	sqliteCheck(t, err)
	var out bytes.Buffer
	packed := gzip.NewWriter(&out)
	_, err = packed.Write(raw)
	sqliteCheck(t, err)
	sqliteCheck(t, packed.Close())
	return out.Bytes()
}

// claudeAccount is the sign-in of a real import: the server holds the session, the runner holds
// revision 8 of it, and the adapter offers its models by their short names.
const claudeAccount = "0f0e0d0c-0b0a-4908-8706-050403020100"

func claudeDescription() *webv1.HarnessDescription {
	efforts := []*webv1.HarnessOption{{Id: "medium", Label: "Medium"}, {Id: "high", Label: "High"}}
	return &webv1.HarnessDescription{
		SignedIn: true, AdapterVersion: "0.119.2", Modes: []*webv1.HarnessOption{{Id: "plan", Label: "Plan"}, {Id: "auto", Label: "Automatic review"}},
		Models: []*webv1.HarnessModel{{Id: "opus", Label: "Opus 5.6", Efforts: efforts}, {Id: "sonnet", Label: "Sonnet 5.6", Efforts: efforts}},
		Levels: []webv1.PermissionLevel{webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING,
			webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS},
	}
}

// describe replaces what the account offers on the machine.
func (r *importRunner) describe(change func(*webv1.HarnessDescription)) {
	r.t.Helper()
	description := claudeDescription()
	if change != nil {
		change(description)
	}
	data, err := proto.Marshal(description)
	sqliteCheck(r.t, err)
	r.write("UPDATE sign_in_machines SET harness_description=$2 WHERE sign_in_id=$1", claudeAccount, data)
}

// startImportRunner joins a runner with a Claude account to a whole server and adds a repository.
func startImportRunner(t *testing.T, w wholeServer, prepare ...func(*importRunner)) (*importRunner, *webv1.Repository) {
	t.Helper()
	return startImportRunnerOf(t, w, "https://git.example.test/team/fixture", prepare...)
}

// prepare sets what the runner answers with, before the runner starts to answer.
func startImportRunnerOf(t *testing.T, w wholeServer, remote string, prepare ...func(*importRunner)) (*importRunner, *webv1.Repository) {
	t.Helper()
	f, db := w.projectApp, w.db
	r := &importRunner{t: t, f: f, db: db, machine: w.enroll(t), head: strings.Repeat("a", 40), acks: make(chan uint64, 1), commands: make(chan *linkv1.Command, 64)}
	r.scan = importScan(t, r.head, 5595)
	// The connection lasts as long as the test. Each wait of the test has its own limit.
	ctx := t.Context()
	stream, welcome, err := ConnectSprintFiveAppPeer(t, ctx, f.link, r.machine)
	sqliteCheck(t, err)
	r.stream, r.token, r.mark = stream, welcome.GetConnectionToken(), welcome.GetLastEventNumber()
	r.write("UPDATE link_connections SET start_agent_policy_version=3 WHERE machine_id=$1", r.machine.ID)
	go func() {
		// No command or acknowledgement can arrive after the stream ends.
		defer close(r.commands)
		defer close(r.acks)
		for {
			frame, err := stream.Receive()
			if err != nil {
				if ctx.Err() == nil {
					t.Errorf("The server ended the connection of the runner: %v", err)
				}
				return
			}
			if ack := frame.GetEventAck(); ack != nil {
				r.acks <- ack.GetThrough()
			} else if command := frame.GetCommand(); command != nil {
				r.commands <- command
			}
		}
	}()
	r.event(&linkv1.Event{Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Fixture", Cores: 8, AgentLimit: 798, Isolation: &linkv1.Isolation{
		Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS, NestedHarnesses: []string{"codex"}}}}})
	description, err := proto.Marshal(claudeDescription())
	sqliteCheck(t, err)
	r.write(`INSERT INTO sign_ins(id,harness,name,position,registry_id,kind,has_token,sync_session,revision,document_revision,renew_after_ms,added_at,secret_changed_at)
 VALUES ($1,'claude','Fixture',1,'claude-acp','subscription',true,true,1,8,$2,$3,$3)`, claudeAccount, time.Now().Add(24*time.Hour).UnixMilli(), time.Now().Add(-time.Hour))
	r.write(`INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,session_revision,description_revision,harness_description,preferred)
 VALUES ($1,'claude',$2,'works',8,8,$3,true)`, claudeAccount, r.machine.ID, description)
	r.event(&linkv1.Event{Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{{Name: "claude", Version: proto.String("2.1.0")}}}}})
	r.event(&linkv1.Event{Report: &linkv1.Event_AgentStarts{AgentStarts: &linkv1.AgentStarts{}}})
	described, err := proto.Marshal(&webv1.HarnessChoice{Id: claudeAccount, RunnerId: r.machine.ID, Harness: "claude", SignInId: proto.String(claudeAccount),
		Result: &webv1.HarnessChoice_Description{Description: claudeDescription()}})
	sqliteCheck(t, err)
	r.write("UPDATE harness_choices SET result=$2 WHERE machine_id=$1 AND harness='claude'", r.machine.ID, described)
	for _, set := range prepare {
		set(r)
	}
	r.serve(ctx)

	const folder = "/work/fixture"
	added := make(chan projectRPC[webv1.AddRepositoryResponse], 1)
	go func() {
		reply, err := f.web.AddRepository(ctx, projectRequest(&webv1.AddRepositoryRequest{RunnerId: r.machine.ID, Path: folder}, "add"))
		added <- projectRPC[webv1.AddRepositoryResponse]{reply, err}
	}()
	look := r.next(func(c *linkv1.Command) bool { return c.GetLookAtFolder() != nil })
	r.event(&linkv1.Event{Report: &linkv1.Event_FolderSeen{FolderSeen: &linkv1.FolderSeen{OperationId: look.GetLookAtFolder().GetOperationId(), CommandId: look.GetId(),
		Result: &linkv1.FolderSeen_Facts{Facts: projectFacts(folder, "fixture", remote)}}}})
	r.done(look)
	return r, requireProjectAdd(t, <-added, r.machine.ID, folder).GetRepository()
}

// startImport starts an import with a Claude lead, reports the lead as running and returns the project.
func (r *importRunner) startImport(repo *webv1.Repository) (string, *linkv1.Command) {
	r.t.Helper()
	files := lgtmv1connect.NewFileServiceClient(r.f.http, r.f.cfg.PublicURL)
	account := claudeAccount
	reply, err := files.RepositorySetup(r.t.Context(), projectRequest(&webv1.RepositorySetupRequest{
		Checkout: &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: repo.Folders[0].Id}}, Head: r.head, ExpectedBranch: proto.String("main"), Action: "start_import",
		ImportLead:       &webv1.ImportLeadChoice{Harness: "claude", ModelId: proto.String("opus"), EffortId: proto.String("high"), SignInId: &account},
		MergeLocalImport: r.checkouts != nil && r.gitHub == nil, ExpectedImportRepository: r.gitHub.GetRepository(),
	}, "start-import"))
	sqliteCheck(r.t, err)
	lead := r.start()
	if !lead.GetStartAgent().GetImportLead() {
		r.t.Fatalf("The first start is not the import lead: %v", lead)
	}
	r.started(lead, proto.String("/work/import"))
	return reply.Msg.ActiveImportProjectId, lead
}

// wholeServer is the assembled server with its database.
type wholeServer struct {
	*projectApp
	db *store.Store
	// keys unlock the vault of a local server.
	keys *testUserKeys
}

// enroll joins a runner. A local server hands its token out through its join command.
func (w wholeServer) enroll(t *testing.T) *machinetest.Machine {
	t.Helper()
	if w.keys == nil {
		return w.join(t)
	}
	token, err := CreateLocalJoinToken(t.Context(), w.cfg, w.keys, true)
	sqliteCheck(t, err)
	machine, err := machinetest.Join(t.Context(), w.link, token, "Fixture")
	sqliteCheck(t, err)
	_, err = w.machines.ApproveRunner(t.Context(), connect.NewRequest(&webv1.ApproveRunnerRequest{Id: machine.ID, Name: "Fixture"}))
	sqliteCheck(t, err)
	return machine
}

// wholeServers runs a test against the assembled server on both databases.
func wholeServers(t *testing.T, test func(*testing.T, wholeServer)) {
	wholeServersWith(t, Limits{}, test)
}

func wholeServersWith(t *testing.T, limits Limits, test func(*testing.T, wholeServer)) {
	wholeServersOn(t, limits, "", test)
}

func wholeServersOn(t *testing.T, limits Limits, gitHub string, test func(*testing.T, wholeServer)) {
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		f := startProjectAppOn(t, nil, limits, gitHub)
		db, err := store.Open(t.Context(), f.cfg.Postgres.Copy(), store.ConnectionPolicy{})
		sqliteCheck(t, err)
		t.Cleanup(db.Close)
		test(t, wholeServer{projectApp: f, db: db})
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		cfg, keys := localConfig(t), new(testUserKeys)
		path := filepath.Join(cfg.DataFolder, "studio.sqlite")
		cfg.GitHubAppClientID = gitHubClient(gitHub)
		startLocalOn(t, cfg, keys, limits, gitHub)
		owner := appClient(t)
		signIn(t, owner, cfg)
		db, err := store.OpenSQLite(t.Context(), path)
		sqliteCheck(t, err)
		t.Cleanup(db.Close)
		test(t, wholeServer{keys: keys, db: db, projectApp: &projectApp{cfg: cfg, http: owner,
			web:      lgtmv1connect.NewProjectServiceClient(owner, cfg.PublicURL),
			machines: lgtmv1connect.NewRunnerServiceClient(owner, cfg.PublicURL),
			session:  lgtmv1connect.NewSessionServiceClient(owner, cfg.PublicURL),
			link:     linkv1connect.NewLinkServiceClient(&http.Client{Transport: owner.Transport}, cfg.PublicURL)}})
	})
}

// mapAgent waits until the agent of the map exists or the map ended, and returns the state of the map.
func (r *importRunner) mapAgent(project string) (state, detail string) {
	r.t.Helper()
	deadline := time.Now().Add(testtime.Wait(r.t, 30*time.Second))
	for {
		var agents int
		r.read(`SELECT state,detail,(SELECT count(*) FROM agents WHERE architecture_chat) FROM import_discovery WHERE project_id=$1 AND part='architecture'`,
			[]any{project}, &state, &detail, &agents)
		if agents > 0 || state != "pending" && state != "working" {
			return state, detail
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("The map stays %q.", state)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// An import whose map ended without an agent takes the map of a retry, also after its explorers ended.
func TestImportTakesTheMapOfARetry(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		r, repo := startImportRunner(t, w)
		// The account offers no read-only level, so the lead starts and the agent of the map does not.
		r.describe(func(d *webv1.HarnessDescription) { d.Levels = d.Levels[1:] })
		project, _ := r.startImport(repo)
		state, detail := r.mapAgent(project)
		if state != "partial" || !strings.Contains(detail, "permission level") {
			t.Fatalf("The map is %q and says %q.", state, detail)
		}
		r.write("UPDATE import_discovery SET state='reported' WHERE project_id=$1 AND part<>'architecture'", project)
		r.describe(nil)
		var harness, account, model, effort string
		r.read(`SELECT j.harness,j.sign_in_id,j.model_id,j.effort_id FROM architecture_jobs j JOIN import_discovery d ON d.job_id=j.id WHERE d.project_id=$1`,
			[]any{project}, &harness, &account, &model, &effort)
		maps := lgtmv1connect.NewArchitectureServiceClient(w.http, w.cfg.PublicURL)
		reply, err := maps.StartArchitectureAnalysis(t.Context(), projectRequest(&webv1.StartArchitectureAnalysisRequest{RepositoryId: repo.Id,
			Checkout: &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: repo.Folders[0].Id}}, UseAgent: true, Retry: true,
			Harness: harness, SignInId: account, ModelId: model, EffortId: effort}, "retry-map"))
		sqliteCheck(t, err)
		var job, path string
		r.read(`SELECT d.job_id,j.checkout_path FROM import_discovery d JOIN architecture_jobs j ON j.id=d.job_id WHERE d.project_id=$1 AND d.part='architecture'`, []any{project}, &job, &path)
		if job != reply.Msg.GetJob().GetId() || path != "/work/import" {
			t.Fatalf("The import waits for the job %s on %s, not for the retry %s.", job, path, reply.Msg.GetJob().GetId())
		}
		if state, detail = r.mapAgent(project); state != "working" {
			t.Fatalf("The retry ended as %q: %s", state, detail)
		}
		if start := r.start().GetStartAgent(); start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE || start.GetModelId() != "opus" {
			t.Fatalf("The retry started another agent: %v", start)
		}
	})
}

// tool sends one tool call of the import lead.
func (r *importRunner) tool(lead *linkv1.Command, call *linkv1.CallToolRequest) *linkv1.CallToolResponse {
	r.t.Helper()
	call.AgentId, call.StartId, call.RunId, call.CallId = lead.GetStartAgent().AgentId, lead.Id, r.machine.RunID, projectTestID(r.t)
	request := connect.NewRequest(call)
	request.Header().Set("Lgtm-Link-Token", r.token)
	reply, err := r.f.link.CallTool(r.t.Context(), request)
	sqliteCheck(r.t, err)
	return reply.Msg
}

// An import asks nothing before its map. The map fails, the lead's question and Extras are refused, the
// owner goes on without the map and the lead hears it. After a retry the map comes, and the question also
// waits for the explorers and the inventory.
func TestImportAsksNothingBeforeItsMap(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		r, repo := startImportRunner(t, w)
		// The account offers no read-only level, so the agent of the map cannot start.
		r.describe(func(d *webv1.HarnessDescription) { d.Levels = d.Levels[1:] })
		project, lead := r.startImport(repo)
		if state, detail := r.mapAgent(project); state != "partial" {
			t.Fatalf("The map is %q and says %q.", state, detail)
		}
		inventory := func(head string) {
			r.write("UPDATE projects SET import_extras_inventory=$2 WHERE id=$1", project, `{"head":"`+head+`","components":[{"name":"web"},{"name":"legacy"}]}`)
		}
		inventory("other")
		ask := func() *linkv1.CallToolResponse {
			return r.tool(lead, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_AskOwner{AskOwner: &linkv1.AskOwnerRequest{
				Question: "Which products are active?", ImportChoice: "products", Options: []*linkv1.QuestionOption{
					{Label: "Site", Description: "Current.", ComponentPaths: []string{"web"}}, {Label: "Legacy", Description: "Retired.", ComponentPaths: []string{"legacy"}}},
			}}})
		}
		if reply := ask(); !strings.Contains(reply.GetRefusal().GetSentence(), "architecture map") {
			t.Fatalf("The lead asked before the map: %v", reply)
		}
		requests := lgtmv1connect.NewRequestServiceClient(w.http, w.cfg.PublicURL)
		if _, err := requests.FinishImportExtras(t.Context(), projectRequest(&webv1.FinishImportExtrasRequest{ProjectId: project, Extras: &webv1.ImportExtras{}}, "extras")); err == nil {
			t.Fatal("Extras closed before the map.")
		}
		maps := lgtmv1connect.NewArchitectureServiceClient(w.http, w.cfg.PublicURL)
		decide := func(part string, decision webv1.ImportDiscoveryDecision, key string) {
			t.Helper()
			_, err := maps.DecideImportDiscovery(t.Context(), projectRequest(&webv1.DecideImportDiscoveryRequest{ProjectId: project, Part: part, Decision: decision}, key))
			sqliteCheck(t, err)
		}
		decide("architecture", webv1.ImportDiscoveryDecision_IMPORT_DISCOVERY_DECISION_GO_ON, "without-map")
		var told int
		r.read(`SELECT (SELECT count(*) FROM agent_waiting_notices WHERE lead_id=$1 AND text LIKE '%without the architecture map%')
 + (SELECT count(*) FROM thread_items WHERE agent_id=$1 AND text LIKE '%without the architecture map%')`, []any{lead.GetStartAgent().AgentId}, &told)
		if told != 1 {
			t.Fatalf("The lead heard about the decision %d times.", told)
		}
		r.describe(nil)
		decide("architecture", webv1.ImportDiscoveryDecision_IMPORT_DISCOVERY_DECISION_RETRY, "retry")
		if state, detail := r.mapAgent(project); state != "working" {
			t.Fatalf("The retry ended as %q: %s", state, detail)
		}
		if start := r.start().GetStartAgent(); start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE {
			t.Fatalf("The retry started another agent: %v", start)
		}
		r.write("UPDATE import_discovery SET state='mapped' WHERE project_id=$1 AND part='architecture'", project)
		if reply := ask(); !strings.Contains(reply.GetRefusal().GetSentence(), "discovery part") {
			t.Fatalf("The lead asked before the explorers reported: %v", reply)
		}
		r.write("UPDATE import_discovery SET state='reported' WHERE project_id=$1 AND part<>'architecture'", project)
		if reply := ask(); !strings.Contains(reply.GetRefusal().GetSentence(), "inventory") {
			t.Fatalf("The lead asked without the inventory of the starting commit: %v", reply)
		}
		inventory(r.head)
		if reply := ask(); reply.GetAskOwner().GetRequestId() == "" {
			t.Fatalf("The lead cannot ask after the map: %v", reply)
		}
	})
}

// Discover ends each wait. The server keeps why an explorer did not start, takes the explorers that the
// lead left out as blocked at the end of its turn, and hands a retry back to the lead.
func TestImportDiscoveryEndsEachWait(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		r, repo := startImportRunner(t, w)
		project, lead := r.startImport(repo)
		// The account offers the policy model under its short name.
		if state, detail := r.mapAgent(project); state != "working" {
			t.Fatalf("The map ended as %q without an agent: %s", state, detail)
		}
		mapStart := r.start().GetStartAgent()
		if mapStart.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE || mapStart.GetModelId() != "opus" || mapStart.GetEffortId() != "high" ||
			mapStart.GetSignInId() != claudeAccount || mapStart.GetOwnerAccountRevision() != 8 || mapStart.GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
			t.Fatalf("The map got another agent: %v", mapStart)
		}
		start := lead.GetStartAgent()
		part := func(name string) (state, detail string, waived bool) {
			t.Helper()
			r.read("SELECT state,detail,waived FROM import_discovery WHERE project_id=$1 AND part=$2", []any{project, name}, &state, &detail, &waived)
			return state, detail, waived
		}
		explorer := func(name string, complexity linkv1.WorkerComplexity) *linkv1.CallToolResponse {
			t.Helper()
			return r.tool(lead, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: &linkv1.StartWorkerRequest{
				Role: linkv1.WorkerRole_WORKER_ROLE_EXPLORER, InLeadCheckout: true, ReadOnlyBoundary: true, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY.Enum(),
				DiscoveryPart: name, Complexity: complexity, Task: "Read the repository.", ComplexityReason: "It reads one part.",
			}}})
		}
		reply := explorer("tests", linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH)
		sentence := reply.GetRefusal().GetSentence()
		if state, detail, _ := part("tests"); sentence == "" || state != "pending" || detail != sentence {
			t.Fatalf("The start got %v, and the explorer is %q and says %q.", reply, state, detail)
		}
		r.event(&linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{AgentId: start.AgentId, StartId: lead.Id, RunId: r.machine.RunID, Turn: 1,
			Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ObservedSelection: &webv1.ModelObservedSelection{ResolutionId: start.GetLaunchPolicy().GetResolutionId(),
				Selection: start.GetLaunchPolicy().GetApprovedModel().GetModel(), Placement: start.GetLaunchPolicy().GetPlacement()}}}})
		if state, detail, _ := part("tests"); state != "blocked" || detail != sentence {
			t.Fatalf("After the turn the refused explorer is %q and says %q.", state, detail)
		}
		if state, detail, _ := part("products"); state != "blocked" || !strings.Contains(detail, "before it started this explorer") {
			t.Fatalf("After the turn the missing explorer is %q and says %q.", state, detail)
		}
		maps := lgtmv1connect.NewArchitectureServiceClient(w.http, w.cfg.PublicURL)
		decide := func(name string, decision webv1.ImportDiscoveryDecision) {
			t.Helper()
			_, err := maps.DecideImportDiscovery(t.Context(), projectRequest(&webv1.DecideImportDiscoveryRequest{ProjectId: project, Part: name, Decision: decision}, name))
			sqliteCheck(t, err)
		}
		decide("tests", webv1.ImportDiscoveryDecision_IMPORT_DISCOVERY_DECISION_RETRY)
		decide("products", webv1.ImportDiscoveryDecision_IMPORT_DISCOVERY_DECISION_GO_ON)
		if state, detail, _ := part("tests"); state != "pending" || detail != "" {
			t.Fatalf("The retry left the explorer %q with %q.", state, detail)
		}
		if state, detail, waived := part("products"); state != "blocked" || detail == "" || !waived {
			t.Fatalf("The explorer without a report is %q, says %q and waived is %t.", state, detail, waived)
		}
		for _, text := range []string{"%another try%", "%goes on without%"} {
			var told int
			r.read(`SELECT (SELECT count(*) FROM agent_waiting_notices WHERE lead_id=$1 AND text LIKE $2)+(SELECT count(*) FROM thread_items WHERE agent_id=$1 AND text LIKE $2)`,
				[]any{start.AgentId, text}, &told)
			if told != 1 {
				t.Errorf("The lead heard %q %d times.", text, told)
			}
		}
	})
}

// A part never waits for an explorer that works no longer. A stall settles it, the server settles the
// parts that nobody works on, and the owner's retry of a running explorer replaces that explorer.
func TestImportDiscoverySettlesItsExplorers(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		r, repo := startImportRunner(t, w)
		project, lead := r.startImport(repo)
		leadID := lead.GetStartAgent().AgentId
		part := func(name string) (state, detail, worker string) {
			t.Helper()
			r.read("SELECT state,detail,worker_id FROM import_discovery WHERE project_id=$1 AND part=$2", []any{project, name}, &state, &detail, &worker)
			return state, detail, worker
		}
		reaches := func(name, want, reason string) {
			t.Helper()
			deadline := time.Now().Add(testtime.Wait(t, 15*time.Second))
			for {
				state, detail, _ := part(name)
				if state == want && strings.Contains(detail, reason) {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("The explorer of %s is %q and says %q.", name, state, detail)
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
		explore := func(name string) string {
			t.Helper()
			r.write("UPDATE agents SET state='working',active_turn=last_turn WHERE id=$1", leadID)
			reply := r.tool(lead, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: &linkv1.StartWorkerRequest{
				Role: linkv1.WorkerRole_WORKER_ROLE_EXPLORER, InLeadCheckout: true, ReadOnlyBoundary: true, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY.Enum(),
				DiscoveryPart: name, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, Task: "Read the repository.", ComplexityReason: "It reads one part.", RequiredCapabilities: []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING},
			}}})
			worker := reply.GetStartWorker().GetWorkerId()
			if worker == "" {
				t.Fatalf("The explorer did not start: %v", reply)
			}
			r.started(r.next(func(c *linkv1.Command) bool { return c.GetStartAgent().GetAgentId() == worker }), nil)
			return worker
		}
		// The lead is idle, and nothing waits for it.
		rests := func() {
			t.Helper()
			r.write("DELETE FROM agent_waiting_notices WHERE lead_id=$1", leadID)
			r.write("UPDATE agents SET state='idle',active_turn=NULL WHERE id=$1", leadID)
		}

		first := explore("tests")
		notices := teams.NewNotices(new(agents.Service))
		notices.SetImportBoard(board.New(r.db, nil, workflow.NewService(r.db)))
		sqliteCheck(t, r.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return notices.WorkerChanged(ctx, tx, agents.WorkerChange{Kind: agents.WorkerStalled, WorkerID: first, LeadID: leadID, Turn: 1})
		}))
		reaches("tests", "interrupted", "gives no output")

		// A stalled explorer can be started again. The start stops the former one.
		second := explore("tests")
		if stop := r.next(func(c *linkv1.Command) bool { return c.GetStopAgent() != nil }); stop.GetStopAgent().GetAgentId() != first {
			t.Fatalf("The new explorer stopped %v, not %s.", stop, first)
		}

		// The owner replaces an explorer that still runs, and its report no longer counts.
		maps := lgtmv1connect.NewArchitectureServiceClient(w.http, w.cfg.PublicURL)
		for _, key := range []string{"replace", "replace-again"} {
			_, err := maps.DecideImportDiscovery(t.Context(), projectRequest(&webv1.DecideImportDiscoveryRequest{ProjectId: project, Part: "tests", Attempt: second,
				Decision: webv1.ImportDiscoveryDecision_IMPORT_DISCOVERY_DECISION_RETRY}, key))
			sqliteCheck(t, err)
		}
		reaches("tests", "pending", "")
		var told int
		r.read(`SELECT (SELECT count(*) FROM agent_waiting_notices WHERE lead_id=$1 AND text LIKE '%another try%')+(SELECT count(*) FROM thread_items WHERE agent_id=$1 AND text LIKE '%another try%')`, []any{leadID}, &told)
		if told != 1 {
			t.Errorf("The lead heard about the retry %d times.", told)
		}
		sqliteCheck(t, r.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return notices.WorkerChanged(ctx, tx, agents.WorkerChange{Kind: agents.WorkerTurnEnded, WorkerID: second, LeadID: leadID, Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED})
		}))
		reaches("tests", "pending", "")

		// While an explorer works, the parts that the lead has not started stay open for it.
		// The fixture leaves both replaced processes alive. Report room for the third.
		r.write("UPDATE link_connections SET resource_window=8,worker_cores=16,load_at=clock_timestamp(),cpu_percent=10,memory_percent=20,disk_pressure_percent=0 WHERE machine_id=$1", r.machine.ID)
		third := explore("tests")
		rests()
		sqliteCheck(t, teams.SettleDiscovery(t.Context(), r.db))
		reaches("products", "pending", "")
		// The explorer is gone without a word, as after a restart of the server.
		r.write("UPDATE agents SET state='stopped',active_turn=NULL WHERE id=$1", third)
		reaches("tests", "interrupted", "stopped before its report")
		reaches("products", "blocked", "ended its turn before it started this explorer")
	})
}
