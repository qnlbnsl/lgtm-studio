package link

import (
	"context"
	"math"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/signing"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The commands of the guided first run, which the owner approved on 2026-12-07: ScanFolder and
// ListChildren read folders under the rules of LookAtFolder, and MakeSigningKey makes the machine's
// SSH signing key. Each runs as running work, like a folder operation of stage 1, and numbers its
// reports through the fenced emitter of required reports before its receipt is done.
const (
	folderScan runnerKind = folderPush + 1 + iota
	folderList
	folderSigningKey
)

const (
	// runningScansMax is how many scans run at once. ScanFolders of the website names at most 16
	// folders, and the server sends one ScanFolder for each.
	runningScansMax = 16
	// runningListsMax is how many lists of child folders run at once.
	runningListsMax = 4
	// onboardingReadBudget bounds a scan or a list. The commands expire after 20 seconds, and a scan
	// stops itself after folders.ScanTimeLimit.
	onboardingReadBudget = 15 * time.Second
	// pageMargin leaves room in a page for the event's number and time, which the store adds.
	pageMargin = 64
)

// The folder reads and the key of the guided first run. Tests replace them.
var (
	scanFolder   = folders.ScanFolder
	listChildren = folders.ListChildren
	makeKey      = signing.MakeKey
)

// onboardingCommandKind checks the shape of a command of the guided first run. It returns zero for
// other actions. A path is checked by the work itself, which refuses an unusable path with a report.
func onboardingCommandKind(msg *linkv1.Command) (runnerKind, error) {
	switch action := msg.GetAction().(type) {
	case *linkv1.Command_ScanFolder:
		if action == nil || action.ScanFolder == nil || !validLinkCommandID(action.ScanFolder.GetOperationId()) {
			return 0, ErrInvalidCommand
		}
		return folderScan, nil
	case *linkv1.Command_ListChildren:
		if action == nil || action.ListChildren == nil || !validLinkCommandID(action.ListChildren.GetOperationId()) {
			return 0, ErrInvalidCommand
		}
		return folderList, nil
	case *linkv1.Command_MakeSigningKey:
		if action == nil || action.MakeSigningKey == nil {
			return 0, ErrInvalidCommand
		}
		return folderSigningKey, nil
	default:
		return 0, nil
	}
}

// onboardingKeysUnsafe reports an operation identifier of a command of the guided first run that
// holds a known secret. The caller holds the filter lock.
func (h *commandHandler) onboardingKeysUnsafe(msg *linkv1.Command) bool {
	switch action := msg.GetAction().(type) {
	case *linkv1.Command_ScanFolder:
		return h.filter.containsSecret(action.ScanFolder.GetOperationId())
	case *linkv1.Command_ListChildren:
		return h.filter.containsSecret(action.ListChildren.GetOperationId())
	}
	return false
}

// startOnboardingCommand runs a fresh command of the guided first run after its started receipt is
// saved. The caller holds no filter or store lock. A command over its kind's limit of running work
// fails at once.
func (h *commandHandler) startOnboardingCommand(ctx context.Context, attempt commandAttempt, msg *linkv1.Command, kind runnerKind, clock serverClock, admission, expiry time.Time) error {
	if h.required == nil || kind == folderSigningKey && h.clientStateDir() == "" {
		return h.finishCommand(ctx, attempt, outcomeUnsupported)
	}
	limit := map[runnerKind]int{folderScan: runningScansMax, folderList: runningListsMax, folderSigningKey: 1}[kind]
	if h.runningFolderOperations(kind) >= limit {
		return h.finishCommand(ctx, attempt, outcomeFailed)
	}
	h.work[attempt.id] = &runnerWork{attempt: attempt, kind: kind}
	canStart := func() bool {
		_, ok := clock.startingAt(admission, expiry)
		return ok
	}
	switch kind {
	case folderScan:
		go h.runScan(ctx, attempt.id, msg.GetScanFolder(), canStart, h.required)
	case folderList:
		go h.runList(ctx, attempt.id, msg.GetListChildren(), canStart, h.required)
	case folderSigningKey:
		go h.runSigningKey(ctx, attempt.id, canStart, h.required)
	default:
		return ErrStoreDamaged
	}
	return nil
}

// appendPages numbers the pages of one report in order, and stops at the first that fails.
func appendPages(ctx context.Context, emit requiredEmitter, events []*linkv1.Event) (linkv1.CommandOutcome, error) {
	for _, event := range events {
		outcome, err := appendRequired(ctx, emit, event)
		if err != nil || outcome != outcomeDone {
			return outcome, err
		}
	}
	return outcomeDone, nil
}

// runScan scans one folder and reports it in pages of FolderScanned.
func (h *commandHandler) runScan(ctx context.Context, id string, request *linkv1.ScanFolder, canStart func() bool, emit requiredEmitter) {
	completion := runnerCompletion{id: id, outcome: outcomeExpired}
	if canStart() {
		filter := h.filter
		var result folders.ScanResult
		refusal := linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE
		if !filter.folderPathUnsafe(request.GetPath(), h.folderHome) {
			readCtx, cancel := context.WithTimeout(ctx, onboardingReadBudget)
			result, refusal = scanFolder(readCtx, request.GetPath(), h.folderHome, folders.ScanOptions{})
			cancel()
		}
		if ctx.Err() != nil {
			// The started receipt stays, and the next run answers it as interrupted.
			return
		}
		if refusal == linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED && filter.ContainsSecret(result.ResolvedPath) {
			refusal = linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE
		}
		completion.outcome, completion.err = appendPages(ctx, emit,
			folderScannedPages(request.GetOperationId(), id, result, refusal))
		if ctx.Err() != nil {
			return
		}
	}
	h.complete(ctx, completion)
}

// runList lists one folder's child folders and reports them in pages of ChildrenListed.
func (h *commandHandler) runList(ctx context.Context, id string, request *linkv1.ListChildren, canStart func() bool, emit requiredEmitter) {
	completion := runnerCompletion{id: id, outcome: outcomeExpired}
	if canStart() {
		filter := h.filter
		var result folders.ListResult
		refusal := linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE
		if !filter.folderPathUnsafe(request.GetPath(), h.folderHome) {
			readCtx, cancel := context.WithTimeout(ctx, onboardingReadBudget)
			result, refusal = listChildren(readCtx, request.GetPath(), h.folderHome, 0)
			cancel()
		}
		if ctx.Err() != nil {
			return
		}
		if refusal == linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED && filter.ContainsSecret(result.ResolvedPath) {
			refusal = linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE
		}
		completion.outcome, completion.err = appendPages(ctx, emit,
			childrenListedPages(request.GetOperationId(), id, result, refusal))
		if ctx.Err() != nil {
			return
		}
	}
	h.complete(ctx, completion)
}

// runSigningKey makes or reads the machine's signing key and reports its public half.
func (h *commandHandler) runSigningKey(ctx context.Context, id string, canStart func() bool, emit requiredEmitter) {
	completion := runnerCompletion{id: id, outcome: outcomeExpired}
	if canStart() {
		key, refusal := makeKey(ctx, h.clientStateDir())
		if ctx.Err() != nil {
			return
		}
		made := &linkv1.SigningKeyMade{CommandId: id}
		if refusal == linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_UNSPECIFIED {
			made.Result = &linkv1.SigningKeyMade_PublicKey{PublicKey: key}
		} else {
			made.Result = &linkv1.SigningKeyMade_Refusal{Refusal: refusal}
		}
		completion.outcome, completion.err = appendRequired(ctx, emit, &linkv1.Event{
			HappenedAt: timestamppb.Now(), Report: &linkv1.Event_SigningKeyMade{SigningKeyMade: made},
		})
		if ctx.Err() != nil {
			return
		}
	}
	h.complete(ctx, completion)
}

// folderScannedPages splits a scan into pages that each fit the event budget. A refusal is a
// single page without repositories, and so is a scan that found none.
func folderScannedPages(operation, command string, result folders.ScanResult, refusal linkv1.FolderRefusal) []*linkv1.Event {
	page := func() *linkv1.FolderScanned {
		scanned := &linkv1.FolderScanned{OperationId: operation, CommandId: command, Refusal: refusal}
		if refusal == linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED {
			scanned.ResolvedPath, scanned.Cut = result.ResolvedPath, result.Cut
			scanned.WorktreesLeftOut = uint32(min(result.Worktrees, math.MaxUint32))
		}
		return scanned
	}
	wrap := func(scanned *linkv1.FolderScanned) *linkv1.Event {
		return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_FolderScanned{FolderScanned: scanned}}
	}
	var pages []*linkv1.FolderScanned
	current := page()
	if refusal == linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED {
		for _, repository := range result.Repositories {
			current.Repositories = append(current.Repositories, repository)
			if len(current.Repositories) > 1 && proto.Size(wrap(current))+pageMargin > eventWireLimit {
				current.Repositories = current.Repositories[:len(current.Repositories)-1]
				pages = append(pages, current)
				current = page()
				current.Repositories = append(current.Repositories, repository)
			}
		}
	}
	pages = append(pages, current)
	events := make([]*linkv1.Event, len(pages))
	for i, scanned := range pages {
		scanned.Page, scanned.Pages = uint32(i), uint32(len(pages))
		events[i] = wrap(scanned)
	}
	return events
}

