package selection

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const ModelsTopic = "harness_models"

var (
	ErrModelRow             = store.NewDomainError("The harness, role, complexity or choice of the model row is invalid.")
	ErrModelTableChanged    = store.NewDomainError("The model table changed since it was read.")
	ErrModelProject         = store.NewDomainError("The project does not exist.")
	ErrNoModelProposal      = store.NewDomainError("There is no proposal for this row.")
	ErrModelProposalPending = store.NewDomainError("The owner has not decided the proposal for this row.")
)

type RowKey struct{ Harness, Role, Complexity string }

func keyOf(row *webv1.ModelRow) RowKey {
	return RowKey{row.GetHarness(), row.GetRole(), row.GetComplexity()}
}

func SupportedHarness(harness string) bool {
	switch harness {
	case "claude", "codex", "antigravity", "cursor":
		return true
	}
	return false
}

func ValidOptionalIdentifier(id string) bool {
	return id == "" || (validIdentifier(id) && strings.TrimSpace(id) != "" && !strings.ContainsRune(id, 0))
}

func validRow(row *webv1.ModelRow) bool {
	key := keyOf(row)
	if !(SupportedHarness(key.Harness) || slices.Contains(Shipped().order, key.Harness)) ||
		(key.Role != leadRole && !slices.Contains(roles, key.Role)) ||
		!slices.Contains(complexities, key.Complexity) || len(row.GetChoices()) > 32 {
		return false
	}
	for _, choice := range row.GetChoices() {
		if choice.GetModelId() == "" || !ValidOptionalIdentifier(choice.GetModelId()) || !ValidOptionalIdentifier(choice.GetEffortId()) {
			return false
		}
	}
	return true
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

// Rows projects the effective registry in harness, role and complexity order.
func (r *Registry) Rows() []*webv1.ModelRow {
	var rows []*webv1.ModelRow
	for _, harness := range r.order {
		for _, role := range append(slices.Clone(roles), leadRole) {
			for _, complexity := range complexities {
				choices := r.lists[harness][role][complexity]
				if len(choices) == 0 {
					continue
				}
				row := &webv1.ModelRow{Harness: harness, Role: role, Complexity: complexity}
				for _, choice := range choices {
					row.Choices = append(row.Choices, &webv1.ModelChoice{ModelId: choice.Model, EffortId: choice.Effort})
				}
				rows = append(rows, row)
			}
		}
	}
	return rows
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

func projectExists(ctx context.Context, q registryQuerier, projectID string) error {
	var exists bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT FROM projects WHERE id = $1)`, projectID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrModelProject
	}
	return nil
}

// ModelTable returns the active rows of the level alongside its local overrides and proposals.
func ModelTable(ctx context.Context, q registryQuerier, projectID string) (*webv1.ModelTable, error) {
	if projectID != "" {
		if err := projectExists(ctx, q, projectID); err != nil {
			return nil, err
		}
	}
	global, local, err := readModelScopes(ctx, q, projectID)
	if err != nil {
		return nil, err
	}
	effective := Shipped().WithOverrides(global.Overrides, local.Overrides).Rows()
	if projectID == "" {
		local.Overrides = global.Overrides
	}
	return &webv1.ModelTable{Effective: effective, Overrides: local.Overrides, Revision: global.Revision + local.Revision}, nil
}

// editModelScope serializes acceptance and proposals with other edits to the same level. A
// project edit holds a shared lock on the global revision that is part of its base revision.
func editModelScope(ctx context.Context, tx *store.Tx, projectID string, base *uint64,
	edit func([]*webv1.ModelRow) ([]*webv1.ModelRow, error)) error {
	var parentRevision uint64
	if projectID != "" {
		if err := tx.QueryRow(ctx, `SELECT revision FROM harness_model_scopes WHERE scope = '' FOR SHARE`).Scan(&parentRevision); err != nil {
			return err
		}
		var id string
		if err := tx.QueryRow(ctx, `SELECT id FROM projects WHERE id = $1 FOR KEY SHARE`, projectID).Scan(&id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrModelProject
			}
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO harness_model_scopes (scope) VALUES ($1) ON CONFLICT DO NOTHING`, projectID); err != nil {
			return err
		}
	}
	var revision uint64
	var data []byte
	if err := tx.QueryRow(ctx, `SELECT revision, rows FROM harness_model_scopes WHERE scope = $1 FOR UPDATE`, projectID).Scan(&revision, &data); err != nil {
		return err
	}
	if base != nil && *base != revision+parentRevision {
		return ErrModelTableChanged
	}
	var table webv1.ModelTable
	if err := proto.Unmarshal(data, &table); err != nil {
		return err
	}
	rows, err := edit(slices.Clone(table.Overrides))
	if err != nil {
		return err
	}
	if proto.Equal(&table, &webv1.ModelTable{Overrides: rows}) {
		return nil
	}
	data, err = proto.Marshal(&webv1.ModelTable{Overrides: rows})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE harness_model_scopes SET revision = revision + 1, rows = $2 WHERE scope = $1`, projectID, data); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: ModelsTopic, Key: "models", Change: store.Saved})
}

// SaveModelRow sets or resets the owner's override at the revision the owner read.
func SaveModelRow(ctx context.Context, tx *store.Tx, projectID string, base uint64, row *webv1.ModelRow) error {
	if !validRow(row) || row.GetProposed() || row.GetProposedBy() != "" {
		return ErrModelRow
	}
	return editModelScope(ctx, tx, projectID, &base, func(rows []*webv1.ModelRow) ([]*webv1.ModelRow, error) {
		rows = slices.DeleteFunc(rows, func(existing *webv1.ModelRow) bool { return keyOf(existing) == keyOf(row) && !existing.GetProposed() })
		if len(row.GetChoices()) > 0 {
			rows = append(rows, row)
		}
		return rows, nil
	})
}

// ProposeModelRow records a lead's proposal alongside the active row.
func ProposeModelRow(ctx context.Context, tx *store.Tx, projectID, agentID string, row *webv1.ModelRow) error {
	if !validRow(row) || projectID == "" || agentID == "" || len(row.GetChoices()) == 0 {
		return ErrModelRow
	}
	return editModelScope(ctx, tx, projectID, nil, func(rows []*webv1.ModelRow) ([]*webv1.ModelRow, error) {
		for _, existing := range rows {
			if keyOf(existing) == keyOf(row) && existing.GetProposed() {
				return nil, ErrModelProposalPending
			}
		}
		pending := proto.CloneOf(row)
		pending.Proposed, pending.ProposedBy = true, agentID
		return append(rows, pending), nil
	})
}

// DecideModelRow resolves the owner's decision and returns the lead to notify.
func DecideModelRow(ctx context.Context, tx *store.Tx, projectID string, key RowKey, approve bool) (string, error) {
	if projectID == "" || !validRow(&webv1.ModelRow{Harness: key.Harness, Role: key.Role, Complexity: key.Complexity}) {
		return "", ErrModelRow
	}
	var proposer string
	err := editModelScope(ctx, tx, projectID, nil, func(rows []*webv1.ModelRow) ([]*webv1.ModelRow, error) {
		index := slices.IndexFunc(rows, func(row *webv1.ModelRow) bool { return row.GetProposed() && keyOf(row) == key })
		if index < 0 {
			return nil, ErrNoModelProposal
		}
		pending := rows[index]
		proposer = pending.GetProposedBy()
		rows = slices.DeleteFunc(rows, func(row *webv1.ModelRow) bool {
			return keyOf(row) == key && (approve || row.GetProposed())
		})
		if approve {
			pending = proto.CloneOf(pending)
			pending.Proposed = false
			rows = append(rows, pending)
		}
		return rows, nil
	})
	return proposer, err
}
