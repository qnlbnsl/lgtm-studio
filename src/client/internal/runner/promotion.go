//go:build linux || darwin

package runner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sessionfiles"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const promotionConflictMessage = "The repository or project changed during promotion. Check both copies, resolve the conflict and resume the project."

// StageChatPromotion creates a fresh worktree. A lost reply or a transaction
// rollback can leave a copy here, but never takes work out of the repository.
// Neither the file contents nor the session cross the service stream.
func StageChatPromotion(ctx context.Context, stateDir, workspace, source string, stage *linkv1.StageChatPromotion) (*linkv1.StageChatPromotionReply, *linkv1.CallError) {
	conflict := &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY, Detail: promotionConflictMessage}
	refusal := &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_GIT_FAILED, Detail: "The project worktree could not be prepared."}
	if !validUUID(stage.GetLeadAgentId()) || !validUUID(stage.GetSourceAgentId()) || stage.SourceAgentId == stage.LeadAgentId ||
		stage.GetFolderTarget().GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED ||
		!strings.HasPrefix(stage.Branch, "lgtm/") || stage.StartPoint == "" || !filepath.IsAbs(stateDir) {
		return nil, refusal
	}
	attached, _, _ := folders.OpenAttached(ctx, source, stage.FolderTarget)
	if attached == nil {
		return nil, refusal
	}
	defer attached.Dir.Close()
	all, err := promotionEdits(ctx, stateDir, stage.SourceAgentId, source)
	if err != nil {
		return nil, conflict
	}
	edits, err := pendingPromotionEdits(ctx, source, all)
	if err != nil || checkPromotionSource(ctx, source, edits) != nil {
		return nil, conflict
	}
	target, err := prepareWorktree(ctx, workspace, stage.LeadAgentId, stage.Branch, &stage.StartPoint, attached, true)
	if err != nil {
		return nil, refusal
	}
	if err := stagePromotion(ctx, source, target, edits); err != nil {
		return nil, conflict
	}
	dir, err := privateHarnessFolder(filepath.Join(stateDir, "promotions"))
	if err != nil {
		return nil, refusal
	}
	receipt := promotionReceipt(stage.SourceAgentId, source, target, stage.Branch, all, edits)
	if state.CreateExclusive(dir, stage.LeadAgentId+".json", receipt) != nil {
		return nil, refusal
	}
	return &linkv1.StageChatPromotionReply{SessionReady: stageSession(stateDir, target, stage)}, nil
}

// Codex and Claude have native snapshot formats with a checked destination.
// Claude's transcript is re-rooted under the project path by sessionfiles.
// Cursor and Antigravity receive the server's handover in a fresh session.
func stageSession(stateDir, target string, stage *linkv1.StageChatPromotion) bool {
	if !validUUID(stage.SessionId) || stage.Harness != codexHarness && stage.Harness != claudeHarness {
		return false
	}
	name, data, err := sessionfiles.Snapshot(stateDir, stage.SourceAgentId, stage.Harness, stage.SessionId)
	if err != nil {
		return false
	}
	defer clear(data)
	if _, err := agentHarnessHome(stateDir, stage.LeadAgentId); err != nil {
		return false
	}
	return sessionfiles.Restore(stateDir, stage.LeadAgentId, stage.Harness, stage.SessionId, target, name, data) == nil
}

// The selected paths exclude already committed and reverted edits. After a
// partial restore we must use exactly that same set, even across restarts.
type promotionManifest struct {
	SourceAgent string
	Paths       map[string]bool
	Digest      [sha256.Size]byte
	Done        bool
}

func promotionDigest(agent, source, target, branch string, all []promotionEdit, paths map[string]bool) [sha256.Size]byte {
	if len(all) == 0 {
		all = nil
	}
	data, _ := json.Marshal([]any{agent, source, target, branch, all, paths})
	return sha256.Sum256(data)
}

func promotionReceipt(agent, source, target, branch string, all, edits []promotionEdit) []byte {
	manifest := promotionManifest{SourceAgent: agent, Paths: make(map[string]bool)}
	for _, edit := range edits {
		manifest.Paths[edit.Path] = true
	}
	manifest.Digest = promotionDigest(agent, source, target, branch, all, manifest.Paths)
	data, _ := json.Marshal(manifest)
	return data
}

func completeChatPromotion(ctx context.Context, stateDir, target string, start *linkv1.StartAgent) error {
	agent, source := start.PromotionSourceAgentId, start.ResolvedPath
	if !validUUID(agent) || !validUUID(start.AgentId) || agent == start.AgentId || !start.KeepCheckout ||
		start.ToolSet != linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD || start.WorktreeBranch == nil ||
		start.GetFolderTarget().GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED {
		return fmt.Errorf("invalid start: %w", errPromotionConflict)
	}
	path := filepath.Join(stateDir, "promotions", start.AgentId+".json")
	lease, err := openGuardLease(path, false)
	if err != nil {
		return fmt.Errorf("invalid lease: %w", errPromotionConflict)
	}
	defer lease.Close()
	if err := lockGuardLease(ctx, lease); err != nil {
		return err
	}
	file, err := openGuardPrivateFile(path, os.O_RDONLY)
	if err != nil {
		return fmt.Errorf("missing receipt: %w", errPromotionConflict)
	}
	defer file.Close()
	var manifest promotionManifest
	if json.NewDecoder(io.LimitReader(file, 1<<20)).Decode(&manifest) != nil || manifest.SourceAgent != agent {
		return fmt.Errorf("invalid receipt: %w", errPromotionConflict)
	}
	if manifest.Done {
		// Never clean a second time, even if an owner later writes identical bytes.
		return nil
	}
	all, err := promotionEdits(ctx, stateDir, agent, source)
	if err != nil {
		return fmt.Errorf("missing evidence: %w", errPromotionConflict)
	}
	edits := make([]promotionEdit, 0, len(all))
	for _, edit := range all {
		if manifest.Paths[edit.Path] {
			edits = append(edits, edit)
		}
	}
	if len(edits) != len(manifest.Paths) || manifest.Digest != promotionDigest(agent, source, target, *start.WorktreeBranch, all, manifest.Paths) {
		return fmt.Errorf("edits changed: %w", errPromotionConflict)
	}
	if err := finishPromotion(ctx, source, target, edits); err != nil {
		return fmt.Errorf("finish: %w", err)
	}
	done, _ := json.Marshal(promotionManifest{SourceAgent: agent, Done: true})
	if err := state.WriteAtomic(filepath.Dir(path), filepath.Base(path), done); err != nil {
		return err
	}
	_ = os.Remove(promotionLedgerPath(stateDir, agent))
	return nil
}
