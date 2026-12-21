package linktest

// Stack item 8 of the plan go-s5-stack-checks drives the exact candidate through its
// deployed proxy. The private launcher deploy/test/checks-s5.sh <candidate-commit> opens a
// stack that it owns, names it in the environment and runs TestSprintFiveDeployed against it.
// The website calls, the watches and the link of every fixture machine pass through the
// stack's own web server. The machines are the real client with the scripted agent.

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/client/clienttest"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

const (
	// The launcher exports these four names to the test. The origin and the commit are
	// the names that the cutover test reads too.
	deployedRecordVariable  = "LGTM_S5_OWNERSHIP_RECORD"
	deployedRestartVariable = "LGTM_S5_RESTART"
	// The launcher also names the website over HTTPS and the copy of the web server's root
	// certificate that deploy/up.sh made in the state folder.
	deployedHTTPSOriginVariable = "LGTM_S5_HTTPS_ORIGIN"
	deployedHTTPSRootVariable   = "LGTM_S5_HTTPS_ROOT"
	deployedHTTPSDefaultPort    = 8788
	deployedHTTPSRootName       = "web-root.crt"
	deployedPlainCookie         = "lgtm_session"
	deployedSecureCookie        = "__Host-lgtm_session"

	deployedWebsiteRevision = 1
	deployedProduct         = "lgtm-studio"
	deployedNoSession       = "Sign in to continue."
	deployedReservedPort    = 8787

	deployedRepositoryName = "deployed-lead"
	deployedGoal           = "deployed first goal"
	deployedFirstPiece     = "The first piece of the deployed answer."
	deployedSecondPiece    = " The second piece of the deployed answer."
	deployedAnswer         = deployedFirstPiece + deployedSecondPiece
)

var (
	deployedOriginPattern      = regexp.MustCompile(`^http://127\.0\.0\.1:([0-9]{1,5})$`)
	deployedHTTPSOriginPattern = regexp.MustCompile(`^https://127\.0\.0\.1:([0-9]{1,5})$`)
)

// TestSprintFiveDeployed is the full private smoke of the exact candidate. Outside the
// launcher's driver it skips at its one marked line. Inside the driver it never skips.
func TestSprintFiveDeployed(t *testing.T) {
	// Serial. The cases restart the same deployed stack.
	stack := openDeployedStack(t)
	// One real client helper and one scripted agent serve every machine of the run, so
	// both digest controls name the same local executable.
	tools := itemSevenTools(t, "", nil)
	t.Run("HTTPS", func(t *testing.T) {
		// Serial. The cases restart the same deployed stack.
		testDeployedHTTPS(t, stack)
	})
	t.Run("Lead", func(t *testing.T) {
		// Serial. The cases restart the same deployed stack.
		testDeployedLead(t, stack, tools)
	})
	t.Run("AdapterDigest", func(t *testing.T) {
		// Serial. The cases restart the same deployed stack.
		testDeployedAdapterDigest(t, stack, tools)
	})
}

// deployedStack is the launcher's owned stack, reached only through its loopback proxy.
type deployedStack struct {
	origin  string
	restart string
	// page, projects and agents make unary calls with the signed-in session.
	page     lgtmv1connect.ClientServiceClient
	projects lgtmv1connect.ProjectServiceClient
	agents   lgtmv1connect.AgentServiceClient
	session  lgtmv1connect.SessionServiceClient
	// The watch clients share the session but have no whole-request time limit.
	watchProjects lgtmv1connect.ProjectServiceClient
	watchAgents   lgtmv1connect.AgentServiceClient
	watchPage     lgtmv1connect.ClientServiceClient
	// anonymous carries no cookie.
	anonymous *http.Client
}

func deployedTransport(t *testing.T) *http.Transport {
	t.Helper()
	// The owned stack is on loopback. No proxy from the environment may sit in between.
	transport := &http.Transport{Proxy: nil}
	t.Cleanup(transport.CloseIdleConnections)
	return transport
}

// openDeployedStack checks the driver's names, the ownership record and the candidate,
// then signs in to the owned website.
func openDeployedStack(t *testing.T) *deployedStack {
	t.Helper()
	origin, record := os.Getenv(cutoverOriginVariable), os.Getenv(deployedRecordVariable)
	if origin == "" && record == "" {
		t.Skip("Runs only inside deploy/test/checks-s5.sh <candidate-commit>, which names its owned stack and ownership record.")
	}
	match := deployedOriginPattern.FindStringSubmatch(origin)
	if match == nil {
		t.Fatal("The driver did not name the owned stack by a loopback origin.")
	}
	if port, err := strconv.Atoi(match[1]); err != nil || port < 1 || port > 65535 || port == deployedReservedPort {
		t.Fatal("The owned stack's port is not a private loopback port.")
	}
	requireDeployedOwnedFile(t, record, "ownership record", false)
	restart := os.Getenv(deployedRestartVariable)
	requireDeployedOwnedFile(t, restart, "restart script", true)
	if filepath.Dir(restart) != filepath.Dir(record) {
		t.Fatal("The restart script does not belong to the fixture of the ownership record.")
	}
	body, err := os.ReadFile(record)
	if err != nil || !slices.ContainsFunc(strings.Split(string(body), "\n"), func(line string) bool {
		return strings.HasPrefix(line, "container ")
	}) {
		t.Fatal("The ownership record lists no container of the owned stack.")
	}
	commit := os.Getenv(cutoverCommitVariable)
	if !cutoverCommitPattern.MatchString(commit) || deployedCheckoutHead(t) != commit {
		t.Fatal("The test does not run in the exact candidate that the driver named.")
	}
	password := os.Getenv(cutoverPassword)
	if password == "" {
		t.Fatal("The driver did not pass the owned website's password.")
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal("Could not create the cookie jar of the website client.")
	}
	unary := &http.Client{Jar: jar, Timeout: 35 * time.Second, Transport: deployedTransport(t)}
	watch := &http.Client{Jar: jar, Transport: deployedTransport(t)}
	stack := &deployedStack{
		origin: origin, restart: restart,
		page:          lgtmv1connect.NewClientServiceClient(unary, origin),
		projects:      lgtmv1connect.NewProjectServiceClient(unary, origin),
		agents:        lgtmv1connect.NewAgentServiceClient(unary, origin),
		session:       lgtmv1connect.NewSessionServiceClient(unary, origin),
		watchProjects: lgtmv1connect.NewProjectServiceClient(watch, origin),
		watchAgents:   lgtmv1connect.NewAgentServiceClient(watch, origin),
		watchPage:     lgtmv1connect.NewClientServiceClient(watch, origin),
		anonymous:     &http.Client{Timeout: 15 * time.Second, Transport: deployedTransport(t)},
	}
	res, err := stack.session.SignIn(t.Context(), connect.NewRequest(&webv1.SignInRequest{Password: password}))
	if err != nil || res.Msg.GetResult() != webv1.SignInResult_SIGN_IN_RESULT_SIGNED_IN {
		t.Fatal("Could not sign in to the website of the owned stack.")
	}
	return stack
}

