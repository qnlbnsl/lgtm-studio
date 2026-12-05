package linktest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The paired checks of the isolation of agents (stage 2, part 12) run the real server and the real
// client against a real PostgreSQL, with the stand-in as the adapter of every agent and a real
// bubblewrap around it. The design is docs/specs/2026-12-02-isolation-of-agents-design.md.
//
// The scripted client reads the stand-in's configuration from its script folder and lets the
// stand-in write its markers to the marker folder. Inside the sandbox, the owner's home path shows
// the agent home, so both folders would be hidden from the stand-in. The fixture therefore moves
// them into the agent home and leaves a link at their old path. The test reads and writes them
// through the link, and the stand-in reaches the same files at the same path inside.

const (
	// isolationNoEntry and isolationReadOnly are the system's sentences of the two refusals that
	// the design names: "No such file or directory" and "Read-only file system".
	isolationNoEntry  = "no such file or directory"
	isolationReadOnly = "read-only file system"
	// isolationOwnerName and isolationOwnerEmail are the owner's Git identity in the test home.
	isolationOwnerName  = "Isolation Owner"
	isolationOwnerEmail = "owner@example.invalid"
)

// isolationStep mirrors the stand-in's step that tries what an agent's commands would try.
type isolationStep struct {
	Name       string           `json:"name"`
	ChecksFile string           `json:"checks_file,omitempty"`
	Checks     []isolationCheck `json:"checks,omitempty"`
}

// isolationCheck mirrors one attempt of the stand-in. A path that begins with ~/ names the HOME
// inside the sandbox, $NAME/ the folder of a variable, and a relative path the agent's folder.
type isolationCheck struct {
	Op   string   `json:"op"`
	Path string   `json:"path,omitempty"`
	Text string   `json:"text,omitempty"`
	PID  int      `json:"pid,omitempty"`
	Args []string `json:"args,omitempty"`
}

// isolationOutcome mirrors what one attempt did.
type isolationOutcome struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	OK    bool   `json:"ok"`
	Text  string `json:"text"`
	Error string `json:"error"`
}

// isolationAction is one step of a turn of the stand-in, with the step of part 12.
type isolationAction struct {
	sprintNineAction
	Isolation *isolationStep `json:"isolation,omitempty"`
}

// isolationConfig is the stand-in's configuration of sprint 6 with the turns of part 12.
type isolationConfig struct {
	sprintSixConfig
	Turns [][]isolationAction `json:"turns,omitempty"`
}

func isoNine(action sprintNineAction) isolationAction {
	return isolationAction{sprintNineAction: action}
}
func isoText(text string) isolationAction          { return isoNine(nineText(text)) }
func isoWait(name string) isolationAction          { return isoNine(nineWait(name)) }
func isoCall(call sprintSevenCall) isolationAction { return isoNine(nineCall(call)) }
func isoChecks(name string, checks ...isolationCheck) isolationAction {
	return isolationAction{Isolation: &isolationStep{Name: name, Checks: checks}}
}

// isoChecksLater runs the checks that the test writes to the marker file name+".checks".
func isoChecksLater(name string) isolationAction {
	return isolationAction{Isolation: &isolationStep{Name: name, ChecksFile: name + ".checks"}}
}

func isoRead(path string) isolationCheck { return isolationCheck{Op: "read", Path: path} }
func isoWrite(path, text string) isolationCheck {
	return isolationCheck{Op: "write", Path: path, Text: text}
}
func isoRun(args ...string) isolationCheck { return isolationCheck{Op: "run", Args: args} }

// isolationFixture is the fixture of sprint 9 whose client runs every agent in a real sandbox.
type isolationFixture struct {
	*sprintNineFixture

	// home is the owner's home folder, and agentHome the folder that stands in for it inside.
	home, agentHome string
	// program is the sandbox program that the client probes.
	program string
	// homeCheckout is a repository inside the owner's home, where a real one lies, and homeID its
	// identifier. The checkout of the sprint fixtures lies in the system's temporary folder.
	homeCheckout, homeID string
	// plan returns the stand-in's configuration of a start. again is true for every start of an
	// agent after its first. A nil plan answers each prompt.
	plan func(id string, start *linkv1.StartAgent, again bool) isolationConfig
	// goals holds the goal of each agent's first start, because a resumed start carries none.
	goals map[string]string
}

