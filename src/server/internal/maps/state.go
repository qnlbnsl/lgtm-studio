package maps

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The files of a map in its checkout, written by Floorplan.
const (
	pageFolder = "floorplan"
	pageName   = "index.html"
	pagePath   = pageFolder + "/" + pageName
	// maxPageBytes is the largest page that a frame serves.
	maxPageBytes = 16 << 20
	// readPart is the most bytes of one read of the page.
	readPart = 1 << 20
	// maxIdentifier is the longest identifier that a request may carry.
	maxIdentifier = 128
)

// The refusals of the part. Each is a domain error, so that it leaves a write unchanged.
var (
	errInvalid      = store.NewDomainError("The request is not valid.")
	errNoPlace      = store.NewDomainError("The project or repository was not found.")
	errNoCheckout   = store.NewDomainError("The checkout of the map was not found.")
	errNoAgent      = store.NewDomainError("No agent can build this map.")
	errActiveTurn   = store.NewDomainError("Wait for the current turn to finish before drawing the architecture.")
	errAgentBusy    = store.NewDomainError("The agent cannot receive a message now.")
	errNotConnected = store.NewDomainError("The machine is not connected.")
	errNoMap        = store.NewDomainError("The map has not been built.")
	errNotRegular   = store.NewDomainError("The map's page is not a regular file.")
	errTooLarge     = store.NewDomainError("The map is larger than 16 MiB.")
)

// publicError gives each refusal its code.
func publicError(err error) error {
	var ce *connect.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, errInvalid), errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, errNoPlace):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, errNotConnected):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, errTooLarge):
		return connect.NewError(connect.CodeResourceExhausted, err)
	case errors.Is(err, errNoCheckout), errors.Is(err, errNoAgent), errors.Is(err, errAgentBusy),
		errors.Is(err, errNoMap), errors.Is(err, errNotRegular), errors.Is(err, errActiveTurn):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return publicerr.OrUnreachable(err)
}

// target names a project's map, or the map of a repository's main checkout.
type target struct {
	projectID, repositoryID string
}

func newTarget(projectID, repositoryID string) (target, error) {
	t := target{projectID: projectID, repositoryID: repositoryID}
	id := projectID + repositoryID
	if (projectID == "") == (repositoryID == "") || len(id) > maxIdentifier || !utf8.ValidString(id) ||
		strings.ContainsRune(id, 0) {
		return target{}, errInvalid
	}
	return t, nil
}

func (t target) key() string {
	if t.projectID != "" {
		return "project:" + t.projectID
	}
	return "repository:" + t.repositoryID
}

