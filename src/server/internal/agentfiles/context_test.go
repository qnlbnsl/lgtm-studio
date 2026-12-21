package agentfiles

import (
	"bytes"
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

func TestContextReceiptsMatchLaunchFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "managed_context_files")
	scopes := []*v1.ScopedModelOverrides{
		{Scope: &v1.ModelDefaultsScope{Target: &v1.ModelDefaultsScope_ProjectId{ProjectId: "project"}}, ContextPolicy: &v1.ContextPolicy{Models: []*v1.ModelContextOverride{{Harness: HarnessClaude, ModelId: "opus", Tokens: 175000}}}},
		{Scope: &v1.ModelDefaultsScope{Target: &v1.ModelDefaultsScope_RepositoryId{RepositoryId: "repository"}}, ContextPolicy: &v1.ContextPolicy{Tokens: new(uint32(300000))}},
	}
	for _, harness := range []string{HarnessClaude, HarnessCodex} {
		p := f.addProject(t, "", harness)
		plan := recordedPlan{StartPlan: f.plan(t, p.id, harness), managed: true, scopes: scopes}
		start := &linkv1.StartAgent{Harness: harness, ModelId: new("opus")}
		if _, err := plan.Apply(start, roles.Instructions{}); err != nil {
			t.Fatal(err)
		}
		hash := f.saveStart(t, p, plan.StartPlan)
		if !bytes.Equal(start.FilesSha256, hash) || !bytes.Equal(hash, FilesHash(plan.files)) {
			t.Fatal("stale file digest")
		}
		var data []byte
		for _, file := range plan.files {
			if file.Path == "settings.json" || file.Path == "config.toml" {
				data = file.Content
			}
		}
		if harness == HarnessClaude && !bytes.Contains(data, []byte("175000")) {
			t.Fatal("model override missing")
		}
		if harness == HarnessCodex && (!bytes.Contains(data, []byte("model_auto_compact_token_limit = 300000")) || !bytes.Contains(data, []byte("cli_auth_credentials_store"))) {
			t.Fatal("codex settings incomplete")
		}
		agent := &v1.Agent{Id: p.agent, Harness: harness}
		if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error { return ReadContextTarget(ctx, tx, agent) }); err != nil {
			t.Fatal(err)
		}
		if agent.GetContextTarget().GetTokens() != plan.target.Tokens || agent.GetContextTarget().GetModelOverride() != (harness == HarnessClaude) {
			t.Fatal("wrong start receipt")
		}
	}
}
func TestContextPreservesDocumentsAndNativeMode(t *testing.T) {
	t.Parallel()
	target := resolveContext(nil, HarnessClaude, "opus", "")
	if target.Tokens != 400000 {
		t.Fatal(target)
	}
	data := []byte(`{"modelSettings":{"opus":{"autoCompactWindow":120000,"effort":"high"}}}`)
	plan := &StartPlan{harness: HarnessClaude, files: []*linkv1.AgentFile{{Path: "settings.json", Content: data}}}
	for _, v := range []*v1.ContextTarget{target, {Source: "service", Tokens: 0}} {
		if err := plan.applyContext(v, ""); err != nil || !bytes.Equal(plan.files[0].Content, data) {
			t.Fatal("changed an existing harness preference", err)
		}
	}
	if err := plan.applyContext(&v1.ContextTarget{Source: "project", Tokens: 150000, ModelId: "opus"}, ""); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(plan.files[0].Content, []byte("high")) || bytes.Count(plan.files[0].Content, []byte("150000")) != 2 {
		t.Fatal("model-specific setting shadows override")
	}
}