// isolationBubblewrap returns a bubblewrap that can confine on this machine: LGTM_TEST_BUBBLEWRAP,
// the system's, or the pinned copy in the adapter cache of the user who runs the tests. It skips the
// check when there is none, as the sandbox package's own tests do.
func isolationBubblewrap(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("The paired checks of isolation run bubblewrap, which exists only on Linux.")
	}
	candidates := []string{os.Getenv("LGTM_TEST_BUBBLEWRAP"), "/usr/bin/bwrap"}
	if home, err := os.UserHomeDir(); err == nil {
		for _, pattern := range []string{"bubblewrap/*/bwrap", "codex/*/bwrap"} {
			found, _ := filepath.Glob(filepath.Join(home, ".local", "state", "lgtm-client", "adapter", pattern))
			candidates = append(candidates, found...)
		}
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		err := exec.CommandContext(ctx, candidate, "--die-with-parent", "--unshare-pid", "--ro-bind", "/", "/",
			"--proc", "/proc", "--dev", "/dev", "--", "/bin/true").Run()
		cancel()
		if err == nil {
			return candidate
		}
	}
	t.Skip("No bubblewrap can confine on this machine; set LGTM_TEST_BUBBLEWRAP.")
	return ""
}

// newIsolationFixture starts the fixture of sprint 9, then restarts its client with the sandbox
// program and the owner's planted files, and waits until the server shows the machine's probe.
func newIsolationFixture(t *testing.T, program string) *isolationFixture {
	t.Helper()
	nine := newSprintNineFixture(t, lifecycleOptions{})
	f := &isolationFixture{sprintNineFixture: nine, program: program, goals: make(map[string]string)}
	f.home = f.opts.Getenv("HOME")
	f.agentHome = filepath.Join(f.opts.StateDir, "sandbox", "home")
	lifecycle := nine.sprintSixFixture.lifecycleFixture
	lifecycle.mu.Lock()
	lifecycle.scenario = f.scenario
	lifecycle.mu.Unlock()

	// The client of the sprint fixture runs without a sandbox. It stops while the folders move.
	f.run.stop(t)
	if err := os.MkdirAll(f.agentHome, 0o700); err != nil {
		t.Fatal("Could not create the agent home.")
	}
	for _, folder := range []string{f.scripts, f.markers} {
		inside := filepath.Join(f.agentHome, filepath.Base(folder))
		if os.Rename(folder, inside) != nil || os.Symlink(inside, folder) != nil {
			t.Fatal("Could not move a fixture folder into the agent home.")
		}
	}
	f.plantOwnerFiles(t)
	// The client copies the owner's Git identity with the git of its search path, which in the other
	// paired checks holds only the fixture's version probe of the harness. The system's folders hold no harness program on a machine
	// that runs these checks, because the client's scan runs every harness program it finds there.
	for _, folder := range []string{"/usr/bin", "/bin"} {
		for _, name := range []string{"claude", "codex"} {
			if _, err := os.Stat(filepath.Join(folder, name)); err == nil {
				t.Skipf("%s holds the harness program %s, which the client's scan would run.", folder, name)
			}
		}
	}
	getenv := f.opts.Getenv
	f.opts.Getenv = func(name string) string {
		if name == "PATH" {
			return strings.Join([]string{getenv(name), "/usr/bin", "/bin"}, ":")
		}
		return getenv(name)
	}
	f.opts.Runner.Bubblewrap = program
	f.run = startClient(t, f.opts)
	f.leg = f.nextWelcomed(t, "the stream of the client with a sandbox")
	waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_ONLINE)

	// A failed check names what the stand-ins wrote and where each agent stands.
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		if entries, err := os.ReadDir(f.markers); err == nil {
			names := make([]string, 0, len(entries))
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			t.Logf("The marker folder holds %s.", strings.Join(names, ", "))
		}
		for _, agent := range f.agentsWhere(func(*webv1.Agent) bool { return true }) {
			t.Logf("The agent %s with the task %q is %s, failure %s.", agent.GetId(), agent.GetTask(), agent.GetState(),
				agent.GetFailure().GetReason())
		}
	})

	f.homeCheckout = filepath.Join(f.home, "code", "checkout")
	isolationGitRepository(t, f.homeCheckout)
	reply := requireAddReply(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), f.homeCheckout), f.id, f.homeCheckout)
	f.homeID = reply.GetRepository().GetId()
	return f
}

