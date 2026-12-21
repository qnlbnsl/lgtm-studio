package requests

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// GetImportExtrasInventory never consults a live checkout. Both the website
// and Finish resolve the same saved Products answer against the starting scan.
func (s *Service) GetImportExtrasInventory(ctx context.Context, req *connect.Request[web.GetImportExtrasInventoryRequest]) (*connect.Response[web.GetImportExtrasInventoryResponse], error) {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
	}
	if !requestID.MatchString(req.Msg.GetProjectId()) {
		return nil, writeError(errInvalidID)
	}
	var result *web.GetImportExtrasInventoryResponse
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		result, err = readExtrasInventory(ctx, tx, req.Msg.ProjectId)
		return err
	})
	if err != nil {
		return nil, writeError(err)
	}
	return connect.NewResponse(result), nil
}

func readExtrasInventory(ctx context.Context, q machines.Querier, project string) (*web.GetImportExtrasInventoryResponse, error) {
	var raw, head string
	err := q.QueryRow(ctx, `SELECT import_extras_inventory,import_start_commit FROM projects WHERE id=$1 AND kind='import'
    AND import_start_commit IS NOT NULL AND NOT deleted AND NOT archived`, project).Scan(&raw, &head)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoRequest
	}
	if err != nil {
		return nil, err
	}
	inv := new(web.RepositoryInventory)
	if raw == "" || protojson.Unmarshal([]byte(raw), inv) != nil || inv.Head != head {
		return nil, errNotWaiting
	}
	single, err := singleProductRecorded(ctx, q, project)
	if err != nil {
		return nil, err
	}
	if single {
		// No checklist is needed. All components of the starting scan belong to the one product.
		result := &web.GetImportExtrasInventoryResponse{Inventory: inv}
		for _, c := range inv.Components {
			result.ComponentPaths = append(result.ComponentPaths, c.Name)
		}
		return result, nil
	}
	result, err := resolvedProducts(ctx, q, project)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return &web.GetImportExtrasInventoryResponse{ProductsPending: true}, nil
	}
	inv.Components = slices.DeleteFunc(inv.Components, func(c *web.ArchitectureComponent) bool { return !slices.Contains(result.ComponentPaths, c.Name) })
	inv.Estimates = slices.DeleteFunc(inv.Estimates, func(e *web.ImportPartEstimate) bool { return !slices.Contains(result.ComponentPaths, e.Component) })
	result.Inventory = inv
	return result, nil
}

func singleProductRecorded(ctx context.Context, q machines.Querier, project string) (bool, error) {
	var single bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM import_discovery
		WHERE project_id=$1 AND part='products' AND single_product)`, project).Scan(&single)
	return single, err
}

// The question may have fallen outside the bounded closed-request watch.
func resolvedProducts(ctx context.Context, q machines.Querier, project string) (*web.GetImportExtrasInventoryResponse, error) {
	var id string
	err := q.QueryRow(ctx, `SELECT request_id FROM import_choices WHERE project_id=$1 AND kind='products'`, project).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	record, found, err := readOne(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if !found || record.ProjectId != project || record.Outcome != web.RequestOutcome_REQUEST_OUTCOME_ANSWERED {
		return nil, nil
	}
	return confirmedPaths(record), nil
}

func confirmedPaths(r *web.Request) *web.GetImportExtrasInventoryResponse {
	questions := r.GetQuestion().GetQuestions()
	answers := r.GetAnswer().GetAnswers().GetAnswers()
	if r.GetQuestion().GetImportChoice() != "products" || len(questions) != 1 || len(answers) != 1 {
		return nil
	}
	// A text-only answer settles Products but does not select any component for up-front work.
	if len(answers[0].Options) == 0 && answers[0].GetText() == "" {
		return nil
	}
	options := questions[0].Options
	result := new(web.GetImportExtrasInventoryResponse)
	counts := map[string]int{}
	for _, o := range options {
		seen := map[string]bool{}
		for _, path := range o.ComponentPaths {
			if !seen[path] {
				counts[path]++
				seen[path] = true
			}
		}
	}
	for _, i := range answers[0].Options {
		if int(i) >= len(options) || len(options[i].ComponentPaths) == 0 {
			return nil
		}
		for _, path := range options[i].ComponentPaths {
			if slices.Contains(result.ComponentPaths, path) {
				continue
			}
			result.ComponentPaths = append(result.ComponentPaths, path)
			if counts[path] > 1 {
				result.SharedPaths = append(result.SharedPaths, path)
			}
		}
	}
	return result
}

// A confirmed empty inventory is different from missing or stale cells.
// Every offered cell is required, including the ones the owner excluded.
func matchesInventory(inv *web.RepositoryInventory, cells []*web.ImportExtraChoice) bool {
	type key struct {
		path string
		part web.ImportPart
	}
	expected := map[key]bool{}
	for _, c := range inv.Components {
		if c.CountsPartial || c.Tests > 0 {
			expected[key{c.Name, web.ImportPart_IMPORT_PART_TESTS}] = true
		}
		if c.CountsPartial || c.Screens > 0 || c.HasInterfaceComponents {
			expected[key{c.Name, web.ImportPart_IMPORT_PART_INTERFACE}] = true
		}
	}
	for _, c := range cells {
		k := key{c.Component, c.Part}
		if !expected[k] {
			return false
		}
		delete(expected, k)
	}
	return len(expected) == 0
}