// requireDeployedOwnedFile accepts only a regular file of this user that others cannot change.
func requireDeployedOwnedFile(t *testing.T, path, what string, executable bool) {
	t.Helper()
	info, err := os.Lstat(path)
	if path == "" || !filepath.IsAbs(path) || err != nil || !info.Mode().IsRegular() {
		t.Fatalf("The driver's %s is not a regular file.", what)
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != os.Geteuid() || info.Mode().Perm()&0o022 != 0 ||
		(executable && info.Mode().Perm()&0o100 == 0) {
		t.Fatalf("The driver's %s is not private to this user.", what)
	}
}

// deployedCheckoutHead reads the commit of the checkout the test binary was built from.
func deployedCheckoutHead(t *testing.T) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", "-c", "core.hooksPath=/dev/null", "rev-parse", "--verify", "HEAD")
	cmd.Dir = ".."
	// The candidate's own Git directory decides. No Git setting of the caller reaches it.
	cmd.Env = fixtureGitEnv()
	out, err := cmd.Output()
	if err != nil {
		t.Fatal("Could not read the commit of the candidate checkout.")
	}
	return strings.TrimSpace(string(out))
}

// deployedMachine is one enrolled fixture machine. Its link passes through a loopback relay
// and the wire observer to the owned proxy.
type deployedMachine struct {
	wire    *itemSevenWire
	relay   *relay
	opts    clienttest.Options
	runner  itemSevenRunner
	id      string
	root    string
	scripts string
	markers string
	run     *runningClient

	mu       sync.Mutex
	legs     []*relayLeg
	arrivals chan *relayLeg
}

// newDeployedMachine enrolls a fresh machine with a fresh token, approves it through the
// proxy and starts the real client. describe supplies the description scenario.
func newDeployedMachine(t *testing.T, stack *deployedStack, tools itemSevenRunner, digest [32]byte, name string,
	describe func(marker func(string) string) []byte,
) *deployedMachine {
	t.Helper()
	m := &deployedMachine{wire: new(itemSevenWire), arrivals: make(chan *relayLeg, 64)}
	m.relay = startRelayWithControls(t, m.wire.client(t, stack.origin), relayControls{})
	m.collectLegs(t)
	m.opts = newClient(t, new(diagnostics))
	installVersionProbe(t, &m.opts)
	home := m.opts.Getenv("HOME")
	m.root = filepath.Join(home, "repositories")
	m.scripts = filepath.Join(home, "scripts")
	m.markers = filepath.Join(home, "markers")
	for _, dir := range []string{m.root, m.scripts, m.markers} {
		if os.Mkdir(dir, 0o700) != nil {
			t.Fatal("Could not create a private fixture folder.")
		}
	}
	if writeLifecycleFile(filepath.Join(m.scripts, "describe.json"), describe(m.marker)) != nil {
		t.Fatal("Could not write the description scenario.")
	}
	m.id = join(t, stack.page, m.opts, m.relay.address)
	writeItemSevenSettings(t, m.opts.StateDir, m.root, 4)
	m.runner = tools
	m.runner.ScriptDirectory = m.scripts
	m.runner.AdapterSHA256 = digest
	attachSprintFiveRunner(&m.opts, m.runner)
	approve(t, stack.page, m.id, name)
	m.run = startClient(t, m.opts)
	return m
}

func (m *deployedMachine) marker(name string) string {
	return filepath.Join(m.markers, name)
}

