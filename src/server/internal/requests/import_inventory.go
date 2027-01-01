package requests

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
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

func readPinnedInventory(ctx context.Context, q machines.Querier, project string) (*web.RepositoryInventory, error) {
	var raw, head string
	err := q.QueryRow(ctx, `SELECT import_extras_inventory,import_start_commit FROM projects WHERE id=$1 AND kind='import'
    AND import_start_commit IS NOT NULL AND NOT deleted AND NOT archived`, project).Scan(&raw, &head)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoRequest
	}
	if err != nil {
		return nil, err
	}
	inv := importscope.PinnedInventory(raw, head)
	if inv == nil {
		return nil, errNotWaiting
	}
	return inv, nil
}

// readExtrasInventory is all that Extras offers: the cells, and the suites that they run.
func readExtrasInventory(ctx context.Context, q machines.Querier, project string) (*web.GetImportExtrasInventoryResponse, error) {
	result, err := readExtrasCells(ctx, q, project)
	if err != nil || result.Inventory == nil || !slices.Contains(result.AllowedParts, web.ImportPart_IMPORT_PART_TESTS) {
		return result, err
	}
	var definition string
	if err := q.QueryRow(ctx, `SELECT test_definition FROM import_options WHERE project_id=$1`, project).Scan(&definition); err != nil {
		return nil, err
	}
	var components []string
	for _, c := range result.Inventory.Components {
		if hasTestsCell(c) {
			components = append(components, c.Name)
		}
	}
	result.TestSuites, result.TestDefinitionSha256, err = testruns.ImportSuites(definition, components, result.Inventory.Discovery)
	return result, err
}

func hasTestsCell(c *web.ArchitectureComponent) bool { return c.TestsPartial || c.Tests > 0 }

func hasInterfaceCell(c *web.ArchitectureComponent) bool {
	return c.ScreensPartial || c.Screens > 0 || c.HasInterfaceComponents
}

func readExtrasCells(ctx context.Context, q machines.Querier, project string) (*web.GetImportExtrasInventoryResponse, error) {
	inv, err := readPinnedInventory(ctx, q, project)
	if err != nil {
		return nil, err
	}
	// A targeted update offers only the parts it asked for; an empty list means every part.
	var parts string
	if err := q.QueryRow(ctx, `SELECT parts FROM import_options WHERE project_id=$1`, project).Scan(&parts); errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoRequest
	} else if err != nil {
		return nil, err
	}
	single, err := singleProductRecorded(ctx, q, project)
	if err != nil {
		return nil, err
	}
	requested := strings.Split(parts, ",")
	var allowed []web.ImportPart
	if parts == "" || slices.Contains(requested, "tests") {
		allowed = append(allowed, web.ImportPart_IMPORT_PART_TESTS)
	}
	if parts == "" || slices.Contains(requested, "interface") {
		allowed = append(allowed, web.ImportPart_IMPORT_PART_INTERFACE)
	}
	if single {
		// No checklist is needed. All components of the starting scan belong to the one product.
		result := &web.GetImportExtrasInventoryResponse{Inventory: inv, AllowedParts: allowed}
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
		return &web.GetImportExtrasInventoryResponse{ProductsPending: true, AllowedParts: allowed}, nil
	}
	if !selectProductPaths(inv, result.ComponentPaths) {
		return nil, errNotWaiting
	}
	result.AllowedParts = allowed
	result.Inventory = inv
	return result, nil
}

// A group can be selected as a whole or split at a tracked folder. Never
// give a nested path the counts or the authorization of its whole group.
func productComponents(inv *web.RepositoryInventory) map[string]*web.ArchitectureComponent {
	paths := map[string]*web.ArchitectureComponent{}
	for _, c := range inv.Components {
		paths[c.Name] = c
		for _, sub := range c.Subpaths {
			paths[sub.Name] = &web.ArchitectureComponent{
				Name: sub.Name, Tests: sub.Tests, Screens: sub.Screens,
				TestsPartial: sub.TestsPartial, ScreensPartial: sub.ScreensPartial, HasInterfaceComponents: sub.HasInterfaceComponents,
			}
		}
	}
	return paths
}

func selectProductPaths(inv *web.RepositoryInventory, selected []string) bool {
	paths := productComponents(inv)
	inv.Components = nil
	for _, name := range selected {
		c := paths[name]
		if c == nil {
			return false
		}
		inv.Components = append(inv.Components, c)
	}
	// The starting estimates cover whole groups only. Use the same rates
	// on the pinned counts of the selected folders.
	inv.Estimates = slices.DeleteFunc(importscope.Estimate(inv), func(e *web.ImportPartEstimate) bool { return e.Component == "" })
	return true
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
	// The owner can select none of the products. Extras then offers nothing.
	if len(answers[0].Options) == 0 && !answers[0].GetNone() {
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
func matchesInventory(offer *web.GetImportExtrasInventoryResponse, msg *web.FinishImportExtrasRequest) bool {
	tests := slices.Contains(offer.AllowedParts, web.ImportPart_IMPORT_PART_TESTS)
	ui := slices.Contains(offer.AllowedParts, web.ImportPart_IMPORT_PART_INTERFACE)
	type key struct {
		path string
		part web.ImportPart
	}
	expected := map[key]bool{}
	for _, c := range offer.Inventory.Components {
		if tests && hasTestsCell(c) {
			expected[key{c.Name, web.ImportPart_IMPORT_PART_TESTS}] = true
		}
		if ui && hasInterfaceCell(c) {
			expected[key{c.Name, web.ImportPart_IMPORT_PART_INTERFACE}] = true
		}
	}
	for _, c := range msg.Extras.Cells {
		k := key{c.Component, c.Part}
		if !expected[k] {
			return false
		}
		delete(expected, k)
	}
	return len(expected) == 0
}
