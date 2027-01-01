package app

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
)

const importTestSuites = `{"suites":[
 {"key":"web","kind":"go","os":["linux"],"go":{"packages":["./web/..."]}},
 {"key":"api","kind":"go","os":["linux"],"go":{"packages":["./api/..."]}},
 {"key":"worker","kind":"go","os":["linux"],"go":{"packages":["./worker/..."]}}]}`

// importCheckouts plays the folder of the repository and the worktree of the import.
type importCheckouts struct {
	mu         sync.Mutex
	main, work *webv1.RepositoryInventory
	// site plays the application of the import. Without it no interface is captured.
	site *importSite
}

func newImportCheckouts(head string) *importCheckouts {
	suites := importTestSuites
	inventory := func(branch string) *webv1.RepositoryInventory {
		discovery := &webv1.ImportDiscovery{TestDefinitionSha256: fmt.Sprintf("%x", sha256.Sum256([]byte(suites)))}
		discovery.Assignments = []*webv1.ImportDiscoveryAssignment{
			{Part: "products", State: "reported"}, {Part: "dependencies", State: "reported"},
			{Part: "interface", State: "reported"}, {Part: "tests", State: "reported"},
			{Part: "architecture", State: "pending"},
		}
		for _, name := range []string{"web", "api", "worker"} {
			discovery.SuiteScopes = append(discovery.SuiteScopes, &webv1.ImportSuiteScope{Key: name, Packages: []*webv1.ImportPackageScope{{Owners: []string{name}}}})
		}
		return &webv1.RepositoryInventory{Head: head, Branch: branch, IsolatedSetup: true, LocalImportDelivery: true, TestDefinition: &suites, Discovery: discovery,
			SetupRead: webv1.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING, Components: []*webv1.ArchitectureComponent{
				{Name: "web", Screens: 66, Tests: 12, WorkspaceLockfiles: []string{"pnpm-lock.yaml"}, PackageManifests: []string{"web/ui/package.json"}}, {Name: "api", Tests: 8}, {Name: "worker", Tests: 4}, {Name: "legacy", Tests: 2}}}
	}
	c := &importCheckouts{main: inventory("main"), work: inventory(importdestination.Branch)}
	// The lead committed its guide.
	c.work.Head, c.work.RepositoryGuide = strings.Repeat("b", 40), "Start the site with go run ./web."
	return c
}

func (c *importCheckouts) answer(call *linkv1.MachineCall, reply *linkv1.CallReply) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if setup := call.GetCommitSetup(); setup != nil {
		commit := setup.LocalImportCommit
		if setup.LocalTargetBranch != "" {
			c.main.Head = commit
		} else {
			commit = strings.Repeat("c", 40)
			c.work.SetupRead, c.work.Source, c.work.Summary = webv1.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID, setup.Head, setup.Summary
			c.work.Head, c.work.OutstandingParts = commit, setup.DeferredParts
			c.work.Design, c.work.Screens, c.work.AssetIndex = setup.Design, setup.Screens, setup.AssetIndex
		}
		reply.Result = &linkv1.CallReply_CommitSetup{CommitSetup: &linkv1.GitCommitReply{Commit: commit}}
		return
	}
	inventory := c.main
	if call.GetCheckoutPath() == "/work/import" {
		inventory = c.work
	}
	reply.Result = &linkv1.CallReply_RepositoryScan{RepositoryScan: proto.CloneOf(inventory)}
}

// wholeImport takes an import through its stages. The owner and the lead use the calls of the server.
// The test stands in for the agents of the map and the parts, for the reviewer and for the test machines.
type wholeImport struct {
	*importRunner
	repo          *webv1.Repository
	project       string
	lead          *linkv1.Command
	requests      lgtmv1connect.RequestServiceClient
	work          lgtmv1connect.WorkServiceClient
	maps          lgtmv1connect.ArchitectureServiceClient
	resourceUsage string
	keys          int
}

func startWholeImport(t *testing.T, w wholeServer) *wholeImport {
	t.Helper()
	r, repo := startImportRunner(t, w, func(r *importRunner) { r.checkouts = newImportCheckouts(r.head) })
	return &wholeImport{importRunner: r, repo: repo,
		requests: lgtmv1connect.NewRequestServiceClient(w.http, w.cfg.PublicURL),
		work:     lgtmv1connect.NewWorkServiceClient(w.http, w.cfg.PublicURL),
		maps:     lgtmv1connect.NewArchitectureServiceClient(w.http, w.cfg.PublicURL)}
}

