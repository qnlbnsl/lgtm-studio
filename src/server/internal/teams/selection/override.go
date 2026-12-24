package selection

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

type RowKey struct{ Harness, Role, Complexity string }

func keyOf(row *webv1.ModelRow) RowKey {
	return RowKey{row.GetHarness(), row.GetRole(), row.GetComplexity()}
}

func SupportedHarness(harness string) bool {
	switch harness {
	case "claude", "codex", "antigravity", "cursor", "opencode":
		return true
	}
	return false
}

func ValidOptionalIdentifier(id string) bool {
	return id == "" || (validIdentifier(id) && strings.TrimSpace(id) != "" && !strings.ContainsRune(id, 0))
}

// WithOverrides applies the approved rows of each level, in order, to a copy of the registry.
func (r *Registry) WithOverrides(levels ...[]*webv1.ModelRow) *Registry {
	result := *r
	result.order = slices.Clone(r.order)
	result.lists = make(map[string]map[string]map[string][]Choice, len(r.lists))
	for harness, byRole := range r.lists {
		result.lists[harness] = make(map[string]map[string][]Choice, len(byRole))
		for role, byComplexity := range byRole {
			result.lists[harness][role] = maps.Clone(byComplexity)
		}
	}
	for _, level := range levels {
		for _, row := range level {
			if row.GetProposed() || len(row.GetChoices()) == 0 {
				continue
			}
			key := keyOf(row)
			if result.lists[key.Harness] == nil {
				result.order = append(result.order, key.Harness)
				result.lists[key.Harness] = make(map[string]map[string][]Choice)
			}
			if result.lists[key.Harness][key.Role] == nil {
				result.lists[key.Harness][key.Role] = make(map[string][]Choice)
			}
			choices := make([]Choice, 0, len(row.GetChoices()))
			for _, c := range row.GetChoices() {
				choices = append(choices, Choice{Model: c.GetModelId(), Effort: c.GetEffortId()})
			}
			result.lists[key.Harness][key.Role][key.Complexity] = choices
		}
	}
	return &result
}

// ResolveStartDefaults fills the gaps of one requested or registry candidate using choices
// that the machine offers. The sign-in gives only a model.
func ResolveStartDefaults(candidate Candidate, signIn string, defaults Choice, supports func(string, string) bool) Candidate {
	if candidate.Model == "" {
		for _, model := range []string{signIn, defaults.Model} {
			if model != "" && supports(model, candidate.Effort) {
				candidate.Model = model
				break
			}
		}
	}
	if candidate.Effort == "" && defaults.Effort != "" && supports(candidate.Model, defaults.Effort) {
		candidate.Effort = defaults.Effort
	}
	return candidate
}

type registryQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func readModelScopes(ctx context.Context, q registryQuerier, projectID string) (global, local *webv1.ModelTable, err error) {
	global, local = &webv1.ModelTable{}, &webv1.ModelTable{}
	rows, err := q.Query(ctx, `SELECT scope, revision, rows FROM harness_model_scopes WHERE scope IN ('', $1)`, projectID)
	if err != nil {
		return global, local, err
	}
	defer rows.Close()
	for rows.Next() {
		var scope string
		var revision uint64
		var data []byte
		if err := rows.Scan(&scope, &revision, &data); err != nil {
			return global, local, err
		}
		level := local
		if scope == "" {
			level = global
		}
		if err := proto.Unmarshal(data, level); err != nil {
			return global, local, err
		}
		level.Revision = revision
	}
	return global, local, rows.Err()
}
