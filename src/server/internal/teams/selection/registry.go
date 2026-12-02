// Package selection holds the server's registry that turns a worker's harness, role and
// complexity into an ordered list of model and effort choices.
//
// The registry ships with the server in registry.json. The identifiers are the ones that the
// client's description of each harness reports: Claude Code's aliases such as "opus" and
// "sonnet", and Codex's model names and reasoning efforts.
package selection

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// maxChoiceBytes is the longest model or effort identifier, as for a lead's own choice.
const maxChoiceBytes = 128

//go:embed registry.json
var shipped []byte

// Choice is one model and one effort.
type Choice struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// Registry holds an ordered list of choices for each harness, role and complexity.
type Registry struct {
	lists map[string]map[string]map[string][]Choice
}

// roles and complexities are the keys that every harness of the file must hold. A harness may
// also hold the role "lead", whose choices a project's lead gets when the repository agent starts
// the project (stage 1, part 5).
var (
	roles        = []string{"builder", "test_writer", "reviewer"}
	leadRole     = "lead"
	complexities = []string{"low", "medium", "high"}
)

// Parse reads a registry file. Every harness holds every role of a worker and may hold the role of
// a lead, every role holds every complexity, and every list holds at least one choice with a model
// and an effort.
func Parse(data []byte) (*Registry, error) {
	var lists map[string]map[string]map[string][]Choice
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&lists); err != nil {
		return nil, fmt.Errorf("the selection registry could not be read: %w", err)
	}
	if len(lists) == 0 {
		return nil, errors.New("the selection registry names no harness")
	}
	for harness, byRole := range lists {
		named := roles
		if _, ok := byRole[leadRole]; ok {
			named = append(slices.Clone(roles), leadRole)
		}
		if len(byRole) != len(named) {
			return nil, fmt.Errorf("the selection registry's harness %q must name exactly the roles %v, and may name %q", harness, roles, leadRole)
		}
		for _, role := range named {
			byComplexity, ok := byRole[role]
			if !ok || len(byComplexity) != len(complexities) {
				return nil, fmt.Errorf("the selection registry's %q role %q must name exactly the complexities %v", harness, role, complexities)
			}
			for _, complexity := range complexities {
				choices, ok := byComplexity[complexity]
				if !ok || len(choices) == 0 {
					return nil, fmt.Errorf("the selection registry's %q role %q has no choice for %q", harness, role, complexity)
				}
				for _, choice := range choices {
					if !validIdentifier(choice.Model) || !validIdentifier(choice.Effort) {
						return nil, fmt.Errorf("the selection registry's %q role %q holds an invalid choice for %q", harness, role, complexity)
					}
				}
			}
		}
	}
	return &Registry{lists: lists}, nil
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