func (i *wholeImport) key() string {
	i.keys++
	return fmt.Sprintf("import-%d", i.keys)
}

func (i *wholeImport) call(call *linkv1.CallToolRequest) *linkv1.CallToolResponse {
	i.t.Helper()
	reply := i.tool(i.lead, call)
	if refusal := reply.GetRefusal(); refusal != nil {
		i.t.Fatalf("%T was refused: %s", call.Tool, refusal.Sentence)
	}
	return reply
}

func (i *wholeImport) decideMap(decision webv1.ImportDiscoveryDecision) {
	i.t.Helper()
	_, err := i.maps.DecideImportDiscovery(i.t.Context(), projectRequest(&webv1.DecideImportDiscoveryRequest{ProjectId: i.project, Part: "architecture", Decision: decision}, i.key()))
	sqliteCheck(i.t, err)
}

// ask sends a question of the lead and answers it as the owner.
func (i *wholeImport) ask(question *linkv1.AskOwnerRequest, options ...uint32) {
	i.t.Helper()
	id := i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_AskOwner{AskOwner: question}}).GetAskOwner().GetRequestId()
	_, err := i.requests.AnswerRequest(i.t.Context(), projectRequest(&webv1.AnswerRequestRequest{RequestId: id, Answer: &webv1.AnswerRequestRequest_Answers{
		Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Options: options}}}}}, i.key()))
	sqliteCheck(i.t, err)
}

func (i *wholeImport) extras(ui webv1.ImportExtraChoice_Timing, reconsider bool) *webv1.ImportExtras {
	i.t.Helper()
	saved, err := i.finishExtras(ui, reconsider)
	sqliteCheck(i.t, err)
	return saved
}

func (i *wholeImport) finishExtras(ui webv1.ImportExtraChoice_Timing, reconsider bool) (*webv1.ImportExtras, error) {
	i.t.Helper()
	const tests, now = webv1.ImportPart_IMPORT_PART_TESTS, webv1.ImportExtraChoice_TIMING_NOW
	shown, err := i.requests.GetImportExtrasInventory(i.t.Context(), connect.NewRequest(&webv1.GetImportExtrasInventoryRequest{ProjectId: i.project}))
	sqliteCheck(i.t, err)
	reply, err := i.requests.FinishImportExtras(i.t.Context(), projectRequest(&webv1.FinishImportExtrasRequest{ProjectId: i.project, ReconsiderPreviews: reconsider, TestDefinitionSha256: shown.Msg.TestDefinitionSha256,
		Extras: &webv1.ImportExtras{ResourceUsage: i.resourceUsage, Cells: []*webv1.ImportExtraChoice{{Component: "web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE, Timing: ui},
			{Component: "web", Part: tests, Timing: now}, {Component: "api", Part: tests, Timing: now}, {Component: "worker", Part: tests, Timing: now}}}}, i.key()))
	if err != nil {
		return nil, err
	}
	return reply.Msg.Extras, nil
}

// The options of the question about the previews.
const (
	preparePreviews = 0
	skipPreviews    = 2
)

// products settles the discovery and the choice of the products. The map is settled before.
func (i *wholeImport) products() {
	i.t.Helper()
	i.write("UPDATE import_discovery SET state='reported' WHERE project_id=$1 AND part<>'architecture'", i.project)
	product := func(label string, paths ...string) *linkv1.QuestionOption {
		return &linkv1.QuestionOption{Label: label, Description: "It has a build.", ComponentPaths: paths}
	}
	i.ask(&linkv1.AskOwnerRequest{Question: "Which products are active?", ImportChoice: "products",
		Options: []*linkv1.QuestionOption{product("Site", "web"), product("Services", "api", "worker"), product("Legacy", "legacy")}}, 0, 1)
}

// define takes the import from its discovery to the confirmed scope.
func (i *wholeImport) define(previews uint32) {
	i.t.Helper()
	i.products()
	if saved := i.extras(webv1.ImportExtraChoice_TIMING_NOW, false); !slices.Equal(slices.Sorted(slices.Values(saved.Suites)), []string{"api", "web", "worker"}) {
		i.t.Fatalf("The import holds the suites %v.", saved.Suites)
	}
	i.ask(&linkv1.AskOwnerRequest{Question: "May Studio start the site?", ImportChoice: "environment"}, previews)
}

// confirm sends the final draft of the lead.
func (i *wholeImport) confirm(work []*linkv1.StatementSpec) *linkv1.WriteEndResultResult {
	i.t.Helper()
	return i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_WriteEndResult{WriteEndResult: &linkv1.WriteEndResultRequest{
		Statements: work, ImportScopeReady: true, NextSteps: proto.String("Write the guide and record the tests.")}}}).GetWriteEndResult()
}