// childrenListedPages splits a list of child folders into pages that each fit the event budget.
func childrenListedPages(operation, command string, result folders.ListResult, refusal linkv1.FolderRefusal) []*linkv1.Event {
	page := func() *linkv1.ChildrenListed {
		listed := &linkv1.ChildrenListed{OperationId: operation, CommandId: command, Refusal: refusal}
		if refusal == linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED {
			listed.ResolvedPath, listed.Cut = result.ResolvedPath, result.Cut
		}
		return listed
	}
	wrap := func(listed *linkv1.ChildrenListed) *linkv1.Event {
		return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_ChildrenListed{ChildrenListed: listed}}
	}
	var pages []*linkv1.ChildrenListed
	current := page()
	if refusal == linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED {
		for _, folder := range result.Folders {
			current.Folders = append(current.Folders, folder)
			if len(current.Folders) > 1 && proto.Size(wrap(current))+pageMargin > eventWireLimit {
				current.Folders = current.Folders[:len(current.Folders)-1]
				pages = append(pages, current)
				current = page()
				current.Folders = append(current.Folders, folder)
			}
		}
	}
	pages = append(pages, current)
	events := make([]*linkv1.Event, len(pages))
	for i, listed := range pages {
		listed.Page, listed.Pages = uint32(i), uint32(len(pages))
		events[i] = wrap(listed)
	}
	return events
}

