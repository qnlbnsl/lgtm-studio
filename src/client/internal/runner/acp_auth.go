package runner

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
)

type acpAuthMethod struct {
	ID   string            `json:"id"`
	Name string            `json:"name"`
	Type string            `json:"type"`
	Args []string          `json:"args"`
	Env  map[string]string `json:"env"`
}

// Unknown method types are extensions. A v1 method with no type uses authenticate.
func parseAuthMethods(raw []json.RawMessage) []acpAuthMethod {
	var methods []acpAuthMethod
	seen := make(map[string]bool)
	for _, entry := range raw {
		var method acpAuthMethod
		if json.Unmarshal(entry, &method) != nil || !acpIdentifier(method.ID, 128) || strings.IndexFunc(method.ID, unicode.IsControl) >= 0 || method.Name == "" || seen[method.ID] {
			continue
		}
		if method.Type == "" {
			method.Type = "agent"
		}
		if method.Type != "agent" && method.Type != "terminal" {
			continue
		}
		methods = append(methods, method)
		seen[method.ID] = true
		if len(methods) == 16 {
			break
		}
	}
	// Prefer device approval, which also works when the browser is on another
	// machine. A method that explicitly requires an API key is outside this flow.
	methods = slices.DeleteFunc(methods, func(m acpAuthMethod) bool {
		name := strings.ToLower(strings.NewReplacer("-", "", "_", "", " ", "").Replace(m.ID + " " + m.Name))
		return strings.Contains(name, "apikey")
	})
	slices.SortStableFunc(methods, func(a, b acpAuthMethod) int {
		score := func(m acpAuthMethod) int {
			if strings.Contains(strings.ToLower(m.ID+" "+m.Name), "device") {
				return 0
			}
			return 1
		}
		return cmp.Compare(score(a), score(b))
	})
	return methods
}
