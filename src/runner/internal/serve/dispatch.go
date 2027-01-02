package serve

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/harness"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/repositoryimport"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/terminal"
)

// changeLimit bounds a changing call after it started. It runs to its end when the stream ends,
// so that its receipt answers a repeat.
const changeLimit = 2 * time.Minute

// maxWriteBytes is the most text that WriteFile carries.
const maxWriteBytes = 1 << 20

// changing says whether a call changes the checkout. The server's flag and the kind both count.
func changing(machineCall *linkv1.MachineCall) bool {
	if machineCall.GetChanges() {
		return true
	}
	switch machineCall.GetKind().(type) {
	case *linkv1.MachineCall_CommitDesign, *linkv1.MachineCall_CommitSetup, *linkv1.MachineCall_StageChatPromotion, *linkv1.MachineCall_WriteFile, *linkv1.MachineCall_GitStage, *linkv1.MachineCall_GitDiscard,
		*linkv1.MachineCall_GitCommit, *linkv1.MachineCall_GitMergeRef, *linkv1.MachineCall_GitResolve,
		*linkv1.MachineCall_GitFinishMerge, *linkv1.MachineCall_CreateEntry, *linkv1.MachineCall_MoveEntry,
		*linkv1.MachineCall_DeleteEntry, *linkv1.MachineCall_RestoreArchived:
		return true
	}
	return false
}

// sprintA says whether the runner of sprint A answers a call's kind.
func sprintA(machineCall *linkv1.MachineCall) bool {
	switch machineCall.GetKind().(type) {
	case *linkv1.MachineCall_DiscardDesign, *linkv1.MachineCall_PrepareDesign, *linkv1.MachineCall_CommitDesign, *linkv1.MachineCall_CommitSetup, *linkv1.MachineCall_StageChatPromotion, *linkv1.MachineCall_RepositoryScan, *linkv1.MachineCall_ListFolder, *linkv1.MachineCall_SearchFiles, *linkv1.MachineCall_ReadFile,
		*linkv1.MachineCall_WriteFile, *linkv1.MachineCall_GitStatus, *linkv1.MachineCall_GitDiff,
		*linkv1.MachineCall_GitLog, *linkv1.MachineCall_GitShowCommit, *linkv1.MachineCall_GitStage,
		*linkv1.MachineCall_GitDiscard, *linkv1.MachineCall_GitCommit, *linkv1.MachineCall_GitMergeRef,
		*linkv1.MachineCall_GitConflict, *linkv1.MachineCall_GitResolve, *linkv1.MachineCall_GitFinishMerge,
		*linkv1.MachineCall_CreateEntry, *linkv1.MachineCall_MoveEntry, *linkv1.MachineCall_DeleteEntry:
		return true
	}
	return false
}

// dispatch runs one call and sends its result.
func (s *Server) dispatch(c *call, machineCall *linkv1.MachineCall) {
	id := machineCall.GetCallId()
	if query := machineCall.GetGenerationOutcome(); query != nil {
		s.generationOutcome(c, id, query)
		return
	}
	if remote := machineCall.GetGitRemote(); remote != nil {
		s.gitRemoteCall(c, machineCall.GetCheckoutPath(), remote)
		return
	}
	if generate := machineCall.GetGenerateText(); generate != nil && s.opts.Generate != nil {
		s.generate(c, id, generate)
		return
	}
	if machineCall.GetJoinDesignRoom() != nil {
		s.joinDesignRoom(c, machineCall)
		return
	}
	if s.terminalCall(c, machineCall) {
		return
	}
	if exchange := machineCall.GetHttpExchange(); exchange != nil {
		s.exchange(c, id, exchange)
		return
	}
	if s.archiveCall(c, machineCall) {
		return
	}
	if machineCall.GetCheckImportAnswer() != nil {
		s.checkImportAnswer(c, machineCall)
		return
	}
	if machineCall.GetPlanImport() != nil {
		s.planImport(c, machineCall)
		return
	}
	if s.actionCall(c, machineCall) {
		return
	}
	if machineCall.GetAddonFolder() != nil {
		s.addonFolder(c, machineCall)
		return
	}
	if own := machineCall.GetReadOwnSettings(); own != nil {
		_ = c.session.send(reply(s.readOwnSettings(id, own)))
		return
	}
	if !sprintA(machineCall) && machineCall.GetResolveObjects() == nil && machineCall.GetStatFile() == nil && machineCall.GetArchitecture() == nil && machineCall.GetFindPreviews() == nil {
		_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported))
		return
	}
	if !changing(machineCall) {
		s.read(c, machineCall)
		return
	}
	var text []byte
	if write := machineCall.GetWriteFile(); write != nil {
		if write.GetDesignFile() && write.GetSize() > checkout.MaxDesignFileBytes {
			_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The design file is larger than 64 MiB."))
			return
		}
		if !write.GetDesignFile() && write.GetSize() > maxWriteBytes {
			_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The text is larger than 1 MiB."))
			return
		}
		var err error
		// A repeated save also drains the upload so the server can receive its receipt.
		text, err = c.receiveInput(write.GetSize())
		if err != nil {
			s.inputFailed(c, err)
			return
		}
	}
	if setup := machineCall.GetCommitSetup(); setup.GetAssetsSize() > 0 {
		data, err := c.receiveInput(min(setup.AssetsSize, importlimits.SetupBytes))
		assets := new(linkv1.CommitSetup)
		if err == nil && (uint64(len(data)) != setup.AssetsSize || proto.Unmarshal(data, assets) != nil) {
			err = errBadInput
		}
		if err != nil {
			s.inputFailed(c, err)
			return
		}
		setup.Screens, setup.AssetPaths, setup.AssetIndex = assets.Screens, assets.AssetPaths, assets.AssetIndex
	}
	entry, first := s.receipts.begin(id)
	if !first {
		s.repeat(c, entry)
		return
	}
	// A change that started runs to its end, also when its stream ends.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), changeLimit)
	defer cancel()
	result := s.change(ctx, machineCall, text)
	frame := reply(result)
	s.receipts.finish(entry, []*linkv1.ServeRequest{frame})
	_ = c.session.send(frame)
}

