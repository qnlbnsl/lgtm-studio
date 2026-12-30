package link

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/publish"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testsource"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const folderInspectionBudget = 5 * time.Second

var inspectFolder = folders.Inspect

var errFolderReportInterrupted = errors.New("link: folder inspection fixture interrupted the run")

type folderInspectionHooksKey struct{}

type folderInspectionHooks struct {
	onStart     func(context.Context, string, string)
	afterReport func(context.Context, uint64) error
}

type activeFolder struct {
	attempt      commandAttempt
	operationID  string
	saveCheckout bool
	cancel       context.CancelFunc
	afterReport  func(context.Context, uint64) error
}

type folderInspection struct {
	facts   *linkv1.FolderFacts
	refusal linkv1.FolderRefusal
	expired bool
}

func (h *commandHandler) startFolder(ctx context.Context, attempt commandAttempt, action *linkv1.LookAtFolder, clock serverClock, admission, expiry time.Time) {
	ctx, cancel := context.WithTimeout(ctx, folderInspectionBudget)
	hooks, _ := ctx.Value(folderInspectionHooksKey{}).(folderInspectionHooks)
	operationID := action.GetOperationId()
	h.folder = &activeFolder{
		attempt: attempt, operationID: operationID, saveCheckout: action.GetSaveCheckout(),
		cancel: cancel, afterReport: hooks.afterReport,
	}
	path, home, filter := action.GetPath(), h.folderHome, h.filter
	reads, completed, inspect := h.folderReads, h.folderCompleted, inspectFolder
	canStart := func() bool { return clock.canStart(admission, expiry) }
	warnBusy := h.warnFolderBusy

	go func() {
		defer cancel()
		unreadable := folderInspection{refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE}
		select {
		case reads <- struct{}{}:
		default:
			// Retired calls keep their permits until the filesystem returns. The next command
			// after one of them returns is inspected again.
			unreadable.expired = !canStart()
			if warnBusy != nil {
				warnBusy()
			}
			completed <- unreadable
			return
		}

		read := make(chan folderInspection, 1)
		go func() {
			result := unreadable
			unsafePath := filter.folderPathUnsafe(path, home)
			switch {
			case ctx.Err() != nil:
			case !canStart():
				result.expired = true
			case unsafePath:
				result.refusal = linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE
			default:
				if hooks.onStart != nil {
					hooks.onStart(ctx, operationID, attempt.id)
				}
				// The observer can hold the worker past cancellation or expiry.
				switch {
				case ctx.Err() != nil:
				case !canStart():
					result.expired = true
				default:
					result.facts, result.refusal = inspect(ctx, path, home)
				}
			}
			<-reads
			read <- result
		}()

		result := unreadable
		select {
		case <-ctx.Done():
		case candidate := <-read:
			if ctx.Err() == nil {
				result = candidate
			}
		}
		completed <- result
	}()
}

func (h *commandHandler) finishFolder(ctx context.Context, inspection folderInspection) error {
	folder := h.folder
	folder.cancel()
	h.folder = nil
	if ctx.Err() != nil {
		return nil
	}
	if inspection.expired {
		return h.finishCommand(ctx, folder.attempt, outcomeExpired)
	}

	seen := &linkv1.FolderSeen{CommandId: folder.attempt.id, OperationId: folder.operationID}
	if inspection.facts != nil {
		seen.Result = &linkv1.FolderSeen_Facts{Facts: inspection.facts}
	} else {
		seen.Result = &linkv1.FolderSeen_Refusal{Refusal: inspection.refusal}
	}
	event := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_FolderSeen{FolderSeen: seen}}
	number, err := h.store.appendReport(ctx, h.filter, event, folder.saveCheckout)
	switch {
	case err == nil:
		if folder.afterReport != nil && folder.afterReport(ctx, number) != nil {
			return errFolderReportInterrupted
		}
		return h.finishCommand(ctx, folder.attempt, outcomeDone)
	case errors.Is(err, ErrOutboxFull), errors.Is(err, ErrEventTooLarge), errors.Is(err, errSaveCheckout):
		return h.finishCommand(ctx, folder.attempt, outcomeFailed)
	case ctx.Err() != nil && errors.Is(err, ctx.Err()):
		return nil
	default:
		return err
	}
}

