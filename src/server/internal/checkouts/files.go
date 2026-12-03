package checkouts

import (
	"context"
	"slices"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The limits of Files.
const (
	// readPart is the most bytes of one read, and the largest text that a save holds.
	readPart = 1 << 20
	// downloadLimit is the largest file that Files reads.
	downloadLimit = 64 << 20
	// maxQueryBytes is the longest search.
	maxQueryBytes = 256
	// maxSearchLimit is the most paths that a search returns.
	maxSearchLimit = 200
)

// ListCheckouts lists the checkouts of a project or a repository.
func (s *fileService) ListCheckouts(ctx context.Context, req *connect.Request[lgtmv1.ListCheckoutsRequest]) (*connect.Response[lgtmv1.ListCheckoutsResponse], error) {
	list, err := s.listCheckouts(ctx, req.Msg.GetProjectId(), req.Msg.GetRepositoryId())
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, c := range list {
		if !slices.Contains(ids, c.machineID) {
			ids = append(ids, c.machineID)
		}
	}
	names, err := s.machineNames(ctx, ids)
	if err != nil {
		return nil, callTransportError(err)
	}
	res := &lgtmv1.ListCheckoutsResponse{}
	for _, c := range list {
		out := &lgtmv1.Checkout{
			Ref: c.ref, Label: c.label, Kind: c.kind, ClientId: c.machineID, ClientName: names[c.machineID],
			ReadOnly: c.readOnly(), Online: s.machines.Online(c.machineID), ProjectId: c.projectID,
		}
		if c.branch != "" {
			out.Branch = &c.branch
		}
		if c.agentID != "" {
			out.AgentId = &c.agentID
		}
		if c.parentRef != "" {
			out.ParentRef = &c.parentRef
		}
		res.Checkouts = append(res.Checkouts, out)
	}
	return connect.NewResponse(res), nil
}

// ListFolder lists one folder of a checkout.
func (s *fileService) ListFolder(ctx context.Context, req *connect.Request[lgtmv1.ListFolderRequest]) (*connect.Response[lgtmv1.ListFolderResponse], error) {
	if !validPath(req.Msg.GetPath(), true) {
		return nil, invalidPath()
	}
	c, err := s.resolve(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c}, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_ListFolder{ListFolder: &linkv1.ListFolder{Path: req.Msg.GetPath()}}
	})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetListFolder()
	if reply == nil {
		return nil, wrongReply()
	}
	res := &lgtmv1.ListFolderResponse{Truncated: reply.GetTruncated()}
	for _, entry := range reply.GetEntries() {
		res.Entries = append(res.Entries, &lgtmv1.FileEntry{
			Name: entry.GetName(), Kind: lgtmv1.FileEntryKind(entry.GetKind()), Size: entry.GetSize(),
			Mark:    lgtmv1.FileMark(entry.GetMark()),
			Tracked: tracked(entry.GetMark()),
		})
	}
	return connect.NewResponse(res), nil
}

// tracked reports whether Git tracks an entry with the mark.
func tracked(mark linkv1.GitMark) bool {
	switch mark {
	case linkv1.GitMark_GIT_MARK_UNSPECIFIED, linkv1.GitMark_GIT_MARK_UNTRACKED, linkv1.GitMark_GIT_MARK_IGNORED:
		return false
	}
	return true
}

// SearchFiles finds files of a checkout by name.
func (s *fileService) SearchFiles(ctx context.Context, req *connect.Request[lgtmv1.SearchFilesRequest]) (*connect.Response[lgtmv1.SearchFilesResponse], error) {
	query, limit := req.Msg.GetQuery(), req.Msg.GetLimit()
	if limit == 0 {
		limit = maxSearchLimit
	}
	if query == "" || len(query) > maxQueryBytes || limit > maxSearchLimit {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	c, err := s.resolve(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c}, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_SearchFiles{SearchFiles: &linkv1.SearchFiles{Query: query, Limit: limit}}
	})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetSearchFiles()
	if reply == nil {
		return nil, wrongReply()
	}
	return connect.NewResponse(&lgtmv1.SearchFilesResponse{Paths: reply.GetPaths(), Truncated: reply.GetTruncated()}), nil
}

// ReadFile reads at most 1 MiB of a file from the offset, with the file's facts.
func (s *fileService) ReadFile(ctx context.Context, req *connect.Request[lgtmv1.ReadFileRequest]) (*connect.Response[lgtmv1.ReadFileResponse], error) {
	if !validPath(req.Msg.GetPath(), false) {
		return nil, invalidPath()
	}
	if req.Msg.GetOffset() > downloadLimit {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	c, err := s.resolve(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c, download: readPart, own: overrides{
		linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE: sentenceTooLarge,
	}}, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_ReadFile{ReadFile: &linkv1.ReadFile{
			Path: req.Msg.GetPath(), Offset: req.Msg.GetOffset(), Length: readPart}}
	})
	if err != nil {
		return nil, err
	}
	info := result.Reply.GetReadFile()
	if info == nil {
		return nil, wrongReply()
	}
	if info.GetSize() > downloadLimit {
		return nil, refuse(connect.CodeResourceExhausted, sentenceTooLarge)
	}
	return connect.NewResponse(&lgtmv1.ReadFileResponse{
		Details: &lgtmv1.FileDetails{
			Size: info.GetSize(), MediaType: info.GetMediaType(), Kind: lgtmv1.FileKind(info.GetKind()),
			Sha256:   info.GetSha256(),
			ReadOnly: info.GetReadOnly() || c.readOnly(), ModifiedAt: info.GetModifiedAt(),
		},
		Data: result.Data,
		More: req.Msg.GetOffset()+uint64(len(result.Data)) < info.GetSize(),
	}), nil
}

