package linktest

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The paired checks of sprint 9 run the real server and the real client against a real
// PostgreSQL, with the stand-in as the adapter of every agent and a real Git.
//
// The design leaves these names to the builders of sprint 9, and the checks choose them:
//   - The argument of start_worker that asks for the lead's checkout is in_lead_checkout, its name
//     in tools.proto, as for every other argument of sprint 7.
//   - The tool's answer names the worker's branch in the field branch of its JSON text, as the
//     answer of read_worker already does.
//   - Each agent keeps one session of its own across its starts, so that a resume finds it.

// sprintNineAction is one step of a turn of the stand-in, with the action of sprint 9.
type sprintNineAction struct {
	sprintSevenAction
	Write  *sprintNineWrite `json:"write,omitempty"`
	Linger bool             `json:"linger,omitempty"`
}

// sprintNineWrite mirrors the stand-in's file that an agent writes inside its folder.
type sprintNineWrite struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// sprintNineConfig is the stand-in's configuration of sprint 7 with the turns of sprint 9.
type sprintNineConfig struct {
	sprintSixConfig
	AskTools bool                 `json:"ask_tools,omitempty"`
	Turns    [][]sprintNineAction `json:"turns,omitempty"`
}

func nine(action sprintSevenAction) sprintNineAction {
	return sprintNineAction{sprintSevenAction: action}
}

func nineText(text string) sprintNineAction { return nine(sevenText(text)) }
func nineMark(name string) sprintNineAction { return nine(sevenMark(name)) }
func nineWait(name string) sprintNineAction { return nine(sevenWait(name)) }
func nineWhere(name string) sprintNineAction {
	return nine(sprintSevenAction{Where: name})
}
func nineCall(call sprintSevenCall) sprintNineAction {
	return nine(sevenCall(call))
}

// nineLinger keeps the stand-in running after its input closes, as an agent does that does not
// notice the end of its client. Only its supervisor, or a check's own kill, then ends its group.
func nineLinger() sprintNineAction { return sprintNineAction{Linger: true} }

func nineWriteFile(path, text string) sprintNineAction {
	return sprintNineAction{Write: &sprintNineWrite{Path: path, Text: text}}
}

// sprintNineFixture is the fixture of sprint 7 with a plan of sprint 9 for each start.
type sprintNineFixture struct {
	*sprintSevenFixture

	// plan9 returns the configuration of a start. again is true for every start of an agent after
	// its first, such as a resume. A nil plan answers every prompt.
	plan9  func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig
	starts map[string]int
}

func newSprintNineFixture(t *testing.T, options lifecycleOptions) *sprintNineFixture {
	t.Helper()
	seven := newSprintSevenFixture(t, options)
	f := &sprintNineFixture{sprintSevenFixture: seven, starts: make(map[string]int)}
	// No start has been offered yet: the fixture has created no project.
	lifecycle := seven.sprintSixFixture.lifecycleFixture
	lifecycle.mu.Lock()
	lifecycle.scenario = f.scenario
	lifecycle.mu.Unlock()
	return f
}

// scenario writes the stand-in's configuration of each start, in the order of the starts.
func (f *sprintNineFixture) scenario(id string, start *linkv1.StartAgent) []byte {
	six := f.sprintSixFixture
	six.planMu.Lock()
	six.starts = append(six.starts, id)
	six.planMu.Unlock()
	f.planMu.Lock()
	f.startCommands[id] = start
	again := f.starts[start.GetAgentId()] > 0
	f.starts[start.GetAgentId()]++
	plan := f.plan9
	f.planMu.Unlock()
	config := f.base(id, start)
	if plan != nil {
		config = plan(id, start, again)
	}
	body, err := json.Marshal(config)
	if err != nil {
		panic("the stand-in configuration cannot be encoded")
	}
	return body
}