// stopFolder joins the deadline wrapper. A read may still hold its permit.
func (h *commandHandler) stopFolder() {
	if h.folder != nil {
		h.folder.cancel()
		<-h.folderCompleted
		h.folder = nil
	}
}

// The folder operations of stage 1: CloneRepository, MergeBranch and ReadBranchLog, and
// PackTestSource of stage 2, part 11. Each runs outside the owner as running work, like
// MakeRepository, and its report is numbered through the fenced emitter of required reports before
// its receipt is done.
const (
	folderClone runnerKind = 100 + iota
	folderMerge
	folderLog
	folderPack
)

// Field limits of the folder operations of stage 1, from the contract.
const (
	cloneLinkLimit    = 2048
	parentFolderLimit = 4096
	mergeMessageLimit = 4096
	logLimitMax       = folders.MaxBranchLogCommits
	conflictPathLimit = 4096
	// conflictPathsBudget keeps a refused merge's paths well inside one event.
	conflictPathsBudget = 32 << 10
	// branchLogBudget bounds one log of a branch. The server waits at most 25 seconds for it.
	branchLogBudget = 15 * time.Second
	// runningLogsMax is how many logs of branches run at once.
	runningLogsMax = 2
)

// The Folders part's operations. Tests replace them.
var (
	cloneRepository = folders.CloneRepository
	mergeBranch     = folders.MergeBranch
	readBranchLog   = folders.ReadBranchLog
)

// folderOperationKind checks the shape of a folder operation of stage 1. It returns zero for other
// actions.
func folderOperationKind(msg *linkv1.Command) (runnerKind, error) {
	switch action := msg.GetAction().(type) {
	case *linkv1.Command_CloneRepository:
		clone := action.CloneRepository
		if action == nil || clone == nil || !validLinkCommandID(clone.GetOperationId()) ||
			!commandString(clone.GetCloneLink(), cloneLinkLimit) || !commandString(clone.GetName(), repositoryNameMax) ||
			!commandString(clone.GetExpectedRoot(), resolvedPathLimit) || !optionalCommandString(clone.ParentFolder, parentFolderLimit) {
			return 0, ErrInvalidCommand
		}
		return folderClone, nil
	case *linkv1.Command_MergeBranch:
		merge := action.MergeBranch
		if action == nil || merge == nil || !validLinkCommandID(merge.GetOperationId()) ||
			!commandString(merge.GetResolvedPath(), resolvedPathLimit) || !optionalCommandString(merge.FirstCommit, commitLimit) ||
			!commandString(merge.GetTarget(), worktreeBranchMax) ||
			!validReportString(merge.GetMessage(), mergeMessageLimit) {
			return 0, ErrInvalidCommand
		}
		if merge.ExpectedHead != "" || merge.TestedBranch != "" {
			if merge.GithubSync != nil || merge.Branch != "" || !commandString(merge.ExpectedHead, commitLimit) ||
				!commandString(merge.TestedBranch, worktreeBranchMax) {
				return 0, ErrInvalidCommand
			}
		} else if !commandString(merge.Branch, worktreeBranchMax) {
			return 0, ErrInvalidCommand
		}
		return folderMerge, nil
	case *linkv1.Command_ReadBranchLog:
		read := action.ReadBranchLog
		if action == nil || read == nil || !validLinkCommandID(read.GetOperationId()) ||
			!commandString(read.GetResolvedPath(), resolvedPathLimit) ||
			!commandString(read.GetBranch(), worktreeBranchMax) || read.GetLimit() == 0 || read.GetLimit() > logLimitMax {
			return 0, ErrInvalidCommand
		}
		return folderLog, nil
	case *linkv1.Command_PackTestSource:
		pack := action.PackTestSource
		if action == nil || pack == nil || !validLinkCommandID(pack.GetRunId()) ||
			!commandString(pack.GetResolvedPath(), resolvedPathLimit) || !optionalCommandString(pack.FirstCommit, commitLimit) ||
			!commandString(pack.GetBranch(), worktreeBranchMax) ||
			(pack.Commit != "" && (!validTreeID(pack.Commit) || pack.MergeTarget != "")) ||
			(pack.MergeTarget != "" && !commandString(pack.MergeTarget, worktreeBranchMax)) {
			return 0, ErrInvalidCommand
		}
		return folderPack, nil
	default:
		return 0, nil
	}
}