// plantOwnerFiles writes the owner's private files that an agent must not read, and the owner's
// Git settings with more than the identity.
func (f *isolationFixture) plantOwnerFiles(t *testing.T) {
	t.Helper()
	files := map[string]string{
		".ssh/id_test":              "PRIVATE KEY OF THE OWNER\n",
		".ssh/known_hosts":          "git.example.invalid ssh-ed25519 AAAAisolation\n",
		".claude/.credentials.json": "{\"owner\":\"claude credentials\"}\n",
		".codex/auth.json":          "{\"owner\":\"codex credentials\"}\n",
		"isolation-marker":          "the owner's own file\n",
		".gitconfig": "[user]\n\tname = " + isolationOwnerName + "\n\temail = " + isolationOwnerEmail +
			"\n[core]\n\teditor = owner-editor\n[alias]\n\tst = status\n",
	}
	for name, text := range files {
		path := filepath.Join(f.home, name)
		if os.MkdirAll(filepath.Dir(path), 0o700) != nil || os.WriteFile(path, []byte(text), 0o600) != nil {
			t.Fatal("Could not plant a file of the owner.")
		}
	}
}

// isolationGitRepository makes a Git repository with one commit at path.
func isolationGitRepository(t *testing.T, path string) {
	t.Helper()
	if os.MkdirAll(path, 0o700) != nil || os.WriteFile(filepath.Join(path, "tracked"), []byte("fixture\n"), 0o600) != nil {
		t.Fatal("Could not create the repository in the owner's home.")
	}
	for _, args := range [][]string{
		{"init", "--initial-branch=main"}, {"add", "."},
		{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "Fixture"},
	} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = path
		cmd.Env = fixtureGitEnv()
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Could not prepare the repository in the owner's home: %v. %s", err, output)
		}
	}
}

// scenario writes the stand-in's configuration of each start. The fixture of sprint 9 keeps its
// account of the start.
func (f *isolationFixture) scenario(id string, start *linkv1.StartAgent) []byte {
	f.planMu.Lock()
	again := f.starts[start.GetAgentId()] > 0
	if _, known := f.goals[start.GetAgentId()]; !known {
		f.goals[start.GetAgentId()] = openingGoal(start)
	}
	f.planMu.Unlock()
	_ = f.sprintNineFixture.scenario(id, start)
	config := isolationConfig{sprintSixConfig: f.base(id, start).sprintSixConfig}
	if plan := f.plan; plan != nil {
		config = plan(id, start, again)
	}
	body, err := json.Marshal(config)
	if err != nil {
		panic("the stand-in configuration cannot be encoded")
	}
	return body
}

// goalOf returns the goal of the agent of a start, also for a resumed start, which carries none.
func (f *isolationFixture) goalOf(start *linkv1.StartAgent) string {
	f.planMu.Lock()
	defer f.planMu.Unlock()
	return f.goals[start.GetAgentId()]
}

// config is the default configuration of a start with the given turns.
func (f *isolationFixture) config(id string, start *linkv1.StartAgent, turns ...[]isolationAction) isolationConfig {
	return isolationConfig{sprintSixConfig: f.base(id, start).sprintSixConfig, Turns: turns}
}

// outcomes waits for the outcomes of a step of the stand-in of a start.
func (f *isolationFixture) outcomes(t *testing.T, startID, name string) []isolationOutcome {
	t.Helper()
	f.waitMarker(t, startID, name)
	var outcomes []isolationOutcome
	data, err := os.ReadFile(f.marker(startID, name))
	if err != nil || json.Unmarshal(data, &outcomes) != nil {
		t.Fatal("Could not read the outcomes of the stand-in's checks.")
	}
	return outcomes
}

// writeChecks gives a waiting step of the stand-in its checks.
func (f *isolationFixture) writeChecks(t *testing.T, startID, name string, checks ...isolationCheck) {
	t.Helper()
	body, err := json.Marshal(checks)
	if err != nil || writeLifecycleFile(f.marker(startID, name+".checks"), body) != nil {
		t.Fatal("Could not write the checks of the stand-in.")
	}
}

// isolation waits until the server shows a probe of the machine that matches, and returns it.
func (f *isolationFixture) isolation(t *testing.T, what string, ready func(*webv1.ClientIsolation) bool) *webv1.ClientIsolation {
	t.Helper()
	var found *webv1.ClientIsolation
	waitFor(t, sprintSixWait, what, func() bool {
		rows, _ := snapshot(t.Context(), f.page)
		for _, row := range rows {
			if row.GetId() == f.id && row.GetIsolation() != nil && ready(row.GetIsolation()) {
				found = row.GetIsolation()
			}
		}
		return found != nil
	})
	return found
}

// rescan asks the machine to describe its harnesses again, which also probes its sandbox.
func (f *isolationFixture) rescan(t *testing.T) {
	t.Helper()
	req := connect.NewRequest(&webv1.ScanClientHarnessesRequest{Id: f.id})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.page.ScanClientHarnesses(t.Context(), req); err != nil {
		t.Fatalf("The protected harness rescan failed (%s).", connect.CodeOf(err))
	}
}