// base is the default configuration of a start. Its session belongs to the agent, so that every
// later start of the agent finds it again.
func (f *sprintNineFixture) base(id string, start *linkv1.StartAgent) sprintNineConfig {
	config := sprintNineConfig{sprintSixConfig: f.standIn(id)}
	config.SessionID = sprintNineSession(start.GetAgentId())
	config.Sessions = []string{config.SessionID}
	return config
}

func sprintNineSession(agentID string) string { return "sprint-nine-session-" + agentID }

// startsOf returns the identifiers of every start of an agent that the client received, in order.
func (f *sprintNineFixture) startsOf(agentID string) []string {
	f.sprintSixFixture.planMu.Lock()
	starts := slices.Clone(f.sprintSixFixture.starts)
	f.sprintSixFixture.planMu.Unlock()
	f.planMu.Lock()
	defer f.planMu.Unlock()
	return slices.DeleteFunc(starts, func(id string) bool { return f.startCommands[id].GetAgentId() != agentID })
}

// command returns the StartAgent of a start.
func (f *sprintNineFixture) command(startID string) *linkv1.StartAgent {
	f.planMu.Lock()
	defer f.planMu.Unlock()
	return f.startCommands[startID]
}

// nextStart waits for a start of the agent after the given number of starts, and returns it.
func (f *sprintNineFixture) nextStart(t *testing.T, agentID string, after int) string {
	t.Helper()
	var id string
	waitFor(t, sprintSixWait, "a new start of the agent", func() bool {
		if starts := f.startsOf(agentID); len(starts) > after {
			id = starts[after]
		}
		return id != ""
	})
	return id
}

// workerAnswer is the JSON text of start_worker's answer.
type sprintNineWorkerAnswer struct {
	WorkerID string `json:"worker_id"`
	Name     string `json:"name"`
	Branch   string `json:"branch"`
}

func sprintNineAnswer(t *testing.T, record sprintSevenRecord) sprintNineWorkerAnswer {
	t.Helper()
	var answer sprintNineWorkerAnswer
	if json.Unmarshal([]byte(record.text()), &answer) != nil || answer.WorkerID == "" {
		t.Fatalf("The answer of start_worker is not the worker's JSON: %s", record.Result)
	}
	return answer
}

// startWorkerReply returns the server's StartWorkerResult of the call that started a worker.
func (f *sprintNineFixture) startWorkerReply(t *testing.T, workerID string) *linkv1.StartWorkerResult {
	t.Helper()
	for _, call := range f.relay.sideCalls() {
		reply, ok := call.reply.(*linkv1.CallToolResponse)
		if call.method == "CallTool" && !call.failed && ok && reply.GetStartWorker().GetWorkerId() == workerID {
			return reply.GetStartWorker()
		}
	}
	t.Fatal("The relay forwarded no answered start_worker call for the worker.")
	return nil
}

var sprintNineBranchForm = regexp.MustCompile(`^lgtm/builder-([0-9]+)-([0-9a-f]{6})$`)

// requireServerBranch checks a branch that the server chose for a builder: the number of the
// worker's name, and the last six hexadecimal digits of the worker's identifier.
func requireSprintNineServerBranch(t *testing.T, branch string, worker *webv1.Agent) {
	t.Helper()
	parts := sprintNineBranchForm.FindStringSubmatch(branch)
	if parts == nil {
		t.Fatalf("The worker's branch %q is not of the form lgtm/builder-<number>-<six characters>.", branch)
	}
	fields := strings.Fields(worker.GetName())
	if len(fields) == 0 || fields[len(fields)-1] != parts[1] {
		t.Fatalf("The branch %q does not carry the number of the worker's name %q.", branch, worker.GetName())
	}
	digits := strings.ToLower(strings.ReplaceAll(worker.GetId(), "-", ""))
	if len(digits) < 6 || digits[len(digits)-6:] != parts[2] {
		t.Fatalf("The branch %q does not end in the last six hexadecimal digits of the worker's identifier.", branch)
	}
}