// folderOperationKeysUnsafe reports an operation identifier that holds a known secret. The caller
// holds the filter lock.
func (h *commandHandler) folderOperationKeysUnsafe(msg *linkv1.Command) bool {
	var operation string
	switch action := msg.GetAction().(type) {
	case *linkv1.Command_CloneRepository:
		operation = action.CloneRepository.GetOperationId()
	case *linkv1.Command_MergeBranch:
		operation = action.MergeBranch.GetOperationId()
	case *linkv1.Command_ReadBranchLog:
		operation = action.ReadBranchLog.GetOperationId()
	case *linkv1.Command_PackTestSource:
		operation = action.PackTestSource.GetRunId()
	}
	return h.filter.containsSecret(operation)
}

// runningFolderOperations counts the running work of one kind. The owner alone calls it.
func (h *commandHandler) runningFolderOperations(kind runnerKind) int {
	count := 0
	for _, work := range h.work {
		if work.kind == kind {
			count++
		}
	}
	return count
}

// runnerStateDir is the runner's state folder, which holds runner.db.
func (h *commandHandler) runnerStateDir() string {
	if h.store == nil || h.store.db == nil {
		return ""
	}
	return filepath.Dir(h.store.db.Path())
}

// startFolderOperation runs a fresh folder operation of stage 1 after its started receipt is
// saved. The caller holds no filter or store lock. One clone and one merge run at a time, and a
// second is failed at once. The clock is checked again in the worker before the first effect.
func (h *commandHandler) startFolderOperation(ctx context.Context, attempt commandAttempt, msg *linkv1.Command, kind runnerKind, clock serverClock, admission, expiry time.Time) error {
	if h.required == nil || h.runner.repositoryRoot == "" || kind == folderPack && h.sources == nil {
		return h.finishCommand(ctx, attempt, outcomeUnsupported)
	}
	busy := h.runningFolderOperations(kind)
	if kind == folderLog && busy >= runningLogsMax || kind != folderLog && busy > 0 {
		return h.finishCommand(ctx, attempt, outcomeFailed)
	}
	h.work[attempt.id] = &runnerWork{attempt: attempt, kind: kind}
	canStart := func() bool {
		_, ok := clock.startingAt(admission, expiry)
		return ok
	}
	switch kind {
	case folderClone:
		go h.runClone(ctx, attempt.id, msg.GetCloneRepository(), canStart, h.required)
	case folderMerge:
		go h.runMerge(ctx, attempt.id, msg.GetMergeBranch(), canStart, h.required)
	case folderLog:
		go h.runBranchLog(ctx, attempt.id, msg.GetReadBranchLog(), canStart, h.required)
	case folderPack:
		go h.runPack(ctx, attempt.id, msg.GetPackTestSource(), canStart, h.required)
	default:
		return ErrStoreDamaged
	}
	return nil
}