// readOwnSettings answers ReadOwnSettings (stage 2, part 10, rule 53d): the owner's own settings
// file of a harness in the home folder of the runner's user, read outside any sandbox. It changes
// nothing, so it keeps no receipt. The document leaves the machine screened.
func (s *Server) readOwnSettings(id string, request *linkv1.ReadOwnSettings) *linkv1.CallReply {
	failed := func(kind linkv1.CallErrorKind, detail string) *linkv1.CallReply {
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: kind, Detail: detail}}}
	}
	home, _ := os.UserHomeDir()
	own, err := harness.ReadOwnSettings(home, request.GetHarness())
	switch {
	case errors.Is(err, harness.ErrOwnSettingsHarness):
		return failed(linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, "The machine reads no settings of this harness.")
	case errors.Is(err, harness.ErrOwnSettingsTooLarge):
		return failed(linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The settings file is larger than 64 KiB.")
	case err != nil:
		return failed(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, "The settings file cannot be read.")
	}
	document, err := s.screen(own.Document)
	if err != nil {
		return failed(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailScreen)
	}
	return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_ReadOwnSettings{ReadOwnSettings: &linkv1.OwnSettings{
		Found: own.Found, Document: document, Source: own.Source,
	}}}
}

// Archive holds the archived scratch files of each repository on the machine (stage 2, part 9,
// sprint J). A refusal carries its kind through a method CallError.
type Archive interface {
	ListArchive(ctx context.Context, checkout string, target *linkv1.FolderTarget) ([]*linkv1.ArchivedFile, error)
	RestoreArchived(ctx context.Context, checkout, path string, target *linkv1.FolderTarget) error
}

// archiveLimit is the most bytes of a reply of ListArchive, with room for its frame.
const archiveLimit = 65536 - 1024

// archiveCall answers ListArchive and RestoreArchived, and reports whether the call was one of them.
// Each names the main checkout of a repository that the runner knows. A restore changes the
// checkout, so it keeps a receipt like every change.
func (s *Server) archiveCall(c *call, machineCall *linkv1.MachineCall) bool {
	id := machineCall.GetCallId()
	switch machineCall.GetKind().(type) {
	case *linkv1.MachineCall_ListArchive:
		if s.opts.Archive == nil {
			_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported))
			return true
		}
		_ = c.session.send(reply(s.listArchive(c.ctx, machineCall)))
		return true
	case *linkv1.MachineCall_RestoreArchived:
		if s.opts.Archive == nil {
			_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported))
			return true
		}
	default:
		return false
	}
	if entry, ok := s.receipts.lookup(id); ok {
		s.repeat(c, entry)
		return true
	}
	entry, first := s.receipts.begin(id)
	if !first {
		s.repeat(c, entry)
		return true
	}
	// A restore that started runs to its end, also when its stream ends.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), changeLimit)
	defer cancel()
	frame := reply(s.restoreArchived(ctx, machineCall))
	s.receipts.finish(entry, []*linkv1.ServeRequest{frame})
	_ = c.session.send(frame)
	return true
}

// listArchive returns the archived files of the checkout's repository, as many as fit one message.
func (s *Server) listArchive(ctx context.Context, machineCall *linkv1.MachineCall) *linkv1.CallReply {
	id := machineCall.GetCallId()
	path, refusal := s.checkoutPath(ctx, machineCall)
	if refusal != nil {
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: refusal}}
	}
	files, err := s.opts.Archive.ListArchive(ctx, path, machineCall.GetListArchive().GetFolderTarget())
	if err != nil {
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: archiveError(err)}}
	}
	listed := &linkv1.ListArchiveReply{Files: files}
	result := &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_ListArchive{ListArchive: listed}}
	for len(listed.Files) > 0 && proto.Size(reply(result)) > archiveLimit {
		listed.Files = listed.Files[:len(listed.Files)*9/10]
	}
	return result
}

// restoreArchived moves an archived file back to its path in the checkout.
func (s *Server) restoreArchived(ctx context.Context, machineCall *linkv1.MachineCall) *linkv1.CallReply {
	id := machineCall.GetCallId()
	path, refusal := s.checkoutPath(ctx, machineCall)
	if refusal == nil {
		restore := machineCall.GetRestoreArchived()
		if err := s.opts.Archive.RestoreArchived(ctx, path, restore.GetPath(), restore.GetFolderTarget()); err != nil {
			refusal = archiveError(err)
		}
	}
	if refusal != nil {
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: refusal}}
	}
	return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_RestoreArchived{RestoreArchived: &linkv1.EntryDone{}}}
}

// checkoutPath checks the checkout of a call as every call of Files does, and returns its resolved
// path.
func (s *Server) checkoutPath(ctx context.Context, machineCall *linkv1.MachineCall) (string, *linkv1.CallError) {
	opened, refusal := s.open(ctx, machineCall)
	if refusal != nil {
		return "", refusal
	}
	defer opened.Close()
	return opened.Path, nil
}

// archiveError keeps the kind and sentence of a refusal of the archive, and turns any other error
// into OTHER with the fixed sentence of the checkout package.
func archiveError(err error) *linkv1.CallError {
	var refusal interface{ CallError() *linkv1.CallError }
	if errors.As(err, &refusal) {
		return refusal.CallError()
	}
	return checkout.AsCallError(err)
}

