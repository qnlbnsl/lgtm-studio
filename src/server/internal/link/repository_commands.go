package link

import (
	"net/url"
	"path"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/runnerpath"
)

// The bounds of the repository commands and their reports. Stage 1, part 5.
const (
	cloneLinkLimit       = 2_048
	branchNameLimit      = 255
	mergeMessageLimit    = 4_096
	commitLimit          = 128
	branchLogLimit       = 50
	commitSubjectLimit   = 256
	commitAuthorLimit    = 128
	conflictedPathCount  = 50
	conflictedPathLimit  = 4_096
	firstCommitTextLimit = 128
)

// cleanCloneRepository returns a copy of a valid clone command with only its declared fields, or
// nil. The link is text without spaces or control characters and holds no password. The name and
// the root follow the rules of MakeRepository. A clone into a parent folder that the person chose,
// which the guided first run of 2026-12-07 added, carries that folder and no root.
func cleanCloneRepository(clone *linkv1.CloneRepository) *linkv1.CloneRepository {
	if clone == nil || !runUUID.MatchString(clone.OperationId) || !validCloneLink(clone.CloneLink) ||
		!validRepositoryName(clone.Name) {
		return nil
	}
	if clone.ParentFolder != nil {
		if !ValidCloneParent(clone.GetParentFolder(), clone.Name) || clone.ExpectedRoot != "" || clone.UseWorkspace {
			return nil
		}
	} else if !ValidCreationRoot(clone.ExpectedRoot, clone.Name, clone.UseWorkspace) {
		return nil
	}
	return &linkv1.CloneRepository{
		OperationId: clone.OperationId, CloneLink: clone.CloneLink, Name: clone.Name, ExpectedRoot: clone.ExpectedRoot, UseWorkspace: clone.UseWorkspace,
		ParentFolder: copyOptionalString(clone.ParentFolder),
	}
}

// ValidCloneParent checks a parent folder that the person chose for a clone: clean text of at most
// 4,096 bytes that is absolute or starts at the runner user's home with "~/", and whose child of
// the name stays inside it.
func ValidCloneParent(parent, name string) bool {
	if !validTypedFolderPath(parent) {
		return false
	}
	if parent != "~" {
		rest, home := strings.CutPrefix(parent, "~/")
		if !home {
			rest = parent
		}
		if rest == "" || path.Clean(rest) != rest || (home && path.IsAbs(rest)) {
			return false
		}
	}
	return validRepositoryChild(parent, name)
}

// ValidCreationRoot checks the root and its immediate child before queuing the command.
func ValidCreationRoot(root, name string, workspace bool) bool {
	if !validRequiredReportText(root, resolvedPathLimit) || path.Clean(root) != root {
		return false
	}
	if !validResolvedPath(root) {
		if !workspace || root != "~" && !strings.HasPrefix(root, "~/") {
			return false
		}
	}
	return validRepositoryChild(root, name)
}

func validRepositoryChild(root, name string) bool {
	if runnerpath.Windows(root) {
		return runnerpath.WindowsName(name) && len(strings.TrimSuffix(root, "\\"))+1+len(name) <= resolvedPathLimit
	}
	child := path.Join(root, name)
	return path.Dir(child) == root && len(child) <= resolvedPathLimit
}

// validCloneLink accepts a link of at most 2,048 bytes without spaces or control characters. A link
// with a scheme may name a user, but never a password. The Projects part checks the forms of a link
// when the owner tracks it.
func validCloneLink(link string) bool {
	if !validRequiredReportText(link, cloneLinkLimit) {
		return false
	}
	for _, char := range link {
		if char <= ' ' || char == 0x7f {
			return false
		}
	}
	if !strings.Contains(link, "://") {
		return true
	}
	parsed, err := url.Parse(link)
	if err != nil || parsed.User == nil {
		return err == nil
	}
	_, hasPassword := parsed.User.Password()
	return !hasPassword
}

// cleanMergeBranch returns a copy of a valid merge command with only its declared fields, or nil.
// Both branches follow Git's rules and are at most 255 bytes, and the message is at most 4,096
// bytes and may be empty.
func cleanMergeBranch(merge *linkv1.MergeBranch) *linkv1.MergeBranch {
	if merge == nil || !runUUID.MatchString(merge.OperationId) || !validResolvedPath(merge.ResolvedPath) ||
		!validOptionalReportText(merge.FirstCommit, firstCommitTextLimit) ||
		!validWorktreeBranch(merge.Target) ||
		!validReportText(merge.Message, mergeMessageLimit) {
		return nil
	}
	sync := merge.GetGithubSync()
	if merge.ExpectedHead != "" || merge.TestedBranch != "" {
		if sync != nil || merge.Branch != "" || !actionCommit.MatchString(merge.ExpectedHead) || !validWorktreeBranch(merge.TestedBranch) {
			return nil
		}
	} else if !validWorktreeBranch(merge.Branch) {
		return nil
	}
	var savedSync *linkv1.GitHubMergeSync
	if sync != nil {
		if !runUUID.MatchString(sync.GetFolderId()) || !actionCommit.MatchString(sync.GetCommit()) ||
			!validRequiredReportText(sync.GetRepository(), 201) {
			return nil
		}
		savedSync = &linkv1.GitHubMergeSync{FolderId: sync.GetFolderId(), Commit: sync.GetCommit(), Repository: sync.GetRepository(), FetchOnly: sync.GetFetchOnly()}
	}
	return &linkv1.MergeBranch{
		OperationId: merge.OperationId, ResolvedPath: merge.ResolvedPath, FirstCommit: copyOptionalString(merge.FirstCommit),
		Target: merge.Target, Branch: merge.Branch, Message: merge.Message,
		ExpectedHead: merge.ExpectedHead, TestedBranch: merge.TestedBranch,
		Identity: copyGitIdentity(merge.Identity), RemoveCredits: merge.RemoveCredits, GithubSync: savedSync,
		FolderTarget: foldertarget.Copy(merge.GetFolderTarget()),
	}
}