// screenOnboardingReport screens a report of the guided first run, and reports false for any other
// report. The caller holds the filter lock. An unsafe correlation is an invalid command, as for
// FolderSeen. A resolved path that holds a secret becomes the refusal PATH_NOT_USABLE. A
// repository or a child folder whose path, name or branch holds a secret is left out, and an origin
// that does is withheld.
func (f *OutgoingFilter) screenOnboardingReport(event *linkv1.Event) (bool, error) {
	var ids []string
	switch report := event.GetReport().(type) {
	case *linkv1.Event_FolderScanned:
		scanned := report.FolderScanned
		if scanned == nil {
			return true, errInvalidReport
		}
		ids = []string{scanned.GetOperationId(), scanned.GetCommandId()}
		if f.containsSecret(scanned.GetResolvedPath()) {
			scanned.ResolvedPath, scanned.Repositories, scanned.Cut, scanned.WorktreesLeftOut = "", nil, false, 0
			scanned.Refusal = linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE
		}
		kept := scanned.Repositories[:0]
		for _, repository := range scanned.GetRepositories() {
			if repository == nil || f.containsSecret(repository.GetPath()) || f.containsSecret(repository.GetName()) ||
				f.containsSecret(repository.GetBranch()) {
				continue
			}
			if repository.Remote != nil {
				if remote := stripRemoteUser(repository.GetRemote()); f.safeKey(remote, 2048) {
					repository.Remote = proto.String(remote)
				} else {
					repository.Remote = nil
				}
			}
			kept = append(kept, repository)
		}
		scanned.Repositories = kept
	case *linkv1.Event_ChildrenListed:
		listed := report.ChildrenListed
		if listed == nil {
			return true, errInvalidReport
		}
		ids = []string{listed.GetOperationId(), listed.GetCommandId()}
		if f.containsSecret(listed.GetResolvedPath()) {
			listed.ResolvedPath, listed.Folders, listed.Cut = "", nil, false
			listed.Refusal = linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE
		}
		kept := listed.Folders[:0]
		for _, folder := range listed.GetFolders() {
			if folder != nil && !f.containsSecret(folder.GetName()) {
				kept = append(kept, folder)
			}
		}
		listed.Folders = kept
	case *linkv1.Event_SigningKeyMade:
		made := report.SigningKeyMade
		if made == nil {
			return true, errInvalidReport
		}
		ids = []string{made.GetCommandId()}
	default:
		return false, nil
	}
	for _, id := range ids {
		if f.containsSecret(id) {
			return true, ErrInvalidCommand
		}
	}
	return true, nil
}

