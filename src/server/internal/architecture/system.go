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
// time, from the calls that one graph leaves unanswered and what the other answers. A web request
// meets an endpoint by the rule that joins requests inside one checkout (package webaddress). A
// remote procedure call meets a handler only when both name the same full procedure, which the
// saved scan knows only in the cases that graph.ProcedureCall lists. Such a link is always inferred.
//
// The view behaves the same in every deployment mode. It reads saved graphs on the server, so the
// repositories may live on different clients, and any of those clients may be offline.

// systemPart is one repository of a combined view, while the view is composed.
type systemPart struct {
	part  *lgtmv1.ArchitectureSystemPart
	facts graph.SystemFacts
	// deployables are the deployable parts of the system view (see isDeployable). Each is a card
	// that a combined view may draw on its own.
	deployables map[string]bool
	// byProcess is the one deployable part of each process label. A process that two deployable
	// parts share has none.
	byProcess map[string]string
}

// deployableKinds are the kinds of area that a person deploys or runs on their own: screens, a
// process that answers requests, and background work.
var deployableKinds = map[lgtmv1.ArchitectureAreaKind]bool{
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INTERFACE: true,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_SERVICE:   true,
	lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_WORKER:    true,
}

// isDeployable reports whether a card of a system view is a deployable part: an area of the kind
// interface, service or worker, or an area of no kind whose files run in one process. The default
// map gives the folder of a program its kind, and a folder inside the program's folder keeps its
// process without the kind.
func isDeployable(card *lgtmv1.ArchitectureCard) bool {
	if card.GetKind() != lgtmv1.ArchitectureItemKind_ARCHITECTURE_ITEM_KIND_AREA {
		return false
	}
	kind := card.GetAreaKind()
	return deployableKinds[kind] || (kind == lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_UNSPECIFIED && card.GetProcess() != "")
}

// readDeployables notes the deployable parts of a system view.
func (p *systemPart) readDeployables(board *lgtmv1.ArchitectureBoard) {
	p.deployables, p.byProcess = map[string]bool{}, map[string]string{}
	shared := map[string]bool{}
	for _, card := range board.GetCards() {
		if !isDeployable(card) {
			continue
		}
		p.deployables[card.GetId()] = true
		if process := card.GetProcess(); process != "" {
			if _, seen := p.byProcess[process]; seen {
				shared[process] = true
			}
			p.byProcess[process] = card.GetId()
		}
	}
	for process := range shared {
		delete(p.byProcess, process)
	}
}

// deployableOf is the deployable part that holds a fact: its card when the card is one, or else the
// one deployable part of its process. It is empty when neither names one.
func (p *systemPart) deployableOf(card, process string) string {
	if p.deployables[card] {
		return card
	}
	if process != "" {
		return p.byProcess[process]
	}
	return ""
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
		part.readDeployables(board)
		part.facts = entry.reader.SystemFacts()
	}

	system := &lgtmv1.ArchitectureSystem{}
	for _, part := range parts {
		system.Parts = append(system.Parts, part.part)
	}
	system.Links = systemLinks(parts)
	return connect.NewResponse(&lgtmv1.GetArchitectureSystemResponse{System: system}), nil
}

// systemLinks joins the unanswered calls of each repository with what the others answer. A remote
// procedure call goes to the one handler of the same full procedure among all other repositories.
// A call that two handlers could answer is left unlinked, because nothing in the saved graphs says
// which of them it reaches. A web request that no handler took goes to the endpoint of the highest
// rank among all other repositories. Among equal ranks, the repository named first wins. Each end of
// a link also names its deployable part, so that a view of the deployables of several repositories
// draws the arrow from the part that sends the calls to the part that answers them.
func systemLinks(parts []*systemPart) []*lgtmv1.ArchitectureSystemLink {
	var links []*lgtmv1.ArchitectureSystemLink
	index := map[[7]string]*lgtmv1.ArchitectureSystemLink{}
	// An end names its repository, its card of the system view and its deployable part.
	type end struct{ id, card, part string }
	add := func(kind lgtmv1.ArchitectureLinkKind, from, to end, label string, call *lgtmv1.ArchitectureSystemCall) {
		key := [7]string{kind.String(), from.id, from.card, from.part, to.id, to.card, to.part}
		link := index[key]
		if link == nil {
			link = &lgtmv1.ArchitectureSystemLink{
				FromRepositoryId: from.id, From: from.card, FromPart: from.part, ToRepositoryId: to.id, To: to.card, ToPart: to.part,
				Basis: lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_INFERRED,
				Label: label, Kind: kind,
			}
			index[key] = link
			links = append(links, link)
		}
		link.Connections++
		if len(link.GetCalls()) < maxSystemCalls {
			link.Calls = append(link.Calls, call)
		}
	}

	// The places of the web requests that went to a handler of a remote procedure.
	type place struct {
		path string
		line uint32
	}
	sentAsCall := map[int]map[place]bool{}
	for from, caller := range parts {
		for _, call := range caller.facts.Calls {
			var found *graph.ProcedureHandler
			foundPart, candidates := -1, 0
			for to, answerer := range parts {
				if to == from {
					continue
				}
				for i := range answerer.facts.Handlers {
					if handler := &answerer.facts.Handlers[i]; handler.Procedure == call.Procedure {
						found, foundPart = handler, to
						candidates++
					}
				}
			}
			if candidates != 1 {
				continue
			}
			if sentAsCall[from] == nil {
				sentAsCall[from] = map[place]bool{}
			}
			sentAsCall[from][place{call.Path, call.Line}] = true
			answerer := parts[foundPart]
			add(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_RPC,
				end{caller.part.GetRepositoryId(), call.Card, caller.deployableOf(call.Card, call.Process)},
				end{answerer.part.GetRepositoryId(), found.Card, answerer.deployableOf(found.Card, found.Process)}, found.Label,
				&lgtmv1.ArchitectureSystemCall{
					Path: call.Path, Line: call.Line, Method: strings.ToUpper(call.Method), Address: call.Address, Endpoint: found.Item,
					Match: webaddress.Exact, Procedure: call.Procedure,
				})
		}
	}

	for from, caller := range parts {
		for _, request := range caller.facts.Requests {
			if sentAsCall[from][place{request.Path, request.Line}] {
				continue
			}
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
				for _, endpoint := range answerer.facts.Endpoints {
					found, rank := webaddress.Score(method, segments, endpoint.Route)
					if found != webaddress.None && rank > score {
						best, bestPart, quality, score = endpoint, to, found, rank
					}
				}
			}
			if bestPart < 0 {
				continue
			}
			answerer := parts[bestPart]
			add(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_HTTP,
				end{caller.part.GetRepositoryId(), request.Card, caller.deployableOf(request.Card, request.Process)},
				end{answerer.part.GetRepositoryId(), best.Card, answerer.deployableOf(best.Card, best.Process)}, best.Label,
				&lgtmv1.ArchitectureSystemCall{
					Path: request.Path, Line: request.Line, Method: method, Address: request.Address, Endpoint: best.Item, Match: quality,
				})
		}
	}
	return links
}
