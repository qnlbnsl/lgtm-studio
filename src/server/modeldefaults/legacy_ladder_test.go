package modeldefaults

import (
	"fmt"
	"testing"
)

func TestOversizedStoredLadderIsAnInvalidChoice(t *testing.T) {
	t.Parallel()
	list := shipped(t)
	key := Key{Builder, areas[0], Medium}
	req := request(list, key)
	seed := list.Seed(key)
	var oversized Ladder
	for i := 0; i < MaxRungs+2; i++ {
		r := seed.Rungs[0]
		r.ID = fmt.Sprintf("legacy-%d", i)
		if i > 0 {
			r.ModelID = fmt.Sprintf("old-%d", i)
			r.Canonical = r.ModelID
		}
		oversized.Rungs = append(oversized.Rungs, r)
	}
	req.Scopes = []Scope{workScope("project", key, oversized)}
	if ValidateScope(req.Scopes[0]) == nil {
		t.Fatal("New oversized policy passed strict validation")
	}
	result, err := list.Resolve(req)
	if err != nil {
		t.Fatalf("An invalid saved ladder blocked the projection: %v", err)
	}
	if result.Selection != nil && result.Selection.Source.Kind == "project" {
		t.Fatal("Resolver executed the valid prefix of an invalid ladder")
	}
	if len(result.Fallbacks) != 1 || len(result.Fallbacks[0].Rejections) == 0 || result.Fallbacks[0].Rejections[0].Code != "unapproved_policy" {
		t.Fatalf("Invalid saved shape is not visible as a policy rejection: %v", result)
	}
	// Scope identity and classification still require strict validation.
	req.Scopes[0].Work[0].Key = Key{}
	if _, err := list.Resolve(req); err == nil {
		t.Fatal("Resolver accepted an invalid scope classification")
	}
}
