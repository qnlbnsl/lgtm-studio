package signins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const registryIndex = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"
const maxRegistryIndex = 4 << 20

var errRegistry = errors.New("The ACP registry could not be loaded.")

type registryIndexCache struct {
	mu      sync.Mutex
	agents  []*webv1.RegistryAgent
	checked time.Time
	loading chan struct{}
}

func readRegistryIndex(ctx context.Context, address string) ([]*webv1.RegistryAgent, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errRegistry
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, errRegistry
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errRegistry
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRegistryIndex+1))
	if err != nil || len(raw) > maxRegistryIndex {
		return nil, errRegistry
	}
	var index struct {
		Agents []struct{ ID, Name, Version string }
	}
	if json.Unmarshal(raw, &index) != nil || len(index.Agents) == 0 {
		return nil, errRegistry
	}
	agents := make([]*webv1.RegistryAgent, 0, len(index.Agents))
	seen := make(map[string]bool, len(index.Agents))
	for _, a := range index.Agents {
		if !registryhome.ValidID(a.ID) || seen[a.ID] || a.Name == "" || len(a.Name) > 256 || a.Version == "" || len(a.Version) > 128 || strings.IndexFunc(a.Name+a.Version, unicode.IsControl) >= 0 {
			return nil, errRegistry
		}
		seen[a.ID] = true
		agents = append(agents, &webv1.RegistryAgent{Id: a.ID, Name: a.Name, Version: a.Version})
	}
	return agents, nil
}

func (cache *registryIndexCache) list(ctx context.Context) ([]*webv1.RegistryAgent, error) {
	for {
		cache.mu.Lock()
		if time.Since(cache.checked) < time.Hour && len(cache.agents) > 0 {
			agents := cache.agents
			cache.mu.Unlock()
			return agents, nil
		}
		if done := cache.loading; done != nil {
			cache.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-done:
				continue
			}
		}
		cache.loading = make(chan struct{})
		cache.mu.Unlock()
		agents, err := readRegistryIndex(ctx, registryIndex)
		cache.mu.Lock()
		if err == nil {
			cache.checked = time.Now()
			cache.agents = agents
		} else if len(cache.agents) > 0 {
			agents, err = cache.agents, nil
		}
		close(cache.loading)
		cache.loading = nil
		cache.mu.Unlock()
		return agents, err
	}
}

func (s *Service) ListRegistryAgents(ctx context.Context, _ *connect.Request[webv1.ListRegistryAgentsRequest]) (*connect.Response[webv1.ListRegistryAgentsResponse], error) {
	agents, err := s.catalogue.list(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, errRegistry)
	}
	return connect.NewResponse(&webv1.ListRegistryAgentsResponse{Agents: agents}), nil
}