// WriteFile saves a text file whose content the owner opened. A file that changed since is refused,
// and the agent of the worktree hears of a save.
func (s *fileService) WriteFile(ctx context.Context, req *connect.Request[lgtmv1.WriteFileRequest]) (*connect.Response[lgtmv1.WriteFileResponse], error) {
	path, text := req.Msg.GetPath(), req.Msg.GetText()
	if !validPath(path, false) {
		return nil, invalidPath()
	}
	if len(req.Msg.GetBaseSha256()) != 32 || len(text) > readPart {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	c, err := s.resolveForChange(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{
		checkout: c, header: req.Header(), procedure: lgtmv1connect.FileServiceWriteFileProcedure, request: req.Msg,
		upload: []byte(text),
		own:    overrides{linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED: sentenceFileChanged},
	}, func(m *linkv1.MachineCall) {
		m.Kind = &linkv1.MachineCall_WriteFile{WriteFile: &linkv1.WriteFile{
			Path: path, BaseSha256: req.Msg.GetBaseSha256(), Size: uint64(len(text))}}
	})
	if err != nil {
		return nil, err
	}
	reply := result.Reply.GetWriteFile()
	if reply == nil {
		return nil, wrongReply()
	}
	s.notify(ctx, c, "The owner changed "+path+".")
	return connect.NewResponse(&lgtmv1.WriteFileResponse{Sha256: reply.GetSha256()}), nil
}

// CreateEntry creates an empty file or folder at a path that does not exist.
func (s *fileService) CreateEntry(ctx context.Context, req *connect.Request[lgtmv1.CreateEntryRequest]) (*connect.Response[lgtmv1.CreateEntryResponse], error) {
	path, kind := req.Msg.GetPath(), req.Msg.GetKind()
	if !validPath(path, false) {
		return nil, invalidPath()
	}
	if kind != lgtmv1.FileEntryKind_FILE_ENTRY_KIND_FILE && kind != lgtmv1.FileEntryKind_FILE_ENTRY_KIND_FOLDER {
		return nil, refuse(connect.CodeInvalidArgument, sentenceInvalid)
	}
	c, err := s.resolveForChange(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c, header: req.Header(), procedure: lgtmv1connect.FileServiceCreateEntryProcedure, request: req.Msg},
		func(m *linkv1.MachineCall) {
			m.Kind = &linkv1.MachineCall_CreateEntry{CreateEntry: &linkv1.CreateEntry{Path: path, Kind: linkv1.EntryKind(kind)}}
		})
	if err != nil {
		return nil, err
	}
	if result.Reply.GetCreateEntry() == nil {
		return nil, wrongReply()
	}
	s.notify(ctx, c, "The owner created "+path+".")
	return connect.NewResponse(&lgtmv1.CreateEntryResponse{}), nil
}

// RenameEntry moves a file or a folder to a path of the same checkout that does not exist.
func (s *fileService) RenameEntry(ctx context.Context, req *connect.Request[lgtmv1.RenameEntryRequest]) (*connect.Response[lgtmv1.RenameEntryResponse], error) {
	from, to := req.Msg.GetFromPath(), req.Msg.GetToPath()
	if !validPath(from, false) || !validPath(to, false) || from == to {
		return nil, invalidPath()
	}
	c, err := s.resolveForChange(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c, header: req.Header(), procedure: lgtmv1connect.FileServiceRenameEntryProcedure, request: req.Msg},
		func(m *linkv1.MachineCall) {
			m.Kind = &linkv1.MachineCall_MoveEntry{MoveEntry: &linkv1.MoveEntry{FromPath: from, ToPath: to}}
		})
	if err != nil {
		return nil, err
	}
	if result.Reply.GetMoveEntry() == nil {
		return nil, wrongReply()
	}
	s.notify(ctx, c, "The owner renamed "+from+" to "+to+".")
	return connect.NewResponse(&lgtmv1.RenameEntryResponse{}), nil
}

// DeleteEntry deletes a file, or a folder with everything in it when it still holds the number of
// entries that the page showed.
func (s *fileService) DeleteEntry(ctx context.Context, req *connect.Request[lgtmv1.DeleteEntryRequest]) (*connect.Response[lgtmv1.DeleteEntryResponse], error) {
	path := req.Msg.GetPath()
	if !validPath(path, false) {
		return nil, invalidPath()
	}
	c, err := s.resolveForChange(ctx, req.Msg.GetCheckout())
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, call{checkout: c, header: req.Header(), procedure: lgtmv1connect.FileServiceDeleteEntryProcedure, request: req.Msg},
		func(m *linkv1.MachineCall) {
			m.Kind = &linkv1.MachineCall_DeleteEntry{DeleteEntry: &linkv1.DeleteEntry{Path: path, ExpectedEntries: req.Msg.GetExpectedEntries()}}
		})
	if err != nil {
		return nil, err
	}
	if result.Reply.GetDeleteEntry() == nil {
		return nil, wrongReply()
	}
	s.notify(ctx, c, "The owner deleted "+path+".")
	return connect.NewResponse(&lgtmv1.DeleteEntryResponse{}), nil
}

// wrongReply is the error of a reply whose arm does not answer its call.
func wrongReply() error {
	return refuse(connect.CodeInternal, sentenceMachineFailed)
}