func (m *deployedMachine) collectLegs(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case leg := <-m.relay.legs:
				m.mu.Lock()
				m.legs = append(m.legs, leg)
				m.mu.Unlock()
				select {
				case m.arrivals <- leg:
				default:
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

// nextWelcomed waits for the next leg that the server welcomes. A leg that ends without
// a Welcome, as while the server restarts, is passed over.
func (m *deployedMachine) nextWelcomed(t *testing.T, within time.Duration, what string) *relayLeg {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		var leg *relayLeg
		select {
		case leg = <-m.arrivals:
		case <-time.After(time.Until(deadline)):
			t.Fatalf("Timed out waiting for %s.", what)
		}
		var ended bool
		waitFor(t, 30*time.Second, "the next leg's Welcome or end", func() bool {
			select {
			case <-leg.done:
				ended = true
			default:
			}
			return ended || leg.observe().welcomed
		})
		if leg.observe().welcomed {
			return leg
		}
	}
	t.Fatalf("Timed out waiting for %s.", what)
	return nil
}

// requireWelcome checks an authenticated revision 5 Open and Welcome for this machine.
func (m *deployedMachine) requireWelcome(t *testing.T, leg *relayLeg, what string) legObservation {
	t.Helper()
	trace := leg.observe()
	if !trace.welcomed || trace.proofs != 1 || trace.hello.machineID != m.id || trace.hello.revision != cutoverRevision ||
		leg.observeSprintFive().welcomeRevision != cutoverRevision {
		t.Fatalf("The %s was not an authenticated revision 5 Open and Welcome for the fixture machine.", what)
	}
	return trace
}

// requireFreshInventory requires Facts, HarnessesFound and AgentStarts as the three events
// directly above the Hello's retained cutoff, all acknowledged, and returns the AgentStarts.
func (m *deployedMachine) requireFreshInventory(t *testing.T, leg *relayLeg, what string) sprintFiveRelayReport {
	t.Helper()
	after := leg.observe().lastEventNumber
	var inventory sprintFiveRelayReport
	waitFor(t, 30*time.Second, "the fresh AgentStarts inventory of "+what, func() bool {
		for _, report := range sprintFiveReportsAtStage(leg, "forwarded") {
			if report.kind == "agent_starts" && report.number > after {
				inventory = report
				return true
			}
		}
		return false
	})
	trace := leg.observe()
	position := slices.Index(trace.events, after+1)
	if inventory.number != after+3 || position < 0 || len(trace.events) < position+3 ||
		!slices.Equal(trace.events[position:position+3], sequenceRange(after+1, after+3)) ||
		!slices.Equal(trace.reports[position:position+3], []reportDelivery{{facts: true}, {harnesses: true}, {}}) {
		t.Fatalf("Above number %d the %s did not carry Facts, HarnessesFound and AgentStarts in order.", after, what)
	}
	waitForDeployedAck(t, leg, inventory.number, what)
	return inventory
}

func waitForDeployedAck(t *testing.T, leg *relayLeg, number uint64, what string) {
	t.Helper()
	waitFor(t, 20*time.Second, "the acknowledgement of the reports of "+what, func() bool {
		return slices.ContainsFunc(leg.observe().acks, func(through uint64) bool { return through >= number })
	})
}

// forwarded lists the reports of one kind for an agent that the relay forwarded on any leg.
func (m *deployedMachine) forwarded(kind, agentID string) []sprintFiveRelayReport {
	m.mu.Lock()
	legs := slices.Clone(m.legs)
	m.mu.Unlock()
	var reports []sprintFiveRelayReport
	for _, leg := range legs {
		for _, report := range sprintFiveReportsAtStage(leg, "forwarded") {
			if report.kind == kind && report.agentID == agentID {
				reports = append(reports, report)
			}
		}
	}
	return reports
}

// deployedWatches are the protected collection watches through the proxy.
type deployedWatches struct {
	repositories *itemSevenWatch[*webv1.Repository]
	projects     *itemSevenWatch[*webv1.Project]
	agents       *itemSevenWatch[*webv1.Agent]
	choices      *itemSevenWatch[*webv1.HarnessChoice]
	machines     *itemSevenWatch[*webv1.Client]
}

func openDeployedWatches(t *testing.T, stack *deployedStack) *deployedWatches {
	t.Helper()
	w := new(deployedWatches)
	w.repositories = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchRepositoriesResponse], error) {
			return stack.watchProjects.WatchRepositories(ctx, connect.NewRequest(&webv1.WatchRepositoriesRequest{}))
		},
		func(r *webv1.WatchRepositoriesResponse) ([]*webv1.Repository, *webv1.Repository, string, bool) {
			return r.GetAll().GetRepositories(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.Repository).GetId)
	w.projects = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchProjectsResponse], error) {
			return stack.watchProjects.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
		},
		func(r *webv1.WatchProjectsResponse) ([]*webv1.Project, *webv1.Project, string, bool) {
			return r.GetAll().GetProjects(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.Project).GetId)
	w.agents = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchAgentsResponse], error) {
			return stack.watchAgents.WatchAgents(ctx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
		},
		func(r *webv1.WatchAgentsResponse) ([]*webv1.Agent, *webv1.Agent, string, bool) {
			return r.GetAll().GetAgents(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.Agent).GetId)
	w.choices = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchHarnessChoicesResponse], error) {
			return stack.watchAgents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		},
		func(r *webv1.WatchHarnessChoicesResponse) ([]*webv1.HarnessChoice, *webv1.HarnessChoice, string, bool) {
			return r.GetAll().GetChoices(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.HarnessChoice).GetId)
	w.machines = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchClientsResponse], error) {
			return stack.watchPage.WatchClients(ctx, connect.NewRequest(&webv1.WatchClientsRequest{}))
		},
		func(r *webv1.WatchClientsResponse) ([]*webv1.Client, *webv1.Client, string, bool) {
			return r.GetAll().GetClients(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.Client).GetId)
	return w
}

func usableChoiceOf(machineID string) func(*webv1.HarnessChoice) bool {
	return func(choice *webv1.HarnessChoice) bool {
		return choice.GetClientId() == machineID && choice.GetHarness() == "claude" && choice.GetDescription().GetSignedIn()
	}
}

// deployedThread is one open WatchThread stream through the proxy. It records the joined
// agent text after every message so that each growth step stays visible.
type deployedThread struct {
	mu      sync.Mutex
	items   map[uint64]*webv1.ThreadItem
	history []string
	ended   bool
}

func openDeployedThread(t *testing.T, stack *deployedStack, agentID string) *deployedThread {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	w := &deployedThread{items: make(map[uint64]*webv1.ThreadItem)}
	done := make(chan struct{})
	// The stream opens on the reader. A proxy that holds the response would otherwise hold the
	// test before the growth assertion can fail.
	go func() {
		defer close(done)
		defer func() {
			w.mu.Lock()
			w.ended = true
			w.mu.Unlock()
		}()
		stream, err := stack.watchAgents.WatchThread(ctx, connect.NewRequest(&webv1.WatchThreadRequest{AgentId: agentID}))
		if err != nil {
			return
		}
		defer stream.Close()
		for stream.Receive() {
			msg := stream.Msg()
			w.mu.Lock()
			switch {
			case msg.GetAll() != nil:
				w.items = make(map[uint64]*webv1.ThreadItem)
				for _, item := range msg.GetAll().GetItems() {
					w.items[item.GetNumber()] = item
				}
			case msg.GetSaved() != nil:
				w.items[msg.GetSaved().GetNumber()] = msg.GetSaved()
			case msg.GetRemovedId() != "":
				if number, err := strconv.ParseUint(msg.GetRemovedId(), 10, 64); err == nil {
					delete(w.items, number)
				}
			}
			w.history = append(w.history, sprintFiveJoinedText(w.agentItems()))
			w.mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return w
}

// agentItems lists the agent items in number order. The caller holds the lock.
func (w *deployedThread) agentItems() []*webv1.ThreadItem {
	items := make([]*webv1.ThreadItem, 0, len(w.items))
	for _, item := range w.items {
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b *webv1.ThreadItem) int { return int(a.GetNumber()) - int(b.GetNumber()) })
	return sprintFiveAgentItems(items, 0)
}

// waitText waits for the open stream to show exactly this agent text.
func (w *deployedThread) waitText(t *testing.T, text, failure string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	ticks := time.NewTicker(25 * time.Millisecond)
	defer ticks.Stop()
	for {
		w.mu.Lock()
		seen, ended := slices.Contains(w.history, text), w.ended
		w.mu.Unlock()
		if seen {
			return
		}
		if ended {
			t.Fatalf("%s The open thread watch ended first.", failure)
		}
		select {
		case <-ticks.C:
		case <-ctx.Done():
			t.Fatal(failure)
		}
	}
}

// readDeployedThread reads one fresh thread window through the proxy.
func readDeployedThread(t *testing.T, stack *deployedStack, agentID string) []*webv1.ThreadItem {
	t.Helper()
	var items []*webv1.ThreadItem
	waitFor(t, 45*time.Second, "a fresh thread window of the lead through the proxy", func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		watch, err := stack.watchAgents.WatchThread(ctx, connect.NewRequest(&webv1.WatchThreadRequest{AgentId: agentID}))
		if err != nil {
			return false
		}
		defer watch.Close()
		if !watch.Receive() || watch.Msg().GetAll() == nil {
			return false
		}
		items = watch.Msg().GetAll().GetItems()
		return true
	})
	return items
}