// delivers is a statement that delivers the guide, the tests of the chosen components and the named interfaces.
func (i *wholeImport) delivers(text string, interfaces ...string) *linkv1.StatementSpec {
	scope := &linkv1.StatementScope{Guide: true}
	for _, name := range allSuites {
		scope.Cells = append(scope.Cells, &linkv1.StatementCell{Component: name, Part: webv1.ImportPart_IMPORT_PART_TESTS})
	}
	for _, name := range interfaces {
		scope.Cells = append(scope.Cells, &linkv1.StatementCell{Component: name, Part: webv1.ImportPart_IMPORT_PART_INTERFACE})
	}
	return &linkv1.StatementSpec{Number: proto.Uint32(1), Text: text, Scope: scope}
}

// approved confirms a final draft that lies inside the saved Extras. The work starts without the owner.
func (i *wholeImport) approved(work ...*linkv1.StatementSpec) {
	i.t.Helper()
	if draft := i.confirm(work); !draft.ApprovedByExtras {
		i.t.Fatalf("The saved Extras left %q to the owner.", draft.OwnerDecides)
	}
	i.stage("import")
}

// decided confirms a final draft that reaches outside the saved Extras. The owner approves it by hand.
func (i *wholeImport) decided(work ...*linkv1.StatementSpec) {
	i.t.Helper()
	draft := i.confirm(work)
	if draft.ApprovedByExtras || len(draft.OwnerDecides) == 0 {
		i.t.Fatalf("The saved Extras gave %v.", draft)
	}
	i.stage("define")
	_, err := i.work.AgreeEndResult(i.t.Context(), projectRequest(&webv1.AgreeEndResultRequest{ProjectId: i.project, Revision: draft.Revision}, i.key()))
	sqliteCheck(i.t, err)
	i.stage("import")
}

// build ends the approved work. The team submitted the guide and the three suites ran once.
func (i *wholeImport) build() {
	i.t.Helper()
	i.guided()
	i.tested()
}

// guided ends the first deliverable, which is the guide.
func (i *wholeImport) guided() {
	i.t.Helper()
	var sprint string
	i.read("SELECT id FROM sprints WHERE project_id=$1 AND number=1", []any{i.project}, &sprint)
	i.write("INSERT INTO sprint_outputs(sprint_id,number,phase_id,text,by_owner,gate_overridden) VALUES($1,1,'collect','The guide names the entry point.',false,false)", sprint)
	i.write("UPDATE sprints SET phase_id='done',lane=$2 WHERE id=$1", sprint, int32(webv1.SprintLane_SPRINT_LANE_DONE))
}

// tested records one run of the three suites.
func (i *wholeImport) tested() {
	i.t.Helper()
	var repository string
	i.read("SELECT repository_id FROM projects WHERE id=$1", []any{i.project}, &repository)
	run, digest := projectTestID(i.t), sha256.Sum256([]byte(importTestSuites))
	i.write(`INSERT INTO test_runs(id,repository_id,project_id,class,scope,commit,tree_id,with_changes,source_bytes,source_sha256,definition,definition_sha256,definition_differs,state,finished_at,test_files)
 VALUES ($1,$2,$3,'check',2,$4,$4,false,1,$5,$6,$5,false,'passed',$7,'{"web":{"web/web_test.go":["TestWeb"]},"api":{"api/api_test.go":["TestApi"]},"worker":{"worker/worker_test.go":["TestWorker"]}}')`,
		run, repository, i.project, i.head, digest[:], importTestSuites, time.Now())
	for at, suite := range []string{"web", "api", "worker"} {
		i.write("INSERT INTO test_legs(run_id,suite_key,os,position,state,test_budget_ms,items) VALUES ($1,$2,'linux',$3,'passed',20000,1)", run, suite, at)
		i.write("INSERT INTO test_results(run_id,suite_key,os,item,job_id,machine_id,outcome,duration_ms,budget_ms) VALUES ($1,$2,'linux',$3,'','',1,5,20000)", run, suite, "Test"+strings.ToUpper(suite[:1])+suite[1:])
	}
	i.write("UPDATE import_options SET run_id=$2 WHERE project_id=$1", i.project, run)
}

