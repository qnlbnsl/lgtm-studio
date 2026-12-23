package architecture

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
)

// secondName is the name with which the owner approves the second client.
const secondName = "Second machine"

// TestArchitectureSecondClient checks the row "Modes: in Connect, the chosen client scans its own
// checkout, and the server keeps the job" of docs/architecture-floorplan-parity.md.
//
// The server runs in the dedicated profile with a disposable PostgreSQL and vault, as a separate
// server of Connect does. Two clients join it with tokens of the Machines page. The first is the
// client of the other tests, inside the test process. The second is the built lgtm-client program
// in a process of its own, with its own home, state folder, identity and connection, and a search
// path that holds only a recording Git, so no harness can start. Both run on this one computer.
//
// One repository has a checkout on each client. The person starts a scan of the second client's
// checkout. The test checks that the job and the saved graph name the second client, and that only
// the second client's Git ran the scanner.
//
// It runs inside deploy/test/with-postgres.sh, and skips without it.
func TestArchitectureSecondClient(t *testing.T) {
	// Serial. The stacks share the Git command log installed by TestMain.
	if os.Getenv("LGTM_TEST_POSTGRES") == "" {
		t.Skip("Run inside deploy/test/with-postgres.sh, which starts the disposable PostgreSQL of the dedicated profile.")
	}
	began := time.Now()
	program := buildClient(t)
	s := startStackIn(t, false)
	t.Logf("The server and the first client are ready after %s.", time.Since(began).Round(time.Millisecond))

	second := s.startSecondClient(t, program)
	t.Logf("The second client %s is online after %s.", second.id, time.Since(began).Round(time.Millisecond))
	if second.id == s.machineID {
		t.Fatal("The two clients share one identity.")
	}

	// One repository: the first client holds the original checkout, the second client a clone.
	original := shopCheckout(t)
	head := git(t, original, "rev-parse", "HEAD")
	clone := filepath.Join(privateFolder(t), "shop")
	git(t, filepath.Dir(clone), "clone", "--quiet", "file://"+original, clone)
	shop := s.addRepository(t, original)
	theirs := s.attachCheckout(t, shop.id, second.id, clone)
	if theirs.folderID == shop.folderID {
		t.Fatal("The checkout of the second client has the folder of the first.")
	}

	// The checkouts of the repository name their clients, as the start panel shows them.
	listed, err := s.files.ListCheckouts(t.Context(), connect.NewRequest(&webv1.ListCheckoutsRequest{RepositoryId: shop.id}))
	if err != nil {
		t.Fatalf("ListCheckouts failed (%s: %v).", connect.CodeOf(err), err)
	}
	clients := map[string]string{}
	for _, checkout := range listed.Msg.GetCheckouts() {
		clients[checkout.GetRef().GetFolderId()] = checkout.GetClientId() + " " + checkout.GetClientName()
		t.Logf("Checkout %q on %q (%s), online %v.", checkout.GetLabel(), checkout.GetClientName(), checkout.GetClientId(), checkout.GetOnline())
	}
	if clients[shop.folderID] != s.machineID+" "+machineName || clients[theirs.folderID] != second.id+" "+secondName {
		t.Fatalf("The checkouts do not name their clients: %v.", clients)
	}

	firstBefore, secondBefore := scannerCommands(t), countScanner(t, second.gitLog)
	scan := time.Now()
	started := s.start(t, theirs, false, requestKey())
	if job := started.GetJob(); job.GetClientId() != second.id || job.GetClientName() != secondName || job.GetCheckout().GetFolderId() != theirs.folderID {
		t.Fatalf("The started job does not name the second client and its checkout: %v.", job)
	}
	done, seen := s.follow(t, shop.id, 2*time.Minute, func(state *webv1.ArchitectureState) bool {
		return state.GetJob().GetId() == started.GetJob().GetId() && state.GetJob().GetState() != webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING
	})
	job := done.GetJob()
	t.Logf("The scan on the second client went through %v in %s: %d files, graph %s.", seen, time.Since(scan).Round(time.Millisecond), job.GetFilesTotal(), job.GetGraphId())
	if job.GetState() != webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED || done.GetGraph() == nil {
		s.logs = append(s.logs, second.log)
		s.showLogs(t)
		t.Fatalf("The scan of the second client's checkout did not succeed: %v.", job)
	}
	info := done.GetGraph()
	t.Logf("Graph %s: client %q (%s), checkout %s, revision %s.", info.GetId(), info.GetClientName(), info.GetClientId(), info.GetCheckout().GetFolderId(), info.GetRevision())
	if info.GetClientId() != second.id || info.GetClientName() != secondName || info.GetCheckout().GetFolderId() != theirs.folderID || info.GetRevision() != head {
		t.Fatalf("The saved graph does not name the second client and its checkout: %v.", info)
	}
	if job.GetClientId() != second.id || job.GetClientName() != secondName {
		t.Fatalf("The ended job does not name the second client: %v.", job)
	}

	// Only the second client read the checkout. The first client's Git ran no command of the scanner.
	firstAfter, secondAfter := scannerCommands(t), countScanner(t, second.gitLog)
	t.Logf("Git commands of the scanner: first client %d, second client %d.", firstAfter-firstBefore, secondAfter-secondBefore)
	if firstAfter != firstBefore {
		t.Fatalf("The first client ran %d Git commands of the scanner for a checkout of the second client.", firstAfter-firstBefore)
	}
	if secondAfter == secondBefore {
		t.Fatal("The second client ran no Git command of the scanner.")
	}

	// The server keeps the job and the graph: a fresh read of the state names the second client.
	state := s.state(t, shop.id)
	if state.GetGraph().GetId() != info.GetId() || state.GetGraph().GetClientName() != secondName || state.GetJob().GetClientId() != second.id {
		t.Fatalf("A fresh read of the state does not name the second client: %v.", state)
	}
	t.Logf("The whole check took %s.", time.Since(began).Round(time.Millisecond))
}

