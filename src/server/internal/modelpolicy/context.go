package modelpolicy

import (
	"context"
	"strings"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// Only the native compaction target is configurable. Never override the
// underlying model window. Zero releases control to the existing harness setup.
func validContextPolicy(p *v1.ContextPolicy) bool {
	valid := func(n uint32) bool { return n == 0 || n >= 1000 && n <= 10_000_000 }
	if p == nil || !valid(p.GetTokens()) || len(p.Models) > 64 {
		return false
	}
	seen := map[[2]string]bool{}
	for _, m := range p.Models {
		if m == nil || (m.Harness != "claude" && m.Harness != "codex") || !valid(m.Tokens) || m.ModelId == "" || len(m.ModelId) > 256 || strings.TrimSpace(m.ModelId) != m.ModelId || strings.ContainsAny(m.ModelId, "\x00\r\n") {
			return false
		}
		key := [2]string{m.Harness, m.ModelId}
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

// ContextScopes reads the same records as the model editor in the start
// transaction. A launch must not depend on an inventory refresh.
func (s *Service) ContextScopes(ctx context.Context, q roles.Querier, project, repo string) ([]*v1.ScopedModelOverrides, error) {
	var scopes []*v1.ScopedModelOverrides
	for _, key := range [][2]string{{"project", project}, {"repository", repo}, {"service", s.options.ServiceID}} {
		if key[1] == "" {
			continue
		}
		record, err := s.readScope(ctx, q, key[0], key[1])
		if err != nil {
			return nil, err
		}
		if record.ContextPolicy != nil {
			scopes = append(scopes, record)
		}
	}
	return scopes, nil
}
