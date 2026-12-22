package modelpolicy

import (
	"context"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestContextOverridesRoundTrip(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	edit := func(p *v1.ContextPolicy) *v1.ModelDefaultsEdit {
		return &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_ContextPolicy{ContextPolicy: p}}
	}
	global := &v1.ContextPolicy{Tokens: new(uint32(380000))}
	repo := &v1.ContextPolicy{Tokens: new(uint32(250000))}
	project := &v1.ContextPolicy{Models: []*v1.ModelContextOverride{{Harness: "claude", ModelId: "opus", Tokens: 120000}}}
	save(t, s, "global-context", serviceScope(), edit(global))
	save(t, s, "repository-context", repoScope(), edit(repo))
	save(t, s, "project-context", projectScope(), edit(project))
	save(t, s, "ladder", projectScope(), emptyLead())
	v := view(t, s, projectScope())
	if !proto.Equal(v.Local.ContextPolicy, project) || !proto.Equal(v.Inherited[0].ContextPolicy, repo) || !proto.Equal(v.Inherited[1].ContextPolicy, global) {
		t.Fatal("model edit lost the context policy")
	}
	if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		scopes, err := s.ContextScopes(ctx, tx, "project", "repo")
		if err == nil && (len(scopes) != 3 || !proto.Equal(scopes[0].ContextPolicy, project) || !proto.Equal(scopes[1].ContextPolicy, repo) || !proto.Equal(scopes[2].ContextPolicy, global)) {
			t.Fatal("launch scopes differ from the editor")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	save(t, s, "release", projectScope(), edit(&v1.ContextPolicy{Tokens: new(uint32(0))}))
	if p := view(t, s, projectScope()).Local.ContextPolicy; p == nil || p.Tokens == nil || p.GetTokens() != 0 {
		t.Fatal("native mode inherited its parent")
	}
	save(t, s, "reset", projectScope(), edit(&v1.ContextPolicy{}))
	after := view(t, s, projectScope())
	if after.Local.ContextPolicy != nil || len(after.Local.GroupSlots) != len(v.Local.GroupSlots) {
		t.Fatal("context reset changed model choices")
	}
}

func TestContextRejectsAmbiguousRules(t *testing.T) {
	t.Parallel()
	m := &v1.ModelContextOverride{Harness: "claude", ModelId: "opus", Tokens: 400000}
	for _, p := range []*v1.ContextPolicy{nil, {Tokens: new(uint32(10))}, {Tokens: new(uint32(10000001))}, {Models: []*v1.ModelContextOverride{m, m}}, {Models: []*v1.ModelContextOverride{{Harness: "cursor", ModelId: "x", Tokens: 300000}}}} {
		if validContextPolicy(p) {
			t.Errorf("accepted invalid policy %v", p)
		}
	}
}
