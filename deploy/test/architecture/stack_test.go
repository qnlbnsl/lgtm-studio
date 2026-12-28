package architecture

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	_ "modernc.org/sqlite"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const (
	password    = "architecture end to end password"
	machineName = "Architecture machine"
	// settle bounds each wait of the set-up. The host may be loaded by other tests.
	settle = 90 * time.Second
)

// realGit is the Git program of the host. gitLog receives one line for each Git command that any
// part of the test process starts, so a test can count the commands of the scanner.
var realGit, gitLog string

// hostEnvironment is the environment before the test moved the home folder. Only the programs
// that the test itself starts to build or to drive a browser get it.
var hostEnvironment []string

func TestMain(m *testing.M) {
	flag.Parse()
	os.Exit(run(m))
}

// run moves the home folder of the test process into a temporary folder, so that neither the
// server nor the runner nor Git can read or write a real installation, and puts a recording Git
// first on the search path.
func run(m *testing.M) int {
	hostEnvironment = os.Environ()
	git, err := exec.LookPath("git")
	if err != nil {
		fmt.Fprintln(os.Stderr, "The Architecture end-to-end tests need Git.")
		return 1
	}
	realGit = git
	base, err := os.MkdirTemp("", "lgtm-architecture-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "Could not create the temporary folder of the tests.")
		return 1
	}
	defer os.RemoveAll(base)
	bin, home := filepath.Join(base, "bin"), filepath.Join(base, "home")
	gitLog = filepath.Join(base, "git.log")
	wrapper := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + gitLog + "'\nexec '" + realGit + "' \"$@\"\n"
	if os.Mkdir(bin, 0o700) != nil || os.Mkdir(home, 0o700) != nil || os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0o700) != nil {
		fmt.Fprintln(os.Stderr, "Could not prepare the temporary folder of the tests.")
		return 1
	}
	for name, value := range map[string]string{
		"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"),
		"XDG_DATA_HOME": filepath.Join(home, ".local", "share"), "XDG_STATE_HOME": filepath.Join(home, ".local", "state"),
		"PATH": bin + string(os.PathListSeparator) + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM": "1",
	} {
		_ = os.Setenv(name, value)
	}
	return m.Run()
}

// scannerCommands counts the Git commands of the Architecture scanner so far, in the record of
// the test process.
func scannerCommands(t *testing.T) int {
	t.Helper()
	return countScanner(t, gitLog)
}

// stack is one server in the local profile and one approved runner.
type stack struct {
	server     *servertest.Server
	arch       lgtmv1connect.ArchitectureServiceClient
	files      lgtmv1connect.FileServiceClient
	page       lgtmv1connect.RunnerServiceClient
	projects   lgtmv1connect.ProjectServiceClient
	machineID  string
	clientOpts runnertest.Options
	stopRunner func()
	logs       []string
}

func startStack(t *testing.T) *stack {
	t.Helper()
	return startStackIn(t, true, 0)
}

// startStackIn starts the server in the local profile, as the desktop does, or else in the
// dedicated profile with a disposable PostgreSQL and vault, as a separate server of Connect does.
// The dedicated profile enrolls the runner with a token of the Machines page.
func startStackIn(t *testing.T, local bool, probeTTL time.Duration) *stack {
	t.Helper()
	logs := privateFolder(t)
	serverLog := openLog(t, filepath.Join(logs, "server.log"))
	runnerLog := openLog(t, filepath.Join(logs, "runner.log"))
	s := &stack{logs: []string{serverLog.Name(), runnerLog.Name()}}
	opts := servertest.Options{Local: local, Password: password, Log: serverLog}
	opts.Limits.ArchitectureProbeTTL = probeTTL
	s.server = servertest.Start(t, opts)
	s.page = s.server.Clients(t)
	signedIn := *s.server.HTTPClient
	signedIn.Timeout = 0
	s.connect(&signedIn)

	home := privateFolder(t)
	for _, dir := range []string{"bin", "repositories"} {
		if os.Mkdir(filepath.Join(home, dir), 0o700) != nil {
			t.Fatal("Could not create a folder of the runner's home.")
		}
	}
	s.clientOpts = runnertest.Options{
		StateDir: filepath.Join(home, "state"),
		Version:  "0.0.0-architecture",
		Stderr:   runnerLog,
		Getenv: func(name string) string {
			switch name {
			case "HOME":
				return home
			case "PATH":
				return filepath.Join(home, "bin")
			}
			return ""
		},
		ReconnectDelays: []time.Duration{100 * time.Millisecond, 400 * time.Millisecond, 1500 * time.Millisecond},
	}
	joining, cancel := context.WithTimeout(t.Context(), settle)
	err := runnertest.Join(joining, s.clientOpts, s.server.URL, s.joinToken(t, local))
	cancel()
	if err != nil {
		s.showLogs(t)
		t.Fatalf("The runner did not join the server: %v.", err)
	}
	s.machineID = readMachineID(t, s.clientOpts.StateDir)
	settings, _ := json.Marshal(map[string]any{"version": 1, "repositories_folder": filepath.Join(home, "repositories"), "agent_limit": 4})
	if os.WriteFile(filepath.Join(s.clientOpts.StateDir, "settings.json"), settings, 0o600) != nil {
		t.Fatal("Could not write the runner's settings.")
	}
	if _, err := s.page.ApproveRunner(t.Context(), connect.NewRequest(&webv1.ApproveRunnerRequest{Id: s.machineID, Name: machineName})); err != nil {
		t.Fatalf("The server did not approve the machine: %v.", err)
	}
	s.runRunner(t)
	s.waitOnline(t, true)
	return s
}

