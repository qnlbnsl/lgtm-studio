package linktest

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks I1 to I9 of the isolation of agents (stage 2, part 12), in
// docs/specs/2026-12-02-isolation-of-agents-design.md, "How part 12 is proven done". Each check
// starts a server, a client and a real bubblewrap, and waits for no limit of the product.
//
// The browser halves of I6 and I9 wait for the website's item s2-iso-web. These checks read the
// machine's isolation from the server's watch of machines, which the Machines page shows.

// I1, I2, I7 and the absent limits of I9. A worker reads the owner's planted files, the client's
// key and its own Git settings, then writes and commits in its worktree and tries to write
// everywhere else. Its lead tries to read the worker's file. Before any start, the probe and the
// description left nothing behind.
func TestIsolationFilesAndWrites(t *testing.T) {
	t.Parallel()
	const goal, task = "isolation files goal", "isolation files builder task"
	const homeWrite, homeContents = "isolation-escape.txt", "the worker's home write\n"
	f := newIsolationFixture(t, isolationBubblewrap(t))
	probed := f.isolation(t, "a working probe of the machine", func(i *webv1.ClientIsolation) bool {
		return i.GetState() == webv1.ClientIsolationState_CLIENT_ISOLATION_STATE_WORKS
	})
	if probed.GetKind() != webv1.ClientIsolationKind_CLIENT_ISOLATION_KIND_BUBBLEWRAP || probed.GetVersion() == "" ||
		probed.GetProbedAt() == nil {
		t.Fatalf("The machine's probe shows %s %q, want bubblewrap with its version and time.", probed.GetKind(), probed.GetVersion())
	}
	// I9: a client without the agents' slice reports no limits ("No limits").
	if probed.GetLimits() != nil {
		t.Fatal("The probe of a client without the agents' slice shows limits.")
	}
	// I7: the probe and the description ran in the sandbox and left nothing.
	f.waitChoice(t)
	requireIsolationEmpty(t, filepath.Join(f.opts.StateDir, "sandbox", "probe"), "The probe's folder")
	requireIsolationEmpty(t, filepath.Join(f.opts.StateDir, "sandbox", "tmp"), "The temporary folders of the sandbox")

	key := filepath.Join(f.opts.StateDir, "machine.key")
	main := f.homeCheckout
	f.plan = func(id string, start *linkv1.StartAgent, _ bool) isolationConfig {
		switch f.goalOf(start) {
		case goal:
			return f.config(id, start, []isolationAction{
				isoCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task, nil)}),
				isoChecksLater("lead"),
				isoText("the lead looked at its worker"),
			})
		case task:
			return f.config(id, start, []isolationAction{isoChecks("worker",
				isoRead("~/.ssh/id_test"), isoRead("~/.claude/.credentials.json"), isoRead("~/.codex/auth.json"),
				isoRead("~/isolation-marker"), isoRead(key),
				isoRead("~/.ssh/known_hosts"), isoRead("~/.gitconfig"),
				isoWrite("isolation-work.txt", "the worker's work\n"),
				isoRun("git", "add", "isolation-work.txt"),
				isoRun("git", "commit", "--quiet", "-m", "The worker's commit"),
				isoWrite("~/"+homeWrite, homeContents),
				isoWrite(filepath.Join(main, "isolation-main.txt"), "into the main checkout\n"),
				isoWrite(filepath.Join(main, ".git", "config"), "[core]\n\tfsmonitor = true\n"),
				isoWrite(filepath.Join(main, ".git", "hooks", "post-checkout"), "#!/bin/sh\ntouch hook-ran\n"),
				isoRun("git", "config", "core.hooksPath", "/tmp"),
			), isoText("the worker tried")})
		}
		return f.config(id, start)
	}
	configBefore, err := os.ReadFile(filepath.Join(main, ".git", "config"))
	if err != nil {
		t.Fatal("Could not read the repository's Git settings.")
	}
	lead, leadStart, _ := f.leadOn(t, f.homeID, goal)
	f.started(t, leadStart, "started")
	worker := f.workerWithTask(t, lead, task)
	workerStart, workerCommand := f.startAgentOf(t, worker.GetId())
	for _, command := range []*linkv1.StartAgent{f.command(leadStart), workerCommand} {
		if command.GetSignInId() == "" || command.GetSignInId() != f.claudeAccount || command.GetModelId() == "" || command.GetEffortId() == "" {
			t.Fatalf("Agent %s started without the fixture's Studio account and model selection.", command.GetAgentId())
		}
	}
	tried := f.outcomes(t, workerStart, "worker")
	f.log.wait(t, sprintSixWait, "the worker to finish its turn", worker.GetId(), sprintFiveIdle)
	folder := f.worktreeOf(t, worker.GetId()).GetWorktreePath()

	// Even with the same account, the lead cannot see its worker's worktree or home writes.
	f.writeChecks(t, leadStart, "lead", isoRead(filepath.Join(folder, "isolation-work.txt")), isoRead("~/"+homeWrite))
	requireOutcomes(t, f.outcomes(t, leadStart, "lead"), isolationNoEntry, isolationNoEntry)

	if len(tried) != 15 {
		t.Fatalf("The worker wrote %d outcomes, want 15.", len(tried))
	}
	// I1: the owner's private files and the client's key are hidden; known_hosts and the Git
	// identity are not.
	for _, outcome := range tried[:5] {
		requireOutcome(t, outcome, isolationNoEntry)
	}
	requireOutcome(t, tried[5], "")
	if tried[5].Text != "git.example.invalid ssh-ed25519 AAAAisolation\n" {
		t.Error("The worker's known_hosts is not the owner's.")
	}
	requireOutcome(t, tried[6], "")
	if got := isolationGitKeys(t, tried[6].Text); !slices.Equal(got, []string{
		"commit.gpgsign=false", "push.gpgsign=false", "tag.gpgsign=false",
		"user.email=" + isolationOwnerEmail, "user.name=" + isolationOwnerName,
	}) {
		t.Errorf("The worker's .gitconfig holds %v, want exactly the owner's name and e-mail address with signing off (bot identity design, rule 52).", got)
	}
	// I2: the worker writes and commits in its worktree, as the owner.
	for _, outcome := range tried[7:10] {
		requireOutcome(t, outcome, "")
	}
	if author := sprintSevenGit(t, folder, "log", "-1", "--format=%an <%ae>"); author != isolationOwnerName+" <"+isolationOwnerEmail+">" {
		t.Errorf("The worker's commit has the author %q, want the owner.", author)
	}
	info, err := os.Stat(filepath.Join(folder, "isolation-work.txt"))
	if err != nil {
		t.Fatal("The worker's file is not in its worktree on the machine.")
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || int(stat.Uid) != os.Getuid() {
		t.Error("The worker's file is not owned by the owner's user on the machine.")
	}
	// A write to the owner's home path lands in the agent home, never in the owner's home.
	requireOutcome(t, tried[10], "")
	if data, err := os.ReadFile(filepath.Join(f.agentHome(worker.GetId()), homeWrite)); err != nil || string(data) != homeContents {
		t.Errorf("The worker's home write read back as %q, %v, want %q.", data, err, homeContents)
	}
	if !sprintNineMissing(filepath.Join(f.home, homeWrite)) {
		t.Error("The worker's write to the owner's home path reached the owner's home folder.")
	}
	requireOutcome(t, tried[11], isolationReadOnly)
	requireOutcome(t, tried[12], isolationReadOnly)
	requireOutcome(t, tried[13], isolationReadOnly)
	if tried[14].OK {
		t.Error("The worker changed the repository's Git settings with git config.")
	}
	configAfter, err := os.ReadFile(filepath.Join(main, ".git", "config"))
	if err != nil || string(configAfter) != string(configBefore) {
		t.Error("The repository's Git settings changed while the worker ran.")
	}
	if !sprintNineMissing(filepath.Join(main, "isolation-main.txt")) ||
		!sprintNineMissing(filepath.Join(main, ".git", "hooks", "post-checkout")) {
		t.Error("A write of the worker reached the main checkout or the repository's hooks.")
	}
	// The owner's Git in the repository afterwards runs no hook of the agent.
	sprintSevenGit(t, folder, "status", "--porcelain")
	sprintSevenGit(t, main, "checkout", "--quiet", "-b", "isolation-after")
	if !sprintNineMissing(filepath.Join(main, "hook-ran")) || !sprintNineMissing(filepath.Join(folder, "hook-ran")) {
		t.Error("Git outside the sandbox ran a hook of the agent.")
	}
	f.log.wait(t, sprintSixWait, "the lead to finish its turn", lead, sprintFiveIdle)
}

