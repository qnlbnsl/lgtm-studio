package architecture

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/webaddress"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of a combined view of several repositories.
const (
	minSystemRepositories = 2
	maxSystemRepositories = 8
	// maxSystemCalls is the most requests that one link of a combined view lists.
	maxSystemCalls = 20
)

// The combined view is a proposal of the Floorplan parity work of 2026-12-18. A person chooses
// several repositories on the Architecture page and sees their newest saved graphs side by side.
// Each repository keeps its own analysis, its own graph and its own corrections, and the consent
// that lets agents read a map stays with its repository. So the view only reads: it builds no graph,
// starts no analysis, and writes nothing. A link between two repositories is computed here, at read
// time, from the requests that one graph leaves unanswered and the endpoints of the other, by the
// rule that joins requests inside one checkout (package webaddress). Such a link is always inferred.
//
// The view behaves the same in every deployment mode. It reads saved graphs on the server, so the
// repositories may live on different clients, and any of those clients may be offline.

// systemPart is one repository of a combined view, while the view is composed.
type systemPart struct {
	part      *lgtmv1.ArchitectureSystemPart
	requests  []graph.WebRequest
	endpoints []graph.WebEndpoint
}

// GetArchitectureSystem composes the newest saved graphs of several repositories.
func (s *Service) GetArchitectureSystem(ctx context.Context, req *connect.Request[lgtmv1.GetArchitectureSystemRequest]) (*connect.Response[lgtmv1.GetArchitectureSystemResponse], error) {
	ids := req.Msg.GetRepositoryIds()
	if len(ids) < minSystemRepositories || len(ids) > maxSystemRepositories {
		return nil, publicError(errInvalid)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !validIdentifier(id) || seen[id] {
			return nil, publicError(errInvalid)
		}
		seen[id] = true
	}
	names := make([]string, len(ids))
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		for i, id := range ids {
			err := tx.QueryRow(ctx, `SELECT name FROM repositories WHERE id = $1 AND NOT removed`, id).Scan(&names[i])
			if errors.Is(err, pgx.ErrNoRows) {
				return errNoRepository
			}
			if err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, publicError(err)
	}

	parts := make([]*systemPart, len(ids))
	for i, id := range ids {
		part := &systemPart{part: &lgtmv1.ArchitectureSystemPart{RepositoryId: id, Name: names[i]}}
		parts[i] = part
		entry, err := s.selectedGraph(ctx, id, "")
		if errors.Is(err, errNotAnalysed) {
			part.part.Missing = true
			continue
		}
		if err != nil {
			return nil, publicError(err)
		}
		board, err := entry.reader.Board("", 0, nil, nil)
		if err != nil {
			return nil, publicError(readFailure(err))
		}
		if board != nil {
			board.GraphId = entry.row.id
		}
		part.part.Board = board
		part.requests, part.endpoints = entry.reader.WebFacts()
	}

	system := &lgtmv1.ArchitectureSystem{}
	for _, part := range parts {
		system.Parts = append(system.Parts, part.part)
	}
	system.Links = systemLinks(parts)
	return connect.NewResponse(&lgtmv1.GetArchitectureSystemResponse{System: system}), nil
}

// systemLinks joins the unanswered requests of each repository with the endpoints of the others.
// A request goes to the endpoint of the highest rank among all other repositories. Among equal
// ranks, the repository named first wins.
func systemLinks(parts []*systemPart) []*lgtmv1.ArchitectureSystemLink {
	var links []*lgtmv1.ArchitectureSystemLink
	index := map[[4]string]*lgtmv1.ArchitectureSystemLink{}
	for from, caller := range parts {
		for _, request := range caller.requests {
			segments := webaddress.RequestSegments(request.Address)
			if len(segments) == 0 {
				continue
			}
			method := strings.ToUpper(request.Method)
			best, bestPart, quality, score := graph.WebEndpoint{}, -1, webaddress.None, -1
			for to, answerer := range parts {
				if to == from {
					continue
				}
				for _, endpoint := range answerer.endpoints {
					found, rank := webaddress.Score(method, segments, endpoint.Route)
					if found != webaddress.None && rank > score {
						best, bestPart, quality, score = endpoint, to, found, rank
					}
				}
			}
			if bestPart < 0 {
				continue
			}
			fromID, toID := caller.part.GetRepositoryId(), parts[bestPart].part.GetRepositoryId()
			key := [4]string{fromID, request.Card, toID, best.Card}
			link := index[key]
			if link == nil {
				link = &lgtmv1.ArchitectureSystemLink{
					FromRepositoryId: fromID, From: request.Card, ToRepositoryId: toID, To: best.Card,
					Basis: lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_INFERRED,
					Label: best.Label,
				}
				index[key] = link
				links = append(links, link)
			}
			link.Connections++
			if len(link.GetCalls()) < maxSystemCalls {
				link.Calls = append(link.Calls, &lgtmv1.ArchitectureSystemCall{
					Path: request.Path, Line: request.Line, Method: method, Address: request.Address, Endpoint: best.Item, Match: quality,
				})
			}
		}
	}
	return links
}