// deliver verifies the import and merges it into the local base.
func (i *wholeImport) reviewAndDeliver() {
	i.reviewAccount()
	i.t.Helper()
	i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MoveProject{MoveProject: &linkv1.MoveProjectRequest{ToPhaseId: "delivery", Output: "The guide is complete."}}})
	i.answerCandidateReview()
	i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MoveProject{MoveProject: &linkv1.MoveProjectRequest{ToPhaseId: "delivery", Output: "Check the reviewed candidate."}}})
}

func (i *wholeImport) deliver() {
	i.t.Helper()
	i.reviewAndDeliver()
	i.stage("handover")
	i.checkouts.mu.Lock()
	defer i.checkouts.mu.Unlock()
	if i.checkouts.main.Head != i.checkouts.work.Head {
		i.t.Fatal("The base does not hold the import.")
	}
}

func (i *wholeImport) stage(want string) {
	i.t.Helper()
	var phase string
	i.read("SELECT phase_id FROM project_stages WHERE project_id=$1", []any{i.project}, &phase)
	if phase != want {
		i.t.Fatalf("The import is in %s, not in %s.", phase, want)
	}
}

// open checks what End import still names. It returns the confirmation of that list.
func (i *wholeImport) open(architecture, delivery bool, interfaces, tests []string, assignments int) string {
	i.t.Helper()
	reply, err := i.work.EndImport(i.t.Context(), projectRequest(&webv1.EndImportRequest{ProjectId: i.project}, i.key()))
	sqliteCheck(i.t, err)
	got := reply.Msg
	if got.Architecture != architecture || got.Delivery != delivery || !slices.Equal(got.Interfaces, interfaces) || !slices.Equal(got.Tests, tests) || len(got.Assignments) != assignments {
		i.t.Fatalf("End import names %v.", got)
	}
	return got.Confirmation
}

func (i *wholeImport) finish() *linkv1.CallToolResponse {
	i.t.Helper()
	return i.tool(i.lead, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_FinishImport{FinishImport: &linkv1.FinishImportRequest{SessionReport: "The import has its guide."}}})
}

// refused checks that the lead cannot end the import on its own.
func (i *wholeImport) refused() {
	i.t.Helper()
	if sentence := i.finish().GetRefusal().GetSentence(); !strings.Contains(sentence, "Only the owner can end an unfinished import.") {
		i.t.Fatalf("The lead ended an unfinished import: %q", sentence)
	}
	i.status(webv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS)
}

// end confirms End import and lets the lead write its report.
func (i *wholeImport) end(confirmation string) {
	i.t.Helper()
	_, err := i.work.EndImport(i.t.Context(), projectRequest(&webv1.EndImportRequest{ProjectId: i.project, Confirmation: confirmation}, i.key()))
	sqliteCheck(i.t, err)
	if refusal := i.finish().GetRefusal(); refusal != nil {
		i.t.Fatalf("The lead cannot report an import that the owner ended: %s", refusal.Sentence)
	}
}

func (i *wholeImport) status(want webv1.ImportStatus) *linkv1.ImportRemainder {
	i.t.Helper()
	var status int32
	var data []byte
	i.read("SELECT import_status,import_session FROM projects WHERE id=$1", []any{i.project}, &status, &data)
	if webv1.ImportStatus(status) != want {
		i.t.Fatalf("The import is %s, not %s.", webv1.ImportStatus(status), want)
	}
	session := new(linkv1.ImportSession)
	sqliteCheck(i.t, proto.Unmarshal(data, session))
	return session.GetRemaining()
}

// mapped starts the import and stands in for the agent that writes the map.
func (i *wholeImport) mapped() {
	i.t.Helper()
	i.project, i.lead = i.startImport(i.repo)
	if state, detail := i.mapAgent(i.project); state != "working" {
		i.t.Fatalf("The map ended as %q: %s", state, detail)
	}
	i.write("UPDATE import_discovery SET state='mapped' WHERE project_id=$1 AND part='architecture'", i.project)
}