// worktreeOf waits until the worker's record holds its worktree path and the worker works or is idle.
func (f *sprintNineFixture) worktreeOf(t *testing.T, workerID string) *webv1.Agent {
	t.Helper()
	return f.log.wait(t, sprintSixWait, "the worker's worktree on its record", workerID, func(agent *webv1.Agent) bool {
		return agent.GetWorktreePath() != "" && (agent.GetState() == webv1.AgentState_AGENT_STATE_WORKING || sprintFiveIdle(agent))
	})
}

// commit commits every change of a worktree, as a worker's own commit does.
func sprintNineCommit(t *testing.T, dir, message string) string {
	t.Helper()
	sprintSevenGit(t, dir, "add", "--all")
	sprintSevenGit(t, dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false",
		"commit", "-m", message)
	return sprintSevenGit(t, dir, "rev-parse", "HEAD")
}

// branchCommit returns the commit of a branch of the lead's repository, or an empty text.
func sprintNineBranchCommit(t *testing.T, checkout, branch string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	cmd.Dir = checkout
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

func sprintNineMissing(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist)
}

func sprintNineRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("Could not read the file %s that the worker wrote.", filepath.Base(path))
	}
	return string(data)
}

// sprintNineGuardRecord is the part of the client's guard record that the checks of issue 1804
// read. The format is the client's.
type sprintNineGuardRecord struct {
	AgentID       string `json:"agent_id"`
	StartID       string `json:"start_id"`
	Phase         string `json:"phase"`
	SupervisorPID int    `json:"supervisor_pid"`
	GuardPID      int    `json:"guard_pid"`
	GroupID       int    `json:"group_id"`
}

// guarded waits for the guarded record of a start and requires its group alive.
func (f *sprintNineFixture) guarded(t *testing.T, startID string) sprintNineGuardRecord {
	t.Helper()
	waitFor(t, 20*time.Second, "the guarded record of the start", func() bool {
		record, ok := readLifecycleGuardRecord(f.opts.StateDir, startID)
		return ok && record.Phase == lifecycleGuardedPhase
	})
	sum := readSprintNineGuardRecord(t, f.opts.StateDir, startID)
	if sum.GroupID <= 1 || sum.SupervisorPID <= 1 || sum.GroupID == unix.Getpgrp() || !sprintFiveGroupAlive(sum.GroupID) ||
		!lifecycleProcessAlive(sum.SupervisorPID) {
		t.Fatal("The guard record names no live agent group and supervisor.")
	}
	// The group was recorded by the client for this check's own agent. A check that fails leaves it
	// to this cleanup, which runs before the fixture stops its client.
	t.Cleanup(func() {
		if sprintFiveGroupAlive(sum.GroupID) {
			_ = unix.Kill(-sum.GroupID, unix.SIGKILL)
		}
	})
	return sum
}

func readSprintNineGuardRecord(t *testing.T, stateDir, startID string) sprintNineGuardRecord {
	t.Helper()
	path := filepath.Join(stateDir, "runner", sprintNineGuardFile(startID))
	var record sprintNineGuardRecord
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &record) != nil {
		t.Fatal("Could not read the client's guard record of the start.")
	}
	return record
}

// sprintNineGuardFile is the name of a start's guard record, as readLifecycleGuardRecord reads it.
func sprintNineGuardFile(startID string) string {
	sum := sha256.Sum256([]byte(startID))
	return hex.EncodeToString(sum[:]) + ".json"
}

// restartOrExit starts the next client and waits until the server welcomes its stream, or until
// the process exits. It returns nil when the process exited first.
func (f *sprintNineFixture) restartOrExit(t *testing.T) *relayLeg {
	t.Helper()
	f.proc = f.startProcess(t, nil)
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case leg := <-f.arrivals:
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
				f.leg = leg
				return leg
			}
		case <-f.proc.done:
			return nil
		case <-time.After(time.Until(deadline)):
		}
	}
	t.Fatal("Timed out waiting for the next client to connect or exit.")
	return nil
}

