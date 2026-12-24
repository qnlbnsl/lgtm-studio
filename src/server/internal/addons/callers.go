package addons

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var tools = []struct{ name, permission, description string }{
	{"list_projects", "projects.read", "List the projects visible to this caller."},
	{"list_agents", "agents.read", "List agent names and states, optionally filtered by project ID."},
}

// mcpService describes a service of the server that the owner can turn off. It is not an add-on, so
// its manifest names no place to run.
func mcpService() *web.Addon {
	m := &web.Manifest{Schema: 1, Id: "studio-mcp", Name: "Studio MCP server", By: "LGTM Studio", Kind: "control", Version: "1.0.0", Studio: ">=0.1.0", Line: "Let approved tools read project names and agent status."}
	c := &web.ServiceContribution{Id: "studio", Type: "mcp"}
	for _, t := range tools {
		c.Tools = append(c.Tools, t.name)
		m.May = append(m.May, t.permission)
	}
	m.Provides = &web.AddonContributions{Services: []*web.ServiceContribution{c}}
	return &web.Addon{Id: m.Id, Manifest: m, Shipped: true, Listed: true, Installed: &web.Installation{Origin: "shipped", SourceLabel: "Ships with Studio", Desired: "on", Version: m.Version, RunsOn: &web.AddonLocation{Where: "server"}}}
}
func (c caller) public() *web.McpCaller {
	p := &web.McpCaller{Id: c.ID, Name: c.Name, Permissions: c.Permissions, ProjectIds: c.Projects, Created: timestamppb.New(c.Created)}
	if !c.LastUsed.IsZero() {
		p.LastUsed = timestamppb.New(c.LastUsed)
	}
	return p
}
func (s *Service) ListMcpCallers(ctx context.Context, _ *connect.Request[web.ListMcpCallersRequest]) (*connect.Response[web.ListMcpCallersResponse], error) {
	d, err := s.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	out := &web.ListMcpCallersResponse{}
	for _, c := range d.Callers {
		out.Callers = append(out.Callers, c.public())
	}
	return connect.NewResponse(out), nil
}
func (s *Service) CreateMcpCaller(ctx context.Context, r *connect.Request[web.CreateMcpCallerRequest]) (*connect.Response[web.CreateMcpCallerResponse], error) {
	name := strings.TrimSpace(r.Msg.Name)
	if name == "" || len(name) > 120 || strings.ContainsFunc(name, unicode.IsControl) || len(r.Msg.Permissions) == 0 || len(r.Msg.Permissions) > len(tools) || len(r.Msg.ProjectIds) > 128 {
		return nil, bad("Choose a caller name, permissions and project scope.")
	}
	for _, id := range r.Msg.ProjectIds {
		if strings.TrimSpace(id) == "" || len(id) > 128 {
			return nil, bad("Check the selected projects.")
		}
	}
	token := "lgtm_mcp_" + randomID()
	c := caller{ID: randomID(), Name: name, Hash: hash([]byte(token)), Permissions: r.Msg.Permissions, Projects: r.Msg.ProjectIds, Created: timestamppb.Now().AsTime()}
	err := s.change(ctx, func(d *state) error {
		if len(d.Callers) >= 128 {
			return refused("Revoke an unused caller first.")
		}
		for i, p := range c.Permissions {
			if !slices.Contains(d.find("studio-mcp").Manifest.May, p) || slices.Contains(c.Permissions[:i], p) {
				return bad("Choose supported permissions.")
			}
		}
		d.Callers = append(d.Callers, c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&web.CreateMcpCallerResponse{Caller: c.public(), Token: token}), nil
}
func (s *Service) RevokeMcpCaller(ctx context.Context, r *connect.Request[web.RevokeMcpCallerRequest]) (*connect.Response[web.RevokeMcpCallerResponse], error) {
	err := s.change(ctx, func(d *state) error {
		d.Callers = slices.DeleteFunc(d.Callers, func(c caller) bool { return c.ID == r.Msg.Id })
		return nil
	})
	return connect.NewResponse(&web.RevokeMcpCallerResponse{}), err
}
