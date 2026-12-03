package linktest

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// Sprint B exercises the website protocols, the paired client and real Git. Only the model
// adapter, the release document and the external GitHub account are stand-ins.
func restBSettings(server *servertest.Server) lgtmv1connect.SettingsServiceClient {
	return lgtmv1connect.NewSettingsServiceClient(copyProjectHTTPClient(server.HTTPClient), server.URL)
}

func restBReadSettings(t *testing.T, settings lgtmv1connect.SettingsServiceClient) *webv1.ServiceSettings {
	t.Helper()
	watch, err := settings.WatchServiceSettings(t.Context(), connect.NewRequest(&webv1.WatchServiceSettingsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("The service settings watch returned no snapshot: %v.", watch.Err())
	}
	views := watch.Msg().GetAll().GetViews()
	if len(views) != 1 || views[0].GetSettings().GetRevision() == 0 {
		t.Fatal("The service settings watch did not show a record with a revision.")
	}
	return views[0].GetSettings()
}

func restBSave(t *testing.T, settings lgtmv1connect.SettingsServiceClient, next *webv1.ServiceSettings) *webv1.ServiceSettings {
	t.Helper()
	res, err := settings.SetServiceSettings(t.Context(), s1RepoKeyed(&webv1.SetServiceSettingsRequest{
		BaseRevision: next.GetRevision(), Settings: next,
	}))
	if err != nil {
		t.Fatalf("Could not save service settings: %v.", err)
	}
	return res.Msg.GetSettings()
}

func restBCheckError(t *testing.T, err error, code connect.Code, sentence string) {
	t.Helper()
	detail, _ := err.(*connect.Error)
	if connect.CodeOf(err) != code || (sentence != "" && (detail == nil || detail.Message() != sentence)) {
		t.Errorf("The call returned %v, want %s with %q.", err, code, sentence)
	}
}

func restBStartWorker(name string) sprintNineAction {
	return nineCall(sprintSevenCall{Tool: "start_worker", Result: name, Arguments: sprintSevenStartArguments(
		"builder", name, map[string]any{"model_id": partThreeAModel, "effort_id": partThreeAEffort})})
}

func restBWorkerID(t *testing.T, f *sprintNineFixture, leadStart, result string) string {
	t.Helper()
	record := f.started(t, leadStart, result)
	return sprintNineAnswer(t, record).WorkerID
}

// The stand-in already has an action to capture its environment. The commit uses the four Git
// identity variables it received, through real Git, with a different fallback from the test.
func restBCaptureWorkerIdentity(f *s1RepoFixture) {
	f.mu.Lock()
	defer f.mu.Unlock()
	scenario := f.lifecycleFixture.scenario
	f.lifecycleFixture.scenario = func(id string, start *linkv1.StartAgent) []byte {
		body := scenario(id, start)
		if start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER {
			return body
		}
		var cfg map[string]json.RawMessage
		if err := json.Unmarshal(body, &cfg); err != nil {
			panic(err)
		}
		cfg["turns"] = json.RawMessage(`[[{"environment":"git-identity"}]]`)
		body, err := json.Marshal(cfg)
		if err != nil {
			panic(err)
		}
		return body
	}
}

func restBCommitAsWorker(t *testing.T, f *s1RepoFixture, workerID string) string {
	t.Helper()
	worker := f.worktreeOf(t, workerID)
	startID, _ := f.startAgentOf(t, workerID)
	f.waitMarker(t, startID, "git-identity")
	env := fixtureGitEnv()
	for _, entry := range readSprintSevenFile[[]string](t, f.marker(startID, "git-identity")) {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL":
			env = append(env, entry)
		}
	}
	cmd := exec.CommandContext(t.Context(), "git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath="+os.DevNull, "commit", "--allow-empty", "-m", "Record the worker's change")
	cmd.Dir, cmd.Env = worker.GetWorktreePath(), env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("The worker's commit failed: %v. %s", err, out)
	}
	return sprintSevenGit(t, cmd.Dir, "log", "-1", "--format=%an <%ae> / %cn <%ce>")
}

func restBServerProgram(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "lgtm-server")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-p", "4", "-o", binary, "../server/cmd/lgtm-server")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Could not build the server program: %v. %s", err, out)
	}
	return binary
}

func restBStartServer(t *testing.T, binary, address string, env map[string]string) <-chan error {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), binary)
	for name, value := range env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	exited := make(chan error, 1)
	go func() {
		exited <- cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-done
	})
	client := &http.Client{Timeout: time.Second}
	waitFor(t, 10*time.Second, "the replacement server to answer its health check", func() bool {
		select {
		case err := <-exited:
			t.Fatalf("The replacement server exited before readiness: %v.", err)
		default:
		}
		res, err := client.Get(address + "/healthz")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == http.StatusNoContent
	})
	return exited
}
