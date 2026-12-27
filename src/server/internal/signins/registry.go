package signins

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"unicode"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	acpregistry "github.com/qnlbnsl/lgtm-studio/third_party/acp_registry"
)

var errRegistry = errors.New("The ACP registry could not be loaded.")

var releaseAgents = sync.OnceValues(func() ([]*webv1.RegistryAgent, error) {
	var index struct {
		Agents []struct{ ID, Name, Version string }
	}
	if json.Unmarshal([]byte(acpregistry.Snapshot()), &index) != nil || len(index.Agents) == 0 {
		return nil, errRegistry
	}
	agents := make([]*webv1.RegistryAgent, 0, len(index.Agents))
	seen := make(map[string]bool, len(index.Agents))
	for _, a := range index.Agents {
		if !registryhome.ValidID(a.ID) || seen[a.ID] || a.Name == "" || len(a.Name) > 256 || a.Version == "" || len(a.Version) > 128 || strings.IndexFunc(a.Name+a.Version, unicode.IsControl) >= 0 {
			return nil, errRegistry
		}
		seen[a.ID] = true
		if a.ID == "opencode" || a.ID == "opencode-v2" {
			continue
		}
		agents = append(agents, &webv1.RegistryAgent{Id: a.ID, Name: a.Name, Version: a.Version})
	}
	return agents, nil
})

func (s *Service) ListRegistryAgents(ctx context.Context, _ *connect.Request[webv1.ListRegistryAgentsRequest]) (*connect.Response[webv1.ListRegistryAgentsResponse], error) {
	agents, err := releaseAgents()
	if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, errRegistry)
	}
	return connect.NewResponse(&webv1.ListRegistryAgentsResponse{Agents: agents}), nil
}