// withoutMap starts the import with an account that cannot start the agent of the map.
func (i *wholeImport) withoutMap() {
	i.t.Helper()
	i.describe(func(d *webv1.HarnessDescription) { d.Levels = d.Levels[1:] })
	i.project, i.lead = i.startImport(i.repo)
	if state, detail := i.mapAgent(i.project); state != "partial" {
		i.t.Fatalf("The map is %q and says %q.", state, detail)
	}
	i.describe(nil)
}

var (
	allSuites = []string{"web", "api", "worker"}
	webOnly   = []string{"web"}
)

// A whole import. The owner refuses the previews of 66 screens and moves them to later. The saved
// Extras approve the rest. After the work and the delivery nothing is open, and the lead completes the import.
func TestWholeImport(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.mapped()
		i.define(skipPreviews)
		i.open(false, true, webOnly, allSuites, 0)
		i.extras(webv1.ImportExtraChoice_TIMING_AS_YOU_GO, true)
		i.open(false, true, nil, allSuites, 0)
		i.approved(i.delivers("The guide describes the repository."))
		i.open(false, true, nil, allSuites, 1)
		i.build()
		i.open(false, true, nil, nil, 1)
		i.refused()
		i.deliver()
		i.open(false, false, nil, nil, 0)
		if refusal := i.finish().GetRefusal(); refusal != nil {
			t.Fatalf("The lead cannot complete the import: %s", refusal.Sentence)
		}
		if left := i.status(webv1.ImportStatus_IMPORT_STATUS_COMPLETE); left.GetArchitecture() || left.GetDelivery() || len(left.GetCells()) > 0 {
			t.Fatalf("The complete import leaves %v.", left)
		}
	})
}

// The owner keeps the refusal of the previews. The interface stays open, so only the owner can end the
// import, and it is Partial. The later decision about the interface completes it.
func TestImportEndsWithRefusedPreviews(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.mapped()
		i.define(skipPreviews)
		// The approval opens nothing that the text asks for. Each permission is checked where the work happens.
		i.approved(i.delivers("The guide describes the repository. Install the packages, start the site, run every suite and merge the branch.", "web"))
		for want, call := range map[string]*linkv1.CallToolRequest{
			"has not authorized preview launches": {Tool: &linkv1.CallToolRequest_StartImportPreview{StartImportPreview: &linkv1.StartImportPreviewRequest{Name: "Site", Command: "npm run dev", Port: 4173, Component: "web"}}},
			"project":                             {Tool: &linkv1.CallToolRequest_MergeProject{MergeProject: &linkv1.MergeProjectRequest{ProjectId: i.project}}},
		} {
			if sentence := i.tool(i.lead, call).GetRefusal().GetSentence(); !strings.Contains(sentence, want) {
				t.Fatalf("%T gave %q.", call.Tool, sentence)
			}
		}
		i.build()
		i.deliver()
		confirmation := i.open(false, false, webOnly, nil, 0)
		i.refused()
		i.end(confirmation)
		if left := i.status(webv1.ImportStatus_IMPORT_STATUS_PARTIAL); left.GetArchitecture() || left.GetDelivery() || len(left.GetCells()) != 1 || left.Cells[0].Component != "web" {
			t.Fatalf("The partial import leaves %v.", left)
		}
		i.extras(webv1.ImportExtraChoice_TIMING_AS_YOU_GO, true)
		if left := i.status(webv1.ImportStatus_IMPORT_STATUS_COMPLETE); len(left.GetCells()) > 0 {
			t.Fatalf("The complete import leaves %v.", left)
		}
	})
}

// An import that goes on without its map delivers the rest and never counts as complete.
func TestImportEndsWithoutItsMap(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.withoutMap()
		i.decideMap(webv1.ImportDiscoveryDecision_IMPORT_DISCOVERY_DECISION_GO_ON)
		i.define(skipPreviews)
		i.extras(webv1.ImportExtraChoice_TIMING_AS_YOU_GO, true)
		// The owner chose no tests of the legacy product, so their documentation waits for the owner.
		legacy := i.delivers("The guide describes the repository and the tests of the legacy product.")
		legacy.Scope.Cells = append(legacy.Scope.Cells, &linkv1.StatementCell{Component: "legacy", Part: webv1.ImportPart_IMPORT_PART_TESTS})
		i.decided(legacy)
		i.build()
		i.deliver()
		confirmation := i.open(true, false, nil, nil, 0)
		i.refused()
		i.end(confirmation)
		if left := i.status(webv1.ImportStatus_IMPORT_STATUS_PARTIAL); !left.GetArchitecture() || left.GetDelivery() || len(left.GetCells()) > 0 {
			t.Fatalf("The partial import leaves %v.", left)
		}
	})
}