// runClone clones a repository. The runner may run a clone for 30 minutes after it took it, so
// only its start waits on the clock. Without a stop of the runner, a clone always ends in a
// report, unless it published its folder and the facts could not be read.
func (h *commandHandler) runClone(ctx context.Context, id string, request *linkv1.CloneRepository, canStart func() bool, emit requiredEmitter) {
	completion := runnerCompletion{id: id, outcome: outcomeExpired}
	if canStart() {
		filter := h.filter
		opts := folders.CloneOptions{
			SafeKey:  func(value string) bool { return !filter.ContainsSecret(value) },
			Home:     h.folderHome,
			StateDir: h.runnerStateDir(),
		}
		if tokens := h.cloneTokens; tokens != nil {
			// A clone of a link on GitHub asks GetPushToken with its operation (2026-12-07).
			opts.Credentials = func(ctx context.Context) (*linkv1.GetPushTokenResponse, error) {
				return tokens(ctx, request.GetOperationId())
			}
		}
		facts, refusal, err := cloneRepository(ctx, h.runner.repositoryRoot, request, opts)
		switch {
		case ctx.Err() != nil:
			// The started receipt stays, and the next run answers it as interrupted.
			return
		case err != nil:
			// The folder may exist. A fixed refusal would be untrue, so send no report.
			completion.outcome = outcomeFailed
		default:
			cloned := &linkv1.RepositoryCloned{OperationId: request.GetOperationId(), CommandId: id}
			if facts != nil {
				cloned.Result = &linkv1.RepositoryCloned_Facts{Facts: facts}
			} else {
				cloned.Result = &linkv1.RepositoryCloned_Refusal{Refusal: refusal}
			}
			completion.outcome, completion.err = appendRequired(ctx, emit, &linkv1.Event{
				HappenedAt: timestamppb.Now(), Report: &linkv1.Event_RepositoryCloned{RepositoryCloned: cloned},
			})
			if ctx.Err() != nil {
				return
			}
		}
	}
	h.complete(ctx, completion)
}

// runMerge merges a project's branch. Its start waits on the clock, and the merge then runs to its
// own limit of 60 seconds.
func (h *commandHandler) runMerge(ctx context.Context, id string, request *linkv1.MergeBranch, canStart func() bool, emit requiredEmitter) {
	completion := runnerCompletion{id: id, outcome: outcomeExpired}
	if canStart() {
		filter := h.filter
		opts := folders.MergeOptions{
			Workspace: h.runner.repositoryRoot,
			SafeKey:   func(value string) bool { return !filter.ContainsSecret(value) },
		}
		if request.GetIdentity().GetSign() {
			opts.SigningKey = signing.ReadyKey(h.runnerStateDir())
		}
		result, err := h.mergeOrSync(ctx, id, request, opts)
		switch {
		case ctx.Err() != nil:
			// The started receipt stays, and the next run answers it as interrupted.
			return
		case err != nil:
			// The merge could not be confirmed undone, so a fixed refusal would be untrue. Without a
			// report, the server refuses it as unknown, as after a restart, and the repository agent
			// checks the checkout.
			completion.outcome = outcomeInterrupted
		default:
			merged := &linkv1.BranchMerged{OperationId: request.GetOperationId(), CommandId: id}
			if result.Done != nil {
				merged.Result = &linkv1.BranchMerged_Merged{Merged: result.Done}
			} else {
				merged.Result = &linkv1.BranchMerged_Refusal{Refusal: result.Refusal}
				merged.ConflictedPaths, merged.ConflictedPathsCut = conflictedPaths(result.Conflicted, result.ConflictedCut)
				merged.SigningNeedsUnlock = result.SigningNeedsUnlock
			}
			completion.outcome, completion.err = appendRequired(ctx, emit, &linkv1.Event{
				HappenedAt: timestamppb.Now(), Report: &linkv1.Event_BranchMerged{BranchMerged: merged},
			})
			if ctx.Err() != nil {
				return
			}
		}
	}
	h.complete(ctx, completion)
}

func (h *commandHandler) mergeOrSync(ctx context.Context, id string, request *linkv1.MergeBranch, opts folders.MergeOptions) (folders.MergeResult, error) {
	sync := request.GetGithubSync()
	if sync == nil {
		return mergeBranch(ctx, request, opts)
	}
	failed := folders.MergeResult{Refusal: linkv1.MergeRefusal_MERGE_REFUSAL_FAILED}
	calls, ok := h.pushTokens.(*Calls)
	if !ok || !validLinkCommandID(sync.GetFolderId()) {
		return failed, nil
	}
	ctx, cancel := context.WithTimeout(ctx, folders.MergeLimit)
	defer cancel()
	// The sync asks for credentials only for the attached folder (issue 1718).
	checkout, _, err := folders.OpenAttached(ctx, request.GetResolvedPath(), folders.OnlyAttached(request.GetFolderTarget()))
	if checkout == nil {
		return folders.MergeResult{Refusal: folders.MergeFolderRefusal(err)}, nil
	}
	defer checkout.Dir.Close()
	credentials, err := calls.getPushToken(ctx, &linkv1.GetPushTokenRequest{FolderId: sync.GetFolderId(), MergeCommandId: id})
	if err != nil {
		return failed, nil
	}
	refusal := publish.FastForwardGitHubMerge(ctx, checkout.Path, request.GetTarget(), sync, credentials)
	if refusal != linkv1.MergeRefusal_MERGE_REFUSAL_UNSPECIFIED {
		return folders.MergeResult{Refusal: refusal}, nil
	}
	done := &linkv1.MergeDone{MergeCommit: sync.GetCommit(), BranchHead: sync.GetCommit()}
	if sync.GetFetchOnly() {
		return folders.MergeResult{Done: done}, nil
	}
	folders.IncludeMergePaths(ctx, folders.FindGit(), checkout.Path, done, opts.SafeKey)
	return folders.MergeResult{Done: done}, nil
}

