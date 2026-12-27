package architecture

import (
	"context"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The owner's brief of 2026-12-18 asks for Floorplan's map for later coding sessions: with consent,
// the leads and the builders of a team look things up in the map before they search the code.
//
// A team agent gets three tools, map_find, map_show and map_path, which the runner sends as the
// lookups FIND, SHOW and PATH of the Architecture tool request. The server answers them from the
// newest saved graph of the repository of the agent's own project, and only while the owner's
// consent is on. They never read a running job's provisional graph or the graph that a question of
// the dedicated agent is about, they read no source, they write nothing, and they start no
// analysis. Every mode is the same: the server answers from the saved graph, so the call works on
// the runner of the team in Personal and in Connect, also while the runner that holds the
// checkout of the analysis is offline.

// The sentences of the map tools.
const (
	// MapNotYours is the refusal of a map tool from any caller but a lead, a team lead or a builder.
	MapNotYours  = "Only a lead or a builder of a team can read the map of its repository."
	mapNoConsent = "The owner has not shared the map of this repository with agents. Search the code instead."
	mapNoGraph   = "The repository has no saved map yet. Search the code instead. A lookup never starts an analysis."
)

// isMapLookup reports whether a request is one of the three lookups that team agents may send.
func isMapLookup(request *linkv1.ArchitectureToolRequest) bool {
	switch request.GetLookup().GetKind() {
	case linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FIND, linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_SHOW,
		linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_PATH:
		return true
	}
	return false
}

// MapLookup answers one map tool of a lead or a builder whose repository the Agents part resolved
// from the caller's own project. It admits only the lookups FIND, SHOW and PATH, and it reads only
// the newest saved graph, with the owner's consent.
func (s *Service) MapLookup(ctx context.Context, tx *store.Tx, repositoryID string, request *linkv1.ArchitectureToolRequest) (*linkv1.CallToolResponse, error) {
	if !isMapLookup(request) || !validIdentifier(repositoryID) {
		return toolRefusal(MapNotYours)
	}
	lookup := request.GetLookup()
	if len(lookup.GetQuery()) > maxLookupQuery || len(lookup.GetItem()) > maxItemBytes || len(lookup.GetTo()) > maxItemBytes ||
		!validText(lookup.GetQuery()) || !validText(lookup.GetItem()) || !validText(lookup.GetTo()) || lookup.GetPage() > maxPage {
		return toolText(toolBadLookup, false)
	}
	repo, err := readRepo(ctx, tx, repositoryID)
	if err != nil {
		return nil, err
	}
	if !repo.mapForAgents {
		return toolText(mapNoConsent, false)
	}
	// The newest saved graph only: never the provisional graph of a running job, and never the
	// graph of a question of the dedicated agent.
	entry, err := s.savedGraph(ctx, tx, repoRow{repositoryID: repositoryID})
	if err != nil {
		return nil, err
	}
	if entry == nil {
		return toolText(mapNoGraph, false)
	}
	text := strings.TrimSpace(entry.reader.Lookup(lookup))
	if text == "" {
		text = "Nothing was found."
	}
	return toolText(mapHeading(repo, entry)+"\n\n"+text, false)
}

// The sentences of the quality of a map that is not a complete analysis.
const (
	mapPartial = "The analysis of this map is partial"
	mapFolders = "This is a folder map: no agent chose its boundaries, and items may lack descriptions."
	mapScan    = "This is a scan without an agent's analysis: the boundaries follow the folders, and items have no checked descriptions."
	mapLegacy  = "This map was saved before its analysis was checked."
	mapVerify  = "A result that is missing here may still exist in the code, so verify it against the source."
)

// mapHeading says which map answered, how complete its analysis is, and whether the checkout moved
// on since it was drawn. The identity and the quality come from the graph that answered, judged by
// the rule of the page, so a refresh that saves a newer graph meanwhile cannot relabel the answer.
func mapHeading(repo repoRow, entry *built) string {
	row := entry.row
	revision := row.revision
	if revision == "" {
		revision = entry.scan.GetRevision()
	}
	if len(revision) > 12 {
		revision = revision[:12]
	}
	lines := []string{fmt.Sprintf("From the saved map %s, drawn at commit %s on %s.", row.id, revision, row.createdAt.UTC().Format("2006-01-02"))}
	analysis, sentence := judge(entry.reader, row)
	legacy := row.analysis == lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_UNSPECIFIED
	switch analysis {
	case lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE:
		if !legacy {
			lines = append(lines, "The analysis of this map is complete.")
		}
	case lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS:
		lines = append(lines, mapFolders)
	case lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_SCAN_ONLY:
		lines = append(lines, mapScan)
	default:
		if sentence = strings.TrimSpace(sentence); sentence != "" {
			lines = append(lines, mapPartial+": "+strings.TrimSuffix(sentence, ".")+".")
		} else {
			lines = append(lines, mapPartial+".")
		}
	}
	if legacy {
		lines = append(lines, mapLegacy)
	}
	if legacy || analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		lines = append(lines, mapVerify)
	}
	fresh := &lgtmv1.ArchitectureFreshness{}
	if repo.freshnessGraphID == row.id && len(repo.freshness) > 0 && proto.Unmarshal(repo.freshness, fresh) == nil && fresh.GetStale() {
		if fresh.GetCompared() {
			lines = append(lines, fmt.Sprintf("The checkout has changed since: %d files differ, so check the code of what you change.", fresh.GetChangedFiles()))
		} else {
			lines = append(lines, "The checkout has changed since, so check the code of what you change.")
		}
	}
	return strings.Join(lines, " ")
}

// MapForAgents reports whether the owner shared the saved map of a repository with agents. A
// repository without a record of this part has not. The Agents part asks it when an agent starts or
// resumes, to offer the map tools only when a call would be answered; each call is checked again in
// MapLookup.
func (s *Service) MapForAgents(ctx context.Context, q machines.Querier, repositoryID string) (bool, error) {
	repo, err := readRepo(ctx, q, repositoryID)
	return err == nil && repo.mapForAgents, err
}

// SetArchitectureMapForAgents turns the owner's consent on or off.
func (s *Service) SetArchitectureMapForAgents(ctx context.Context, req *connect.Request[lgtmv1.SetArchitectureMapForAgentsRequest]) (*connect.Response[lgtmv1.SetArchitectureMapForAgentsResponse], error) {
	repositoryID := req.Msg.GetRepositoryId()
	if !validIdentifier(repositoryID) {
		return nil, publicError(errInvalid)
	}
	_, err := s.writeOnce(ctx, req.Header(), lgtmv1connect.ArchitectureServiceSetArchitectureMapForAgentsProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			exists, err := repositoryExists(ctx, tx, repositoryID)
			if err != nil {
				return nil, err
			}
			if !exists {
				return nil, errNoRepository
			}
			if _, err := lockRepo(ctx, tx, repositoryID); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `UPDATE architecture_repositories SET map_for_agents = $2 WHERE repository_id = $1`, repositoryID, req.Msg.GetOn()); err != nil {
				return nil, err
			}
			return []byte{}, changed(tx, repositoryID)
		})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.SetArchitectureMapForAgentsResponse{}), nil
}
