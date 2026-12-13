//go:build linux || darwin

package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sessionfiles"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	promotionSource  = "0190a000-0000-7000-8000-000000000001"
	promotionLead    = "0190a000-0000-7000-8000-000000000002"
	promotionSession = "0190a000-0000-7000-8000-000000000003"
)

func TestPromotionDurableStart(t *testing.T) {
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
	start := &linkv1.StartAgent{AgentId: promotionLead, PromotionSourceAgentId: promotionSource, KeepCheckout: true, WorktreeBranch: &stage.Branch,
		ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD, ResolvedPath: source, FolderTarget: stage.FolderTarget}
	f.write("tracked", "late overlap")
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

func TestPromotionLocalSession(t *testing.T) {
	for _, harness := range []string{"claude", "codex", "antigravity", "cursor"} {
		t.Run(harness, func(t *testing.T) {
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
	build := buildACPFixture(t)
	for _, method := range []string{"unsupported", "missing", "available"} {
		t.Run(method, func(t *testing.T) {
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