// conflictedPaths keeps at most 50 paths within the budget of one event, and says when it cut.
func conflictedPaths(paths []string, cut bool) ([]string, bool) {
	kept, size := make([]string, 0, min(len(paths), folders.MaxConflictedPaths)), 0
	for _, path := range paths {
		if path == "" || len(path) > conflictPathLimit || !validReportText(path) ||
			len(kept) == folders.MaxConflictedPaths || size+len(path) > conflictPathsBudget {
			cut = true
			continue
		}
		kept, size = append(kept, path), size+len(path)
	}
	return kept, cut
}

// runBranchLog reads the latest commits of a branch under a short budget.
func (h *commandHandler) runBranchLog(ctx context.Context, id string, request *linkv1.ReadBranchLog, canStart func() bool, emit requiredEmitter) {
	completion := runnerCompletion{id: id, outcome: outcomeExpired}
	if canStart() {
		filter := h.filter
		readCtx, cancel := context.WithTimeout(ctx, branchLogBudget)
		log, refusal := readBranchLog(readCtx, request, folders.BranchLogOptions{Display: filter.displayTextLocked})
		cancel()
		if ctx.Err() != nil {
			return
		}
		seen := &linkv1.BranchLogSeen{OperationId: request.GetOperationId(), CommandId: id}
		if log != nil {
			seen.Result = &linkv1.BranchLogSeen_Log{Log: log}
		} else {
			seen.Result = &linkv1.BranchLogSeen_Refusal{Refusal: refusal}
		}
		completion.outcome, completion.err = appendRequired(ctx, emit, &linkv1.Event{
			HappenedAt: timestamppb.Now(), Report: &linkv1.Event_BranchLogSeen{BranchLogSeen: seen},
		})
		if ctx.Err() != nil {
			return
		}
	}
	h.complete(ctx, completion)
}

// packBudget bounds the packing and the sending of one source for PackTestSource.
const packBudget = 10 * time.Minute

// packTestSource packs the head of a branch of a main checkout and sends it. Tests replace it.
var packTestSource = packCheckout

// runPack packs the source of a run that the owner started, by rule 22 of the testing runner, and
// reports it with TestSourcePacked. Its start waits on the clock. A source that cannot be made is
// reported with its fault.
func (h *commandHandler) runPack(ctx context.Context, id string, request *linkv1.PackTestSource, canStart func() bool, emit requiredEmitter) {
	completion := runnerCompletion{id: id, outcome: outcomeExpired}
	if canStart() {
		packCtx, cancel := context.WithTimeout(ctx, packBudget)
		packed := packTestSource(packCtx, request, h.sources, h.runnerStateDir())
		cancel()
		if ctx.Err() != nil {
			// The started receipt stays, and the next run answers it as interrupted.
			return
		}
		completion.outcome, completion.err = appendRequired(ctx, emit, &linkv1.Event{
			HappenedAt: timestamppb.Now(), Report: &linkv1.Event_TestSourcePacked{TestSourcePacked: packed},
		})
		if ctx.Err() != nil {
			return
		}
	}
	h.complete(ctx, completion)
}