// generate answers GenerateText without a checkout. Governed calls retain durable outcome
// receipts. The harness's text leaves the machine screened, with its observation preserved.
func (s *Server) generate(c *call, id string, request *linkv1.GenerateText) {
	if request.LaunchPolicy != nil {
		s.generateGoverned(c, id, request)
		return
	}
	s.generateReply(c, id, request, nil)
}

func (s *Server) generateReply(c *call, id string, request *linkv1.GenerateText, save func(*linkv1.CallReply) bool) {
	written, refusal := s.opts.Generate(c.ctx, request)
	if refusal == nil && written == nil {
		refusal = &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: detailUnsupported}
	}
	if refusal == nil {
		text, err := s.screen([]byte(written.GetText()))
		if err != nil {
			refusal = checkout.AsCallError(err)
		} else {
			written = proto.CloneOf(written)
			written.Text = string(text)
		}
	}
	answer := &linkv1.CallReply{CallId: id}
	if refusal != nil {
		// A legacy server did not negotiate the governed generation error vocabulary.
		if request.GetLaunchPolicy() == nil {
			switch refusal.Kind {
			case linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_QUOTA_EXHAUSTED,
				linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_ACCOUNT_BLOCKED,
				linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_OUTCOME_UNCERTAIN:
				refusal = proto.CloneOf(refusal)
				refusal.Kind = linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER
			}
		}
		answer.Result = &linkv1.CallReply_Error{Error: refusal}
	} else {
		answer.Result = &linkv1.CallReply_GenerateText{GenerateText: written}
	}
	if save != nil && !save(answer) {
		return
	}
	_ = c.session.send(reply(answer))
}

// repeat answers a changing call that ran before with its first reply, after that call ended.
func (s *Server) repeat(c *call, entry *receipt) {
	select {
	case <-entry.done:
	case <-c.ctx.Done():
		return
	}
	for _, frame := range entry.frames {
		if err := c.session.send(frame); err != nil {
			return
		}
	}
	if entry.download != nil {
		c.finishBytes(0, entry.download)
	}
}

// inputFailed answers a call whose bytes did not arrive whole.
func (s *Server) inputFailed(c *call, err error) {
	switch {
	case errors.Is(err, errIdle):
		_ = c.session.send(replyError(c.id, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailIdle))
	case errors.Is(err, errBadInput):
		_ = c.session.send(replyError(c.id, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall))
	}
	// A call that the server ended, or whose stream ended, gets no reply.
}

// open opens the checkout of a call.
func (s *Server) open(ctx context.Context, machineCall *linkv1.MachineCall) (*checkout.Checkout, *linkv1.CallError) {
	opened, err := s.opts.Locator.Open(ctx, machineCall.GetCheckoutPath())
	if err != nil {
		return nil, checkout.AsCallError(err)
	}
	return opened, nil
}

// change runs a changing call and returns its reply.
func (s *Server) change(ctx context.Context, machineCall *linkv1.MachineCall, text []byte) *linkv1.CallReply {
	id := machineCall.GetCallId()
	if _, staging := machineCall.GetKind().(*linkv1.MachineCall_StageChatPromotion); staging && (s.opts.StageChatPromotion == nil || !machineCall.Changes) {
		// Refuse unsupported promotion before resolving any checkout path.
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{
			Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: detailUnsupported}}}
	}
	failed := func(err error) *linkv1.CallReply {
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: checkout.AsCallError(err)}}
	}
	opened, refusal := s.open(ctx, machineCall)
	if refusal != nil {
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: refusal}}
	}
	defer opened.Close()
	done := &linkv1.GitDone{}
	entryDone := &linkv1.EntryDone{}
	switch kind := machineCall.GetKind().(type) {
	case *linkv1.MachineCall_CommitDesign:
		written, err := s.commitDesign(ctx, opened, kind.CommitDesign)
		if err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_CommitDesign{CommitDesign: written}}
	case *linkv1.MachineCall_CommitSetup:
		x, err := opened.CommitSetup(ctx, kind.CommitSetup)
		if err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_CommitSetup{CommitSetup: x}}
	case *linkv1.MachineCall_StageChatPromotion:
		if !opened.ReadOnly {
			return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{
				Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: detailUnsupported}}}
		}
		staged, refusal := s.opts.StageChatPromotion(ctx, s.opts.Locator.StateDir, s.opts.Locator.Workspace, opened.Path, kind.StageChatPromotion)
		if refusal != nil {
			return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: refusal}}
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_StageChatPromotion{StageChatPromotion: staged}}
	case *linkv1.MachineCall_WriteFile:
		var written *linkv1.WriteFileReply
		var err error
		if kind.WriteFile.GetDesignFile() && s.opts.Designs != nil {
			written, err = s.opts.Designs.WriteFile(ctx, opened, kind.WriteFile, text)
		} else {
			written, err = opened.WriteFile(kind.WriteFile, text)
		}
		if err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_WriteFile{WriteFile: written}}
	case *linkv1.MachineCall_GitStage:
		if err := opened.Stage(ctx, kind.GitStage); err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_GitStage{GitStage: done}}
	case *linkv1.MachineCall_GitDiscard:
		if err := opened.Discard(ctx, kind.GitDiscard); err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_GitDiscard{GitDiscard: done}}
	case *linkv1.MachineCall_GitCommit:
		committed, err := opened.Commit(ctx, kind.GitCommit)
		if err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_GitCommit{GitCommit: committed}}
	case *linkv1.MachineCall_GitMergeRef:
		merged, err := opened.MergeRef(ctx, kind.GitMergeRef)
		if err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_GitMergeRef{GitMergeRef: merged}}
	case *linkv1.MachineCall_GitResolve:
		if err := opened.Resolve(ctx, kind.GitResolve); err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_GitResolve{GitResolve: done}}
	case *linkv1.MachineCall_GitFinishMerge:
		finished, err := opened.FinishMerge(ctx, kind.GitFinishMerge)
		if err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_GitFinishMerge{GitFinishMerge: finished}}
	case *linkv1.MachineCall_CreateEntry:
		if err := opened.CreateEntry(kind.CreateEntry); err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_CreateEntry{CreateEntry: entryDone}}
	case *linkv1.MachineCall_MoveEntry:
		if err := opened.MoveEntry(kind.MoveEntry); err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_MoveEntry{MoveEntry: entryDone}}
	case *linkv1.MachineCall_DeleteEntry:
		if err := opened.DeleteEntry(kind.DeleteEntry); err != nil {
			return failed(err)
		}
		return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_DeleteEntry{DeleteEntry: entryDone}}
	}
	return &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{
		Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: detailUnsupported}}}
}

