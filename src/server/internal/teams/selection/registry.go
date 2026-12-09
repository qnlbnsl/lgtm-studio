// Package selection holds the server's registry that turns a worker's harness, role and
// complexity into an ordered list of model and effort choices.
//
// The legacy registry ships with the server in legacy_registry.json. Its identifiers are the ones
// that the client's description of each harness reports: Claude Code's aliases such as "opus" and
// "sonnet", and Codex's model names and reasoning efforts.
package selection

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// maxChoiceBytes is the longest model or effort identifier, as for a lead's own choice.
const maxChoiceBytes = 128

//go:embed legacy_registry.json
var shipped []byte

// Choice is one model and one effort.
type Choice struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// Registry holds an ordered list of choices for each harness, role and complexity, the harnesses in
// the order of the file, and the vendor of each harness and of each model choice that names one.
type Registry struct {
	lists map[string]map[string]map[string][]Choice
	// order holds the harnesses in the order of the file.
	order []string
	// vendors holds the vendor of each harness, and modelVendors the vendor of a model choice that
	// names its own.
	vendors      map[string]string
	modelVendors map[string]map[string]string
}

// roles and complexities are the keys that every harness of the file must hold. A harness may
// also hold the role "lead", whose choices a project's lead gets when the repository agent starts
// the project (stage 1, part 5).
var (
	roles        = []string{"builder", "test_writer", "reviewer"}
	leadRole     = "lead"
	complexities = []string{"low", "medium", "high"}
)

// vendorKey is the key of a harness's vendor in the file. It sits beside the roles.
const vendorKey = "vendor"

// defaultVendors are the vendors of the harnesses that LGTM Studio supports, for a file that names
// no vendor of a harness (stage 1, part 3, sprint B).
var defaultVendors = map[string]string{"claude": "anthropic", "codex": "openai", "antigravity": "google", "cursor": "cursor"}

// fileChoice is a choice as the file holds it. A choice may name the vendor of its model.
type fileChoice struct {
	Model  string  `json:"model"`
	Effort string  `json:"effort"`
	Vendor *string `json:"vendor"`
}

// Parse reads a registry file. Every harness holds every role of a worker and may hold the role of
// a lead, every role holds every complexity, and every list holds at least one choice with a model.
// Antigravity and Cursor may omit efforts. A harness may name its vendor, and a choice may name the
// model's vendor. Without an explicit vendor, a supported harness has its default vendor.
// An unrecognized harness is its own vendor.
func Parse(data []byte) (*Registry, error) {
	order, raw, err := orderedObject(data)
	if err != nil {
		return nil, fmt.Errorf("the selection registry could not be read: %w", err)
	}
	if len(order) == 0 {
		return nil, errors.New("the selection registry names no harness")
	}
	r := &Registry{
		lists: map[string]map[string]map[string][]Choice{}, order: order,
		vendors: map[string]string{}, modelVendors: map[string]map[string]string{},
	}
	for _, harness := range order {
		effortOptional := harness == "antigravity" || harness == "cursor"
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw[harness], &fields); err != nil {
			return nil, fmt.Errorf("the selection registry's harness %q could not be read: %w", harness, err)
		}
		vendor := cmp.Or(defaultVendors[harness], harness)
		if value, ok := fields[vendorKey]; ok {
			if err := json.Unmarshal(value, &vendor); err != nil || !validVendor(vendor) {
				return nil, fmt.Errorf("the selection registry's harness %q names an invalid vendor", harness)
			}
			delete(fields, vendorKey)
		}
		r.vendors[harness] = vendor
		named := roles
		if _, ok := fields[leadRole]; ok {
			named = append(slices.Clone(roles), leadRole)
		}
		if len(fields) != len(named) {
			return nil, fmt.Errorf("the selection registry's harness %q must name exactly the roles %v, and may name %q and %q", harness, roles, leadRole, vendorKey)
		}
		byRole := map[string]map[string][]Choice{}
		for _, role := range named {
			value, ok := fields[role]
			if !ok {
				return nil, fmt.Errorf("the selection registry's harness %q must name exactly the roles %v, and may name %q and %q", harness, roles, leadRole, vendorKey)
			}
			var byComplexity map[string][]fileChoice
			decoder := json.NewDecoder(bytes.NewReader(value))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&byComplexity); err != nil {
				return nil, fmt.Errorf("the selection registry's %q role %q could not be read: %w", harness, role, err)
			}
			if len(byComplexity) != len(complexities) {
				return nil, fmt.Errorf("the selection registry's %q role %q must name exactly the complexities %v", harness, role, complexities)
			}
			byRole[role] = map[string][]Choice{}
			for _, complexity := range complexities {
				choices, ok := byComplexity[complexity]
				if !ok || len(choices) == 0 {
					return nil, fmt.Errorf("the selection registry's %q role %q has no choice for %q", harness, role, complexity)
				}
				for _, choice := range choices {
					validEffort := validIdentifier(choice.Effort) || (effortOptional && choice.Effort == "")
					if !validIdentifier(choice.Model) || !validEffort ||
						(choice.Vendor != nil && !validVendor(*choice.Vendor)) {
						return nil, fmt.Errorf("the selection registry's %q role %q holds an invalid choice for %q", harness, role, complexity)
					}
					if choice.Vendor != nil || harness == "claude" || harness == "codex" {
						if r.modelVendors[harness] == nil {
							r.modelVendors[harness] = map[string]string{}
						}
						modelVendor := vendor
						if choice.Vendor != nil {
							modelVendor = *choice.Vendor
						}
						r.modelVendors[harness][choice.Model] = modelVendor
					}
					byRole[role][complexity] = append(byRole[role][complexity], Choice{Model: choice.Model, Effort: choice.Effort})
				}
			}
		}
		r.lists[harness] = byRole
	}
	return r, nil
}

