//go:build linux || darwin

package runner

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sessionfiles"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	promotionSource  = "0190a000-0000-7000-8000-000000000001"
	promotionLead    = "0190a000-0000-7000-8000-000000000002"
	promotionSession = "0190a000-0000-7000-8000-000000000003"
)

func TestPromotionDurableStart(t *testing.T) {
	t.Parallel()
	f := newLedgerFixture(t)
	f.write("unrelated", "owner edit")
	ledger := f.start(promotionSource)
	f.write("tracked", "first\nnew\nlast\n")
	f.frames(ledger, ledgerEditStart+`"rawInput":{"file_path":"tracked","old_string":"old","new_string":"new"}`, ledgerEditFinish)
	source, workspace := f.repo.Path, t.TempDir()
	stage := &linkv1.StageChatPromotion{SourceAgentId: promotionSource, LeadAgentId: promotionLead, Branch: "lgtm/renamed-chat", StartPoint: "main",
		FolderTarget: attachedTarget(rootCommitForTest(t, source)), Harness: "cursor"}
	require := func(root, path, text string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, path))
		if err != nil || string(got) != text {
			t.Fatalf("%s: %q %v, want %q", path, got, err, text)
		}
	}
	f.write("tracked", "late owner edit")
	if _, err := StageChatPromotion(t.Context(), f.state, workspace, source, stage); err.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY {
		t.Fatalf("unexpected staging response %v", err)
	}
	require(source, "tracked", "late owner edit")
	f.write("tracked", "first\nnew\nlast\n")
	reply, failed := StageChatPromotion(t.Context(), f.state, workspace, source, stage)
	if failed != nil || reply == nil || reply.SessionReady {
		t.Fatalf("stage: %v %v", reply, failed)
	}
	target := ownWorktreePath(workspace, promotionLead)
	require(source, "tracked", "first\nnew\nlast\n")
	require(source, "unrelated", "owner edit")
	require(target, "tracked", "first\nnew\nlast\n")
	require(target, "unrelated", "owner\n")
	// A new client has no in-memory call receipt. Reuse the staged copy
	// without replacing it, even if another file has since been edited.
	file := filepath.Join(target, "tracked")
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	putPromotionFile(t, target, "unrelated", []byte("local project edit"), 0o600)
	if again, refusal := StageChatPromotion(t.Context(), f.state, workspace, source, stage); refusal != nil || again == nil || again.SessionReady {
		t.Fatalf("retry after lost reply: %v %v", again, refusal)
	}
	if after, err := os.Stat(file); err != nil || !os.SameFile(before, after) {
		t.Fatal("retry replaced the staged file")
	}
	require(target, "unrelated", "local project edit")
	for _, changed := range []string{"owner replacement", "first\nold\nlast\n"} {
		putPromotionFile(t, target, "tracked", []byte(changed), 0o600)
		if _, refusal := StageChatPromotion(t.Context(), f.state, workspace, source, stage); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY {
			t.Fatalf("retry accepted a changed target: %v", refusal)
		}
		require(target, "tracked", changed)
		require(source, "tracked", "first\nnew\nlast\n")
	}
	putPromotionFile(t, target, "tracked", []byte("first\nnew\nlast\n"), 0o600)
	start := &linkv1.StartAgent{AgentId: promotionLead, PromotionSourceAgentId: promotionSource, KeepCheckout: true, WorktreeBranch: &stage.Branch,
		ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD, ResolvedPath: source, FolderTarget: stage.FolderTarget}
	f.write("tracked", "late overlap")
	if _, refusal := StageChatPromotion(t.Context(), f.state, workspace, source, stage); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY {
		t.Fatalf("retry accepted a changed source: %v", refusal)
	}
	if err := completeChatPromotion(t.Context(), f.state, target, start); err == nil {
		t.Fatal("lost edit between approval and start")
	}
	require(source, "tracked", "late overlap")
	f.write("tracked", "first\nnew\nlast\n")
	if err := completeChatPromotion(t.Context(), f.state, target, start); err != nil {
		t.Fatal(err)
	}
	require(source, "tracked", "first\nold\nlast\n")
	require(source, "unrelated", "owner edit")
	require(target, "tracked", "first\nnew\nlast\n")
	f.write("tracked", "first\nnew\nlast\n")
	if err := completeChatPromotion(t.Context(), f.state, target, start); err != nil {
		t.Fatal(err)
	}
	require(source, "tracked", "first\nnew\nlast\n")
}