// place is where a map lives and who builds it.
type place struct {
	// machineID and path name the checkout that serves the map and where the agent builds it.
	machineID, path string
	// agentID is the agent that builds the map: the project's lead or the repository agent. It is
	// empty when the repository has none.
	agentID    string
	activeTurn *int64
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// The lead uses its worktree if it has a branch, and its attached folder otherwise.
const leadPlaceQuery = `
SELECT a.machine_id,
    coalesce(CASE WHEN a.branch IS NOT NULL THEN a.worktree_path ELSE f.resolved_path END, ''),
    a.id, a.active_turn
FROM projects p JOIN agents a ON a.id = p.lead_agent_id
LEFT JOIN repository_folders f ON f.id = coalesce(a.checkout_folder_id, p.folder_id)
    AND f.machine_id = a.machine_id AND f.repository_id = p.repository_id
`

// resolve finds the checkout of a map and its agent.
func resolve(ctx context.Context, q querier, t target) (place, error) {
	id, match := t.projectID, `WHERE p.id = $1`
	if id == "" {
		id, match = t.repositoryID, `WHERE p.repository_id = $1 AND p.kind = 'repository' AND NOT p.archived ORDER BY p.id LIMIT 1`
	}
	var p place
	err := q.QueryRow(ctx, leadPlaceQuery+match, id).Scan(&p.machineID, &p.path, &p.agentID, &p.activeTurn)
	switch {
	case err == nil:
		if p.path == "" {
			return place{}, errNoCheckout
		}
		return p, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return place{}, err
	case t.projectID != "":
		return place{}, errNoPlace
	}

	// A repository without an agent can still show the map in its first attachment.
	var exists bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT FROM repositories WHERE id = $1)`, t.repositoryID).Scan(&exists); err != nil {
		return place{}, err
	}
	if !exists {
		return place{}, errNoPlace
	}
	err = q.QueryRow(ctx, `
SELECT machine_id, resolved_path FROM repository_folders WHERE repository_id = $1 ORDER BY id LIMIT 1`, t.repositoryID).
		Scan(&p.machineID, &p.path)
	if errors.Is(err, pgx.ErrNoRows) {
		return place{}, errNoCheckout
	}
	if err != nil {
		return place{}, err
	}
	return p, nil
}

// readPlace resolves a map's place in a read of its own.
func (s *Service) readPlace(ctx context.Context, t target) (place, error) {
	var p place
	err := s.options.Store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		p, err = resolve(ctx, tx, t)
		return err
	})
	return p, err
}

// stat asks the checkout's machine for the facts of the map. It returns nil when the machine does
// not answer, so that the last facts stay.
func (s *Service) stat(ctx context.Context, p place) *linkv1.MapStat {
	if s.machines == nil {
		return nil
	}
	result, err := s.machines.Call(ctx, p.machineID, machinecalls.Request{Call: &linkv1.MachineCall{
		CheckoutPath: p.path, Kind: &linkv1.MachineCall_StatMap{StatMap: &linkv1.StatMap{}},
	}})
	if err != nil {
		return nil
	}
	if failure := result.Reply.GetError(); failure != nil {
		if failure.GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
			// The machine holds no such checkout, so it has no map either.
			return &linkv1.MapStat{}
		}
		return nil
	}
	return result.Reply.GetStatMap()
}

// view builds the map as the website receives it.
func view(t target, building bool, stat *linkv1.MapStat) *lgtmv1.CodebaseMap {
	m := &lgtmv1.CodebaseMap{ProjectId: t.projectID, RepositoryId: t.repositoryID, State: lgtmv1.MapState_MAP_STATE_NONE, Building: building}
	if stat == nil || !stat.GetExists() {
		return m
	}
	m.State = lgtmv1.MapState_MAP_STATE_READY
	m.SizeBytes = stat.GetSize()
	m.ModifiedAt = stat.GetModifiedAt()
	if counts := stat.GetCounts(); counts != nil {
		m.Facts = &lgtmv1.MapFacts{
			GeneratedAt: counts.GetGeneratedAt(), Files: counts.Files, Lines: counts.Lines, Parts: counts.Parts, Links: counts.Links,
		}
	}
	return m
}

// checkPage finds the page in its checkout. A missing page, a page that is not a regular file and a
// page over 16 MiB are refused.
func (s *Service) checkPage(ctx context.Context, p place) error {
	if s.machines == nil {
		return errNotConnected
	}
	result, err := s.machines.Call(ctx, p.machineID, machinecalls.Request{Call: &linkv1.MachineCall{
		CheckoutPath: p.path, Kind: &linkv1.MachineCall_ListFolder{ListFolder: &linkv1.ListFolder{Path: pageFolder}},
	}})
	if err != nil {
		return err
	}
	if failure := result.Reply.GetError(); failure != nil {
		if failure.GetKind() == linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
			return errNoMap
		}
		return connect.NewError(connect.CodeInternal, errors.New("The machine could not read the map."))
	}
	for _, entry := range result.Reply.GetListFolder().GetEntries() {
		if entry.GetName() != pageName {
			continue
		}
		if entry.GetKind() != linkv1.EntryKind_ENTRY_KIND_FILE {
			return errNotRegular
		}
		if entry.GetSize() > maxPageBytes {
			return errTooLarge
		}
		return nil
	}
	return errNoMap
}

// readPage reads the page from its checkout in parts of 1 MiB.
func (s *Service) readPage(ctx context.Context, p place) ([]byte, error) {
	var page []byte
	for {
		result, err := s.machines.Call(ctx, p.machineID, machinecalls.Request{
			Call: &linkv1.MachineCall{CheckoutPath: p.path, Kind: &linkv1.MachineCall_ReadFile{ReadFile: &linkv1.ReadFile{
				Path: pagePath, Offset: uint64(len(page)), Length: readPart,
			}}},
			Download: readPart,
		})
		if err != nil {
			return nil, err
		}
		if failure := result.Reply.GetError(); failure != nil || result.EndError != nil {
			return nil, errNoMap
		}
		info := result.Reply.GetReadFile()
		if info.GetSize() > maxPageBytes || len(page)+len(result.Data) > maxPageBytes {
			return nil, errTooLarge
		}
		page = append(page, result.Data...)
		if len(result.Data) < readPart || uint64(len(page)) >= info.GetSize() {
			return page, nil
		}
	}
}
