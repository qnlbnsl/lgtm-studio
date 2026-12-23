package folders

import (
	"context"
	"errors"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// MaxBranchLogCommits is the most commits that one log of a branch reads.
const MaxBranchLogCommits = 50

const (
	maxBranchLogSubjectBytes = 256
	maxBranchLogAuthorBytes  = 128
)

// BranchLogOptions supplies the masking of display text.
type BranchLogOptions struct {
	// Display masks known secrets in a text and cuts it to the limit in bytes, at a character.
	Display func(text string, limit int) string
	// Git is the Git program. Empty means the one on the client's search path.
	Git string
}

// ReadBranchLog reads the latest commits of the command's branch in the repository of the main
// checkout, newest first. It opens the main checkout with the checks of a start, for the command's
// attached target and its whole set of roots, and changes nothing. A subject and an author are display text, masked by opts.Display.
//
// The refusal is FOLDER_REFUSAL_NOT_A_FOLDER when the main checkout is gone,
// FOLDER_REFUSAL_NOT_A_GIT_REPOSITORY when it is not a Git repository,
// FOLDER_REFUSAL_OTHER_REPOSITORY when it holds another repository (issue 2033), and
// FOLDER_REFUSAL_PATH_NOT_USABLE when it fails its other checks. FOLDER_REFUSAL_NOT_READABLE means
// Git could not read the log.
func ReadBranchLog(ctx context.Context, command *linkv1.ReadBranchLog, opts BranchLogOptions) (*linkv1.BranchLog, linkv1.FolderRefusal) {
	main, _, err := OpenAttached(ctx, command.GetResolvedPath(), OnlyAttached(command.GetFolderTarget()))
	if main == nil {
		switch {
		case errors.Is(err, ErrFolderGone):
			return nil, folderNotDirectory
		case errors.Is(err, ErrNotGitRepository):
			return nil, folderNotRepository
		case errors.Is(err, ErrOtherRepository):
			return nil, linkv1.FolderRefusal_FOLDER_REFUSAL_OTHER_REPOSITORY
		}
		return nil, folderPathNotUsable
	}
	defer main.Dir.Close()
	git := opts.Git
	if git == "" {
		git = FindGit()
	}
	limit := command.GetLimit()
	if git == "" || opts.Display == nil || limit == 0 || limit > MaxBranchLogCommits {
		return nil, folderNotReadable
	}
	branch := command.GetBranch()
	if !validGitBranch(ctx, git, branch) {
		return &linkv1.BranchLog{BranchMissing: true}, folderOK
	}
	head, err := gitCommit(ctx, git, main.Path, "refs/heads/"+branch, false)
	if err != nil {
		return nil, folderNotReadable
	}
	if head == "" {
		return &linkv1.BranchLog{BranchMissing: true}, folderOK
	}
	out, code, err := runRepositoryGit(ctx, git, main.Path, false, nil,
		"-c", "log.showSignature=false", "log", "--no-color", "--no-mailmap", "--encoding=UTF-8",
		"-z", "--max-count="+strconv.FormatUint(uint64(limit), 10), "--format=%H%x00%s%x00%an%x00%ct", head, "--")
	if err != nil || code != 0 {
		return nil, folderNotReadable
	}
	commits, ok := parseBranchLog(out, int(limit), opts.Display)
	if !ok {
		return nil, folderNotReadable
	}
	return &linkv1.BranchLog{Commits: commits}, folderOK
}

// parseBranchLog reads records of four fields, each ended by a null byte: the commit, the subject,
// the author and the commit time. Git ends a record with one more null byte between records.
func parseBranchLog(out string, limit int, display func(string, int) string) ([]*linkv1.BranchCommit, bool) {
	var fields []string
	for field := range strings.SplitSeq(out, "\x00") {
		fields = append(fields, strings.TrimPrefix(field, "\n"))
	}
	for len(fields) > 0 && fields[len(fields)-1] == "" {
		fields = fields[:len(fields)-1]
	}
	if len(fields)%4 != 0 || len(fields)/4 > limit {
		return nil, false
	}
	commits := make([]*linkv1.BranchCommit, 0, len(fields)/4)
	for i := 0; i < len(fields); i += 4 {
		commit, subject, author, when := fields[i], fields[i+1], fields[i+2], fields[i+3]
		unix, err := strconv.ParseInt(when, 10, 64)
		if !validGitObject(commit) || err != nil {
			return nil, false
		}
		commits = append(commits, &linkv1.BranchCommit{
			Commit:        commit,
			Subject:       display(subject, maxBranchLogSubjectBytes),
			Author:        display(author, maxBranchLogAuthorBytes),
			CommittedUnix: unix,
		})
	}
	return commits, true
}
