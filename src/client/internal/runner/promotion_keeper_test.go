//go:build linux || darwin

package runner

import (
	"errors"
	"os"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestPromotionKeeperLedger(t *testing.T) {
	update := func(fields acpFields) acpFields {
		return acpFields{"method": "session/update", "params": acpFields{"sessionId": acpFixtureSession, "update": fields}}
	}
	// The scripted agent's mark operation truncates a real tracked file.
	edit := acpAutoScript().turn(runnerGoal).
		frame(update(acpFields{"sessionUpdate": "tool_call", "toolCallId": "edit", "kind": "edit", "title": "Write",
			"status": "in_progress", "rawInput": acpFields{"file_path": "tracked", "content": ""}})).
		mark("tracked").
		frame(update(acpFields{"sessionUpdate": "tool_call_update", "toolCallId": "edit", "status": "completed"}))
	t.Run("live edit", func(t *testing.T) {
		testPromotionKeeper(t, edit, true)
	})
	t.Run("closed clean chat after interruption", func(t *testing.T) {
		testPromotionKeeper(t, acpAutoScript().turn(runnerGoal), false)
	})
}

func testPromotionKeeper(t *testing.T, script acpScript, edited bool) {
	f := newKeeperFixture(t, script.reply(acpFields{"stopReason": "end_turn"}).wait("stay"))
	if err := os.Chmod(f.root, 0o700); err != nil {
		t.Fatal(err)
	}
	putPromotionFile(t, f.dir, "tracked", []byte("initial"), 0o600)
	repo := runnerFixture{ctx: f.ctx, root: f.root}
	repo.git(t, f.dir, "add", "tracked")
	repo.git(t, f.dir, "commit", "--quiet", "-m", "Initial")
	first := rootCommitForTest(t, f.dir)
	dir, err := os.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if !edited {
		// An earlier keeper stopped during a tool call. The client can
		// verify this checkout is clean before handing it to a new keeper.
		previous, err := openPromotionLedger(f.root, promotionSource, &folders.Reserved{Path: f.dir, Dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		previous.pending["interrupted"] = &promotionCall{}
		if err := previous.save(); err != nil {
			t.Fatal(err)
		}
	}
	r, cancel := f.open(t, "promotion-client")
	defer cancel()
	r.opts.Workspace = t.TempDir()
	cmd := runnerStartCommand(promotionSource, runnerStart, f.dir, first)
	chat := cmd.GetStartAgent()
	parent := "0190a000-0000-7000-8000-000000000004"
	chat.ChatId, chat.SharedClaimAgentId = "0190a000-0000-7000-8000-000000000005", &parent
	chat.ToolSet, chat.FolderTarget = linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY, attachedTarget(first)
	if outcome := run(t, f.ctx, r, cmd); outcome != runnerDone {
		t.Fatalf("start: %v", outcome)
	}
	end := f.buffer.wait(t, f.ctx, "the chat turn", func(e *linkv1.Event) bool {
		return e.GetTurnEnded() != nil || e.GetAgentStartFailed() != nil || e.GetAgentEnded() != nil
	})
	if end.GetTurnEnded().GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		t.Fatalf("chat turn: %v", end)
	}
	record := f.record(t, r)
	if record.Phase != guardKept || !keeperAlive(record) {
		t.Fatal("the chat did not run in a keeper")
	}
	evidence, err := readPromotionRecord(promotionLedgerPath(f.root, promotionSource), promotionSource, f.dir, dir, false)
	wantEdits := 0
	if edited {
		wantEdits = 1
	}
	if err != nil || evidence.Pending || evidence.Incomplete || len(evidence.Edits) != wantEdits || len(evidence.Disputed) != 0 {
		t.Fatalf("client ledger: error %v, pending %t, incomplete %t, edits %d, disputed %d", err, evidence.Pending, evidence.Incomplete, len(evidence.Edits), len(evidence.Disputed))
	}
	workspace := r.opts.Workspace
	stage := &linkv1.StageChatPromotion{SourceAgentId: promotionSource, LeadAgentId: promotionLead,
		Branch: "lgtm/kept-chat", StartPoint: "main", FolderTarget: chat.FolderTarget, Harness: chat.Harness}
	var target string
	stageChat := func() {
		t.Helper()
		if reply, refusal := StageChatPromotion(f.ctx, f.root, workspace, f.dir, stage); refusal != nil || reply == nil {
			t.Fatalf("stage chat: %v", refusal)
		}
		target = ownWorktreePath(workspace, promotionLead)
	}
	if edited {
		stageChat()
		requirePromotionImage(t, target, "tracked", nil, 0o600)
		requirePromotionImage(t, f.dir, "tracked", nil, 0o600)
	}
	stop := &linkv1.Command{Id: "stop-chat", Action: &linkv1.Command_StopAgent{
		StopAgent: &linkv1.StopAgent{AgentId: promotionSource, StartId: runnerStart},
	}}
	// The client admits the new lead immediately after sending the stop to
	// the keeper. Its release job may not exist until the keeper replies.
	stopped, err := r.Admit(stop, nil)
	if err != nil {
		t.Fatal(err)
	}
	lead := runnerStartCommand(promotionLead, "promoted-start", f.dir, first)
	start := lead.GetStartAgent()
	start.PromotionSourceAgentId, start.KeepCheckout = promotionSource, true
	start.WorktreeBranch, start.WorktreeStartPoint = &stage.Branch, &stage.StartPoint
	start.ToolSet, start.FolderTarget = linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD, chat.FolderTarget
	start.OpeningTurn = 3
	if edited {
		if outcome := run(t, f.ctx, r, lead); outcome != runnerDone {
			t.Fatalf("promoted lead start while the chat stops: %v", outcome)
		}
	}
	if outcome, err := stopped(f.ctx); err != nil || outcome != runnerDone {
		t.Fatalf("stop: %v, %v", outcome, err)
	}
	if !guardFixtureWait(f.ctx, func() bool {
		_, err := os.Stat(record.KeeperDir)
		return errors.Is(err, os.ErrNotExist) && !keeperAlive(record)
	}) {
		t.Fatal("the keeper was not released")
	}
	if !edited {
		stageChat()
		if err := completeChatPromotion(f.ctx, f.root, target, start); err != nil {
			t.Fatalf("complete after the keeper was released: %v", err)
		}
	}
	requirePromotionImage(t, f.dir, "tracked", []byte("initial"), 0o600)
	if edited {
		requirePromotionImage(t, target, "tracked", nil, 0o600)
		if outcome := run(t, f.ctx, r, &linkv1.Command{Id: "stop-project", Action: &linkv1.Command_StopAgent{
			StopAgent: &linkv1.StopAgent{AgentId: promotionLead, StartId: lead.Id},
		}}); outcome != runnerDone {
			t.Fatalf("stop promoted lead: %v", outcome)
		}
	}
	if _, err := os.Stat(promotionLedgerPath(f.root, promotionSource)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("promotion ledger after completion: %v", err)
	}
}