// orderedObject reads a JSON object and returns its keys in the order of the text and the value of
// each key. A key that comes twice is refused.
func orderedObject(data []byte) ([]string, map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil {
		return nil, nil, err
	} else if token != json.Delim('{') {
		return nil, nil, errors.New("the file is not an object")
	}
	var order []string
	values := map[string]json.RawMessage{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, nil, err
		}
		key, _ := token.(string)
		if _, seen := values[key]; seen {
			return nil, nil, fmt.Errorf("the harness %q is named twice", key)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, nil, err
		}
		order, values[key] = append(order, key), value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, nil, err
	}
	if decoder.More() {
		return nil, nil, errors.New("the file holds more than one object")
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("the file holds more than one object")
	}
	return order, values, nil
}

// validVendor reports whether a vendor's name is usable: nonblank and at most 128 bytes.
func validVendor(vendor string) bool {
	return strings.TrimSpace(vendor) != "" && validIdentifier(vendor)
}

func validIdentifier(id string) bool {
	return id != "" && len(id) <= maxChoiceBytes && utf8.ValidString(id)
}

var shippedRegistry = sync.OnceValue(func() *Registry {
	registry, err := Parse(shipped)
	if err != nil {
		// The file is part of the server's build, and a test reads it.
		panic(err)
	}
	return registry
})

// Shipped returns the registry that ships with the server.
func Shipped() *Registry { return shippedRegistry() }

// ForProject returns the registry after the global and project overrides. A store using
// only the earlier selection schema has the shipped registry.
func ForProject(ctx context.Context, q registryQuerier, projectID string) (*Registry, error) {
	var installed bool
	if err := q.QueryRow(ctx, "SELECT to_regclass('harness_model_scopes') IS NOT NULL").Scan(&installed); err != nil {
		return nil, err
	}
	if !installed {
		return Shipped(), nil
	}
	global, local, err := readModelScopes(ctx, q, projectID)
	if err != nil {
		return nil, err
	}
	if len(global.GetOverrides())+len(local.GetOverrides()) == 0 {
		return Shipped(), nil
	}
	return Shipped().WithOverrides(global.Overrides, local.Overrides), nil
}

// Choices returns the ordered choices for a harness, a role and a complexity, or nil when the
// registry holds none. Unspecified means medium. The caller may change the returned list.
func (r *Registry) Choices(harness, role string, complexity linkv1.WorkerComplexity) []Choice {
	word := "medium"
	switch complexity {
	case linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW:
		word = "low"
	case linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH:
		word = "high"
	}
	return slices.Clone(r.lists[harness][role][word])
}

// StartCandidates applies a named effort to the registry, including when a request pins the
// model. The registry may supply an effort for that model, while the model stays pinned.
func (r *Registry) StartCandidates(harness, role string, complexity linkv1.WorkerComplexity, model, effort *string) []Candidate {
	if model == nil || effort != nil {
		return r.Candidates(harness, role, complexity, model, effort)
	}
	var candidates []Candidate
	for _, choice := range r.Choices(harness, role, complexity) {
		if choice.Model == *model && choice.Effort != "" {
			candidates = append(candidates, Candidate{Harness: harness, Model: *model, Effort: choice.Effort})
		}
	}
	return append(candidates, Candidate{Harness: harness, Model: *model})
}

// ShippedVendor returns the vendor metadata. Model overrides hold no vendor metadata.
func ShippedVendor(harness, model string) string { return Shipped().Vendor(harness, model) }

// Harnesses returns the harnesses of the registry in the order of the file.
func (r *Registry) Harnesses() []string { return slices.Clone(r.order) }

// Vendor returns the vendor of a catalogued model or of a known model family. Claude Code and
// Codex run only their own vendor's models, so any other model of theirs, an alias such as
// "default" or the adapter's default among them, has the harness's vendor. On Antigravity, Cursor
// and any other harness, a model without a catalogue entry or a known family has no known vendor
// (rule 23 of the Antigravity design of 2026-12-03).
func (r *Registry) Vendor(harness, model string) string {
	switch {
	case strings.HasPrefix(model, "claude-"):
		return "anthropic"
	case strings.HasPrefix(model, "gemini-"):
		return "google"
	case strings.HasPrefix(model, "gpt-"):
		return "openai"
	}
	if vendor, ok := r.modelVendors[harness][model]; ok && model != "" {
		return vendor
	}
	if harness == "claude" || harness == "codex" {
		return cmp.Or(r.vendors[harness], defaultVendors[harness])
	}
	return ""
}