func TestPromotionStageRestart(t *testing.T) {
	t.Parallel()
	const child = "LGTM_TEST_PROMOTION_RETRY"
	stage := &linkv1.StageChatPromotion{SourceAgentId: promotionSource, LeadAgentId: promotionLead, Branch: "lgtm/retry",
		StartPoint: "main", Harness: "claude", SessionId: promotionSession}
	if state := os.Getenv(child); state != "" {
		source := os.Getenv("LGTM_TEST_PROMOTION_SOURCE")
		stage.FolderTarget = attachedTarget(rootCommitForTest(t, source))
		reply, refusal := StageChatPromotion(t.Context(), state, os.Getenv("LGTM_TEST_PROMOTION_WORKSPACE"), source, stage)
		if refusal != nil || reply == nil || reply.SessionReady != (os.Getenv("LGTM_TEST_PROMOTION_READY") == "yes") {
			t.Fatalf("restart reply: %v, %v", reply, refusal)
		}
		return
	}
	for _, ready := range []string{"yes", "no"} {
		t.Run(ready, func(t *testing.T) {
			t.Parallel()
			stage := proto.CloneOf(stage)
			f := newLedgerFixture(t)
			f.start(promotionSource)
			source, workspace := f.repo.Path, t.TempDir()
			stage.FolderTarget = attachedTarget(rootCommitForTest(t, source))
			home, err := agentHarnessHome(f.state, promotionSource)
			if err != nil {
				t.Fatal(err)
			}
			createSession := func() {
				t.Helper()
				if err := sessionfiles.Restore(f.state, promotionSource, stage.Harness, stage.SessionId, source,
					promotionSession+".jsonl", []byte("{\"fixture\":true}\n")); err != nil {
					t.Fatal(err)
				}
			}
			if ready == "yes" {
				createSession()
			}
			reply, refusal := StageChatPromotion(t.Context(), f.state, workspace, source, stage)
			if refusal != nil || reply == nil || reply.SessionReady != (ready == "yes") {
				t.Fatalf("first reply: %v, %v", reply, refusal)
			}
			// Invert availability. The new process must return the previously
			// recorded result, without attempting to copy a session again.
			if ready == "yes" {
				if err := os.Rename(home, home+"-old"); err != nil {
					t.Fatal(err)
				}
			} else {
				createSession()
			}
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPromotionStageRestart$")
			cmd.Env = append(os.Environ(), child+"="+f.state, "LGTM_TEST_PROMOTION_SOURCE="+source,
				"LGTM_TEST_PROMOTION_WORKSPACE="+workspace, "LGTM_TEST_PROMOTION_READY="+ready)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("fresh client: %v, %s", err, out)
			}
			_, _, err = sessionfiles.Snapshot(f.state, promotionLead, stage.Harness, stage.SessionId)
			if (err == nil) != (ready == "yes") {
				t.Fatal("the retry changed the target session")
			}
		})
	}
}