// leadOn creates a project on a repository and returns its lead, the lead's first start and the
// project.
func (f *isolationFixture) leadOn(t *testing.T, repositoryID, goal string) (lead, startID, projectID string) {
	t.Helper()
	f.waitChoice(t)
	waitFor(t, sprintSixWait, "the machine to accept the project", func() bool {
		req := connect.NewRequest(&webv1.CreateProjectRequest{ClientId: f.id, RepositoryId: repositoryID, Goal: goal, Harness: "claude"})
		req.Header().Set("Lgtm-Request-Key", newPairedID())
		reply, err := f.projects.CreateProject(t.Context(), req)
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused a lead that should start (%s): %v", connect.CodeOf(err), err)
		}
		lead, projectID = reply.Msg.GetLeadAgentId(), reply.Msg.GetProjectId()
		return true
	})
	startID = f.nextStart(t, lead, 0)
	return lead, startID, projectID
}

// stopAndWait stops an agent and waits until its record shows the stop.
func (f *isolationFixture) stopAndWait(t *testing.T, agentID string) {
	t.Helper()
	f.stopAgent(t, agentID)
	f.log.wait(t, sprintSixWait, "the agent to stop", agentID, lifecycleStopped)
}

// updateFolders sets the read-only folders of a project.
func (f *isolationFixture) updateFolders(ctx context.Context, projectID string, paths ...string) error {
	req := connect.NewRequest(&webv1.UpdateProjectRequest{ProjectId: projectID, ReadOnlyFolders: &webv1.ReadOnlyFolders{Paths: paths}})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	_, err := f.projects.UpdateProject(ctx, req)
	return err
}

// tempFolder is the host folder that the sandbox of a start shows as /tmp, by the client's rule.
func (f *isolationFixture) tempFolder(startID string) string {
	sum := sha256.Sum256([]byte(startID))
	return filepath.Join(f.opts.StateDir, "sandbox", "tmp", hex.EncodeToString(sum[:16]))
}

// keeperPID reads the keeper of a start from the client's guard record.
func (f *isolationFixture) keeperPID(t *testing.T, startID string) int {
	t.Helper()
	var record struct {
		KeeperPID int `json:"keeper_pid"`
	}
	waitFor(t, 20*time.Second, "the keeper in the guard record of the start", func() bool {
		data, err := os.ReadFile(filepath.Join(f.opts.StateDir, "runner", sprintNineGuardFile(startID)))
		return err == nil && json.Unmarshal(data, &record) == nil && record.KeeperPID > 1
	})
	return record.KeeperPID
}

// isolationToken returns a word that names one check's files and processes.
func isolationToken(t *testing.T) string {
	t.Helper()
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal("Could not draw a token.")
	}
	return "isolation-" + hex.EncodeToString(raw[:])
}

// requireOutcome checks the outcome of one attempt: ok, or failed with the sentence want.
func requireOutcome(t *testing.T, outcome isolationOutcome, want string) {
	t.Helper()
	switch {
	case want == "" && !outcome.OK:
		t.Errorf("The agent's %s of %s failed with %q, want it to work.", outcome.Op, outcome.Path, outcome.Error)
	case want != "" && outcome.OK:
		t.Errorf("The agent's %s of %s worked, want %q.", outcome.Op, outcome.Path, want)
	case want != "" && !strings.Contains(outcome.Error, want):
		t.Errorf("The agent's %s of %s failed with %q, want %q.", outcome.Op, outcome.Path, outcome.Error, want)
	}
}

// requireOutcomes checks a list of outcomes against the sentence wanted for each.
func requireOutcomes(t *testing.T, outcomes []isolationOutcome, wants ...string) {
	t.Helper()
	if len(outcomes) != len(wants) {
		t.Fatalf("The stand-in wrote %d outcomes, want %d.", len(outcomes), len(wants))
	}
	for index, want := range wants {
		requireOutcome(t, outcomes[index], want)
	}
}

// isolationProcess finds the host's process whose command line holds the token, or returns 0.
func isolationProcess(token string) int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err == nil && strings.Contains(string(data), "\x00"+token) {
			return pid
		}
	}
	return 0
}

// isolationGone reports whether a host process has ended.
func isolationGone(pid int) bool {
	return syscall.Kill(pid, 0) == syscall.ESRCH
}

// requireIsolationEmpty fails when a folder of the client holds anything.
func requireIsolationEmpty(t *testing.T, path, what string) {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("Could not read %s.", what)
	}
	if len(entries) > 0 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Errorf("%s holds %s, want nothing.", what, strings.Join(names, ", "))
	}
}