// buildClient builds the client program from its sources into a private folder.
func buildClient(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(privateFolder(t), "lgtm-client")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", program, "./src/runner/cmd/lgtm-client")
	build.Dir = root
	build.Env = append(slices.Clone(hostEnvironment), "GOPROXY=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("Could not build the client: %v. %s", err, output)
	}
	return program
}

// secondClient is the client program in a process of its own.
type secondClient struct {
	id, home, state, gitLog, log string
}

// harnessPrograms are the programs that the client's harness scan runs with --version.
var harnessPrograms = []string{"claude", "codex", "agy", "cursor-agent", "agent"}

// environment is the whole environment of the second client's processes. Nothing of the test
// process or of the host is passed on. The search path holds the recording Git, and then the
// folder of the host's Git, because the client inspects a folder only with a Git whose folders
// belong to the system. startSecondClient checks that this folder holds no harness program.
func (c secondClient) environment() []string {
	return []string{
		"HOME=" + c.home, "XDG_CONFIG_HOME=" + filepath.Join(c.home, ".config"), "XDG_CACHE_HOME=" + filepath.Join(c.home, ".cache"),
		"XDG_DATA_HOME=" + filepath.Join(c.home, ".local", "share"), "XDG_STATE_HOME=" + filepath.Join(c.home, ".local", "state"),
		"TMPDIR=" + filepath.Join(c.home, "tmp"), "PATH=" + filepath.Join(c.home, "bin") + string(os.PathListSeparator) + filepath.Dir(realGit),
		"LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "LGTM_CLIENT_STATE_DIR=" + c.state,
	}
}