// read runs a call that only reads, and sends its reply, and its bytes with their end when it has
// bytes.
func (s *Server) read(c *call, machineCall *linkv1.MachineCall) {
	id := machineCall.GetCallId()
	send := func(result *linkv1.CallReply) { result.CallId = id; _ = c.session.send(reply(result)) }
	failed := func(err error) {
		send(&linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: checkout.AsCallError(err)}})
	}
	opened, refusal := s.open(c.ctx, machineCall)
	if refusal != nil {
		send(&linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: refusal}})
		return
	}
	defer opened.Close()
	ctx := c.ctx
	switch kind := machineCall.GetKind().(type) {
	case *linkv1.MachineCall_DiscardDesign:
		if _, err := s.designs.take(opened.Path, kind.DiscardDesign); err != nil {
			failed(err)
			return
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_DiscardDesign{DiscardDesign: &linkv1.EntryDone{}}})
	case *linkv1.MachineCall_PrepareDesign:
		prepared, err := s.prepareDesign(ctx, opened, kind.PrepareDesign)
		if err != nil {
			failed(err)
			return
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_PrepareDesign{PrepareDesign: prepared}})
	case *linkv1.MachineCall_RepositoryScan:
		scan := opened.RepositoryScan
		if r := kind.RepositoryScan; r.GetTriggerBranch() != "" || r.GetTriggerCommit() != "" {
			x, err := opened.TriggerSnapshot(ctx, r.GetTriggerBranch(), r.GetTriggerCommit())
			if err != nil {
				failed(err)
				return
			}
			send(&linkv1.CallReply{Result: &linkv1.CallReply_RepositoryScan{RepositoryScan: x}})
			return
		} else if commit := kind.RepositoryScan.GetSetupCommit(); commit != "" {
			scan = func(ctx context.Context) (*webv1.RepositoryInventory, error) { return opened.SetupAt(ctx, commit) }
		} else if kind.RepositoryScan.GetSetupOnly() {
			scan = opened.SetupInventory
		} else if kind.RepositoryScan.GetImportSnapshot() {
			scan = opened.ImportSnapshot
		}
		if commit := kind.RepositoryScan.GetContainsCommit(); commit != "" && !opened.Contains(ctx, commit) {
			failed(checkout.MissingBase())
			return
		}
		x, err := scan(ctx)
		if err != nil {
			failed(err)
			return
		}
		if kind.RepositoryScan.GetSetupOnly() {
			x.AssetIndex = nil
		}
		if slices.Contains(x.Settings, ".lgtm/tests.json") {
			x.TestDefinition = opened.ImportTestDefinition(ctx, x.Head)
		}
		index := x.AssetIndex
		if len(index) > importlimits.InlineBytes {
			x.AssetIndex, x.AssetIndexSize = nil, uint64(len(index))
		}
		if r := kind.RepositoryScan; r.GetImportSnapshot() && !r.GetSetupOnly() && r.GetSetupCommit() == "" {
			if err := s.discoverImport(ctx, opened, x, r.ImportSelection, r.ImportParts); err != nil {
				failed(err)
				return
			}
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_RepositoryScan{RepositoryScan: x}})
		if x.AssetIndexSize > 0 {
			c.finishBytes(0, index)
		}
	case *linkv1.MachineCall_ListFolder:
		listed, err := opened.ListFolder(ctx, kind.ListFolder.GetPath(), kind.ListFolder.Commit)
		if err != nil {
			failed(err)
			return
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_ListFolder{ListFolder: listed}})
	case *linkv1.MachineCall_SearchFiles:
		found, err := opened.SearchFiles(ctx, kind.SearchFiles.GetQuery(), kind.SearchFiles.GetLimit())
		if err != nil {
			failed(err)
			return
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_SearchFiles{SearchFiles: found}})
	case *linkv1.MachineCall_ReadFile:
		read, err := opened.ReadFile(ctx, kind.ReadFile)
		if err != nil {
			failed(err)
			return
		}
		data := read.Data
		if read.Info.GetKind() == linkv1.FileKind_FILE_KIND_TEXT {
			if data, err = s.screen(data); err != nil {
				failed(err)
				return
			}
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_ReadFile{ReadFile: read.Info}})
		c.finishBytes(kind.ReadFile.GetOffset(), data)
	case *linkv1.MachineCall_GitStatus:
		status, err := opened.Status(ctx, kind.GitStatus)
		if err != nil {
			failed(err)
			return
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_GitStatus{GitStatus: status}})
	case *linkv1.MachineCall_GitDiff:
		diff, err := opened.Diff(ctx, kind.GitDiff)
		if err != nil {
			failed(err)
			return
		}
		patch, err := s.screen(diff.Patch)
		if err != nil {
			failed(err)
			return
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_GitDiff{GitDiff: diff.Reply}})
		c.finishBytes(0, patch)
	case *linkv1.MachineCall_GitLog:
		page, err := opened.Log(ctx, kind.GitLog)
		if err != nil {
			failed(err)
			return
		}
		for _, commit := range page.GetCommits() {
			if err := s.screenCommit(commit); err != nil {
				failed(err)
				return
			}
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_GitLog{GitLog: page}})
	case *linkv1.MachineCall_GitShowCommit:
		shown, err := opened.ShowCommit(ctx, kind.GitShowCommit)
		if err != nil {
			failed(err)
			return
		}
		if err := s.screenCommit(shown.GetCommit()); err != nil {
			failed(err)
			return
		}
		body, err := s.screen([]byte(shown.GetBody()))
		if err != nil {
			failed(err)
			return
		}
		shown.Body = string(body)
		send(&linkv1.CallReply{Result: &linkv1.CallReply_GitShowCommit{GitShowCommit: shown}})
	case *linkv1.MachineCall_ResolveObjects:
		objects, err := opened.ResolveObjects(ctx, kind.ResolveObjects)
		if err != nil {
			failed(err)
			return
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_ResolveObjects{ResolveObjects: objects}})
	case *linkv1.MachineCall_StatFile:
		info, err := opened.StatFile(ctx, kind.StatFile)
		if err != nil {
			failed(err)
			return
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_StatFile{StatFile: info}})
	case *linkv1.MachineCall_GitConflict:
		parts, err := opened.Conflict(ctx, kind.GitConflict)
		if err != nil {
			failed(err)
			return
		}
		if err := s.screenConflict(parts); err != nil {
			failed(err)
			return
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_GitConflict{GitConflict: parts}})
	case *linkv1.MachineCall_FindPreviews:
		result := &webv1.FindPreviewsResponse{}
		if folders.CheckTarget(ctx, opened.Path, kind.FindPreviews.FolderTarget) == nil {
			for _, candidate := range previews.Find(ctx, opened.Path) {
				// A masked name must never become a different workspace selector.
				text := candidate.Name + "\n" + candidate.Command
				if masked, err := s.screen([]byte(text)); err == nil && string(masked) == text {
					result.Candidates = append(result.Candidates, candidate)
				}
			}
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_FindPreviews{FindPreviews: result}})
	case *linkv1.MachineCall_Architecture:
		s.architectureCall(c, opened.Path, kind.Architecture, send)
	}
}

