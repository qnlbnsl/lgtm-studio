package linktest

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// Two scripted agents use their own tool sockets and one recorded checkout.
// No editor endpoint is configured. The runner must supply the drawing engine.
func TestOpenPencilRunnerAgents(t *testing.T) {
	worker := os.Getenv("LGTM_TEST_OPENPENCIL_WORKER")
	if worker == "" {
		t.Skip("Set LGTM_TEST_OPENPENCIL_WORKER to the built helper.")
	}
	f := drawingFixture(t, worker)
	f.setPlan(func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		var calls []sprintSevenAction
		if n == 0 {
			calls = append(calls, restHCall("record_design", "design", "registered"),
				restHCall("openpencil", "inspect", "inspected"), restHCall("openpencil", "first", "created-a"), restHCall("openpencil", "second", "created-b"))
		}
		for _, step := range []string{"read", "edit", "save", "check"} {
			calls = append(calls, restHCall("openpencil", step, step+"-result"))
		}
		config.Turns = [][]sprintSevenAction{calls}
		return config
	})
	data, err := os.ReadFile("../../../../design/lgtm.fig")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.checkout, "design"), 0700); err != nil {
		t.Fatal(err)
	}
	restAWrite(t, f.checkout, restHDesignFile, data)
	commit := sprintNineCommit(t, f.checkout, "Record the drawing")
	agent, a, _ := f.repositoryAgent(t, "Draw the heading")
	f.writeArguments(t, a, "design", map[string]any{"commit": commit, "file": restHDesignFile})
	f.work.succeeded(t, a, "registered")
	request := func(start, step, tool, args string, base any) {
		fields := map[string]any{"operation": "call", "tool": tool, "arguments_json": args}
		if base != nil {
			fields["base_sha256"] = base
		}
		f.writeArguments(t, start, step, fields)
	}
	request(a, "inspect", "list_pages", "{}", nil)
	initial := f.work.succeeded(t, a, "inspected")
	request(a, "first", "create_shape", `{"type":"TEXT","x":10,"y":20}`, initial["sha256"])
	first := f.work.succeeded(t, a, "created-a")
	request(a, "second", "create_shape", `{"type":"TEXT","x":10,"y":80}`, first["sha256"])
	second := f.work.succeeded(t, a, "created-b")
	_, b := secondDesigner(t, f, agent)
	ids := map[string]any{a: first["result"].(map[string]any)["id"], b: second["result"].(map[string]any)["id"]}
	labels := map[string]string{a: "Heading", b: "Label"}
	for start, id := range ids {
		request(start, "read", "get_node", fmt.Sprintf(`{"id":%q}`, id), nil)
		if read := f.work.succeeded(t, start, "read-result"); read["sha256"] != second["sha256"] {
			t.Fatal(read)
		}
	}
	for start, id := range ids {
		request(start, "edit", "set_text", fmt.Sprintf(`{"id":%q,"text":%q}`, id, labels[start]), second["sha256"])
	}
	for start := range ids {
		if saved := f.work.succeeded(t, start, "edit-result"); saved["saved"] != false {
			t.Fatal(saved)
		}
	}
	for start := range ids {
		f.writeArguments(t, start, "save", map[string]any{"operation": "save"})
	}
	for start := range ids {
		if got := f.work.succeeded(t, start, "save-result"); got["saved"] != true {
			t.Fatal(got)
		}
	}
	saved, err := os.ReadFile(filepath.Join(f.checkout, restHDesignFile))
	if err != nil {
		t.Fatal(err)
	}
	for start, id := range ids {
		request(start, "check", "get_node", fmt.Sprintf(`{"id":%q}`, id), nil)
		result := f.work.succeeded(t, start, "check-result")
		if result["sha256"] != fmt.Sprintf("%x", sha256.Sum256(saved)) || result["result"].(map[string]any)["characters"] != labels[start] {
			t.Fatal(result)
		}
	}
}

func drawingFixture(t *testing.T, worker string) *restHFixture {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	f := newRestHFixture(t, func(opts *runnertest.Options) {
		// The fixture has its own home, so a version manager under the
		// developer's home is outside its trusted installation directories.
		bin := opts.Getenv("PATH")
		script := "#!/bin/sh\nif [ \"$5\" = --room ]; then echo $$ >> \"$0.pids\"; fi\nexec '" + strings.ReplaceAll(node, "'", "'\\''") + "' \"$@\"\n"
		if err := os.WriteFile(filepath.Join(bin, "node"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		original := opts.Getenv
		opts.Getenv = func(name string) string {
			if name == "LGTM_OPENPENCIL_WORKER" {
				return worker
			}
			return original(name)
		}
	})
	if f.opts.Stderr.(*diagnostics).has("design_session_unavailable", "") {
		t.Fatal("The runner did not find its editor.")
	}
	return f
}

func secondDesigner(t *testing.T, f *restHFixture, agent string) (string, string) {
	t.Helper()
	chats := lgtmv1connect.NewChatServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	chat, err := chats.CreateChat(t.Context(), s1RepoKeyed(&webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_REPOSITORY, RepositoryId: f.repositoryID, Text: "Draw the label"}))
	if err != nil {
		t.Fatal(err)
	}
	other := chat.Msg.GetChat().GetAgentId()
	if agent == other {
		t.Fatal("The agents must be distinct.")
	}
	b, _ := f.startAgentOf(t, other)
	return other, b
}