// clientLog returns what a client subprocess wrote to its error output.
func sprintNineClientLog(p *lifecycleProcess) string {
	data, _ := os.ReadFile(filepath.Join(p.control, "client.log"))
	return string(data)
}

// TestSprintNineStandIn proves the stand-in's additions of sprint 9, so that a paired check that
// fails names the product and not the stand-in. It needs no database.
func TestSprintNineStandIn(t *testing.T) {
	standIn := buildSprintSixStandIn(t, t.TempDir())
	t.Run("Write", parallel(func(t *testing.T) {
		folder := t.TempDir()
		cmd, input := runSprintNineStandIn(t, standIn, folder,
			nineWriteFile("notes/work.txt", "first text"), nineWriteFile("../outside.txt", "never written"), nineText("written"))
		_ = input.Close()
		_ = cmd.Wait()
		if got := sprintNineRead(t, filepath.Join(folder, "notes", "work.txt")); got != "first text" {
			t.Fatalf("The stand-in wrote %q, want the configured text.", got)
		}
		if !sprintNineMissing(filepath.Join(filepath.Dir(folder), "outside.txt")) {
			t.Fatal("The stand-in wrote a file outside its folder.")
		}
	}))
	t.Run("Linger", parallel(func(t *testing.T) {
		cmd, input := runSprintNineStandIn(t, standIn, t.TempDir(), nineLinger(), nineText("lingering"))
		exited := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(exited)
		}()
		_ = input.Close()
		select {
		case <-exited:
			t.Fatal("The lingering stand-in exited when its input closed.")
		case <-time.After(500 * time.Millisecond):
		}
		_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
		receive(t, exited, "the killed stand-in to exit")
	}))
}

// runSprintNineStandIn starts the stand-in in its own group, opens a session in the folder and
// plays one turn of the actions until its prompt is answered. The caller closes the input.
func runSprintNineStandIn(t *testing.T, standIn, folder string, actions ...sprintNineAction) (*exec.Cmd, io.WriteCloser) {
	t.Helper()
	config := sprintNineConfig{sprintSixConfig: sprintSixControlConfig(), Turns: [][]sprintNineAction{actions}}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	config.Marks, config.Journal = filepath.Join(dir, "mark-"), filepath.Join(dir, "journal")
	body, err := json.Marshal(config)
	if err != nil || os.WriteFile(path, body, 0o600) != nil {
		t.Fatal("Could not write the configuration of the stand-in.")
	}
	cmd := exec.Command(standIn, path)
	cmd.Dir, cmd.Env = dir, []string{}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("Could not open the input of the stand-in.")
	}
	output, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		t.Fatal("Could not start the stand-in.")
	}
	t.Cleanup(func() {
		// The stand-in leads its own group, which only this control started.
		_ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
	})
	reader := bufio.NewReader(output)
	send := func(id int, method string, params any) {
		data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if _, err := input.Write(append(data, '\n')); err != nil {
			t.Fatal("Could not write to the stand-in.")
		}
	}
	answered := func(id int) {
		for {
			line, err := reader.ReadBytes('\n')
			var frame struct {
				ID *int `json:"id"`
			}
			if json.Unmarshal(line, &frame) == nil && frame.ID != nil && *frame.ID == id {
				return
			}
			if err != nil {
				t.Fatalf("The stand-in ended before it answered request %d.", id)
			}
		}
	}
	send(1, "initialize", map[string]any{"protocolVersion": 1})
	answered(1)
	send(2, "session/new", sprintFiveSessionNew(folder))
	answered(2)
	send(3, "session/prompt", map[string]any{"sessionId": sprintSixSession, "prompt": []map[string]string{{"type": "text", "text": "goal"}}})
	answered(3)
	return cmd, input
}