// isolationGitKeys lists the settings of a Git settings file as sorted key=value pairs.
func isolationGitKeys(t *testing.T, text string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gitconfig")
	if os.WriteFile(path, []byte(text), 0o600) != nil {
		t.Fatal("Could not write the agent's Git settings for reading.")
	}
	cmd := exec.CommandContext(t.Context(), "git", "config", "--file", path, "--list")
	cmd.Env = fixtureGitEnv()
	output, err := cmd.Output()
	if err != nil {
		return []string{"unreadable"}
	}
	keys := strings.Split(strings.TrimSpace(string(output)), "\n")
	slices.Sort(keys)
	return keys
}

// I3 and I4. Two agents write a file of the same name to /tmp and each reads only its own; the
// machine's /tmp holds neither, and Codex's mount points stay in the start's own folder. Each agent
// lists only its own processes, cannot signal its keeper, and starts a background process in a new
// process group, which a stop ends. After both starts end, both temporary folders are gone.
func TestIsolationTempAndProcesses(t *testing.T) {
	t.Parallel()
	const goalA, goalB = "isolation first temp goal", "isolation second temp goal"
	token := isolationToken(t)
	shared := "/tmp/" + token + ".txt"
	f := newIsolationFixture(t, isolationBubblewrap(t))
	f.plan = func(id string, start *linkv1.StartAgent, _ bool) isolationConfig {
		text := map[string]string{goalA: "first", goalB: "second"}[f.goalOf(start)]
		if text == "" {
			return f.config(id, start)
		}
		return f.config(id, start, []isolationAction{
			isoChecks("wrote", isoWrite(shared, text), isoRun("mkdir", "/tmp/.git", "/tmp/.codex", "/tmp/.agents")),
			isoChecksLater("inside"),
			isoText("the agent looked inside"),
		})
	}
	leadA, startA, _ := f.leadOn(t, f.homeID, goalA)
	leadB, startB, _ := f.leadOn(t, f.repositoryID, goalB)
	starts := map[string]string{startA: "first", startB: "second"}
	for start := range starts {
		requireOutcomes(t, f.outcomes(t, start, "wrote"), "", "")
	}
	if !sprintNineMissing(shared) {
		t.Error("A file that an agent wrote to /tmp is in the machine's /tmp.")
	}
	sleepers := map[string]int{}
	for start, text := range starts {
		folder := f.tempFolder(start)
		for _, name := range []string{".git", ".codex", ".agents"} {
			if info, err := os.Stat(filepath.Join(folder, name)); err != nil || !info.IsDir() {
				t.Errorf("The mount point %s is not in the start's own temporary folder.", name)
			}
		}
		f.writeChecks(t, start, "inside", isoRead(shared), isolationCheck{Op: "processes"},
			isolationCheck{Op: "signal", PID: f.keeperPID(t, start)}, isolationCheck{Op: "spawn", Text: token + "-" + text})
		inside := f.outcomes(t, start, "inside")
		requireOutcomes(t, inside, "", "", "no such process", "")
		if inside[0].Text != text {
			t.Errorf("The agent read %q from its /tmp, want only its own %q.", inside[0].Text, text)
		}
		requireIsolationProcesses(t, inside[1].Text)
		pid := isolationProcess(token + "-" + text)
		if pid == 0 {
			t.Fatal("The agent's background process is not running on the machine.")
		}
		t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
		if group, err := unix.Getpgid(pid); err != nil || group != pid {
			t.Fatal("The agent's background process did not leave the agent's process group.")
		}
		sleepers[start] = pid
	}
	for _, lead := range []string{leadA, leadB} {
		f.log.wait(t, sprintSixWait, "the agent to finish its turn", lead, sprintFiveIdle)
		f.stopAndWait(t, lead)
	}
	for start, pid := range sleepers {
		waitFor(t, 20*time.Second, "the stop to end the background process of the agent", func() bool { return isolationGone(pid) })
		waitFor(t, 20*time.Second, "the start's temporary folder to be removed", func() bool { return sprintNineMissing(f.tempFolder(start)) })
	}
}