// packCheckout verifies the main checkout, snapshots the commit at the head of the branch as for a
// named commit, and makes sure that the server holds the source, with the run as its owner.
func packCheckout(ctx context.Context, request *linkv1.PackTestSource, sender testsource.Sender, stateDir string) *linkv1.TestSourcePacked {
	packed := &linkv1.TestSourcePacked{RunId: request.GetRunId()}
	fault := func(err error) *linkv1.TestSourcePacked {
		kind := linkv1.TestJobFault_TEST_JOB_FAULT_SOURCE_UNAVAILABLE
		switch {
		case errors.Is(err, testsource.ErrNoGit):
			kind = linkv1.TestJobFault_TEST_JOB_FAULT_TOOL_MISSING
		case errors.Is(err, testsource.ErrUnreadable):
			kind = linkv1.TestJobFault_TEST_JOB_FAULT_OTHER
		}
		packed.Result = &linkv1.TestSourcePacked_Fault{Fault: kind}
		return packed
	}
	// The source comes only from the attached folder (issue 1718). A folder that is gone, is not a
	// Git repository or holds another repository is reported with the fault that says which, so
	// the run keeps its sentence (issue 2033).
	main, _, err := folders.OpenAttached(ctx, request.GetResolvedPath(), folders.OnlyAttached(request.GetFolderTarget()))
	if main == nil {
		if kind, ok := folderFault(err); ok {
			packed.Result = &linkv1.TestSourcePacked_Fault{Fault: kind}
			return packed
		}
		return fault(testsource.ErrNotRepository)
	}
	defer main.Dir.Close()
	var opts testsource.Options
	if stateDir != "" {
		opts.TempDir = filepath.Join(stateDir, "test-sources")
		if err := os.MkdirAll(opts.TempDir, 0o700); err != nil {
			return fault(testsource.ErrUnreadable)
		}
	}
	commit := request.GetCommit()
	if commit == "" {
		commit, err = testsource.BranchCommit(ctx, main.Path, request.GetBranch(), opts)
		if err != nil {
			return fault(err)
		}
	}
	source, err := testsource.Snapshot(ctx, main.Path, commit, opts)
	if err != nil {
		return fault(err)
	}
	defer source.Remove()
	source.BaseCommit = ""
	if request.GetMergeTarget() != "" {
		source.BaseCommit = testsource.MergeBase(ctx, main.Path, commit, request.GetMergeTarget(), opts)
	}
	if err := testsource.Upload(ctx, sender, source, testsource.RunOwner(request.GetRunId())); err != nil {
		return fault(err)
	}
	packed.Result = &linkv1.TestSourcePacked_Source{Source: source.Message()}
	packed.SizeBytes, packed.Sha256 = source.Size, source.SHA256
	return packed
}

// screenTestSourcePacked screens the report of PackTestSource. The caller holds the filter lock. A
// definition that holds a known secret is left out, as if the tree had none. The run identifier is
// an exact correlation.
func (f *OutgoingFilter) screenTestSourcePacked(packed *linkv1.TestSourcePacked) error {
	if packed == nil {
		return errInvalidReport
	}
	if f.containsSecret(packed.GetRunId()) {
		return ErrInvalidCommand
	}
	if source := packed.GetSource(); source != nil && source.Definition != nil && f.containsSecret(source.GetDefinition()) {
		source.Definition = nil
	}
	return nil
}

// Limits of TestSourcePacked, from the design of the testing runner.
const (
	sourceMarkersMax = 16
	sourceMarkerMax  = 64
	changedPathsMax  = 500
	changedPathsSize = 24 << 10
)

// validTestSourcePacked checks a stored report of PackTestSource: a run, and either a source with
// its size and SHA-256, or a fault without them.
// folderFault is the fault of a test source pack whose attached folder failed its check: the folder
// is gone, is not a Git repository or holds another repository (issue 2033).
func folderFault(err error) (linkv1.TestJobFault, bool) {
	switch {
	case errors.Is(err, folders.ErrFolderGone):
		return linkv1.TestJobFault_TEST_JOB_FAULT_FOLDER_GONE, true
	case errors.Is(err, folders.ErrNotGitRepository):
		return linkv1.TestJobFault_TEST_JOB_FAULT_NOT_A_GIT_REPOSITORY, true
	case errors.Is(err, folders.ErrOtherRepository):
		return linkv1.TestJobFault_TEST_JOB_FAULT_OTHER_REPOSITORY, true
	}
	return linkv1.TestJobFault_TEST_JOB_FAULT_UNSPECIFIED, false
}

