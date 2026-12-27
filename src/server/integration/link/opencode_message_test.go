package linktest

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"google.golang.org/protobuf/proto"
)

func TestOpenCodeMessages(t *testing.T) {
	model := newOCModel()
	defer model.server.Close()
	f, profiles := ocReview(t, model, webv1.ModelCapability_MODEL_CAPABILITY_WRITES_MESSAGES)
	m := f.m
	settings := lgtmv1connect.NewSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	key := &webv1.ModelWorkKey{WorkKind: webv1.ModelWorkKind_MODEL_WORK_KIND_GIT_MESSAGES, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_NONE, Complexity: webv1.ModelComplexity_MODEL_COMPLEXITY_NONE}
	ocOrder(t, f, key, profiles["qwen"], profiles["other"])

	checkout, _, _ := gitCheckout(t)
	repo := requireAddReply(t, addFolder(t.Context(), f.projects, m.id, newPairedID(), checkout), m.id, checkout)
	file := filepath.Join(checkout, "subfolder", "tracked")
	if err := os.WriteFile(file, []byte("staged marker\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sprintSevenGit(t, checkout, "add", "subfolder/tracked")
	git := lgtmv1connect.NewGitServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	generate := func() (*webv1.GenerateCommitMessageResponse, error) {
		req := &webv1.GenerateCommitMessageRequest{Checkout: &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: repo.GetFolder().GetId()}}}
		res, err := git.GenerateCommitMessage(t.Context(), connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	const title = "Describe the staged marker"
	const summary = "Check the service before launch"
	const fallback = "Use the second model"
	guards := make(chan sprintNineGuardRecord, 1)
	model.mu.Lock()
	model.hook = func(w http.ResponseWriter, _ *http.Request, seen ocSeen) bool {
		// OpenCode also asks for a session title without tools.
		if len(seen.tools) == 0 {
			return false
		}
		var answer string
		switch {
		case strings.Contains(seen.user, "+staged marker"):
			answer = title
		case strings.Contains(seen.user, "report marker"):
			answer = `[{"reports":[0],"category":"workflow","change":"` + summary + `"}]`
		default:
			return false
		}
		if seen.model == "other" {
			answer = fallback
		}
		for _, pat := range []string{"sandbox/tmp/*", "oc-*/m", "harness-homes/describe-*"} {
			items, err := filepath.Glob(filepath.Join(m.opts.StateDir, pat))
			if err != nil || len(items) != 1 {
				t.Errorf("expected a live sandbox entry for %s, found %d", pat, len(items))
			}
		}
		paths, _ := filepath.Glob(filepath.Join(m.opts.StateDir, "generation-guards", "*.json"))
		var guard sprintNineGuardRecord
		if len(paths) == 1 {
			data, _ := os.ReadFile(paths[0])
			if json.Unmarshal(data, &guard) != nil || guard.GroupID <= 1 || !sprintFiveGroupAlive(guard.GroupID) || guard.SupervisorPID <= 1 || !lifecycleProcessAlive(guard.SupervisorPID) {
				t.Error("missing running guard group")
			}
		} else {
			t.Error("expected one guard journal")
		}
		select {
		case guards <- guard:
		default:
			t.Error("unexpected extra generation")
		}
		model.reply(w, seen.model, map[string]any{"role": "assistant", "content": answer}, "stop")
		return true
	}
	model.mu.Unlock()
	noScratch := func() {
		t.Helper()
		for _, pattern := range []string{"generation-guards/*", "describe-*", "harness-homes/describe-*", "oc-*", "sandbox/tmp/*"} {
			paths, err := filepath.Glob(filepath.Join(m.opts.StateDir, pattern))
			if err != nil || len(paths) != 0 {
				t.Errorf("generation left %d entries matching %s", len(paths), pattern)
			}
		}
	}
	cleaned := func() {
		t.Helper()
		select {
		case guard := <-guards:
			if guard.GroupID > 1 && (sprintFiveGroupAlive(guard.GroupID) || lifecycleProcessAlive(guard.SupervisorPID)) {
				t.Error("generation processes still running")
			}
		default:
			t.Fatal("the fixture model did not receive the expected request")
		}
		noScratch()
	}

	got, err := generate()
	if err != nil {
		t.Fatal(err)
	}
	if got.Message != title || got.ModelResolution.GetSelection().GetModelId() != profiles["qwen"].ModelId || got.ObservedSelection.GetSelection().GetModelId() != profiles["qwen"].ModelId {
		t.Fatal("wrong commit message or choice")
	}
	cleaned()

	if _, err := settings.ConfigureSessionReports(t.Context(), keyed(&webv1.ConfigureSessionReportsRequest{Enabled: true, ReviewRunnerId: m.id})); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.AddSessionReport(t.Context(), keyed(&webv1.AddSessionReportRequest{RepositoryId: repo.GetRepository().GetId(), Outcome: "report marker", Improvement: "Check setup", Category: "workflow"})); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.ReviewSessionReports(t.Context(), keyed(&webv1.ReviewSessionReportsRequest{})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 30*time.Second, "a model review", func() bool {
		resp, err := settings.ListSessionReports(t.Context(), connect.NewRequest(&webv1.ListSessionReportsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if resp.Msg.ModelReviewState == "unavailable" {
			t.Fatal("review unavailable")
		}
		return len(resp.Msg.Suggestions) == 1 && resp.Msg.Suggestions[0].Synthesized && resp.Msg.Suggestions[0].Suggestion == summary
	})
	cleaned()

	// Stop just the preferred model without a scan. The runner alone
	// knows it disappeared. The next choice still serves requests.
	model.mu.Lock()
	model.models = []string{"other"}
	model.mu.Unlock()
	got, err = generate()
	if err != nil {
		t.Fatal(err)
	}
	if got.Message != fallback || got.ObservedSelection.GetSelection().GetModelId() != profiles["other"].ModelId {
		t.Fatal("did not use the next model")
	}
	if rejected := got.ModelResolution.GetRejections(); len(rejected) != 1 || rejected[0].GetCode() != webv1.ModelRejectionCode_MODEL_REJECTION_CODE_MODEL_UNAVAILABLE {
		t.Error("the retry did not identify the unavailable model")
	}
	cleaned()

	// A stopped service makes both choices unavailable.
	model.server.Close()
	_, err = generate()
	restBCheckError(t, err, connect.CodeFailedPrecondition, "The model for Git messages is not available on this machine.")
	noScratch()

	// Inspect every dispatch, including refusals, so a second, hosted call
	// cannot pass unnoticed behind a successful OpenCode reply.
	rows, err := f.db.Query(t.Context(), "SELECT g.request FROM model_policy_generations g JOIN model_policy_resolutions r ON r.id=g.resolution_id ORDER BY r.recorded_at")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var calls []string
	for rows.Next() {
		var data []byte
		var call linkv1.MachineCall
		if rows.Scan(&data) != nil || proto.Unmarshal(data, &call) != nil || call.GetGenerateText().GetHarness() != "opencode" {
			t.Fatal("unexpected generation outside OpenCode")
		}
		calls = append(calls, call.GetGenerateText().GetModelId())
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	first, second := profiles["qwen"].ModelId, profiles["other"].ModelId
	if !slices.Equal(calls, []string{first, first, first, second, first, second}) {
		t.Fatal("unexpected model order or extra generation")
	}
}