func copyGitIdentity(identity *linkv1.GitIdentity) *linkv1.GitIdentity {
	if identity == nil {
		return nil
	}
	return &linkv1.GitIdentity{Name: identity.GetName(), Email: identity.GetEmail(), Sign: identity.GetSign()}
}

// cleanReadBranchLog returns a copy of a valid branch log command with only its declared fields, or
// nil. The limit is from 1 through 50.
func cleanReadBranchLog(read *linkv1.ReadBranchLog) *linkv1.ReadBranchLog {
	if read == nil || !runUUID.MatchString(read.OperationId) || !validResolvedPath(read.ResolvedPath) ||
		!validWorktreeBranch(read.Branch) || read.Limit == 0 || read.Limit > branchLogLimit {
		return nil
	}
	return &linkv1.ReadBranchLog{
		OperationId: read.OperationId, ResolvedPath: read.ResolvedPath, Branch: read.Branch, Limit: read.Limit,
		FolderTarget: foldertarget.Copy(read.GetFolderTarget()),
	}
}

// validRepositoryCloned checks the shape of a clone's report: the operation and command, and either
// the facts of a new repository, as for RepositoryMade, or a known refusal. The Projects part
// decides whether the facts prove the requested clone.
func validRepositoryCloned(report *linkv1.RepositoryCloned) bool {
	if report == nil || !runUUID.MatchString(report.OperationId) || !runUUID.MatchString(report.CommandId) {
		return false
	}
	switch result := report.Result.(type) {
	case *linkv1.RepositoryCloned_Facts:
		return result != nil && validRepositoryMadeFacts(result.Facts)
	case *linkv1.RepositoryCloned_Refusal:
		return result != nil && result.Refusal >= linkv1.CloneRefusal_CLONE_REFUSAL_NAME_EXISTS &&
			result.Refusal <= linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_NOT_WRITABLE
	default:
		return false
	}
}

// validBranchMerged checks the shape of a merge's report. A merge names the branch's head, and a
// merge commit exactly when the branch was not merged already. A refusal has a known reason.
// Conflicted paths, at most 50, belong only to a refusal for a conflict.
func validBranchMerged(report *linkv1.BranchMerged) bool {
	if report == nil || !runUUID.MatchString(report.OperationId) || !runUUID.MatchString(report.CommandId) ||
		len(report.ConflictedPaths) > conflictedPathCount {
		return false
	}
	conflict := false
	switch result := report.Result.(type) {
	case *linkv1.BranchMerged_Merged:
		done := report.GetMerged()
		if done == nil || report.GetSigningNeedsUnlock() || !validRequiredReportText(done.BranchHead, commitLimit) {
			return false
		}
		if done.AlreadyMerged != (done.MergeCommit == "") || !validReportText(done.MergeCommit, commitLimit) {
			return false
		}
		if len(done.ChangedPaths) > 512 {
			return false
		}
		total := 0
		for _, path := range done.ChangedPaths {
			total += len(path)
			if total > 32<<10 || !validRequiredReportText(path, conflictedPathLimit) {
				return false
			}
		}
	case *linkv1.BranchMerged_Refusal:
		if result == nil || result.Refusal < linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_MISSING ||
			result.Refusal > linkv1.MergeRefusal_MERGE_REFUSAL_OTHER_REPOSITORY ||
			report.GetSigningNeedsUnlock() && result.Refusal != linkv1.MergeRefusal_MERGE_REFUSAL_FAILED {
			return false
		}
		conflict = result.Refusal == linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT
	default:
		return false
	}
	if !conflict && (len(report.ConflictedPaths) != 0 || report.ConflictedPathsCut) {
		return false
	}
	for _, conflicted := range report.ConflictedPaths {
		if !validRequiredReportText(conflicted, conflictedPathLimit) {
			return false
		}
	}
	return true
}

// validBranchLogSeen checks the shape of a branch log's report: at most 50 commits, each with an
// object identifier of at most 128 bytes, a subject of at most 256 and an author of at most 128, or
// a refusal of FolderSeen. A missing branch has no commits.
func validBranchLogSeen(report *linkv1.BranchLogSeen) bool {
	if report == nil || !runUUID.MatchString(report.OperationId) || !runUUID.MatchString(report.CommandId) {
		return false
	}
	switch result := report.Result.(type) {
	case *linkv1.BranchLogSeen_Log:
		log := report.GetLog()
		if log == nil || len(log.Commits) > branchLogLimit ||
			(log.BranchMissing && len(log.Commits) != 0) {
			return false
		}
		for _, commit := range log.Commits {
			if commit == nil || !validRequiredReportText(commit.Commit, commitLimit) ||
				!validReportText(commit.Subject, commitSubjectLimit) || !validReportText(commit.Author, commitAuthorLimit) {
				return false
			}
		}
		return true
	case *linkv1.BranchLogSeen_Refusal:
		return result != nil && (result.Refusal >= linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_FOLDER &&
			result.Refusal <= linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE ||
			result.Refusal == linkv1.FolderRefusal_FOLDER_REFUSAL_OTHER_REPOSITORY ||
			result.Refusal == linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND)
	default:
		return false
	}
}