// finishBytes sends the bytes of a read and its end. A failure after the reply ends the call with
// an error, or with nothing when the stream is gone.
func (c *call) finishBytes(offset uint64, data []byte) {
	end := &linkv1.CallEnd{CallId: c.id}
	if err := c.sendBytes(offset, data); err != nil {
		if c.ctx.Err() != nil && !errors.Is(err, errIdle) {
			return
		}
		end.Error = &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailIdle}
	}
	_ = c.session.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_End{End: end}})
}

// screen masks a text with the runner's outgoing filter.
func (s *Server) screen(text []byte) ([]byte, error) {
	if s.opts.Screen == nil || len(text) == 0 {
		return text, nil
	}
	masked, err := s.opts.Screen(text)
	if err != nil {
		return nil, &checkout.Error{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailScreen}
	}
	return masked, nil
}

// screenCommit masks the author and the subject of a commit.
func (s *Server) screenCommit(commit *linkv1.GitCommitInfo) error {
	if commit == nil {
		return nil
	}
	for _, field := range []*string{&commit.AuthorName, &commit.Subject} {
		masked, err := s.screen([]byte(*field))
		if err != nil {
			return err
		}
		*field = string(masked)
	}
	return nil
}

// screenConflict masks every line of a conflict.
func (s *Server) screenConflict(conflict *linkv1.GitConflictReply) error {
	lines := func(list []string) error {
		for i, line := range list {
			masked, err := s.screen([]byte(line))
			if err != nil {
				return err
			}
			list[i] = string(masked)
		}
		return nil
	}
	for _, part := range conflict.GetParts() {
		if agreed := part.GetAgreed(); agreed != nil {
			if err := lines(agreed.Lines); err != nil {
				return err
			}
		}
		if block := part.GetBlock(); block != nil {
			for _, list := range [][]string{block.Ours, block.Base, block.Theirs} {
				if err := lines(list); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Previews passes the HTTP requests of a preview's frame to a preview that runs (sprint G of part 9
// of stage 2). The caller closes the body of the response.
type Previews interface {
	Exchange(ctx context.Context, request *linkv1.HttpExchange, body []byte) (*linkv1.HttpResponseHead, io.ReadCloser, *linkv1.CallError)
}

// Limits of the passing of HTTP, from the rules of "Previews".
const (
	// maxRequestBody is the most bytes of a request's body.
	maxRequestBody = 8 << 20
	// maxResponseBody is the most bytes of a response's body.
	maxResponseBody = 64 << 20
	// responseBlock is the most bytes of a response that the runner reads at once.
	responseBlock = 8 * ChunkBytes
	// detailResponseTooLarge refuses a response above its limit.
	detailResponseTooLarge = "The response is larger than 64 MiB."
	// detailResponseBroken ends a response that the preview did not finish.
	detailResponseBroken = "The machine could not complete the call."
)

// An ordinary exchange reads the request through CallEnd before replying.
// A WebSocket upgrade starts both directions after the reply head.
func (s *Server) exchange(c *call, id string, request *linkv1.HttpExchange) {
	backend := s.opts.Previews
	limit, detail := uint64(maxResponseBody), detailResponseTooLarge
	if request.GetDevelopmentSite() != nil {
		backend = s.opts.BrowserPages
		limit, detail = 8<<20, "The development page is larger than 8 MiB."
	}
	if backend == nil {
		_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported))
		return
	}
	var body []byte
	var err error
	if !request.Websocket {
		body, err = c.receiveInput(maxRequestBody)
	}
	if err != nil {
		s.inputFailed(c, err)
		return
	}
	if request.GetCapture() != nil {
		managed, ok := backend.(interface{ Managed(string) bool })
		if !ok || !managed.Managed(request.PreviewId) {
			_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported))
			return
		}
	}
	if request.GetCapture() != nil && request.ItemKey != "" {
		if len(request.Inventory) > 0 {
			_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall))
			return
		}
		request.Inventory, err = repositoryimport.CaptureInventory(body)
		if err != nil {
			_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall))
			return
		}
		body = nil
	}
	if request.GetCapture() != nil || request.GetCompareUi() {
		backend = uiExchange{backend}
	}
	head, response, refusal := backend.Exchange(c.ctx, request, body)
	if refusal != nil {
		_ = c.session.send(reply(&linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: refusal}}))
		return
	}
	defer response.Close()
	if err := c.session.send(reply(&linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_HttpExchange{HttpExchange: head}})); err != nil {
		return
	}
	if request.Websocket {
		socket, ok := response.(io.ReadWriteCloser)
		if !ok || head.GetStatus() != 101 {
			return
		}
		done := make(chan struct{})
		go func() { defer close(done); defer socket.Close(); c.socketInput(socket) }()
		defer func() { c.cancel(); socket.Close(); <-done }()
	}
	end := &linkv1.CallEnd{CallId: id}
	block := make([]byte, responseBlock)
	var offset uint64
	for {
		n, readErr := response.Read(block)
		if n > 0 {
			if offset+uint64(n) > limit {
				end.Error = &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, Detail: detail}
				break
			}
			if err := c.sendBytes(offset, block[:n]); err != nil {
				if c.ctx.Err() != nil && !errors.Is(err, errIdle) {
					return
				}
				end.Error = &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailIdle}
				break
			}
			offset += uint64(n)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			if c.ctx.Err() != nil {
				return
			}
			end.Error = &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailResponseBroken}
			break
		}
	}
	_ = c.session.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_End{End: end}})
}

