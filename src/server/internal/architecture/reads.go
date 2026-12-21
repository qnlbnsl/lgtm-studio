package architecture

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
)

// exportPart is the most bytes of one part of an exported file.
const exportPart = 256 << 10

// The reads below are answered from built graphs in memory. They make no machine call, so they
// work while the client is offline and while a refresh runs.

// GetArchitectureGraph reads what a saved graph says about the whole repository. An empty graph
// identifier means the newest graph of the repository.
func (s *Service) GetArchitectureGraph(ctx context.Context, req *connect.Request[lgtmv1.GetArchitectureGraphRequest]) (*connect.Response[lgtmv1.GetArchitectureGraphResponse], error) {
	repositoryID, graphID := req.Msg.GetRepositoryId(), req.Msg.GetGraphId()
	if !validIdentifier(repositoryID) || (graphID != "" && !validOwnID(graphID)) {
		return nil, publicError(errInvalid)
	}
	entry, err := s.selectedGraph(ctx, repositoryID, graphID)
	if err != nil {
		return nil, publicError(err)
	}
	summary := entry.reader.Summary()
	if summary == nil {
		summary = &lgtmv1.ArchitectureGraph{}
	}
	row := entry.row
	if !row.blueprint {
		row.analysis, row.incompleteSentence = judge(entry.reader, row)
	}
	summary.Info = infoOf(entry.reader, row, entry.scan)
	summary.PackageCount, summary.Toolchains = scanInventory(entry.scan)
	return connect.NewResponse(&lgtmv1.GetArchitectureGraphResponse{Graph: summary}), nil
}