func validTestSourcePacked(packed *linkv1.TestSourcePacked) bool {
	if packed == nil || !validLinkCommandID(packed.GetRunId()) {
		return false
	}
	switch result := packed.GetResult().(type) {
	case *linkv1.TestSourcePacked_Source:
		source := result.Source
		if result == nil || source == nil || !validTreeID(source.GetTreeId()) ||
			source.Commit != nil && !validTreeID(source.GetCommit()) ||
			source.BaseCommit != "" && !validTreeID(source.BaseCommit) ||
			source.Definition != nil && !validReportString(source.GetDefinition(), testsource.DefinitionLimit) ||
			len(source.GetMarkers()) > sourceMarkersMax || len(source.GetChangedPaths()) > changedPathsMax ||
			!source.GetChangedPathsKnown() && len(source.GetChangedPaths()) != 0 ||
			packed.GetSizeBytes() == 0 || packed.GetSizeBytes() > testsource.MaxSourceBytes || len(packed.GetSha256()) != 32 {
			return false
		}
		for _, marker := range source.GetMarkers() {
			if marker == "" || !validReportString(marker, sourceMarkerMax) {
				return false
			}
		}
		size := 0
		for _, path := range source.GetChangedPaths() {
			size += len(path)
			if path == "" || !validReportString(path, conflictPathLimit) {
				return false
			}
		}
		return size <= changedPathsSize
	case *linkv1.TestSourcePacked_Fault:
		return result != nil && result.Fault != linkv1.TestJobFault_TEST_JOB_FAULT_UNSPECIFIED && validTestFault(result.Fault) &&
			packed.GetSizeBytes() == 0 && len(packed.GetSha256()) == 0
	default:
		return false
	}
}

// displayTextLocked masks a display text from a worker that holds no filter lock.
func (f *OutgoingFilter) displayTextLocked(text string, limit int) string {
	unlock := f.lockSecrets()
	defer unlock()
	return f.displayText(text, limit)
}

// screenFolderOperation screens the report of a folder operation of stage 1, and reports false for
// any other report. The caller holds the filter lock. An unsafe correlation is an invalid command,
// as for FolderSeen. Facts that hold a secret become the refusal PATH_NOT_USABLE. A conflicted path
// that holds a secret is left out, and the list is marked as cut. A subject or an author is masked.
func (f *OutgoingFilter) screenFolderOperation(event *linkv1.Event) (bool, error) {
	var operation, command string
	switch report := event.GetReport().(type) {
	case *linkv1.Event_RepositoryCloned:
		cloned := report.RepositoryCloned
		if cloned == nil {
			return true, errInvalidReport
		}
		operation, command = cloned.GetOperationId(), cloned.GetCommandId()
		if !f.screenFolderFacts(cloned.GetFacts()) {
			cloned.Result = &linkv1.RepositoryCloned_Refusal{Refusal: linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE}
		}
	case *linkv1.Event_BranchMerged:
		merged := report.BranchMerged
		if merged == nil {
			return true, errInvalidReport
		}
		operation, command = merged.GetOperationId(), merged.GetCommandId()
		kept := merged.ConflictedPaths[:0]
		for _, path := range merged.GetConflictedPaths() {
			if f.containsSecret(path) {
				merged.ConflictedPathsCut = true
				continue
			}
			kept = append(kept, path)
		}
		merged.ConflictedPaths = kept
		if done := merged.GetMerged(); done != nil {
			kept := done.ChangedPaths[:0]
			for _, path := range done.ChangedPaths {
				if f.containsSecret(path) || !validReportText(path) {
					done.ChangedPathsKnown = false
					continue
				}
				kept = append(kept, path)
			}
			done.ChangedPaths = kept
		}
	case *linkv1.Event_BranchLogSeen:
		seen := report.BranchLogSeen
		if seen == nil {
			return true, errInvalidReport
		}
		operation, command = seen.GetOperationId(), seen.GetCommandId()
		for _, commit := range seen.GetLog().GetCommits() {
			if commit != nil {
				commit.Subject = f.displayText(commit.GetSubject(), 256)
				commit.Author = f.displayText(commit.GetAuthor(), 128)
			}
		}
	default:
		return false, nil
	}
	if f.containsSecret(operation) || f.containsSecret(command) {
		return true, ErrInvalidCommand
	}
	return true, nil
}