// joinToken is the local join token of the desktop, or a token of the Machines page.
func (s *stack) joinToken(t *testing.T, local bool) string {
	t.Helper()
	if local {
		return s.server.LocalJoinToken(t)
	}
	token, err := s.page.CreateRunnerToken(t.Context(), connect.NewRequest(&webv1.CreateRunnerTokenRequest{}))
	if err != nil || token.Msg.GetToken() == "" {
		t.Fatalf("Could not issue an enrollment token: %v.", err)
	}
	return token.Msg.GetToken()
}

// connect makes the website's runners of the services that the tests call.
func (s *stack) connect(client *http.Client) {
	s.arch = lgtmv1connect.NewArchitectureServiceClient(client, s.server.URL)
	s.files = lgtmv1connect.NewFileServiceClient(client, s.server.URL)
	s.projects = lgtmv1connect.NewProjectServiceClient(client, s.server.URL)
}

// privateFolder makes a temporary folder that only this user can enter. The runner refuses a state
// folder below a folder that a group can write, and the folders of t.TempDir follow the umask.
func privateFolder(t *testing.T) string {
	t.Helper()
	created, err := os.MkdirTemp("", "a")
	if err != nil {
		t.Fatal("Could not create a temporary folder.")
	}
	t.Cleanup(func() { _ = os.RemoveAll(created) })
	resolved, err := filepath.EvalSymlinks(created)
	if err != nil {
		t.Fatal("Could not resolve a temporary folder.")
	}
	return resolved
}

func openLog(t *testing.T, path string) *os.File {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal("Could not open a log file of the stack.")
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func readMachineID(t *testing.T, stateDir string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(stateDir, "identity.json"))
	var identity struct {
		MachineID string `json:"machineId"`
	}
	if err != nil || json.Unmarshal(body, &identity) != nil || identity.MachineID == "" {
		t.Fatal("Could not read the machine's identity.")
	}
	return identity.MachineID
}

// runRunner runs the runner until stopRunner is called or the test ends.
func (s *stack) runRunner(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	done := make(chan int, 1)
	go func() { done <- runnertest.Run(ctx, s.clientOpts) }()
	stopped := false
	s.stopRunner = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case <-done:
		case <-time.After(settle):
			t.Error("The runner did not stop.")
		}
	}
	t.Cleanup(func() {
		s.stopRunner()
		if runnertest.EndAgents(s.clientOpts.StateDir) != 0 {
			t.Error("Could not end the agents that the runner left in keepers.")
		}
	})
}