func TestPromotionStageRejectsMismatchedReceipt(t *testing.T) {
	t.Parallel()
	f := newLedgerFixture(t)
	f.start(promotionSource)
	source, workspace := f.repo.Path, t.TempDir()
	stage := &linkv1.StageChatPromotion{SourceAgentId: promotionSource, LeadAgentId: promotionLead, Branch: "lgtm/retry",
		StartPoint: "main", Harness: "claude", FolderTarget: attachedTarget(rootCommitForTest(t, source))}
	if _, refusal := StageChatPromotion(t.Context(), f.state, workspace, source, stage); refusal != nil {
		t.Fatal(refusal)
	}
	refuse := func() {
		t.Helper()
		if reply, refusal := StageChatPromotion(t.Context(), f.state, workspace, source, stage); refusal == nil || reply != nil {
			t.Fatal("accepted a different stage or unproven worktree")
		}
	}
	for field, value := range map[*string]string{
		&stage.SessionId: promotionSession, &stage.Harness: "codex", &stage.StartPoint: "other",
		&stage.Branch: "lgtm/other", &stage.FolderTarget.FolderId: "another-folder",
	} {
		old := *field
		*field = value
		refuse()
		*field = old
	}
	path := filepath.Join(f.state, "promotions", promotionLead+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{append(data, []byte("{}")...), []byte("{}"), data[:len(data)/2]} {
		putPromotionFile(t, filepath.Dir(path), filepath.Base(path), bad, 0o600)
		refuse()
	}
	for _, change := range []func(*promotionManifest){
		func(m *promotionManifest) { m.SessionReady = true },
		func(m *promotionManifest) { m.Paths = nil },
		func(m *promotionManifest) { m.StageDigest = "" }, // Legacy receipt.
	} {
		var saved promotionManifest
		if err := json.Unmarshal(data, &saved); err != nil {
			t.Fatal(err)
		}
		change(&saved)
		bad, err := json.Marshal(saved)
		if err != nil {
			t.Fatal(err)
		}
		putPromotionFile(t, filepath.Dir(path), filepath.Base(path), bad, 0o600)
		refuse()
	}
	putPromotionFile(t, filepath.Dir(path), filepath.Base(path), data, 0o600)
	target := ownWorktreePath(workspace, promotionLead)
	if err := os.Rename(target, target+"-saved"); err != nil {
		t.Fatal(err)
	}
	refuse()
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("retry recreated a missing worktree: %v", err)
	}
	if err := os.Rename(target+"-saved", target); err != nil {
		t.Fatal(err)
	}
	f.runner.git(t, target, "commit", "--quiet", "--allow-empty", "-m", "Owner work")
	refuse()
}

func TestPromotionLocalSession(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{"claude", "codex", "antigravity", "cursor"} {
		t.Run(harness, func(t *testing.T) {
			t.Parallel()
			state, repo, project := t.TempDir(), t.TempDir(), t.TempDir()
			stage := &linkv1.StageChatPromotion{SourceAgentId: promotionSource, LeadAgentId: promotionLead, Harness: harness, SessionId: promotionSession}
			if stageSession(state, project, stage) {
				t.Fatal("invented an absent session")
			}
			if harness == "cursor" || harness == "antigravity" {
				return
			}
			if _, err := agentHarnessHome(state, promotionSource); err != nil {
				t.Fatal(err)
			}
			name := promotionSession + ".jsonl"
			if harness == "codex" {
				name = "rollout-2026-12-10T12-34-56-" + name
			}
			data := []byte("{\"fixture\":true}\n")
			if err := sessionfiles.Restore(state, promotionSource, harness, promotionSession, repo, name, data); err != nil {
				t.Fatal(err)
			}
			if !stageSession(state, project, stage) {
				t.Fatal("did not relocate a supported session")
			}
			got, body, err := sessionfiles.Snapshot(state, promotionLead, harness, promotionSession)
			if err != nil || got != name || string(body) != string(data) {
				t.Fatalf("snapshot %s %s %v", got, body, err)
			}
			if err := sessionfiles.Restore(state, promotionLead, harness, promotionSession, project, name, data); err != nil {
				t.Fatal("wrong project path", err)
			}
		})
	}
}

func TestPromotionFallsBackOnlyWhenSessionMissing(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, method := range []string{"unsupported", "missing", "available"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			script := acpResumeScript(acpFields{})
			if method != "unsupported" {
				script = acpResumeScript(acpFields{"loadSession": true}).expect(acpLoadMethod, nil)
				if method == "missing" {
					script = script.failure(acpResourceNotFound)
				} else {
					script = script.reply(acpFields{"configOptions": acpFixtureConfig("default", "local", "medium")})
				}
			}
			want := promotionSession
			if method != "available" {
				want = acpFixtureSession
				script = script.expect("session/new", nil).reply(acpFields{"sessionId": want, "configOptions": acpFixtureConfig("default", "local", "medium")})
			}
			f := build.start(t, script.wait("stay"))
			session, err := openSessionWithSetup(f.ctx, f.guard, f.dir, acpSessionSetup{ResumeID: promotionSession, Harness: "claude", promotion: true})
			if err != nil || session.id != want {
				t.Fatalf("open: %v, want session %s", err, want)
			}
		})
	}
}