// validFolderOperationReport checks a stored report of a folder operation of stage 1, and reports
// false in its first result for any other report.
func validFolderOperationReport(event *linkv1.Event) (handled, valid bool) {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_RepositoryCloned:
		return true, report != nil && validRepositoryCloned(report.RepositoryCloned)
	case *linkv1.Event_BranchMerged:
		return true, report != nil && validBranchMerged(report.BranchMerged)
	case *linkv1.Event_BranchLogSeen:
		return true, report != nil && validBranchLogSeen(report.BranchLogSeen)
	default:
		return false, false
	}
}

func validRepositoryCloned(cloned *linkv1.RepositoryCloned) bool {
	if cloned == nil || !validLinkCommandID(cloned.GetOperationId()) || !validLinkCommandID(cloned.GetCommandId()) {
		return false
	}
	switch result := cloned.GetResult().(type) {
	case *linkv1.RepositoryCloned_Facts:
		return result != nil && validFolderFacts(result.Facts)
	case *linkv1.RepositoryCloned_Refusal:
		return result != nil && result.Refusal >= linkv1.CloneRefusal_CLONE_REFUSAL_NAME_EXISTS &&
			result.Refusal <= linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_NOT_WRITABLE
	default:
		return false
	}
}

func validBranchMerged(merged *linkv1.BranchMerged) bool {
	if merged == nil || !validLinkCommandID(merged.GetOperationId()) || !validLinkCommandID(merged.GetCommandId()) {
		return false
	}
	paths := merged.GetConflictedPaths()
	size := 0
	for _, path := range paths {
		size += len(path)
		if path == "" || !validReportString(path, conflictPathLimit) {
			return false
		}
	}
	if len(paths) > folders.MaxConflictedPaths || size > conflictPathsBudget {
		return false
	}
	switch result := merged.GetResult().(type) {
	case *linkv1.BranchMerged_Merged:
		done := result.Merged
		return result != nil && done != nil && len(paths) == 0 && !merged.GetConflictedPathsCut() &&
			!merged.GetSigningNeedsUnlock() &&
			commandString(done.GetBranchHead(), commitLimit) && validReportString(done.GetMergeCommit(), commitLimit) &&
			(done.GetMergeCommit() == "") == done.GetAlreadyMerged()
	case *linkv1.BranchMerged_Refusal:
		conflict := result != nil && result.Refusal == linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT
		return result != nil && result.Refusal >= linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_MISSING &&
			result.Refusal <= linkv1.MergeRefusal_MERGE_REFUSAL_OTHER_REPOSITORY &&
			(!merged.GetSigningNeedsUnlock() || result.Refusal == linkv1.MergeRefusal_MERGE_REFUSAL_FAILED) &&
			(conflict || len(paths) == 0 && !merged.GetConflictedPathsCut())
	default:
		return false
	}
}

func validBranchLogSeen(seen *linkv1.BranchLogSeen) bool {
	if seen == nil || !validLinkCommandID(seen.GetOperationId()) || !validLinkCommandID(seen.GetCommandId()) {
		return false
	}
	switch result := seen.GetResult().(type) {
	case *linkv1.BranchLogSeen_Log:
		log := result.Log
		if result == nil || log == nil || len(log.GetCommits()) > logLimitMax || log.GetBranchMissing() && len(log.GetCommits()) != 0 {
			return false
		}
		for _, commit := range log.GetCommits() {
			if commit == nil || !commandString(commit.GetCommit(), commitLimit) ||
				!validReportString(commit.GetSubject(), 256) || !validReportString(commit.GetAuthor(), 128) {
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
