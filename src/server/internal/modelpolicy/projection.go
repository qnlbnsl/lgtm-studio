package modelpolicy

import (
	"context"
	"slices"
	"strings"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

// View reads local policy and all dependencies in the caller's snapshot. It performs no writes.
func (s *Service) View(ctx context.Context, q Querier, r *v1.WatchModelDefaultsRequest) (*v1.ResolvedModelDefaults, error) {
	scopes, inv, project, repository, err := s.load(ctx, q, r.GetScope(), false)
	if err != nil {
		return nil, err
	}
	writeSources := sources(scopes, inv, s.list.ListVersion)
	if r.GetPreviewProjectId() != "" {
		kind, _ := scopeKind(r.Scope)
		if kind != "repository" {
			return nil, invalid
		}
		var repo string
		if err = q.QueryRow(ctx, `SELECT repository_id FROM projects WHERE id=$1`, r.GetPreviewProjectId()).Scan(&repo); err != nil {
			return nil, missing
		}
		if repo != repository {
			return nil, invalid
		}
		if _, err = s.authorize(ctx, q, scopePB("project", r.GetPreviewProjectId()), false); err != nil {
			return nil, err
		}
		project = r.GetPreviewProjectId()
		p, err := s.readScope(ctx, q, "project", project)
		if err != nil {
			return nil, err
		}
		scopes = append([]*v1.ScopedModelOverrides{p}, scopes...)
	}
	out := &v1.ResolvedModelDefaults{Scope: proto.CloneOf(r.Scope), Sources: writeSources, SignedInHarnesses: inv.SignedInHarnesses, PreviewProjectId: r.GetPreviewProjectId()}
	previewSources := sources(scopes, inv, s.list.ListVersion)
	for _, v := range scopes {
		if proto.Equal(v.Scope, r.Scope) {
			out.Local = v
		} else {
			out.Inherited = append(out.Inherited, v)
		}
	}
	req := md.Request{ServiceID: s.options.ServiceID, ProjectID: project, RepositoryID: repository, UseConfiguredRunModes: true, Inventory: inv.Placements, InventoryRevision: inv.Revision, TargetMachine: r.GetTargetMachineId(), TargetSignIn: r.GetSignInId()}
	for _, v := range scopes {
		req.Scopes = append(req.Scopes, scope(v))
	}
	// Previews follow the preferred account on each machine unless an account was selected.
	if req.TargetSignIn == "" {
		req.Inventory = preferredPlacements(req.Inventory)
	}
	out.ModelNames = advertisedNames(req)
	if kind, _ := scopeKind(r.Scope); kind == "service" {
		out.TeamModels = s.teamOptions(inv)
	}
	seen := map[string]bool{}
	for _, k := range md.Keys() {
		req.Key = k
		for _, h := range inv.SignedInHarnesses {
			c := s.catalog().GuideCell(h, k)
			cell := &v1.ModelGuideCell{Harness: h, Key: keyPB(k), Status: v1.ModelGuideStatus_MODEL_GUIDE_STATUS_NOT_EVALUATED}
			if c != nil {
				cell.Status = v1.ModelGuideStatus(v1.ModelGuideStatus_value["MODEL_GUIDE_STATUS_"+upper(c.Status)])
				cell.EvidenceIds = c.Evidence
				cell.Limitation = c.Limitation
				if c.Best != nil {
					cell.Best = rungPB(*c.Best)
				}
			}
			out.Guide = append(out.Guide, cell)
		}
		if k.Kind == md.Reviewer {
			req.ReviewedSubjectID = "preview"
		}
		result, err := s.catalog().Resolve(req)
		if err != nil {
			return nil, invalid
		}
		resolution := resolutionPB(result, req, previewSources)
		resolution.RequiredCapabilities = capabilitiesPB(req)
		out.Previews = append(out.Previews, &v1.ModelLaunchPreview{Key: keyPB(k), Resolution: resolution, EditorChoices: s.editorChoices(req, inv.SignedInHarnesses)})
		for _, g := range s.catalog().GroupDefaults {
			if slotMatchesKey(g, k) {
				id := slotID(g)
				if !seen[id] {
					seed, _, err := s.catalog().Prefill(req)
					if err != nil {
						return nil, err
					}
					g.Ladder = seed
					out.SuggestedUpdates = append(out.SuggestedUpdates, slotPB(g))
					seen[id] = true
				}
				break
			}
		}
	}
	return out, nil
}
func upper(s string) string { return strings.ToUpper(s) }
func preferredPlacements(ps []md.Placement) []md.Placement {
	out := slices.Clone(ps)
	best := map[string]md.Placement{}
	for _, p := range ps {
		k := p.MachineID + "/" + p.Harness
		if b, ok := best[k]; !ok || p.Priority < b.Priority {
			best[k] = p
		}
	}
	return slices.DeleteFunc(out, func(p md.Placement) bool { return best[p.MachineID+"/"+p.Harness].SignInID != p.SignInID })
}
func slotID(s md.Slot) string {
	return string(s.Group) + "/" + string(s.Area) + "/" + string(s.Complexity)
}
func slotMatchesKey(s md.Slot, k md.Key) bool {
	a := k.Area
	if k.Group() == md.Leads || k.Group() == md.TestWriters || k.Group() == md.Reviewers {
		a = md.Any
	}
	return s.Group == k.Group() && s.Area == a && s.Complexity == k.Complexity
}

// A service view can cover several machines. If the labels disagree, use
// the stable policy name until the user narrows the view to a machine.
func advertisedNames(req md.Request) []*v1.AdvertisedModelName {
	type key struct{ harness, model string }
	labels := make(map[key]string)
	var order []key
	for _, p := range req.Inventory {
		if !p.SignedIn || !p.Authorized || p.Blocked ||
			req.TargetMachine != "" && p.MachineID != req.TargetMachine ||
			req.TargetSignIn != "" && p.SignInID != req.TargetSignIn {
			continue
		}
		for _, m := range p.Models {
			if m.Label == "" {
				continue
			}
			k := key{p.Harness, m.ModelID}
			if old, ok := labels[k]; !ok {
				order = append(order, k)
				labels[k] = m.Label
			} else if old != m.Label {
				labels[k] = ""
			}
		}
	}
	var out []*v1.AdvertisedModelName
	for _, k := range order {
		if label := labels[k]; label != "" {
			out = append(out, &v1.AdvertisedModelName{Harness: k.harness, ModelId: k.model, Label: label})
		}
	}
	return out
}