// deployedStartScenario opens the session in the exact checkout, reads the goal, writes the
// first piece of its answer, waits for its release, writes the second piece, ends the turn
// and stays alive until its group is stopped.
func deployedStartScenario(start *linkv1.StartAgent, marker func(string) string) []byte {
	session := itemSevenSmallSession()
	mode := itemSevenPermissionMode(start.GetPermissionLevel())
	model, effort := session.models[0].id, session.efforts[0].id
	script := new(itemSevenScript)
	script.expect("initialize", nil)
	script.reply(map[string]any{"protocolVersion": 1, "agentInfo": map[string]string{"version": session.version}})
	script.expect("session/new", sprintFiveSessionNew(start.GetResolvedPath(), start))
	script.reply(map[string]any{"sessionId": itemSevenSessionID, "configOptions": session.config(session.modes[0].id, model, effort, session.efforts)})
	set := func(configID, value string) {
		script.expect("session/set_config_option", map[string]string{"sessionId": itemSevenSessionID, "configId": configID, "value": value})
	}
	set("mode", mode)
	script.reply(map[string]any{"configOptions": session.config(mode, model, effort, session.efforts)})
	if start.ModelId != nil {
		model = start.GetModelId()
		set("model", model)
		script.reply(map[string]any{"configOptions": session.config(mode, model, effort, session.efforts)})
	}
	if start.EffortId != nil {
		effort = start.GetEffortId()
		set("effort", effort)
		script.reply(map[string]any{"configOptions": session.config(mode, model, effort, session.efforts)})
	}
	script.expect("session/prompt", map[string]any{"sessionId": itemSevenSessionID,
		"prompt": []map[string]string{{"type": "text", "text": start.GetGoal()}}})
	script.step("mark_file", marker("goal-read"))
	lifecycleText(script, deployedFirstPiece)
	script.step("mark_file", marker("first-written"))
	script.step("wait_file", marker("release-second"))
	lifecycleText(script, deployedSecondPiece)
	script.reply(map[string]string{"stopReason": "end_turn"})
	script.step("mark_file", marker("turn-finished"))
	// No step writes this marker, so the lead stays until its group ends.
	script.step("wait_file", marker("never"))
	return script.encode()
}

// deployedDescribeScenario marks its own launch, then marks the end of initialization and the
// opened session while it offers the small session's choices.
func deployedDescribeScenario(marker func(string) string) []byte {
	session := itemSevenSmallSession()
	var script itemSevenScript
	script.step("mark_file", marker("launched"))
	script.expect("initialize", nil)
	script.reply(map[string]any{"protocolVersion": 1, "agentInfo": map[string]string{"version": session.version}})
	script.step("mark_file", marker("initialized"))
	script.expect("session/new", nil)
	script.reply(map[string]any{"sessionId": itemSevenDescribeID,
		"configOptions": session.config(session.modes[0].id, session.models[0].id, session.efforts[0].id, session.efforts)})
	script.step("mark_file", marker("session-open"))
	for _, model := range session.models[1:] {
		script.expect("session/set_config_option", map[string]string{"sessionId": itemSevenDescribeID, "configId": "model", "value": model.id})
		script.reply(map[string]any{"configOptions": session.config(session.modes[0].id, model.id, "", nil)})
	}
	script.step("wait_file", marker("never"))
	return script.encode()
}

func waitDeployedFile(t *testing.T, path, what string) {
	t.Helper()
	waitFor(t, 45*time.Second, what, func() bool { return deployedFileExists(path) })
}

func deployedFileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func testDeployedLead(t *testing.T, stack *deployedStack, tools itemSevenRunner) {
	// Discovery on the owned proxy, before any session.
	anonymous := lgtmv1connect.NewSessionServiceClient(stack.anonymous, stack.origin)
	server, err := anonymous.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil {
		t.Fatalf("The owned proxy did not answer GetServer (%s).", connect.CodeOf(err))
	}
	if msg := server.Msg; msg.GetProduct() != deployedProduct || msg.GetContract() != deployedWebsiteRevision ||
		msg.GetSample() || msg.GetSignedIn() {
		t.Fatal("GetServer on the owned proxy did not describe a real, signed-out lgtm-studio server at website revision 1.")
	}
	services := server.Msg.GetServices()
	if !slices.Contains(services, lgtmv1connect.ProjectServiceName) || !slices.Contains(services, lgtmv1connect.AgentServiceName) {
		t.Fatalf("The owned proxy advertised %q, want both %s and %s.",
			services, lgtmv1connect.ProjectServiceName, lgtmv1connect.AgentServiceName)
	}

	// A missing session is refused on a protected call and on a protected watch.
	_, err = lgtmv1connect.NewClientServiceClient(stack.anonymous, stack.origin).
		CreateClientToken(t.Context(), connect.NewRequest(&webv1.CreateClientTokenRequest{}))
	requireDeployedNoSession(t, err, "a protected call")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	watch, err := lgtmv1connect.NewProjectServiceClient(stack.anonymous, stack.origin).
		WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
	if err == nil {
		if watch.Receive() {
			t.Fatal("A protected watch sent a message to a caller without a session.")
		}
		err = watch.Err()
		_ = watch.Close()
	}
	cancel()
	requireDeployedNoSession(t, err, "a protected watch")

	signed, err := stack.session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil || !signed.Msg.GetSignedIn() || !slices.Equal(signed.Msg.GetServices(), services) {
		t.Fatal("GetServer on the owned proxy did not report the signed-in session with the same services.")
	}

	watches := openDeployedWatches(t, stack)
	m := newDeployedMachine(t, stack, tools, tools.AdapterSHA256, "Deployed fixture", func(marker func(string) string) []byte {
		return itemSevenDescribeScenario(itemSevenSmallSession(), marker("describe-never"))
	})
	m.wire.mu.Lock()
	m.wire.onStart = func(id string, start *linkv1.StartAgent) {
		marker := func(name string) string { return m.marker(id + "-" + name) }
		_ = writeLifecycleFile(filepath.Join(m.scripts, id+".json"), sprintFiveStartScript(deployedStartScenario(start, marker), start, m.opts))
	}
	m.wire.mu.Unlock()

	// Readiness. The Welcome, the applied root, the fresh inventory and the usable choice
	// all name the one enrolled machine.
	leg := m.nextWelcomed(t, 60*time.Second, "the approved stream of the deployed machine")
	m.requireWelcome(t, leg, "approved stream")
	facts := m.wire.waitReport(t, "approved Facts with the repository root", func(report itemSevenReport) bool {
		return report.facts.RepositoryRoot != nil
	})
	if facts.facts.GetRepositoryRoot() != m.root {
		t.Fatal("The approved Facts did not report the canonical configured repository root.")
	}
	waitForDeployedAck(t, leg, facts.number, "the Facts with the repository root")
	if inventory := m.requireFreshInventory(t, leg, "approved stream"); len(inventory.starts) != 0 {
		t.Fatal("The fresh inventory of a machine without leads held a start.")
	}
	watches.machines.waitItem(t, "the deployed machine online with its scanned harness", func(row *webv1.Client) bool {
		return row.GetId() == m.id && row.GetState() == webv1.ClientState_CLIENT_STATE_ONLINE && row.GetHarnessesScanned() &&
			slices.ContainsFunc(row.GetHarnesses(), func(item *webv1.InstalledHarness) bool { return item.GetHarness() == "claude" })
	})
	watches.choices.waitItem(t, "a usable description of the scripted harness on the deployed machine", usableChoiceOf(m.id))

	// Protected repository creation proves the root is ready.
	request := connect.NewRequest(&webv1.CreateRepositoryRequest{ClientId: m.id, Name: deployedRepositoryName})
	request.Header().Set("Lgtm-Request-Key", newPairedID())
	created, err := stack.projects.CreateRepository(t.Context(), request)
	if err != nil {
		t.Fatalf("CreateRepository through the proxy refused the ready root (%s).", connect.CodeOf(err))
	}
	repository, folder := created.Msg.GetRepository(), created.Msg.GetFolder()
	checkout := filepath.Join(m.root, deployedRepositoryName)
	if repository.GetId() == "" || folder.GetId() == "" || folder.GetClientId() != m.id || folder.GetResolvedPath() != checkout {
		t.Fatal("CreateRepository did not return the new checkout under the applied root of the deployed machine.")
	}
	if err := checkItemSevenUnbornMain(checkout); err != nil {
		t.Fatalf("The created checkout is wrong on disk: %v.", err)
	}
	watches.repositories.waitItem(t, "the created repository in its watch", func(r *webv1.Repository) bool {
		return r.GetId() == repository.GetId() && slices.ContainsFunc(r.GetFolders(), func(f *webv1.RepositoryFolder) bool {
			return f.GetId() == folder.GetId() && f.GetClientId() == m.id
		})
	})

	// Protected project creation proves the inventory and the choices.
	request2 := connect.NewRequest(&webv1.CreateProjectRequest{ClientId: m.id, RepositoryId: repository.GetId(),
		Goal: deployedGoal, Harness: "claude"})
	request2.Header().Set("Lgtm-Request-Key", newPairedID())
	project, err := stack.projects.CreateProject(t.Context(), request2)
	if err != nil || project.Msg.GetProjectId() == "" || project.Msg.GetLeadAgentId() == "" {
		t.Fatalf("CreateProject through the proxy refused a lead that should start (%s).", connect.CodeOf(err))
	}
	projectID, agentID := project.Msg.GetProjectId(), project.Msg.GetLeadAgentId()
	thread := openDeployedThread(t, stack, agentID)
	watches.projects.waitItem(t, "the returned project in its watch", func(p *webv1.Project) bool {
		return p.GetId() == projectID && p.GetLeadAgentId() == agentID && p.GetRepositoryId() == repository.GetId() &&
			p.GetClientId() == m.id && p.GetFolderId() == folder.GetId()
	})
	watches.agents.waitItem(t, "the returned lead in its watch", func(a *webv1.Agent) bool {
		return a.GetId() == agentID && a.GetProjectId() == projectID && a.GetClientId() == m.id &&
			a.GetRole() == webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD
	})
	start := m.wire.waitCommand(t, "the StartAgent command of the new lead", itemSevenStartOf(agentID))
	if start.start.GetResolvedPath() != checkout || openingGoal(start.start) != deployedGoal {
		t.Fatal("The start of the lead did not name the created checkout and the goal.")
	}
	marker := func(name string) string { return m.marker(start.id + "-" + name) }
	waitDeployedFile(t, marker("first-written"), "the scripted lead to write the first piece of its answer")

	// Two steps of growth on the one open thread watch through the proxy.
	thread.waitText(t, deployedFirstPiece,
		"The open thread watch on the proxy did not show the first piece of the answer while the second piece was held.")
	if deployedFileExists(marker("turn-finished")) {
		t.Fatal("The scripted lead finished its turn before the release of the second piece.")
	}
	if writeLifecycleFile(marker("release-second"), nil) != nil {
		t.Fatal("Could not release the second piece of the answer.")
	}
	thread.waitText(t, deployedAnswer, "The open thread watch on the proxy did not grow to the whole answer.")
	waitDeployedFile(t, marker("turn-finished"), "the scripted lead to finish its turn")
	watches.agents.waitItem(t, "the lead to be idle and still holding its checkout", func(a *webv1.Agent) bool {
		return a.GetId() == agentID && a.GetState() == webv1.AgentState_AGENT_STATE_IDLE && a.GetHoldsFolder()
	})
	started := m.forwarded("agent_started", agentID)
	if len(started) != 1 || started[0].startID != start.id || started[0].runID == "" {
		t.Fatal("The relay did not forward exactly one AgentStarted report for the lead's start.")
	}
	before := sprintFiveAgentItems(readDeployedThread(t, stack, agentID), 0)
	if sprintFiveJoinedText(before) != deployedAnswer {
		t.Fatal("A fresh thread window before the restart did not hold the whole answer.")
	}

	// Restart only the server, then reopen the thread on the same proxy.
	restart := exec.CommandContext(t.Context(), stack.restart)
	restart.Env = os.Environ()
	if restart.Run() != nil {
		t.Fatal("The launcher's restart script did not restart the private server.")
	}
	receive(t, leg.done, "the stream of the deployed machine to end with the server restart")
	after := m.nextWelcomed(t, 3*time.Minute, "the stream of the deployed machine after the server restart")
	welcome := m.requireWelcome(t, after, "stream after the server restart")
	if welcome.hello.runID != leg.observe().hello.runID {
		t.Fatal("The client process changed while only the server restarted.")
	}
	inventory := m.requireFreshInventory(t, after, "stream after the server restart")
	if !slices.Equal(inventory.starts, []sprintFiveHeldStart{{agentID, start.id, started[0].runID, true}}) {
		t.Fatal("The fresh inventory after the restart did not hold the live lead's start with its producing run.")
	}
	reopened := sprintFiveAgentItems(readDeployedThread(t, stack, agentID), 0)
	if len(reopened) != len(before) || sprintFiveJoinedText(reopened) != deployedAnswer ||
		strings.Count(sprintFiveJoinedText(reopened), deployedFirstPiece) != 1 {
		t.Fatal("The reopened thread did not hold the saved answer exactly once.")
	}
	for i := range before {
		if reopened[i].GetNumber() != before[i].GetNumber() || reopened[i].GetText() != before[i].GetText() {
			t.Fatal("The reopened thread changed a saved item of the answer.")
		}
	}
	watches.agents.waitItem(t, "the lead after the restart to keep the same hold", func(a *webv1.Agent) bool {
		return a.GetId() == agentID && a.GetProjectId() == projectID && a.GetState() == webv1.AgentState_AGENT_STATE_IDLE &&
			a.GetHoldsFolder()
	})

	// Stop with confirmed release.
	stop := connect.NewRequest(&webv1.StopAgentRequest{AgentId: agentID})
	stop.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := stack.agents.StopAgent(t.Context(), stop); err != nil {
		t.Fatalf("StopAgent through the proxy refused the idle lead (%s).", connect.CodeOf(err))
	}
	waitFor(t, 45*time.Second, "the client to confirm the exit of the lead's group", func() bool {
		return slices.ContainsFunc(m.forwarded("agent_ended", agentID), func(report sprintFiveRelayReport) bool {
			return report.startID == start.id
		})
	})
	ended := m.forwarded("agent_ended", agentID)
	waitForDeployedAck(t, after, ended[0].number, "the confirmed exit of the lead")
	watches.agents.waitItem(t, "the lead to stop and release its checkout", func(a *webv1.Agent) bool {
		return a.GetId() == agentID && a.GetState() == webv1.AgentState_AGENT_STATE_STOPPED && !a.GetHoldsFolder()
	})
}