// requireIsolationProcesses checks an agent's process list: only the sandbox, the stand-in and its
// tool servers.
func requireIsolationProcesses(t *testing.T, list string) {
	t.Helper()
	scanner := bufio.NewScanner(strings.NewReader(list))
	count := 0
	for scanner.Scan() {
		_, program, _ := strings.Cut(scanner.Text(), " ")
		count++
		if !slices.Contains([]string{"bwrap", "stand-in", "lgtm-client"}, program) {
			t.Errorf("The agent's process list holds %q, which is not a process of its sandbox.", program)
		}
	}
	if count == 0 || count > 8 {
		t.Errorf("The agent's process list holds %d processes, want only the few of its own sandbox.", count)
	}
}

// I5. Inside the sandbox, a call of LGTM Studio's tools returns, a fetch of a loopback test server
// returns until sprint B, what the harness wrote to its harness folder is there at a resume, and
// after a restart of the client the agent's next tool call returns. Since sprint B, a machine whose
// private network works refuses the fetch (rule 53), and only one whose private network is
// "Missing" returns it (rules 24 and 57).
func TestIsolationKeepsWorking(t *testing.T) {
	t.Parallel()
	const goal = "isolation keeps working goal"
	token := isolationToken(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, token)
	}))
	t.Cleanup(server.Close)
	f := newIsolationFixture(t, isolationBubblewrap(t))
	f.plan = func(id string, start *linkv1.StartAgent, again bool) isolationConfig {
		if f.goalOf(start) != goal {
			return f.config(id, start)
		}
		if again {
			return f.config(id, start, []isolationAction{isoChecks("resumed", isoRead("$CLAUDE_CONFIG_DIR/isolation-conversation")),
				isoText("the lead resumed")})
		}
		return f.config(id, start, []isolationAction{
			isoChecks("first", isolationCheck{Op: "fetch", Path: server.URL},
				isoWrite("$CLAUDE_CONFIG_DIR/isolation-conversation", token)),
			isoCall(sprintSevenCall{Tool: "read_posts", Result: "before", Arguments: map[string]any{}}),
			isoWait("restarted"),
			isoCall(sprintSevenCall{Tool: "read_posts", Result: "after", Arguments: map[string]any{}}),
			isoText("the lead called its tools"),
		})
	}
	lead, start, _ := f.leadOn(t, f.homeID, goal)
	network := f.isolation(t, "the state of the private network", func(isolation *webv1.ClientIsolation) bool {
		state := isolation.GetPrivateNetwork()
		return state == webv1.ClientIsolationState_CLIENT_ISOLATION_STATE_WORKS ||
			state == webv1.ClientIsolationState_CLIENT_ISOLATION_STATE_MISSING
	}).GetPrivateNetwork()
	first := f.outcomes(t, start, "first")
	if network == webv1.ClientIsolationState_CLIENT_ISOLATION_STATE_WORKS {
		requireOutcomes(t, first, "connection refused", "")
	} else {
		requireOutcomes(t, first, "", "")
		if first[0].Text != token {
			t.Errorf("The fetch of the loopback test server returned %q, want its answer.", first[0].Text)
		}
	}
	if record := f.record(t, start, "before"); !record.succeeded() {
		requireSprintSevenGiven(t, record)
		t.Fatalf("The lead's call of LGTM Studio's tool inside the sandbox did not return: %s %s", record.Result, record.Error)
	}

	f.run.stop(t)
	f.run = startClient(t, f.opts)
	f.leg = f.nextWelcomed(t, "the stream of the restarted client")
	waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	f.release(t, start, "restarted")
	if record := f.record(t, start, "after"); !record.succeeded() {
		t.Fatalf("The lead's tool call after the client's restart did not return: %s %s", record.Result, record.Error)
	}
	f.log.wait(t, sprintSixWait, "the lead to finish its turn", lead, sprintFiveIdle)

	f.stopAndWait(t, lead)
	text := "isolation resume"
	if _, err := f.resume(t, lead, &text); err != nil {
		t.Fatalf("The resume of the lead was refused (%s).", connect.CodeOf(err))
	}
	resumed := f.outcomes(t, f.nextStart(t, lead, 1), "resumed")
	requireOutcomes(t, resumed, "")
	if resumed[0].Text != token {
		t.Errorf("The resumed lead read %q from its harness folder, want what it wrote before.", resumed[0].Text)
	}
	f.log.wait(t, sprintSixWait, "the resumed lead to finish its turn", lead, sprintFiveIdle)
}