// startSecondClient joins the program to the server with a token of the Machines page, approves the
// machine, runs it until the test ends, and waits until the server shows it online.
func (s *stack) startSecondClient(t *testing.T, program string) secondClient {
	t.Helper()
	for _, program := range harnessPrograms {
		if _, err := os.Lstat(filepath.Join(filepath.Dir(realGit), program)); err == nil {
			t.Skipf("The folder of the host's Git holds the harness program %s, which the second client would start.", program)
		}
	}
	home := privateFolder(t)
	c := secondClient{home: home, state: filepath.Join(home, "state"), gitLog: filepath.Join(home, "git.log"), log: filepath.Join(home, "client.log")}
	for _, dir := range []string{"bin", "repositories", "tmp"} {
		if os.Mkdir(filepath.Join(home, dir), 0o700) != nil {
			t.Fatal("Could not create a folder of the second client's home.")
		}
	}
	wrapper := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + c.gitLog + "'\nexec '" + realGit + "' \"$@\"\n"
	if os.WriteFile(filepath.Join(home, "bin", "git"), []byte(wrapper), 0o700) != nil {
		t.Fatal("Could not install the second client's Git.")
	}
	logFile := openLog(t, c.log)
	s.logs = append(s.logs, c.log, c.gitLog)

	join := exec.CommandContext(t.Context(), program, "join", s.server.URL, s.joinToken(t, false))
	join.Env, join.Stdout, join.Stderr = c.environment(), logFile, logFile
	join.WaitDelay = 10 * time.Second
	if err := join.Run(); err != nil {
		s.showLogs(t)
		t.Fatalf("The second client did not join the server: %v.", err)
	}
	c.id = readMachineID(t, c.state)
	settings, _ := json.Marshal(map[string]any{"version": 1, "repositories_folder": filepath.Join(home, "repositories"), "agent_limit": 1})
	if os.WriteFile(filepath.Join(c.state, "settings.json"), settings, 0o600) != nil {
		t.Fatal("Could not write the second client's settings.")
	}
	if _, err := s.page.ApproveClient(t.Context(), connect.NewRequest(&webv1.ApproveClientRequest{Id: c.id, Name: secondName})); err != nil {
		t.Fatalf("The server did not approve the second machine: %v.", err)
	}

	run := exec.Command(program, "run")
	run.Env, run.Stdout, run.Stderr = c.environment(), logFile, logFile
	if err := run.Start(); err != nil {
		t.Fatalf("Could not start the second client: %v.", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- run.Wait() }()
	t.Cleanup(func() {
		_ = run.Process.Signal(syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(settle):
			_ = run.Process.Kill()
			<-exited
			t.Error("The second client did not stop after SIGTERM.")
		}
		if runnertest.EndAgents(c.state) != 0 {
			t.Error("Could not end the agents that the second client left in keepers.")
		}
	})
	s.waitFor(t, "the second machine to be online", func(ctx context.Context) bool {
		select {
		case err := <-exited:
			s.showLogs(t)
			t.Fatalf("The second client ended: %v.", err)
		default:
		}
		watch, err := s.page.WatchClients(ctx, connect.NewRequest(&webv1.WatchClientsRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		return watch.Receive() && slices.ContainsFunc(watch.Msg().GetAll().GetClients(), func(client *webv1.Client) bool {
			return client.GetId() == c.id && client.GetState() == webv1.ClientState_CLIENT_STATE_ONLINE
		})
	})
	return c
}

// attachCheckout adds a checkout of another machine to an existing repository.
func (s *stack) attachCheckout(t *testing.T, repositoryID, machineID, checkout string) repository {
	t.Helper()
	added := repository{id: repositoryID, checkout: checkout}
	s.waitFor(t, "the second machine to add its checkout", func(ctx context.Context) bool {
		reply, err := s.projects.AddRepository(ctx, keyed(&webv1.AddRepositoryRequest{ClientId: machineID, Path: checkout, RepositoryId: &repositoryID}, requestKey()))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetRepository().GetId() != repositoryID || reply.Msg.GetFolder().GetId() == "" {
			s.showLogs(t)
			t.Fatalf("The server refused the checkout of the second machine (%s: %v).", connect.CodeOf(err), err)
		}
		added.folderID = reply.Msg.GetFolder().GetId()
		return true
	})
	return added
}

// countScanner counts the Git commands of the scanner in one record of Git commands. Only the
// scanner starts Git with these two options first.
func countScanner(t *testing.T, path string) int {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("Could not read %s.", filepath.Base(path))
	}
	count := 0
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "--no-pager --no-optional-locks ") {
			count++
		}
	}
	return count
}