// selectedGraph resolves the page and its questions against the same retained scan.
func (s *Service) selectedGraph(ctx context.Context, repositoryID, graphID string) (*built, error) {
	var row graphRow
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		exists, err := repositoryExists(ctx, tx, repositoryID)
		if err != nil {
			return err
		}
		if !exists {
			return errNoRepository
		}
		if graphID == "" {
			var has bool
			if row, has, err = newestGraph(ctx, tx, repositoryID); err == nil && !has {
				err = errNotAnalysed
			}
			return err
		}
		if row, err = readGraph(ctx, tx, graphID); errors.Is(err, errNoGraph) {
			// A version of a blueprint is read only by its identifier, never as the newest graph.
			var blueprint blueprintRow
			if blueprint, err = readBlueprint(ctx, tx, graphID); err == nil {
				row = blueprintGraphRow(blueprint)
			}
		}
		if err != nil {
			return err
		}
		// A graph of another repository is not found, so that repositories never see each other.
		if row.repositoryID != repositoryID {
			return errNoGraph
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.open(ctx, row.id)
}

// validFilters checks the lists of kinds and statuses that a board leaves out.
func validFilters(kinds []lgtmv1.ArchitectureLinkKind, statuses []lgtmv1.ArchitectureStatus) bool {
	if len(kinds) > maxFilters || len(statuses) > maxFilters {
		return false
	}
	for _, kind := range kinds {
		if _, known := lgtmv1.ArchitectureLinkKind_name[int32(kind)]; !known || kind == 0 {
			return false
		}
	}
	for _, status := range statuses {
		if _, known := lgtmv1.ArchitectureStatus_name[int32(status)]; !known || status == 0 {
			return false
		}
	}
	return true
}

// GetArchitectureBoard reads one board of a saved graph.
func (s *Service) GetArchitectureBoard(ctx context.Context, req *connect.Request[lgtmv1.GetArchitectureBoardRequest]) (*connect.Response[lgtmv1.GetArchitectureBoardResponse], error) {
	msg := req.Msg
	// Eight product options can each carry up to 32 paths.
	if len(msg.ComponentPaths) > 8*32 {
		return nil, publicError(errInvalid)
	}
	for _, path := range msg.ComponentPaths {
		if len(path) > 1024 || !validSourcePath(path) {
			return nil, publicError(errInvalid)
		}
	}
	if (msg.GetItemId() != "" && !validItem(msg.GetItemId())) || msg.GetPage() > maxPage ||
		!validFilters(msg.GetHiddenKinds(), msg.GetHiddenStatuses()) || len(msg.GetItemIds()) > graph.MaxFocusedCards {
		return nil, publicError(errInvalid)
	}
	for _, id := range msg.GetItemIds() {
		if !validItem(id) {
			return nil, publicError(errInvalid)
		}
	}
	entry, err := s.open(ctx, msg.GetGraphId())
	if err != nil {
		return nil, publicError(err)
	}
	var board *lgtmv1.ArchitectureBoard
	if len(msg.GetItemIds()) > 0 {
		board = entry.reader.FocusedBoard(msg.GetItemIds(), msg.GetHiddenKinds(), msg.GetHiddenStatuses())
		if board == nil {
			return nil, publicError(readFailure(graph.ErrNoItem))
		}
	} else {
		board, err = entry.reader.Board(msg.GetItemId(), msg.GetPage(), msg.GetHiddenKinds(), msg.GetHiddenStatuses())
		if err != nil {
			return nil, publicError(readFailure(err))
		}
	}
	if board != nil {
		board.GraphId = entry.row.id
		if len(msg.ComponentPaths) > 0 {
			board.Components = entry.reader.Components(board, msg.ComponentPaths)
		}
	}
	return connect.NewResponse(&lgtmv1.GetArchitectureBoardResponse{Board: board}), nil
}

// GetArchitectureItem reads the details of one item of a saved graph.
func (s *Service) GetArchitectureItem(ctx context.Context, req *connect.Request[lgtmv1.GetArchitectureItemRequest]) (*connect.Response[lgtmv1.GetArchitectureItemResponse], error) {
	if !validItem(req.Msg.GetItemId()) {
		return nil, publicError(errInvalid)
	}
	entry, err := s.open(ctx, req.Msg.GetGraphId())
	if err != nil {
		return nil, publicError(err)
	}
	item, err := entry.reader.Item(req.Msg.GetItemId())
	if err != nil {
		return nil, publicError(readFailure(err))
	}
	return connect.NewResponse(&lgtmv1.GetArchitectureItemResponse{Item: item}), nil
}

// GetArchitectureConnection reads the single connections behind one link of a board.
func (s *Service) GetArchitectureConnection(ctx context.Context, req *connect.Request[lgtmv1.GetArchitectureConnectionRequest]) (*connect.Response[lgtmv1.GetArchitectureConnectionResponse], error) {
	msg := req.Msg
	if !validItem(msg.GetFrom()) || !validItem(msg.GetTo()) || msg.GetPage() > maxPage {
		return nil, publicError(errInvalid)
	}
	entry, err := s.open(ctx, msg.GetGraphId())
	if err != nil {
		return nil, publicError(err)
	}
	response, err := entry.reader.Connection(msg.GetFrom(), msg.GetTo(), msg.GetPage())
	if err != nil {
		return nil, publicError(readFailure(err))
	}
	if response == nil {
		response = &lgtmv1.GetArchitectureConnectionResponse{}
	}
	return connect.NewResponse(response), nil
}

// SearchArchitecture finds items of a saved graph by name, path, address or description.
func (s *Service) SearchArchitecture(ctx context.Context, req *connect.Request[lgtmv1.SearchArchitectureRequest]) (*connect.Response[lgtmv1.SearchArchitectureResponse], error) {
	msg := req.Msg
	if len(msg.GetQuery()) > maxQueryBytes || !validText(msg.GetQuery()) || len(msg.GetKinds()) > maxFilters {
		return nil, publicError(errInvalid)
	}
	for _, kind := range msg.GetKinds() {
		if _, known := lgtmv1.ArchitectureItemKind_name[int32(kind)]; !known || kind == 0 {
			return nil, publicError(errInvalid)
		}
	}
	entry, err := s.open(ctx, msg.GetGraphId())
	if err != nil {
		return nil, publicError(err)
	}
	response := entry.reader.Search(msg.GetQuery(), msg.GetKinds())
	if response == nil {
		response = &lgtmv1.SearchArchitectureResponse{}
	}
	return connect.NewResponse(response), nil
}

// TraceArchitecturePath finds a path of connections between two items of a saved graph. The reply
// has no flow when no path joins them.
func (s *Service) TraceArchitecturePath(ctx context.Context, req *connect.Request[lgtmv1.TraceArchitecturePathRequest]) (*connect.Response[lgtmv1.TraceArchitecturePathResponse], error) {
	msg := req.Msg
	if !validItem(msg.GetFrom()) || !validItem(msg.GetTo()) {
		return nil, publicError(errInvalid)
	}
	entry, err := s.open(ctx, msg.GetGraphId())
	if err != nil {
		return nil, publicError(err)
	}
	for _, reference := range []string{msg.GetFrom(), msg.GetTo()} {
		if _, known := entry.reader.Resolve(reference); !known {
			return nil, publicError(errUnknownItem)
		}
	}
	return connect.NewResponse(&lgtmv1.TraceArchitecturePathResponse{Flow: entry.reader.Path(msg.GetFrom(), msg.GetTo())}), nil
}

// ExportArchitecture streams a saved graph as one file, in parts of at most 256 KiB. The first
// part names the file.
func (s *Service) ExportArchitecture(ctx context.Context, req *connect.Request[lgtmv1.ExportArchitectureRequest], stream *connect.ServerStream[lgtmv1.ExportArchitectureResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	format := req.Msg.GetFormat()
	if format != lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON &&
		format != lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_MARKDOWN &&
		format != lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_HTML {
		return publicError(refuse(connect.CodeInvalidArgument, "Choose JSON, Markdown or a page for the export."))
	}
	entry, err := s.open(ctx, req.Msg.GetGraphId())
	if err != nil {
		return publicError(err)
	}
	fileName, mediaType, data, err := entry.reader.Export(format, req.Msg.GetContents())
	if err != nil {
		return publicError(errBuild)
	}
	first := true
	for first || len(data) > 0 {
		part := data[:min(len(data), exportPart)]
		data = data[len(part):]
		response := &lgtmv1.ExportArchitectureResponse{Data: part}
		if first {
			response.FileName, response.MediaType = cleanSentence(fileName, 200), cleanSentence(mediaType, 100)
			first = false
		}
		if err := transport.Send(ctx, func() error { return stream.Send(response) }); err != nil {
			return err
		}
	}
	return nil
}

// readFailure is the refusal of a read that the graph could not answer.
func readFailure(err error) error {
	if errors.Is(err, graph.ErrNoItem) {
		return errUnknownItem
	}
	return errRead
}