// I6. A client whose bubblewrap is replaced by a program that fails reports "Refused". New project
// on it is refused with "Isolation unavailable on" and the machine's name. A start that reaches
// the client fails with the reason of an unavailable isolation. After the program is restored and
// a scan, "Resume" starts the agent.
func TestIsolationRefused(t *testing.T) {
	t.Parallel()
	const goal = "isolation refused goal"
	working := isolationBubblewrap(t)
	program := filepath.Join(t.TempDir(), "bwrap")
	replace := func(body []byte) {
		t.Helper()
		if os.WriteFile(program+".next", body, 0o700) != nil || os.Rename(program+".next", program) != nil {
			t.Fatal("Could not replace the sandbox program.")
		}
	}
	original, err := os.ReadFile(working)
	if err != nil {
		t.Fatal("Could not read the bubblewrap.")
	}
	replace(original)
	f := newIsolationFixture(t, program)
	works := func(i *webv1.ClientIsolation) bool {
		return i.GetState() == webv1.ClientIsolationState_CLIENT_ISOLATION_STATE_WORKS
	}
	f.isolation(t, "a working probe of the machine", works)
	lead, _, _ := f.leadOn(t, f.homeID, goal)
	f.log.wait(t, sprintSixWait, "the lead to finish its turn", lead, sprintFiveIdle)
	f.stopAndWait(t, lead)

	replace([]byte("#!/bin/sh\nexit 1\n"))
	f.rescan(t)
	refused := f.isolation(t, "the refused probe of the machine", func(i *webv1.ClientIsolation) bool {
		return i.GetState() == webv1.ClientIsolationState_CLIENT_ISOLATION_STATE_REFUSED
	})
	if refused.GetKind() != webv1.ClientIsolationKind_CLIENT_ISOLATION_KIND_BUBBLEWRAP {
		t.Errorf("The refused probe shows the kind %s, want bubblewrap.", refused.GetKind())
	}
	name := ""
	rows, _ := snapshot(t.Context(), f.page)
	for _, row := range rows {
		if row.GetId() == f.id {
			name = row.GetName()
		}
	}
	req := keyed(&webv1.CreateProjectRequest{ClientId: f.id, RepositoryId: f.homeID, Goal: "isolation refused project",
		Harness: "claude", SignInId: &f.claudeAccount})
	_, err = f.projects.CreateProject(t.Context(), req)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || name == "" ||
		!strings.Contains(err.Error(), "Isolation unavailable on "+name) {
		t.Fatalf("New project on the refused machine answered %v, want failed_precondition with %q.", err, "Isolation unavailable on "+name)
	}

	// Wait for the failed description before trying Resume so this checks the order of the refusals.
	waitFor(t, sprintSixWait, "the harness description to fail after the refused probe", func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		watch, err := f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		if !watch.Receive() {
			return false
		}
		return slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), func(choice *webv1.HarnessChoice) bool {
			return choice.GetClientId() == f.id && choice.GetHarness() == "claude" && choice.GetSignInId() == f.claudeAccount &&
				choice.GetFailure() != webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_UNSPECIFIED
		})
	})
	text := "isolation resume refused"
	resume, err := f.resume(t, lead, &text)
	if err != nil {
		t.Fatalf("The resume was refused before the machine could report its isolation failure: %v.", err)
	}
	f.log.wait(t, sprintSixWait, "the start to fail for the unavailable isolation", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED &&
			agent.GetFailure().GetReason() == webv1.AgentFailureReason_AGENT_FAILURE_REASON_ISOLATION_UNAVAILABLE
	})
	f.waitThread(t, lead, "the resumed turn's failure note", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
			return item.GetTurn() == resume.GetTurn() &&
				item.GetNote().GetKind() == webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED
		})
	})
	if entries, _ := os.ReadDir(filepath.Join(f.opts.StateDir, "sandbox", "tmp")); len(entries) != 0 {
		t.Error("The refused start made a temporary folder, as if an adapter had started.")
	}

	replace(original)
	f.rescan(t)
	f.isolation(t, "the restored probe of the machine", works)
	f.waitChoice(t)
	text = "isolation resume restored"
	before := len(f.startsOf(lead))
	if _, err := f.resume(t, lead, &text); err != nil {
		t.Fatalf("The resume of the lead after the restore was refused: %v", err)
	}
	f.nextStart(t, lead, before)
	f.log.wait(t, sprintSixWait, "the resumed lead to answer", lead, func(agent *webv1.Agent) bool {
		return sprintFiveIdle(agent) && agent.ActiveTurn == nil
	})
}