func requireDeployedNoSession(t *testing.T, err error, what string) {
	t.Helper()
	var coded *connect.Error
	if connect.CodeOf(err) != connect.CodeUnauthenticated || !errors.As(err, &coded) || coded.Message() != deployedNoSession {
		t.Fatalf("Without a session, %s ended with %s, want unauthenticated and %q.", what, connect.CodeOf(err), deployedNoSession)
	}
}

// deployedAdapterProcesses lists the processes whose executable is the adapter. Only Linux
// exposes this through /proc. Elsewhere the markers alone observe a launch.
func deployedAdapterProcesses(adapter string) []int {
	if runtime.GOOS != "linux" {
		return nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var found []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		if exe, err := os.Readlink(filepath.Join("/proc", entry.Name(), "exe")); err == nil && exe == adapter {
			found = append(found, pid)
		}
	}
	return found
}

func testDeployedAdapterDigest(t *testing.T, stack *deployedStack, tools itemSevenRunner) {
	executable, err := os.ReadFile(tools.AdapterPath)
	if err != nil || sha256.Sum256(executable) != tools.AdapterSHA256 {
		t.Fatal("The matching digest is not the digest of the local scripted agent.")
	}
	wrong := tools.AdapterSHA256
	wrong[0] ^= 0xff
	watches := openDeployedWatches(t, stack)

	t.Run("Wrong", func(t *testing.T) {
		// Serial. The cases restart the same deployed stack.
		// Sample the processes from before the start until the refusal is reported.
		var mu sync.Mutex
		var seen []int
		stopSampling := make(chan struct{})
		sampled := make(chan struct{})
		go func() {
			defer close(sampled)
			ticks := time.NewTicker(5 * time.Millisecond)
			defer ticks.Stop()
			for {
				if found := deployedAdapterProcesses(tools.AdapterPath); len(found) > 0 {
					mu.Lock()
					seen = append(seen, found...)
					mu.Unlock()
				}
				select {
				case <-stopSampling:
					return
				case <-ticks.C:
				}
			}
		}()
		m := newDeployedMachine(t, stack, tools, wrong, "Wrong digest fixture", deployedDescribeScenario)
		m.requireWelcome(t, m.nextWelcomed(t, 60*time.Second, "the approved stream of the wrong-digest machine"), "approved stream")
		describe := m.wire.waitCommand(t, "the DescribeHarness command of the wrong-digest machine", func(c itemSevenCommand) bool {
			return c.describe.GetHarness() == "claude"
		})
		report := m.wire.waitReport(t, "the description report of the wrong-digest machine", func(r itemSevenReport) bool {
			return r.described.GetCommandId() == describe.id
		})
		close(stopSampling)
		<-sampled
		for _, name := range []string{"launched", "initialized", "session-open"} {
			if deployedFileExists(m.marker(name)) {
				t.Fatalf("The wrong digest still executed the scripted agent, which wrote its %s marker.", name)
			}
		}
		mu.Lock()
		children := len(seen)
		mu.Unlock()
		if children != 0 {
			t.Fatal("The wrong digest still spawned a process of the scripted agent.")
		}
		m.wire.waitAck(t, report.number)
		watches.choices.waitItem(t, "the refused choice of the wrong-digest machine", func(choice *webv1.HarnessChoice) bool {
			return choice.GetClientId() == m.id && choice.GetHarness() == "claude" &&
				choice.GetFailure() != webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_UNSPECIFIED
		})
		if report.described.GetDescription() != nil ||
			report.described.GetFailure() == linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_UNSPECIFIED {
			t.Fatal("The wrong-digest machine did not report a fixed description failure.")
		}
		for _, choice := range watches.choices.all() {
			if choice.GetClientId() == m.id && choice.GetDescription() != nil {
				t.Fatal("The wrong-digest machine offered a description.")
			}
		}
	})

	t.Run("Matching", func(t *testing.T) {
		// Serial. The cases restart the same deployed stack.
		m := newDeployedMachine(t, stack, tools, tools.AdapterSHA256, "Matching digest fixture", deployedDescribeScenario)
		m.requireWelcome(t, m.nextWelcomed(t, 60*time.Second, "the approved stream of the matching-digest machine"), "approved stream")
		describe := m.wire.waitCommand(t, "the DescribeHarness command of the matching-digest machine", func(c itemSevenCommand) bool {
			return c.describe.GetHarness() == "claude"
		})
		waitDeployedFile(t, m.marker("launched"), "the matching digest to launch the scripted agent")
		waitDeployedFile(t, m.marker("initialized"), "the scripted agent to write its marker after initialization")
		waitDeployedFile(t, m.marker("session-open"), "the scripted agent to open its session")
		report := m.wire.waitReport(t, "the description report of the matching-digest machine", func(r itemSevenReport) bool {
			return r.described.GetCommandId() == describe.id
		})
		if !report.described.GetDescription().GetSignedIn() {
			t.Fatal("The matching digest did not describe the signed-in scripted harness.")
		}
		m.wire.waitAck(t, report.number)
		watches.choices.waitItem(t, "a usable description of the matching-digest machine", usableChoiceOf(m.id))
	})
}