// The fixed sentences of the terminal calls (stage 2, part 9, sprint C).
const (
	detailTerminalUnknown = "The machine does not hold this terminal."
	detailTerminalLimit   = "The machine runs 8 terminals."
	detailTerminalSize    = "The terminal size is not valid."
	detailTerminalFolder  = "The folder of the terminal is not known."
	detailTerminalStart   = "The terminal could not start."
)

// terminalCall answers OpenTerminal, AttachTerminal, ResizeTerminal and CloseTerminal, and says
// whether the call was one of them. An open and an attach stay open while the terminal lives: the
// shell's output leaves as CallBytes at its output offsets, the server's CallBytes are the input,
// and the shell's end is a CallEnd with its exit code. The end of the call or of its stream only
// detaches: the shell lives on in its keeper.
func (s *Server) terminalCall(c *call, machineCall *linkv1.MachineCall) bool {
	id := machineCall.GetCallId()
	switch machineCall.GetKind().(type) {
	case *linkv1.MachineCall_TerminalView, *linkv1.MachineCall_TerminalImage, *linkv1.MachineCall_OpenTerminal, *linkv1.MachineCall_AttachTerminal,
		*linkv1.MachineCall_ResizeTerminal, *linkv1.MachineCall_CloseTerminal:
	default:
		return false
	}
	terminals := s.opts.Terminals
	if terminals == nil {
		_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported))
		return true
	}
	refuse := func(refusal *linkv1.CallError) {
		_ = c.session.send(reply(&linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: refusal}}))
	}
	switch kind := machineCall.GetKind().(type) {
	case *linkv1.MachineCall_TerminalView:
		req := kind.TerminalView
		result, err := terminals.SaveView(req.GetTerminalId(), req.GetView())
		if err != nil {
			_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, "This terminal cannot share the Studio page."))
			return true
		}
		_ = c.session.send(reply(&linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_TerminalView{TerminalView: result}}))
	case *linkv1.MachineCall_TerminalImage:
		req := kind.TerminalImage
		if req.GetSize() == 0 || req.GetSize() > terminal.MaxImageBytes {
			_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "Paste a PNG or JPEG up to 8 MiB."))
			return true
		}
		data, err := c.receiveInput(req.GetSize())
		if err != nil {
			s.inputFailed(c, err)
			return true
		}
		name, err := terminals.SaveImage(req.GetTerminalId(), data)
		if err != nil {
			_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, "The terminal could not store this image."))
			return true
		}
		_ = c.session.send(reply(&linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_TerminalImage{TerminalImage: &linkv1.TerminalImageReply{Path: name}}}))
	case *linkv1.MachineCall_OpenTerminal:
		open := kind.OpenTerminal
		// The shell starts only in the folder that the call names (issue 1718).
		folder, refusal := s.terminalFolder(c.ctx, open.GetCwd(), open.GetFolderTarget())
		if refusal != nil {
			refuse(refusal)
			return true
		}
		attachment, err := terminals.Open(c.ctx, open.GetTerminalId(), folder, open.GetCols(), open.GetRows())
		if err != nil {
			refuse(terminalError(err))
			return true
		}
		s.carryTerminal(c, attachment, &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_OpenTerminal{
			OpenTerminal: &linkv1.TerminalOpened{OldestOffset: attachment.Oldest, NextOffset: attachment.Next}}})
	case *linkv1.MachineCall_AttachTerminal:
		attach := kind.AttachTerminal
		attachment, err := terminals.Attach(c.ctx, attach.GetTerminalId(), attach.GetOffset())
		if err != nil {
			refuse(terminalError(err))
			return true
		}
		s.carryTerminal(c, attachment, &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_AttachTerminal{
			AttachTerminal: &linkv1.TerminalOpened{OldestOffset: attachment.Oldest, NextOffset: attachment.Next}}})
	case *linkv1.MachineCall_ResizeTerminal:
		resize := kind.ResizeTerminal
		if err := terminals.Resize(c.ctx, resize.GetTerminalId(), resize.GetCols(), resize.GetRows()); err != nil {
			refuse(terminalError(err))
			return true
		}
		_ = c.session.send(reply(&linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_ResizeTerminal{ResizeTerminal: &linkv1.GitDone{}}}))
	case *linkv1.MachineCall_CloseTerminal:
		// A close changes the machine, so a repeat gets its first reply.
		entry, first := s.receipts.begin(id)
		if !first {
			s.repeat(c, entry)
			return true
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), changeLimit)
		defer cancel()
		result := &linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_CloseTerminal{CloseTerminal: &linkv1.GitDone{}}}
		if err := terminals.Close(ctx, kind.CloseTerminal.GetTerminalId()); err != nil {
			result.Result = &linkv1.CallReply_Error{Error: terminalError(err)}
		}
		frame := reply(result)
		s.receipts.finish(entry, []*linkv1.ServeRequest{frame})
		_ = c.session.send(frame)
	}
	return true
}