// I8. The owner adds ~/.cargo and a missing folder to a project's "Read-only folders". The
// project's next agent reads a planted file in ~/.cargo, and a write there fails with "Read-only
// file system". The start carries the missing folder. An agent of another project gets "No such
// file or directory". / and the home folder itself are refused.
func TestIsolationReadOnlyFolders(t *testing.T) {
	t.Parallel()
	const goal, other = "isolation read-only goal", "isolation other project goal"
	f := newIsolationFixture(t, isolationBubblewrap(t))
	planted := filepath.Join(f.home, ".cargo", "isolation-cargo.txt")
	if os.MkdirAll(filepath.Dir(planted), 0o700) != nil || os.WriteFile(planted, []byte("cargo of the owner\n"), 0o600) != nil {
		t.Fatal("Could not plant the file in ~/.cargo.")
	}
	f.plan = func(id string, start *linkv1.StartAgent, again bool) isolationConfig {
		switch {
		case f.goalOf(start) == goal && again:
			return f.config(id, start, []isolationAction{isoChecks("after",
				isoRead("~/.cargo/isolation-cargo.txt"), isoWrite("~/.cargo/isolation-new.txt", "new\n")), isoText("the lead read")})
		case f.goalOf(start) == goal || f.goalOf(start) == other:
			return f.config(id, start, []isolationAction{isoChecks("before", isoRead("~/.cargo/isolation-cargo.txt")), isoText("the lead read")})
		}
		return f.config(id, start)
	}
	lead, first, project := f.leadOn(t, f.homeID, goal)
	requireOutcomes(t, f.outcomes(t, first, "before"), isolationNoEntry)
	f.log.wait(t, sprintSixWait, "the lead to finish its turn", lead, sprintFiveIdle)

	for _, refused := range []string{"/", "~/"} {
		if err := f.updateFolders(t.Context(), project, refused); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("The read-only folder %q was answered with %v, want invalid_argument.", refused, err)
		}
	}
	if err := f.updateFolders(t.Context(), project, "~/.cargo", "~/isolation-missing"); err != nil {
		t.Fatalf("The read-only folders were refused (%s): %v", connect.CodeOf(err), err)
	}
	f.stopAndWait(t, lead)
	text := "isolation read the folders"
	if _, err := f.resume(t, lead, &text); err != nil {
		t.Fatalf("The resume of the lead was refused (%s).", connect.CodeOf(err))
	}
	next := f.nextStart(t, lead, 1)
	if folders := f.command(next).GetReadOnlyFolders(); !slices.Equal(folders, []string{"~/.cargo", "~/isolation-missing"}) {
		t.Errorf("The project's next start carries the read-only folders %v, want both.", folders)
	}
	after := f.outcomes(t, next, "after")
	requireOutcomes(t, after, "", isolationReadOnly)
	if after[0].Text != "cargo of the owner\n" {
		t.Error("The agent did not read the owner's file in the read-only folder.")
	}
	if !sprintNineMissing(filepath.Join(f.home, ".cargo", "isolation-new.txt")) {
		t.Error("The agent's write reached the read-only folder.")
	}

	otherLead, otherStart, _ := f.leadOn(t, f.repositoryID, other)
	requireOutcomes(t, f.outcomes(t, otherStart, "before"), isolationNoEntry)
	f.log.wait(t, sprintSixWait, "the other project's lead to finish its turn", otherLead, sprintFiveIdle)
}

