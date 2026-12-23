package realserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestRestGapViewsBrowser builds the real stack and runs one browser spec. Starting the stack
// and its disposable database can take more than 20 seconds.
func TestRestGapViewsBrowser(t *testing.T) {
	// Serial. The browser fixture sets process environment variables.
	site := os.Getenv("LGTM_REAL_SERVER_SITE")
	if site == "" || os.Getenv("LGTM_TEST_POSTGRES") == "" {
		t.Skip("Build the website and provide LGTM_REAL_SERVER_SITE, then run inside deploy/test/with-postgres.sh.")
	}
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal("Could not find the repository root.")
	}
	s := startStack(t, buildTools(t, root), site, "rest-gap-views.spec.ts")
	s.prepareRestGapViews(t)
	s.runSpec(t, root, "src/client/ui/e2e/real-server/views/rest-gap-views.spec.ts")
}

// prepareRestGapViews gives the browser real checkouts and recorded rows in the disposable stack.
func (s *stack) prepareRestGapViews(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	env := s.server.Environment()
	secret, err := os.ReadFile(env["LGTM_POSTGRES_PASSWORD_FILE"])
	if err != nil {
		t.Fatal("Could not read the disposable database credential.")
	}
	dsn := url.URL{Scheme: "postgresql", User: url.UserPassword(env["LGTM_POSTGRES_USER"], strings.TrimSuffix(string(secret), "\n")),
		Host: net.JoinHostPort(env["LGTM_POSTGRES_HOST"], env["LGTM_POSTGRES_PORT"]), Path: "/" + env["LGTM_POSTGRES_DATABASE"], RawQuery: "sslmode=disable"}
	db, err := pgx.Connect(ctx, dsn.String())
	if err != nil {
		t.Fatal("Could not connect to the disposable database.")
	}
	defer db.Close(context.Background())

	var repository, main string
	err = db.QueryRow(ctx, `SELECT r.id, f.resolved_path FROM repositories r
JOIN repository_folders f ON f.repository_id = r.id WHERE f.machine_id = $1`, s.machineID).Scan(&repository, &main)
	if err != nil {
		t.Fatalf("Could not find the disposable repository: %v.", err)
	}
	req := connect.NewRequest(&webv1.CreateProjectRequest{RunnerId: s.machineID, RepositoryId: repository,
		Harness: "claude", Goal: "Show the recorded checkout work."})
	req.Header().Set("Lgtm-Request-Key", requestKey())
	created, err := s.projects.CreateProject(ctx, req)
	if err != nil {
		t.Fatalf("Could not create the project for the browser: %v.", err)
	}
	project, lead := created.Msg.GetProjectId(), created.Msg.GetLeadAgentId()
	var leadPath, branch string
	s.waitFor(t, "the project lead's checkout", func(ctx context.Context) bool {
		return db.QueryRow(ctx, `SELECT worktree_path, branch FROM agents
WHERE id = $1 AND worktree_path IS NOT NULL AND branch IS NOT NULL`, lead).Scan(&leadPath, &branch) == nil
	})
	write := func(dir, path, text string) {
		t.Helper()
		path = filepath.Join(dir, path)
		if os.MkdirAll(filepath.Dir(path), 0o700) != nil || os.WriteFile(path, []byte(text), 0o600) != nil {
			t.Fatalf("Could not write the disposable fixture file %s.", filepath.Base(path))
		}
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Could not prepare the disposable Git checkout: %v. %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(dir, subject string) string {
		git(dir, "add", ".")
		git(dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", subject)
		return git(dir, "rev-parse", "HEAD")
	}
	const worker = "views-worker"
	const sprint = "views-sprint"
	const handoff = "views-handoff"
	const workerBranch = "browser-worker-views"
	workerPath := filepath.Join(filepath.Dir(leadPath), worker)
	git(leadPath, "worktree", "add", "-b", workerBranch, workerPath)
	write(workerPath, "src/handoff.txt", "Contents of the recorded handoff.\n")
	hash := commit(workerPath, "Worker handoff commit")
	write(workerPath, "src/tracked", "fixture\nA local change in the worker checkout.\n")
	write(main, "design/main.pen", "{}\n")
	write(main, "design/empty.html", "<!doctype html><h1>Recorded empty state</h1>\n")
	write(main, "design/filled.html", "<!doctype html><h1>Recorded filled state</h1>\n")
	designHash := commit(main, "Record the screen states")
	record, err := proto.Marshal(&linkv1.RecordDesignRequest{File: "design/main.pen", Commit: designHash, Flows: []*linkv1.DesignFlowRecord{
		{Screen: "Inbox", State: "Empty", Path: "design/empty.html"}, {Screen: "Inbox", State: "Filled", Path: "design/filled.html"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	seed := func(statement string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, statement, args...); err != nil {
			t.Fatalf("Could not seed the recorded browser fixture: %v.", err)
		}
	}
	seed(`INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, last_turn,
    holds_folder, last_item_number, thread_revision, state_thread_revision, role, started_by_agent_id, task, branch, worktree_path)
VALUES ($1,$2,$3,'View worker','claude',1,'idle',1,false,1,1,1,'builder',$4,'Show checkout work',$5,$6)`,
		worker, project, s.machineID, lead, workerBranch, workerPath)
	seed(`INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank,
    depends_on, plan, workflow_sha256, last_task_number)
VALUES ($1,$2,$3,1,'View work','Show the handoff',1,'build',$4,1,'{}','',$5,2)`,
		sprint, project, repository, int32(webv1.SprintLane_SPRINT_LANE_IN_PROGRESS), make([]byte, 32))
	seed(`INSERT INTO tasks (id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when,
    points, complexity, state, outcome, commit, files_changed, handoff_note, added_by_owner, last_event_number)
VALUES ($1,$2,$3,1,'Deliver the file','Read the checkout',1,'{}','{}','',1,1,'queued',$4,$5,
    ARRAY['src/handoff.txt'],'Continue with the next file.',false,1)`,
		handoff, project, sprint, int32(webv1.TaskOutcome_TASK_OUTCOME_HANDOFF), hash)
	seed(`INSERT INTO task_events (task_id, number, kind, agent_id, by_owner, outcome, commit)
VALUES ($1,1,$2,$3,false,$4,$5)`, handoff, int32(webv1.TaskEventKind_TASK_EVENT_KIND_FINISHED), worker,
		int32(webv1.TaskOutcome_TASK_OUTCOME_HANDOFF), hash)
	seed(`INSERT INTO tasks (id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when,
    points, complexity, state, holder_agent_id, added_by_owner)
VALUES ('views-current',$1,$2,2,'Current checkout task','Read the work in progress',1,'{}','{}','',1,1,'claimed',$3,false)`,
		project, sprint, worker)
	seed(`INSERT INTO action_runs (id, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path,
    role, starter, state, ended_at)
VALUES ($1,$2,$3,'.github/workflows/full.yml','Browser full run',$4,$5,$6,$7,2,'owner',3,clock_timestamp())`,
		requestKey(), project, repository, git(leadPath, "rev-parse", "HEAD"), branch, s.machineID, leadPath)
	seed(`INSERT INTO usage_turns (agent_id, start_id, turn, machine_id, harness, project_id, repository_id, account_key,
    recorded_at, price_version, has_counts, tokens, priced_tokens)
VALUES ($1,'views-start',1,$2,'claude',$3,$4,'views-usage',clock_timestamp(),'fixture',true,12345,0)`,
		worker, s.machineID, project, repository)
	seed(`INSERT INTO design_file_revisions (repository_id, revision, agent_id, machine_id, checkout_path, record)
VALUES ($1,1,$2,$3,$4,$5)`, repository, lead, s.machineID, main, record)

	addresses, err := json.Marshal(map[string]string{"project": project, "repository": repository, "worker": worker, "lead": lead,
		"sprint": sprint, "handoff": handoff, "hash": hash})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_REST_GAP_VIEWS", string(addresses))
	t.Setenv("LGTM_REST_GAP_DISPLAY_SOCKET", restGapDisplaySocket(t))
}

// restGapDisplaySocket carries only the disposable server's loopback display ports across the
// browser's network namespace. The browser still visits the different origin from the frame URL.
func restGapDisplaySocket(t *testing.T) string {
	t.Helper()
	path := filepath.Join(privateFolder(t, "display"), "frame")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("Could not listen on the disposable display socket: %v.", err)
	}
	proxy := &httputil.ReverseProxy{Rewrite: func(req *httputil.ProxyRequest) {
		req.SetURL(&url.URL{Scheme: "http", Host: req.In.Host})
	}}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, port, err := net.SplitHostPort(r.Host)
		number, parseErr := strconv.Atoi(port)
		if err != nil || parseErr != nil || host != "127.0.0.1" || number < 8790 || number > 8809 || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	})
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return path
}