// validOnboardingReport checks a stored report of the guided first run, and reports false in its
// first result for any other report.
func validOnboardingReport(event *linkv1.Event) (handled, valid bool) {
	switch report := event.GetReport().(type) {
	case *linkv1.Event_FolderScanned:
		return true, report != nil && validFolderScanned(report.FolderScanned) && proto.Size(event)+11 <= eventWireLimit
	case *linkv1.Event_ChildrenListed:
		return true, report != nil && validChildrenListed(report.ChildrenListed) && proto.Size(event)+11 <= eventWireLimit
	case *linkv1.Event_SigningKeyMade:
		return true, report != nil && validSigningKeyMade(report.SigningKeyMade)
	default:
		return false, false
	}
}

// validReadRefusal accepts the refusals that FolderScanned and ChildrenListed may carry.
func validReadRefusal(refusal linkv1.FolderRefusal) bool {
	switch refusal {
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND, linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_FOLDER, linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE,
		linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE:
		return true
	}
	return false
}

// validReadPage checks the fields that FolderScanned and ChildrenListed share. A refusal is a
// single page without a path, and a scanned or listed page names the absolute path.
func validReadPage(operation, command string, page, pages uint32, path string, refusal linkv1.FolderRefusal, items int, cut bool) bool {
	if !validLinkCommandID(operation) || !validLinkCommandID(command) || pages == 0 || page >= pages {
		return false
	}
	if refusal != linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED {
		return validReadRefusal(refusal) && pages == 1 && path == "" && items == 0 && !cut
	}
	return path != "" && path[0] == '/' && validReportString(path, 8192)
}

func validFolderScanned(scanned *linkv1.FolderScanned) bool {
	if scanned == nil || !validReadPage(scanned.GetOperationId(), scanned.GetCommandId(), scanned.GetPage(), scanned.GetPages(),
		scanned.GetResolvedPath(), scanned.GetRefusal(), len(scanned.GetRepositories()), scanned.GetCut()) ||
		len(scanned.GetRepositories()) > folders.ScanRepositoryLimit ||
		scanned.GetRefusal() != linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED && scanned.GetWorktreesLeftOut() != 0 {
		return false
	}
	for _, repository := range scanned.GetRepositories() {
		if repository == nil || repository.GetPath() == "" || repository.GetPath()[0] != '/' ||
			!validReportString(repository.GetPath(), 8192) || repository.GetName() == "" || !validReportString(repository.GetName(), 255) ||
			!validOptionalReportString(repository.Branch, worktreeBranchMax) || !validOptionalReportString(repository.Remote, 2048) {
			return false
		}
	}
	return true
}

func validChildrenListed(listed *linkv1.ChildrenListed) bool {
	if listed == nil || !validReadPage(listed.GetOperationId(), listed.GetCommandId(), listed.GetPage(), listed.GetPages(),
		listed.GetResolvedPath(), listed.GetRefusal(), len(listed.GetFolders()), listed.GetCut()) ||
		len(listed.GetFolders()) > folders.ChildFolderLimit {
		return false
	}
	for _, folder := range listed.GetFolders() {
		if folder == nil || !commandString(folder.GetName(), 255) {
			return false
		}
	}
	return true
}

func validSigningKeyMade(made *linkv1.SigningKeyMade) bool {
	if made == nil || !validLinkCommandID(made.GetCommandId()) {
		return false
	}
	switch result := made.GetResult().(type) {
	case *linkv1.SigningKeyMade_PublicKey:
		key := result.PublicKey
		return len(key) <= 1024 && len(key) > len("ssh-ed25519 ") && key[:len("ssh-ed25519 ")] == "ssh-ed25519 " &&
			validReportText(key)
	case *linkv1.SigningKeyMade_Refusal:
		return result.Refusal >= linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_WRITABLE &&
			result.Refusal <= linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_FAILED
	default:
		return false
	}
}