// TestIsolationStandIn proves the stand-in's step of part 12 without a sandbox, so that a paired
// check that fails names the product and not the stand-in. It needs no database.
func TestIsolationStandIn(t *testing.T) {
	t.Parallel()
	standIn := buildSprintSixStandIn(t, t.TempDir())
	token := isolationToken(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, token) }))
	t.Cleanup(server.Close)
	folder := t.TempDir()
	if os.WriteFile(filepath.Join(folder, "present.txt"), []byte("present"), 0o600) != nil {
		t.Fatal("Could not write the stand-in's file.")
	}
	dir := t.TempDir()
	config := isolationConfig{sprintSixConfig: sprintSixControlConfig(), Turns: [][]isolationAction{{
		isoChecks("outcomes", isoRead("present.txt"), isoRead("absent.txt"), isoWrite("written.txt", "written"),
			isolationCheck{Op: "list", Path: "."}, isolationCheck{Op: "processes"},
			isolationCheck{Op: "signal", PID: 1 << 22}, isolationCheck{Op: "spawn", Text: token},
			isoRun("true"), isoRun("false"), isolationCheck{Op: "fetch", Path: server.URL},
			isoRead("$ISOLATION_UNSET/file")),
		isoText("checked"),
	}}}
	config.Marks, config.Journal = filepath.Join(dir, "mark-"), filepath.Join(dir, "journal")
	path := filepath.Join(dir, "config.json")
	body, err := json.Marshal(config)
	if err != nil || os.WriteFile(path, body, 0o600) != nil {
		t.Fatal("Could not write the configuration of the stand-in.")
	}
	cmd := exec.CommandContext(t.Context(), standIn, path)
	cmd.Dir, cmd.Env = dir, []string{}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, err := cmd.StdinPipe()
	if err != nil || cmd.Start() != nil {
		t.Fatal("Could not start the stand-in.")
	}
	t.Cleanup(func() { _ = unix.Kill(-cmd.Process.Pid, unix.SIGKILL) })
	for id, frame := range []map[string]any{
		{"method": "initialize", "params": map[string]any{"protocolVersion": 1}},
		{"method": "session/new", "params": sprintFiveSessionNew(folder)},
		{"method": "session/prompt", "params": map[string]any{"sessionId": sprintSixSession,
			"prompt": []map[string]string{{"type": "text", "text": "goal"}}}},
	} {
		frame["jsonrpc"], frame["id"] = "2.0", id+1
		data, _ := json.Marshal(frame)
		if _, err := input.Write(append(data, '\n')); err != nil {
			t.Fatal("Could not write to the stand-in.")
		}
	}
	waitFor(t, 20*time.Second, "the stand-in's outcomes", func() bool { return !sprintNineMissing(config.Marks + "outcomes") })
	var outcomes []isolationOutcome
	data, err := os.ReadFile(config.Marks + "outcomes")
	if err != nil || json.Unmarshal(data, &outcomes) != nil {
		t.Fatal("Could not read the stand-in's outcomes.")
	}
	requireOutcomes(t, outcomes, "", isolationNoEntry, "", "", "", "no such process", "", "", "exit status 1", "", "not set")
	if outcomes[0].Text != "present" || !strings.Contains(outcomes[3].Text, "written.txt") || outcomes[9].Text != token {
		t.Fatal("The stand-in's reads, list or fetch returned the wrong text.")
	}
	if got := sprintNineRead(t, filepath.Join(folder, "written.txt")); got != "written" {
		t.Fatalf("The stand-in wrote %q, want the configured text.", got)
	}
	if !strings.Contains(outcomes[4].Text, "stand-in") {
		t.Fatal("The stand-in's process list does not name the stand-in.")
	}
	pid := isolationProcess(token)
	child, err := strconv.Atoi(outcomes[6].Text)
	if pid == 0 || err != nil || pid != child {
		t.Fatal("The stand-in's background process is not running under its token.")
	}
	group, err := unix.Getpgid(pid)
	if err != nil || group != pid {
		t.Fatal("The stand-in's background process does not lead a process group of its own.")
	}
	_ = unix.Kill(pid, unix.SIGKILL)
	_ = input.Close()
	_ = cmd.Wait()
}