// deployedOriginTransport sends what a page of one origin sends: its Origin header and, when
// set, the cookies that the browser holds. It records the protocol of every answer.
type deployedOriginTransport struct {
	base   http.RoundTripper
	origin string
	cookie string

	mu     sync.Mutex
	protos []string
}

func (d *deployedOriginTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Origin", d.origin)
	if d.cookie != "" {
		r.Header.Set("Cookie", d.cookie)
	}
	res, err := d.base.RoundTrip(r)
	if err == nil {
		d.mu.Lock()
		d.protos = append(d.protos, res.Proto)
		d.mu.Unlock()
	}
	return res, err
}

func (d *deployedOriginTransport) onlyHTTP2() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.protos) > 0 && !slices.ContainsFunc(d.protos, func(p string) bool { return p != "HTTP/2.0" })
}

// deployedSite is one address of the website as one page sees it.
type deployedSite struct {
	transport *deployedOriginTransport
	session   lgtmv1connect.SessionServiceClient
	page      lgtmv1connect.ClientServiceClient
}

func newDeployedSite(base http.RoundTripper, origin, cookie string) *deployedSite {
	transport := &deployedOriginTransport{base: base, origin: origin, cookie: cookie}
	client := &http.Client{Transport: transport}
	return &deployedSite{
		transport: transport,
		session:   lgtmv1connect.NewSessionServiceClient(client, origin),
		page:      lgtmv1connect.NewClientServiceClient(client, origin),
	}
}

// deployedRootPool reads the launcher's copy, which must hold exactly one certificate of an
// authority and nothing else, so that no key ever leaves the web server's own folder.
func deployedRootPool(t *testing.T, path string) *x509.CertPool {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("The copy of the web server's root certificate cannot be read.")
	}
	var roots []*x509.Certificate
	for rest := body; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			if strings.TrimSpace(string(rest)) != "" {
				t.Fatal("The copy of the web server's root holds more than its certificate.")
			}
			break
		}
		if block.Type != "CERTIFICATE" {
			t.Fatal("The copy of the web server's root holds a block that is not a certificate.")
		}
		root, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !root.IsCA {
			t.Fatal("The copy of the web server's root is not the certificate of an authority.")
		}
		roots = append(roots, root)
	}
	if len(roots) != 1 {
		t.Fatalf("The copy of the web server's root holds %d certificates, want exactly one.", len(roots))
	}
	pool := x509.NewCertPool()
	pool.AddCert(roots[0])
	return pool
}

// deployedSignIn signs one page in and returns the only cookie that the answer sets.
func deployedSignIn(t *testing.T, site *deployedSite, password, what string) *http.Cookie {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	res, err := site.session.SignIn(ctx, connect.NewRequest(&webv1.SignInRequest{Password: password}))
	if err != nil || res.Msg.GetResult() != webv1.SignInResult_SIGN_IN_RESULT_SIGNED_IN {
		t.Fatalf("Could not sign in to %s.", what)
	}
	cookies := (&http.Response{Header: res.Header()}).Cookies()
	if len(cookies) != 1 {
		t.Fatalf("Signing in to %s set %d cookies, want exactly one.", what, len(cookies))
	}
	return cookies[0]
}

