//go:build linux || darwin

package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sessionfiles"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

const promotionConflictMessage = "The repository or project changed during promotion. Check both copies, resolve the conflict and resume the project."

// StageChatPromotion creates a fresh worktree or verifies the staged copy
// after a lost reply. Only the durable start takes work out of the repository.
// Neither the file contents nor the session cross the service stream.
func StageChatPromotion(ctx context.Context, stateDir, workspace, source string, stage *linkv1.StageChatPromotion) (*linkv1.StageChatPromotionReply, *linkv1.CallError) {
	conflict := &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY, Detail: promotionConflictMessage}
	refusal := &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_GIT_FAILED, Detail: "The project worktree could not be prepared."}
	if !validUUID(stage.GetLeadAgentId()) || !validUUID(stage.GetSourceAgentId()) || stage.SourceAgentId == stage.LeadAgentId ||
		stage.GetFolderTarget().GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED ||
		!strings.HasPrefix(stage.Branch, "lgtm/") || stage.StartPoint == "" || !filepath.IsAbs(stateDir) {
		return nil, refusal
	}
	attached, _, err := openProjectSource(ctx, source, stage.FolderTarget, true)
	if errors.Is(err, errUncommittedBase) {
		return nil, &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY, Detail: errUncommittedBase.Error()}
	}
	if attached == nil {
		return nil, refusal
	}
	defer attached.Dir.Close()
	// Serialize the first copy, retries after a lost reply and the durable
	// start. A missing receipt is the only case that may create a worktree.
	path := filepath.Join(stateDir, "promotions", stage.LeadAgentId+".json")
	lease, err := openGuardLease(path, true)
	if err != nil {
		return nil, refusal
	}
	defer lease.Close()
	if lockGuardLease(ctx, lease) != nil {
		return nil, refusal
	}
	saved, err := readPromotionReceipt(path)
	retry := err == nil
	if retry {
		if saved.Done || saved.StageDigest == "" || saved.SourceAgent != stage.SourceAgentId {
			return nil, conflict
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, conflict
	}
	all, err := promotionEdits(ctx, stateDir, stage.SourceAgentId, source)
	if err != nil {
		return nil, conflict
	}
	edits, err := pendingPromotionEdits(ctx, source, all)
	if err != nil || checkPromotionSource(ctx, source, edits) != nil {
		return nil, conflict
	}
	var target string
	if retry {
		target = ownWorktreePath(workspace, stage.LeadAgentId)
		if target == "" || transferPromotion(ctx, source, target, edits, verifyPromotion) != nil {
			return nil, conflict
		}
	} else {
		target, err = prepareWorktree(ctx, workspace, stage.LeadAgentId, stage.Branch, &stage.StartPoint, attached, true)
		if err != nil {
			return nil, refusal
		}
		if err := stagePromotion(ctx, source, target, edits); err != nil {
			return nil, conflict
		}
	}
	ready := saved.SessionReady
	if !retry {
		ready = stageSession(stateDir, target, stage)
	}
	manifest, err := promotionReceipt(ctx, stage, source, target, all, edits, ready)
	if err != nil {
		return nil, conflict
	}
	if retry {
		if saved.Digest != manifest.Digest || saved.StageDigest != manifest.StageDigest || !maps.Equal(saved.Paths, manifest.Paths) {
			return nil, conflict
		}
	} else if data, err := json.Marshal(manifest); err != nil || state.CreateExclusive(filepath.Dir(path), filepath.Base(path), data) != nil {
		return nil, refusal
	}
	return &linkv1.StageChatPromotionReply{SessionReady: ready}, nil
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
	// Older receipts can still finish an approved start. They cannot
	// answer a repeated stage because they did not record its result.
	StageDigest  string `json:",omitempty"`
	SessionReady bool   `json:",omitempty"`
}

func readPromotionReceipt(path string) (promotionManifest, error) {
	file, err := openGuardPrivateFile(path, os.O_RDONLY)
	if err != nil {
		return promotionManifest{}, err
	}
	defer file.Close()
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	var saved promotionManifest
	if err != nil || len(data) > limit || json.Unmarshal(data, &saved) != nil {
		return promotionManifest{}, errPromotionConflict
	}
	// Receipts are private canonical JSON. Reject unknown or duplicate
	// fields, partial digests and trailing data instead of guessing.
	if canonical, err := json.Marshal(saved); err != nil || !bytes.Equal(canonical, data) {
		return promotionManifest{}, errPromotionConflict
	}
	if saved.Done {
		if saved.Paths != nil || saved.Digest != [sha256.Size]byte{} || saved.StageDigest != "" || saved.SessionReady {
			return promotionManifest{}, errPromotionConflict
		}
	} else if saved.Paths == nil {
		return promotionManifest{}, errPromotionConflict
	}
	return saved, nil
}

func promotionDigest(agent, source, target, branch string, all []promotionEdit, paths map[string]bool) [sha256.Size]byte {
	if len(all) == 0 {
		all = nil
	}
	data, _ := json.Marshal([]any{agent, source, target, branch, all, paths})
	return sha256.Sum256(data)
}

func promotionReceipt(ctx context.Context, stage *linkv1.StageChatPromotion, source, target string, all, edits []promotionEdit, ready bool) (promotionManifest, error) {
	manifest := promotionManifest{SourceAgent: stage.SourceAgentId, Paths: make(map[string]bool), SessionReady: ready}
	for _, edit := range edits {
		manifest.Paths[edit.Path] = true
	}
	manifest.Digest = promotionDigest(stage.SourceAgentId, source, target, stage.Branch, all, manifest.Paths)
	// Bind the exact request and session result to this worktree and its
	// original commit. A replacement on the same branch is not the copy.
	request, err := (proto.MarshalOptions{Deterministic: true}).Marshal(stage)
	if err != nil {
		return promotionManifest{}, err
	}
	root, err := promotionRoot(ctx, target)
	if err != nil {
		return promotionManifest{}, err
	}
	defer root.Close()
	git := worktreeGit()
	common, err := worktreeGitPath(ctx, git, source, "--git-common-dir")
	if err != nil || !reusableWorktree(ctx, git, target, stage.Branch, common) {
		return promotionManifest{}, errPromotionConflict
	}
	head, err := worktreeStartCommit(ctx, git, target, nil)
	device, inode, ok := runnerDirectoryID(root)
	if err != nil || !fullCommitName(head) || !ok || !acpDirectoryMatches(root) {
		return promotionManifest{}, errPromotionConflict
	}
	data, err := json.Marshal([]any{request, manifest.Digest, device, inode, head, ready})
	if err != nil {
		return promotionManifest{}, err
	}
	manifest.StageDigest = fmt.Sprintf("%x", sha256.Sum256(data))
	return manifest, nil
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
	manifest, err := readPromotionReceipt(path)
	if err != nil || manifest.SourceAgent != agent {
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
