package serve

import (
	"context"
	"errors"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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
	case *linkv1.MachineCall_WriteFile, *linkv1.MachineCall_GitStage, *linkv1.MachineCall_GitDiscard,
		*linkv1.MachineCall_GitCommit, *linkv1.MachineCall_GitMergeRef, *linkv1.MachineCall_GitResolve,
		*linkv1.MachineCall_GitFinishMerge, *linkv1.MachineCall_CreateEntry, *linkv1.MachineCall_MoveEntry,
		*linkv1.MachineCall_DeleteEntry:
		return true
	}
	return false
}

// sprintA says whether the client of sprint A answers a call's kind.
func sprintA(machineCall *linkv1.MachineCall) bool {
	switch machineCall.GetKind().(type) {
	case *linkv1.MachineCall_ListFolder, *linkv1.MachineCall_SearchFiles, *linkv1.MachineCall_ReadFile,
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
	if generate := machineCall.GetGenerateText(); generate != nil && s.opts.Generate != nil {
		s.generate(c, id, generate)
		return
	}
	if !sprintA(machineCall) {
		_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, detailUnsupported))
		return
	}
	if !changing(machineCall) {
		s.read(c, machineCall)
		return
	}
	if entry, ok := s.receipts.lookup(id); ok {
		s.repeat(c, entry)
		return
	}
	var text []byte
	if write := machineCall.GetWriteFile(); write != nil {
		if write.GetSize() > maxWriteBytes {
			_ = c.session.send(replyError(id, linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE, "The text is larger than 1 MiB."))
			return
		}
		var err error
		text, err = c.receiveInput(write.GetSize())
		if err != nil {
			s.inputFailed(c, err)
			return
		}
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

// generate answers GenerateText (stage 2, part 9). It reads no checkout and changes nothing, so it
// keeps no receipt. The harness's text leaves the machine screened, and a runner that is not ready
// answers unsupported.
func (s *Server) generate(c *call, id string, request *linkv1.GenerateText) {
	written, refusal := s.opts.Generate(c.ctx, request)
	if refusal == nil && written == nil {
		refusal = &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED, Detail: detailUnsupported}
	}
	if refusal == nil {
		text, err := s.screen([]byte(written.GetText()))
		if err != nil {
			refusal = checkout.AsCallError(err)
		} else {
			written = &linkv1.GenerateTextReply{Text: string(text)}
		}
	}
	if refusal != nil {
		_ = c.session.send(reply(&linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_Error{Error: refusal}}))
		return
	}
	_ = c.session.send(reply(&linkv1.CallReply{CallId: id, Result: &linkv1.CallReply_GenerateText{GenerateText: written}}))
}

// repeat answers a changing call that ran before with its first reply, after that call ended.
func (s *Server) repeat(c *call, entry *receipt) {
	select {
	case <-entry.done:
	case <-c.ctx.Done():
		return
	}
	for _, frame := range entry.frames {
		_ = c.session.send(frame)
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
	case *linkv1.MachineCall_WriteFile:
		written, err := opened.WriteFile(kind.WriteFile, text)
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
	case *linkv1.MachineCall_ListFolder:
		listed, err := opened.ListFolder(ctx, kind.ListFolder.GetPath())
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

// screen masks a text with the client's outgoing filter.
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