// terminalFolder checks the folder of a new terminal against the call's folder target (issue
// 1718). A workspace target, which only a terminal of the machine names, must resolve to the
// runner's workspace folder. Any other target must pass CheckTarget, and the folder must be a
// checkout that the runner knows. An attached folder that is gone, is not a Git repository or
// holds another repository is refused as a changed folder whose detail is the sentence that says
// which (issue 2033).
func (s *Server) terminalFolder(ctx context.Context, cwd string, target *linkv1.FolderTarget) (string, *linkv1.CallError) {
	unknown := &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, Detail: detailTerminalFolder}
	if !filepath.IsAbs(cwd) || filepath.Clean(cwd) != cwd {
		return "", unknown
	}
	if target.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKSPACE {
		workspace := s.opts.Locator.Workspace
		if workspace == "" || len(target.GetRootCommits()) > 0 || target.GetFolderId() != "" {
			return "", unknown
		}
		resolved, err := filepath.EvalSymlinks(cwd)
		own, ownErr := filepath.EvalSymlinks(workspace)
		if err != nil || ownErr != nil || resolved != own {
			return "", unknown
		}
		return resolved, nil
	}
	if err := folders.CheckTarget(ctx, cwd, target); err != nil {
		kind := linkv1.CallErrorKind_CALL_ERROR_KIND_FOLDER_CHANGED
		if errors.Is(err, folders.ErrNoTarget) {
			kind = linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER
		}
		return "", &linkv1.CallError{Kind: kind, Detail: err.Error()}
	}
	opened, err := s.opts.Locator.Open(ctx, cwd)
	if err != nil {
		return "", unknown
	}
	path := opened.Path
	opened.Close()
	return path, nil
}

// terminalError turns a refusal of the terminals into the error of a call.
func terminalError(err error) *linkv1.CallError {
	refusal := func(kind linkv1.CallErrorKind, detail string) *linkv1.CallError {
		return &linkv1.CallError{Kind: kind, Detail: detail}
	}
	switch {
	case errors.Is(err, terminal.ErrNotFound):
		return refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, detailTerminalUnknown)
	case errors.Is(err, terminal.ErrLimit):
		return refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY, detailTerminalLimit)
	case errors.Is(err, terminal.ErrSize):
		return refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailTerminalSize)
	case errors.Is(err, terminal.ErrID):
		return refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailBadCall)
	case errors.Is(err, terminal.ErrFolder):
		return refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, detailTerminalFolder)
	}
	return refusal(linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, detailTerminalStart)
}

// carryTerminal sends the reply of an open or an attach, then carries the terminal's bytes both
// ways until the shell ends, the server ends the call, or the stream ends.
func (s *Server) carryTerminal(c *call, attachment *terminal.Attachment, head *linkv1.CallReply) {
	defer attachment.Close()
	if c.session.send(reply(head)) != nil {
		return
	}
	end := func(refusal *linkv1.CallError, code *int32) {
		_ = c.session.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_End{End: &linkv1.CallEnd{CallId: c.id, Error: refusal, ExitCode: code}}})
	}
	var detaching atomic.Bool
	output := make(chan struct{})
	go func() {
		defer close(output)
		for {
			event, err := attachment.Receive()
			if err != nil {
				// A keeper that is gone ends the call. A detach that this side made, and a newer
				// attachment that took the terminal, send nothing: the newer call carries it.
				if !detaching.Load() && c.ctx.Err() == nil && !errors.Is(err, terminal.ErrTaken) {
					end(&linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND, Detail: detailTerminalUnknown}, nil)
				}
				return
			}
			if event.Exited {
				code := event.ExitCode
				end(nil, &code)
				return
			}
			if err := sendTerminalEvent(c, event); err != nil {
				if errors.Is(err, errIdle) {
					end(&linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailIdle}, nil)
				}
				return
			}
		}
	}()
	detach := func() {
		detaching.Store(true)
		_ = attachment.Close()
		<-output
	}
	// The input counts its bytes from 0 in each call, and each chunk is credited after the shell
	// took it.
	var expected uint64
	for {
		select {
		case <-output:
			return
		case chunk := <-c.input:
			data := chunk.GetData()
			if chunk.GetOffset() != expected || len(data) == 0 || len(data) > ChunkBytes {
				detach()
				end(&linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailBadCall}, nil)
				return
			}
			// A write that fails ends the output too, which reports it.
			_ = attachment.Write(data)
			expected += uint64(len(data))
			credit := &linkv1.ServeRequest{Up: &linkv1.ServeRequest_Credit{Credit: &linkv1.CallCredit{CallId: c.id, Chunks: 1}}}
			if c.session.send(credit) != nil {
				detach()
				return
			}
		case <-c.inputEnd:
			detach()
			return
		case <-c.ctx.Done():
			detach()
			return
		}
	}
}