// waitOnline waits until the server shows the machine online, or offline.
func (s *stack) waitOnline(t *testing.T, online bool) {
	t.Helper()
	s.waitFor(t, fmt.Sprintf("the machine to be online=%v", online), func(ctx context.Context) bool {
		watch, err := s.page.WatchRunners(ctx, connect.NewRequest(&webv1.WatchRunnersRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		return watch.Receive() && slices.ContainsFunc(watch.Msg().GetAll().GetRunners(), func(client *webv1.Runner) bool {
			return client.GetId() == s.machineID && (client.GetState() == webv1.RunnerState_RUNNER_STATE_ONLINE) == online
		})
	})
}

// waitFor polls a condition with a fresh context for each attempt.
func (s *stack) waitFor(t *testing.T, what string, condition func(context.Context) bool) {
	t.Helper()
	deadline := time.Now().Add(settle)
	for {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		ok := condition(ctx)
		cancel()
		if ok {
			return
		}
		if time.Now().After(deadline) || t.Context().Err() != nil {
			s.showLogs(t)
			t.Fatalf("Timed out waiting for %s.", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// showLogs writes the end of each log of the stack into the test's output.
func (s *stack) showLogs(t *testing.T) {
	t.Helper()
	for _, path := range s.logs {
		body, _ := os.ReadFile(path)
		lines := strings.Split(strings.TrimSpace(string(body)), "\n")
		t.Logf("The last lines of %s:\n%s", filepath.Base(path), strings.Join(lines[max(0, len(lines)-40):], "\n"))
	}
}

// logLines returns the lines of a log of the stack that hold a text.
func (s *stack) logLines(index int, text string) []string {
	body, _ := os.ReadFile(s.logs[index])
	var found []string
	for _, line := range strings.Split(string(body), "\n") {
		if strings.Contains(line, text) {
			found = append(found, line)
		}
	}
	return found
}

// requestKey is a fresh request key in the shape of a UUID of version 7.
func requestKey() string {
	var id [16]byte
	binary.BigEndian.PutUint64(id[:8], uint64(time.Now().UnixMilli())<<16)
	_, _ = rand.Read(id[6:])
	id[6] = 0x70 | id[6]&0x0f
	id[8] = 0x80 | id[8]&0x3f
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func keyed[T any](msg *T, key string) *connect.Request[T] {
	request := connect.NewRequest(msg)
	request.Header().Set("Lgtm-Request-Key", key)
	return request
}

// git runs the real Git in a folder with an identity given on the command line and no settings of
// the host.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)
	cmd := exec.CommandContext(t.Context(), realGit, full...)
	cmd.Dir = dir
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "HOME=" + privateFolder(t), "PATH=" + filepath.Dir(realGit)}
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed: %v. %s", strings.Join(args, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

// repository is one repository of the server with its one checkout on the machine.
type repository struct {
	id, folderID, checkout string
}

func (r repository) ref() *webv1.CheckoutRef {
	return &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: r.folderID}}
}

// addRepository adds a Git checkout of the machine as a repository.
func (s *stack) addRepository(t *testing.T, checkout string) repository {
	t.Helper()
	added := repository{checkout: checkout}
	s.waitFor(t, "the machine to add the repository", func(ctx context.Context) bool {
		reply, err := s.projects.AddRepository(ctx, keyed(&webv1.AddRepositoryRequest{RunnerId: s.machineID, Path: checkout}, requestKey()))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetRepository().GetId() == "" || len(reply.Msg.GetRepository().GetFolders()) != 1 {
			t.Fatalf("The server refused the repository (%s: %v).", connect.CodeOf(err), err)
		}
		added.id, added.folderID = reply.Msg.GetRepository().GetId(), reply.Msg.GetRepository().GetFolders()[0].GetId()
		return true
	})
	return added
}

// copyTree copies the regular files of a folder.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatalf("Could not copy %s: %v.", from, err)
	}
}

// state reads the Architecture state of a repository as the first message of a watch gives it.
func (s *stack) state(t *testing.T, repositoryID string) *webv1.ArchitectureState {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	watch, err := s.arch.WatchArchitecture(ctx, connect.NewRequest(&webv1.WatchArchitectureRequest{RepositoryId: repositoryID}))
	if err != nil || !watch.Receive() {
		s.showLogs(t)
		t.Fatalf("The Architecture watch gave no first message: %v %v.", err, watchErr(watch))
	}
	defer watch.Close()
	all := watch.Msg().GetAll()
	if all == nil {
		t.Fatal("The first message of the Architecture watch is not the whole list.")
	}
	for _, state := range all.GetStates() {
		if state.GetRepositoryId() != repositoryID {
			t.Fatalf("The watch of repository %s holds the state of repository %s.", repositoryID, state.GetRepositoryId())
		}
	}
	if len(all.GetStates()) == 0 {
		return &webv1.ArchitectureState{RepositoryId: repositoryID}
	}
	return all.GetStates()[0]
}

func watchErr(watch *connect.ServerStreamForClient[webv1.WatchArchitectureResponse]) error {
	if watch == nil {
		return nil
	}
	return watch.Err()
}

// follow keeps one watch open and returns the first state that the condition accepts, with every
// stage and count that the watch showed on the way.
func (s *stack) follow(t *testing.T, repositoryID string, limit time.Duration, accept func(*webv1.ArchitectureState) bool) (*webv1.ArchitectureState, []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	var seen []string
	note := func(state *webv1.ArchitectureState) {
		job := state.GetJob()
		if job == nil {
			return
		}
		line := fmt.Sprintf("%s/%s", strings.TrimPrefix(job.GetState().String(), "ARCHITECTURE_JOB_STATE_"), strings.TrimPrefix(job.GetStage().String(), "ARCHITECTURE_JOB_STAGE_"))
		if len(seen) == 0 || seen[len(seen)-1] != line {
			seen = append(seen, line)
		}
	}
	for ctx.Err() == nil {
		watch, err := s.arch.WatchArchitecture(ctx, connect.NewRequest(&webv1.WatchArchitectureRequest{RepositoryId: repositoryID}))
		if err != nil {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		for watch.Receive() {
			var state *webv1.ArchitectureState
			switch change := watch.Msg().GetChange().(type) {
			case *webv1.WatchArchitectureResponse_All:
				state = &webv1.ArchitectureState{RepositoryId: repositoryID}
				if len(change.All.GetStates()) > 0 {
					state = change.All.GetStates()[0]
				}
			case *webv1.WatchArchitectureResponse_Saved:
				state = change.Saved
			default:
				continue
			}
			note(state)
			if accept(state) {
				_ = watch.Close()
				return state, seen
			}
		}
		_ = watch.Close()
		// The stream ended, for example because the server restarted. Open it again.
		time.Sleep(200 * time.Millisecond)
	}
	s.showLogs(t)
	t.Fatalf("The Architecture watch did not reach the awaited state within %s. Seen: %v.", limit, seen)
	return nil, nil
}

func jobIs(states ...webv1.ArchitectureJobState) func(*webv1.ArchitectureState) bool {
	return func(state *webv1.ArchitectureState) bool { return slices.Contains(states, state.GetJob().GetState()) }
}

// start starts an analysis without the agent.
func (s *stack) start(t *testing.T, r repository, refresh bool, key string) *webv1.StartArchitectureAnalysisResponse {
	t.Helper()
	reply, err := s.arch.StartArchitectureAnalysis(t.Context(), keyed(&webv1.StartArchitectureAnalysisRequest{
		RepositoryId: r.id, Checkout: r.ref(), Refresh: refresh,
	}, key))
	if err != nil {
		s.showLogs(t)
		t.Fatalf("The server refused the start (%s: %v).", connect.CodeOf(err), err)
	}
	return reply.Msg
}

// rows counts the rows of a table of the server's database, which the test opens for reading only.
func (s *stack) rows(t *testing.T, query string, args ...any) int {
	t.Helper()
	path := filepath.Join(s.server.Environment()["LGTM_DATA_FOLDER"], "studio.sqlite")
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("Could not open the server's database for reading: %v.", err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&count); err != nil {
		t.Fatalf("Could not count with %q: %v.", query, err)
	}
	return count
}

func (s *stack) graph(t *testing.T, repositoryID, graphID string) *webv1.ArchitectureGraph {
	t.Helper()
	reply, err := s.arch.GetArchitectureGraph(t.Context(), connect.NewRequest(&webv1.GetArchitectureGraphRequest{RepositoryId: repositoryID, GraphId: graphID}))
	if err != nil {
		s.showLogs(t)
		t.Fatalf("GetArchitectureGraph failed (%s: %v).", connect.CodeOf(err), err)
	}
	return reply.Msg.GetGraph()
}

func (s *stack) board(t *testing.T, graphID, itemID string, page uint32) *webv1.ArchitectureBoard {
	t.Helper()
	reply, err := s.arch.GetArchitectureBoard(t.Context(), connect.NewRequest(&webv1.GetArchitectureBoardRequest{GraphId: graphID, ItemId: itemID, Page: page}))
	if err != nil {
		t.Fatalf("GetArchitectureBoard of %q failed (%s: %v).", itemID, connect.CodeOf(err), err)
	}
	return reply.Msg.GetBoard()
}

func (s *stack) item(t *testing.T, graphID, itemID string) *webv1.ArchitectureItem {
	t.Helper()
	reply, err := s.arch.GetArchitectureItem(t.Context(), connect.NewRequest(&webv1.GetArchitectureItemRequest{GraphId: graphID, ItemId: itemID}))
	if err != nil {
		t.Fatalf("GetArchitectureItem of %q failed (%s: %v).", itemID, connect.CodeOf(err), err)
	}
	return reply.Msg.GetItem()
}

func (s *stack) search(t *testing.T, graphID, query string, kinds ...webv1.ArchitectureItemKind) []*webv1.ArchitectureHit {
	t.Helper()
	reply, err := s.arch.SearchArchitecture(t.Context(), connect.NewRequest(&webv1.SearchArchitectureRequest{GraphId: graphID, Query: query, Kinds: kinds}))
	if err != nil {
		t.Fatalf("SearchArchitecture of %q failed (%s: %v).", query, connect.CodeOf(err), err)
	}
	return reply.Msg.GetHits()
}

// export reads one export of a graph to its end.
func (s *stack) export(t *testing.T, graphID string, format webv1.ArchitectureExportFormat) (data []byte, name, media string) {
	t.Helper()
	stream, err := s.arch.ExportArchitecture(t.Context(), connect.NewRequest(&webv1.ExportArchitectureRequest{GraphId: graphID, Format: format}))
	if err != nil {
		t.Fatalf("ExportArchitecture failed (%s: %v).", connect.CodeOf(err), err)
	}
	defer stream.Close()
	for stream.Receive() {
		data = append(data, stream.Msg().GetData()...)
		if stream.Msg().GetFileName() != "" {
			name, media = stream.Msg().GetFileName(), stream.Msg().GetMediaType()
		}
	}
	if stream.Err() != nil {
		t.Fatalf("The export ended with an error (%s: %v).", connect.CodeOf(stream.Err()), stream.Err())
	}
	return data, name, media
}

// cardLine is one card as a line of the test's output.
func cardLine(card *webv1.ArchitectureCard) string {
	kind := strings.TrimPrefix(card.GetKind().String(), "ARCHITECTURE_ITEM_KIND_")
	line := fmt.Sprintf("%s %q [%s", card.GetId(), card.GetLabel(), kind)
	if card.GetAreaKind() != 0 {
		line += " " + strings.TrimPrefix(card.GetAreaKind().String(), "ARCHITECTURE_AREA_KIND_")
	}
	if card.GetProcess() != "" {
		line += ", process " + card.GetProcess()
	}
	return line + fmt.Sprintf(", %d files, %d children]", card.GetFiles(), card.GetChildren())
}

// boardText is a board as lines of the test's output.
func boardText(board *webv1.ArchitectureBoard) string {
	var b strings.Builder
	fmt.Fprintf(&b, "focus %s, page %d of %d, %d more cards\n", cardLine(board.GetFocus()), board.GetPage()+1, board.GetPages(), board.GetMoreCards())
	for _, card := range board.GetCards() {
		fmt.Fprintf(&b, "  inside  %s\n", cardLine(card))
	}
	for _, card := range board.GetUsedBy() {
		fmt.Fprintf(&b, "  used by %s\n", cardLine(card))
	}
	for _, card := range board.GetUses() {
		fmt.Fprintf(&b, "  uses    %s\n", cardLine(card))
	}
	for _, link := range board.GetLinks() {
		crossing := ""
		if link.GetCrossesProcess() {
			crossing = ", crosses a process boundary"
		}
		fmt.Fprintf(&b, "  link    %s -> %s: %s (%s%s)\n", link.GetFrom(), link.GetTo(), link.GetLabel(), strings.TrimPrefix(link.GetBasis().String(), "ARCHITECTURE_BASIS_"), crossing)
	}
	return b.String()
}

// flowText is a flow or a traced path as lines of the test's output.
func flowText(flow *webv1.ArchitectureFlow) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%q, %d steps\n", flow.GetTitle(), len(flow.GetSteps()))
	for i, step := range flow.GetSteps() {
		crossing := ""
		if step.GetCrossesProcess() {
			crossing = " CROSSES"
		}
		evidence := ""
		if len(step.GetEvidence()) > 0 {
			evidence = fmt.Sprintf(" at %s:%d", step.GetEvidence()[0].GetPath(), step.GetEvidence()[0].GetLine())
		}
		fmt.Fprintf(&b, "  %d. %s %q [%s] by %s%s%s\n", i+1, step.GetItemId(), step.GetLabel(), step.GetProcess(),
			strings.TrimPrefix(step.GetLinkKind().String(), "ARCHITECTURE_LINK_KIND_"), crossing, evidence)
	}
	return b.String()
}