// The owner can leave during the discovery and before the approval. A map that the owner retried belongs
// to the import like its first map, so an end and a stop each cancel it.
func TestImportEndsBeforeItsWork(t *testing.T) {
	t.Parallel()
	again := map[string]func(*wholeImport){
		"try again": func(i *wholeImport) { i.decideMap(webv1.ImportDiscoveryDecision_IMPORT_DISCOVERY_DECISION_RETRY) },
		"retry on the map": func(i *wholeImport) {
			var harness, account, model, effort string
			i.read(`SELECT j.harness,j.sign_in_id,j.model_id,j.effort_id FROM architecture_jobs j JOIN import_discovery d ON d.job_id=j.id WHERE d.project_id=$1`,
				[]any{i.project}, &harness, &account, &model, &effort)
			_, err := i.maps.StartArchitectureAnalysis(i.t.Context(), projectRequest(&webv1.StartArchitectureAnalysisRequest{RepositoryId: i.repo.Id,
				Checkout: &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: i.repo.Folders[0].Id}}, UseAgent: true, Retry: true,
				Harness: harness, SignInId: account, ModelId: model, EffortId: effort}, i.key()))
			sqliteCheck(i.t, err)
		},
	}
	leave := map[string]func(*wholeImport){
		"end": func(i *wholeImport) {
			i.end(i.open(true, true, nil, nil, 0))
			if left := i.status(webv1.ImportStatus_IMPORT_STATUS_PARTIAL); !left.GetArchitecture() || !left.GetDelivery() {
				i.t.Fatalf("The partial import leaves %v.", left)
			}
		},
		"stop": func(i *wholeImport) {
			agents := lgtmv1connect.NewAgentServiceClient(i.f.http, i.f.cfg.PublicURL)
			_, err := agents.StopAgent(i.t.Context(), projectRequest(&webv1.StopAgentRequest{AgentId: i.lead.GetStartAgent().AgentId}, i.key()))
			sqliteCheck(i.t, err)
		},
	}
	for _, test := range []struct{ again, leave string }{{"try again", "end"}, {"try again", "stop"}, {"retry on the map", "stop"}} {
		t.Run(test.again+", then "+test.leave, func(t *testing.T) {
			t.Parallel()
			wholeServers(t, func(t *testing.T, w wholeServer) {
				i := startWholeImport(t, w)
				i.withoutMap()
				again[test.again](i)
				if state, detail := i.mapAgent(i.project); state != "working" {
					t.Fatalf("The retry ended as %q: %s", state, detail)
				}
				var job, owner string
				i.read(`SELECT j.id,j.import_project FROM import_discovery d JOIN architecture_jobs j ON j.id=d.job_id WHERE d.project_id=$1 AND d.part='architecture'`, []any{i.project}, &job, &owner)
				if owner != i.project {
					t.Fatalf("The retried map belongs to %q.", owner)
				}
				leave[test.leave](i)
				var state int32
				i.read("SELECT state FROM architecture_jobs WHERE id=$1", []any{job}, &state)
				if webv1.ArchitectureJobState(state) == webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING {
					t.Fatal("The map runs on after the import.")
				}
			})
		})
	}
	t.Run("before the approval", func(t *testing.T) {
		t.Parallel()
		wholeServers(t, func(t *testing.T, w wholeServer) {
			i := startWholeImport(t, w)
			i.mapped()
			i.define(skipPreviews)
			confirmation := i.open(false, true, webOnly, allSuites, 0)
			i.refused()
			// A decision changes the list, so its earlier confirmation ends nothing.
			i.extras(webv1.ImportExtraChoice_TIMING_AS_YOU_GO, true)
			if _, err := i.work.EndImport(t.Context(), projectRequest(&webv1.EndImportRequest{ProjectId: i.project, Confirmation: confirmation}, i.key())); err == nil {
				t.Fatal("The confirmation of another list ended the import.")
			}
			i.end(i.open(false, true, nil, allSuites, 0))
			if left := i.status(webv1.ImportStatus_IMPORT_STATUS_PARTIAL); left.GetArchitecture() || !left.GetDelivery() || len(left.GetCells()) != 3 {
				t.Fatalf("The partial import leaves %v.", left)
			}
		})
	})
}