func sendTerminalEvent(c *call, event terminal.Event) error {
	snapshot := event.Context
	if snapshot == nil {
		return c.sendBytes(event.Offset, event.Data)
	}
	screen := func(label string) string {
		safe, err := c.session.server.screen([]byte(label))
		if err != nil || string(safe) != label {
			return ""
		}
		return label
	}
	report := &linkv1.TerminalContextReport{
		CallId: c.id, Sequence: snapshot.Sequence, Directory: screen(snapshot.Directory),
		Command: screen(snapshot.Command), StartingDirectory: snapshot.StartingDirectory,
	}
	switch {
	case screen(snapshot.Branch) != "":
		report.GitRef = &linkv1.TerminalContextReport_Branch{Branch: snapshot.Branch}
	case screen(snapshot.DetachedHead) != "":
		report.GitRef = &linkv1.TerminalContextReport_DetachedHead{DetachedHead: snapshot.DetachedHead}
	}
	return c.sendChunk(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_TerminalContext{TerminalContext: report}})
}

// detailActionCall ends a call of the actions that the machine could not complete.
const detailActionCall = "The machine could not complete the call."

// actionCall answers ListActions, ReadActionLog and GitDiffStat (stage 2, part 9, sprint F), and
// says whether the call was one of them. Each only reads. The texts of the action files and of a log
// leave the machine through the runner's outgoing filter.
func (s *Server) actionCall(c *call, machineCall *linkv1.MachineCall) bool {
	id := machineCall.GetCallId()
	send := func(result *linkv1.CallReply) { result.CallId = id; _ = c.session.send(reply(result)) }
	refuse := func(refusal *linkv1.CallError) {
		send(&linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: refusal}})
	}
	switch kind := machineCall.GetKind().(type) {
	case *linkv1.MachineCall_ListActions:
		opened, refusal := s.open(c.ctx, machineCall)
		if refusal != nil {
			refuse(refusal)
			return true
		}
		defer opened.Close()
		listed, err := actions.List(opened.Path)
		if err != nil {
			refuse(&linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailActionCall})
			return true
		}
		if err := s.screenActions(listed); err != nil {
			refuse(checkout.AsCallError(err))
			return true
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_ListActions{ListActions: listed}})
	case *linkv1.MachineCall_ReadActionLog:
		if s.opts.ActionLogs == "" {
			refuse(&linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: detailUnsupported})
			return true
		}
		part, err := actions.ReadLog(s.opts.ActionLogs, kind.ReadActionLog)
		if err != nil {
			var refusal *actions.LogError
			if errors.As(err, &refusal) {
				refuse(refusal.CallError())
			} else {
				refuse(&linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER, Detail: detailActionCall})
			}
			return true
		}
		data, err := s.screen(part.Data)
		if err != nil {
			refuse(checkout.AsCallError(err))
			return true
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_ReadActionLog{ReadActionLog: part.Info}})
		c.finishBytes(kind.ReadActionLog.GetOffset(), data)
	case *linkv1.MachineCall_GitDiffStat:
		opened, refusal := s.open(c.ctx, machineCall)
		if refusal != nil {
			refuse(refusal)
			return true
		}
		defer opened.Close()
		stat, err := opened.DiffStat(c.ctx, kind.GitDiffStat)
		if err != nil {
			refuse(checkout.AsCallError(err))
			return true
		}
		send(&linkv1.CallReply{Result: &linkv1.CallReply_GitDiffStat{GitDiffStat: stat}})
	default:
		return false
	}
	return true
}

// screenActions masks every text of the action files.
func (s *Server) screenActions(listed *linkv1.ListActionsReply) error {
	mask := func(field *string) error {
		masked, err := s.screen([]byte(*field))
		if err != nil {
			return err
		}
		*field = string(masked)
		return nil
	}
	maskAll := func(list []string) error {
		for i := range list {
			if err := mask(&list[i]); err != nil {
				return err
			}
		}
		return nil
	}
	for _, file := range listed.GetActions() {
		if err := mask(&file.Name); err != nil {
			return err
		}
		for _, field := range []*string{&file.RunName, &file.ConcurrencyGroup, &file.CancelInProgress} {
			if err := mask(field); err != nil {
				return err
			}
		}
		if len(file.DispatchDefaults) > 0 {
			data, err := s.screen(file.DispatchDefaults)
			if err != nil {
				return err
			}
			file.DispatchDefaults = data
		}
		for _, input := range file.GetDispatchInputs() {
			if err := mask(&input.Description); err != nil {
				return err
			}
		}
		if err := maskAll(file.TriggerLines); err != nil {
			return err
		}
		if err := maskAll(file.Unsupported); err != nil {
			return err
		}
		for _, job := range file.GetJobs() {
			if err := mask(&job.Name); err != nil {
				return err
			}
			for _, step := range job.GetSteps() {
				if err := mask(&step.Name); err != nil {
					return err
				}
				for _, field := range []*string{step.Run, step.Uses} {
					if field != nil {
						if err := mask(field); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	return nil
}