func deployedSignedIn(t *testing.T, site *deployedSite, what string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	res, err := site.session.GetServer(ctx, connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil {
		t.Fatalf("GetServer on %s ended with %s.", what, connect.CodeOf(err))
	}
	return res.Msg.GetSignedIn()
}

// testDeployedHTTPS checks the second listener of the stack: the same server answers there
// over HTTP/2 with the Secure session cookie, a watch and a call share one connection, and
// the session of each address is refused on the other.
func testDeployedHTTPS(t *testing.T, stack *deployedStack) {
	origin := os.Getenv(deployedHTTPSOriginVariable)
	match := deployedHTTPSOriginPattern.FindStringSubmatch(origin)
	if match == nil {
		t.Fatal("The driver did not name the owned website over HTTPS by a loopback origin.")
	}
	port, err := strconv.Atoi(match[1])
	if err != nil || port < 1 || port > 65535 || port == deployedReservedPort || port == deployedHTTPSDefaultPort ||
		strings.TrimPrefix(origin, "https://") == strings.TrimPrefix(stack.origin, "http://") {
		t.Fatal("The owned website over HTTPS is not on its own private loopback port.")
	}
	root := os.Getenv(deployedHTTPSRootVariable)
	requireDeployedOwnedFile(t, root, "copy of the web server's root certificate", false)
	if filepath.Base(root) != deployedHTTPSRootName ||
		filepath.Dir(filepath.Dir(root)) != filepath.Dir(os.Getenv(deployedRecordVariable)) {
		t.Fatal("The copy of the web server's root certificate is not in the state folder of the owned stack.")
	}
	password := os.Getenv(cutoverPassword)

	// A browser sends no server name for an IP address, and Go does not either. One
	// connection at most: over HTTP/1.1 a second call would wait behind an open watch.
	secureBase := &http.Transport{
		Proxy:             nil,
		ForceAttemptHTTP2: true,
		MaxConnsPerHost:   1,
		TLSClientConfig:   &tls.Config{RootCAs: deployedRootPool(t, root), MinVersion: tls.VersionTLS12},
	}
	t.Cleanup(secureBase.CloseIdleConnections)
	plainBase := deployedTransport(t)

	// The same server answers GetServer on both addresses.
	secureAnonymous := newDeployedSite(secureBase, origin, "")
	plainAnonymous := newDeployedSite(plainBase, stack.origin, "")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	overTLS, err := secureAnonymous.session.GetServer(ctx, connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil {
		t.Fatalf("GetServer over HTTPS ended with %s.", connect.CodeOf(err))
	}
	plain, err := plainAnonymous.session.GetServer(ctx, connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil {
		t.Fatalf("GetServer on the plain address ended with %s.", connect.CodeOf(err))
	}
	if !proto.Equal(overTLS.Msg, plain.Msg) || overTLS.Msg.GetProduct() != deployedProduct || overTLS.Msg.GetSignedIn() {
		t.Fatal("GetServer over HTTPS did not give the plain address's answer of the real server.")
	}
	if !secureAnonymous.transport.onlyHTTP2() {
		t.Fatal("The website over HTTPS did not answer over HTTP/2.")
	}

	// Each address sets its own session cookie. Only the HTTPS one is Secure.
	secureCookie := deployedSignIn(t, newDeployedSite(secureBase, origin, ""), password, "the website over HTTPS")
	if secureCookie.Name != deployedSecureCookie || !secureCookie.Secure || !secureCookie.HttpOnly ||
		secureCookie.SameSite != http.SameSiteStrictMode || secureCookie.Path != "/" || secureCookie.Domain != "" ||
		secureCookie.Value == "" {
		t.Fatalf("Signing in over HTTPS set the cookie %q, want %s with Secure, HttpOnly, SameSite=Strict and Path=/.",
			secureCookie.Name, deployedSecureCookie)
	}
	plainCookie := deployedSignIn(t, newDeployedSite(plainBase, stack.origin, ""), password, "the plain address")
	if plainCookie.Name != deployedPlainCookie || plainCookie.Secure || !plainCookie.HttpOnly ||
		plainCookie.SameSite != http.SameSiteStrictMode || plainCookie.Value == "" {
		t.Fatalf("Signing in on the plain address set the cookie %q, want %s without Secure.",
			plainCookie.Name, deployedPlainCookie)
	}
	secureSession := secureCookie.Name + "=" + secureCookie.Value
	plainSession := plainCookie.Name + "=" + plainCookie.Value

	// A browser sends both cookies to both ports. Each address reads only its own.
	if !deployedSignedIn(t, newDeployedSite(secureBase, origin, secureSession), "the website over HTTPS") ||
		!deployedSignedIn(t, newDeployedSite(secureBase, origin, plainSession+"; "+secureSession), "the website over HTTPS") ||
		!deployedSignedIn(t, newDeployedSite(plainBase, stack.origin, plainSession), "the plain address") {
		t.Fatal("A session was not accepted on the address that set it.")
	}
	if deployedSignedIn(t, newDeployedSite(secureBase, origin, plainSession), "the website over HTTPS") {
		t.Fatal("The plain address's session was accepted over HTTPS.")
	}
	if deployedSignedIn(t, newDeployedSite(plainBase, stack.origin, secureSession), "the plain address") {
		t.Fatal("The HTTPS session was accepted on the plain address.")
	}

	// Six watches stay open on the one connection, and a seventh call still answers at once.
	site := newDeployedSite(secureBase, origin, secureSession)
	watchCtx, stopWatches := context.WithTimeout(t.Context(), 45*time.Second)
	defer stopWatches()
	for i := range 6 {
		stream, err := site.page.WatchClients(watchCtx, connect.NewRequest(&webv1.WatchClientsRequest{}))
		if err != nil || !stream.Receive() || stream.Msg().GetAll() == nil {
			t.Fatalf("Watch %d of the machines did not open over HTTPS with its first list.", i+1)
		}
		defer stream.Close()
	}
	callCtx, cancelCall := context.WithTimeout(watchCtx, 5*time.Second)
	defer cancelCall()
	call, err := site.session.GetServer(callCtx, connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil || !call.Msg.GetSignedIn() {
		t.Fatal("A call over HTTPS did not answer within 5 seconds while six watches were open.")
	}
	if !site.transport.onlyHTTP2() {
		t.Fatal("The watches and the call over HTTPS did not use HTTP/2.")
	}

	// The watch refuses the other address's session in both directions.
	for _, refused := range []struct {
		site *deployedSite
		what string
	}{
		{newDeployedSite(secureBase, origin, plainSession), "the watch over HTTPS with the plain session"},
		{newDeployedSite(plainBase, stack.origin, secureSession), "the plain watch with the HTTPS session"},
	} {
		stream, err := refused.site.page.WatchClients(watchCtx, connect.NewRequest(&webv1.WatchClientsRequest{}))
		if err == nil {
			if stream.Receive() {
				t.Fatalf("%s delivered a list.", refused.what)
			}
			err = stream.Err()
			_ = stream.Close()
		}
		requireDeployedNoSession(t, err, refused.what)
	}
}
