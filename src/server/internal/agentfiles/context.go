package agentfiles

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"google.golang.org/protobuf/proto"
)

// Prefer the nearest scope. Within that scope the exact harness and model
// beat its general threshold. A zero target explicitly keeps native settings.
func resolveContext(scopes []*v1.ScopedModelOverrides, harness, model, canonical string) *v1.ContextTarget {
	target := &v1.ContextTarget{Source: "default", Tokens: 400000, ModelId: model}
	for _, level := range scopes {
		policy := level.GetContextPolicy()
		if policy == nil {
			continue
		}
		source := "service"
		if level.Scope.GetProjectId() != "" {
			source = "project"
		} else if level.Scope.GetRepositoryId() != "" {
			source = "repository"
		}
		// A verified launch can map an advertised alias to a canonical model.
		// An exact adapter identifier wins over the canonical fallback.
		for _, id := range []string{model, canonical} {
			if id == "" {
				continue
			}
			for _, m := range policy.Models {
				if m.Harness == harness && m.ModelId == id {
					target.Source, target.Tokens, target.ModelOverride = source, m.Tokens, true
					return target
				}
			}
		}
		if policy.Tokens != nil {
			target.Source, target.Tokens = source, *policy.Tokens
			return target
		}
	}
	return target
}

// Apply the launch-specific target after composing the owner's files. Preserve
// the base composition fingerprint used by Restart changed agents. The file
// hash sent to the runner always covers the exact bytes that it receives.
func (p recordedPlan) Apply(start *linkv1.StartAgent, instructions roles.Instructions) (roles.Instructions, error) {
	if p.managed {
		target := resolveContext(p.scopes, p.harness, start.GetModelId(), start.GetLaunchPolicy().GetCanonicalModel())
		if err := p.applyContext(target, start.GetLaunchPolicy().GetCanonicalModel()); err != nil {
			return instructions, err
		}
		p.target = target
	}
	return p.StartPlan.Apply(start, instructions)
}

func (p *StartPlan) applyContext(t *v1.ContextTarget, canonical string) error {
	if t.Tokens == 0 {
		return nil
	}
	path, key := "settings.json", "autoCompactWindow"
	if p.harness == HarnessCodex {
		path, key = "config.toml", "model_auto_compact_token_limit"
	}
	for _, f := range p.files {
		if f.Path != path {
			continue
		}
		doc, err := decodeDocument(p.harness, string(f.Content))
		if err != nil {
			return err
		}
		// An existing managed document takes priority over the built-in fallback.
		_, custom := doc[key]
		var specific []map[string]any
		if p.harness == HarnessClaude {
			models, _ := doc["modelSettings"].(map[string]any)
			for _, model := range []string{t.ModelId, canonical} {
				if model == "" {
					continue
				}
				if settings, ok := models[model].(map[string]any); ok {
					specific = append(specific, settings)
					if _, exists := settings[key]; exists {
						custom = true
					}
				}
			}
		}
		if custom && t.Source == "default" {
			t.Source = "document"
			t.Tokens = 0
			return nil
		}
		doc[key] = int64(t.Tokens)
		for _, settings := range specific {
			settings[key] = int64(t.Tokens)
		}
		if p.harness == HarnessCodex {
			f.Content = []byte(writeTOML(doc))
		} else {
			f.Content = marshalJSON(doc)
		}
		if filesSize(p.files) > MaxCompositionBytes || len(f.Content) > MaxPageBytes {
			return errTooLarge
		}
		p.filesHash = FilesHash(p.files)
		return nil
	}
	return errors.New("missing managed context settings file")
}

// ReadContextTarget returns only the receipt, never the private launch files.
func ReadContextTarget(ctx context.Context, tx *store.ReadTx, a *v1.Agent) error {
	if a.Harness != HarnessClaude && a.Harness != HarnessCodex {
		return nil
	}
	var data []byte
	err := tx.QueryRow(ctx, `SELECT s.context_target FROM agent_start_setups s JOIN agents a ON s.agent_id=a.id AND a.start_id=s.start_id WHERE a.id=$1`, a.Id).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || len(data) == 0 {
		return err
	}
	target := new(v1.ContextTarget)
	if err = proto.Unmarshal(data, target); err != nil {
		return err
	}
	a.ContextTarget = target
	return nil
}
