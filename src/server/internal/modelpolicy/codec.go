// Package modelpolicy stores scoped preferences and supplies the server's model projections.
// Existing process paths remain independent until policy enforcement is integrated.
package modelpolicy

import (
	"strings"
	"time"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func enumWord(s, prefix string) string { return strings.ToLower(strings.TrimPrefix(s, prefix)) }
func area(s v1.ModelWorkArea) md.Area {
	return md.Area(strings.ReplaceAll(enumWord(s.String(), "MODEL_WORK_AREA_"), "_", "-"))
}
func complexity(s v1.ModelComplexity) md.Complexity {
	return md.Complexity(enumWord(s.String(), "MODEL_COMPLEXITY_"))
}
func workKey(k *v1.ModelWorkKey) md.Key {
	return md.Key{Kind: md.Kind(enumWord(k.GetWorkKind().String(), "MODEL_WORK_KIND_")), Area: area(k.GetWorkArea()), Complexity: complexity(k.GetComplexity())}
}
func keyPB(k md.Key) *v1.ModelWorkKey {
	return &v1.ModelWorkKey{WorkKind: v1.ModelWorkKind(v1.ModelWorkKind_value["MODEL_WORK_KIND_"+strings.ToUpper(string(k.Kind))]), WorkArea: v1.ModelWorkArea(v1.ModelWorkArea_value["MODEL_WORK_AREA_"+strings.ToUpper(strings.ReplaceAll(string(k.Area), "-", "_"))]), Complexity: v1.ModelComplexity(v1.ModelComplexity_value["MODEL_COMPLEXITY_"+strings.ToUpper(string(k.Complexity))])}
}
func effort(s string) v1.ModelEffort {
	return v1.ModelEffort(v1.ModelEffort_value["MODEL_EFFORT_"+strings.ToUpper(s)])
}
func origin(s string) v1.ModelOrigin {
	return v1.ModelOrigin(v1.ModelOrigin_value["MODEL_ORIGIN_"+strings.ToUpper(s)])
}
func rung(r *v1.ModelLadderRung) md.Rung {
	s := r.GetSelection()
	return md.Rung{ID: r.GetRungId(), Harness: s.GetHarness(), ModelID: s.GetModelId(), Canonical: s.GetCanonicalModel(), Effort: s.GetEffortId(), Tier: enumWord(s.GetLaunchTier().String(), "MODEL_LAUNCH_TIER_"), Evidence: r.GetEvidenceIds(), Origin: enumWord(r.GetOrigin().String(), "MODEL_ORIGIN_"), Provisional: r.GetProvisional()}
}
func selectionPB(r md.Rung, vendor string) *v1.ModelSelection {
	return &v1.ModelSelection{Harness: r.Harness, ModelId: r.ModelID, CanonicalModel: r.Canonical, Effort: effort(r.Effort), EffortId: r.Effort, LaunchTier: v1.ModelLaunchTier(v1.ModelLaunchTier_value["MODEL_LAUNCH_TIER_"+strings.ToUpper(r.Tier)]), Vendor: vendor}
}
func rungPB(r md.Rung) *v1.ModelLadderRung {
	return &v1.ModelLadderRung{RungId: r.ID, Selection: selectionPB(r, ""), EvidenceIds: r.Evidence, Origin: origin(r.Origin), Provisional: r.Provisional}
}
func ladder(l *v1.ModelLadder) md.Ladder {
	out := md.Ladder{Revision: l.GetRevision(), Origin: enumWord(l.GetOrigin().String(), "MODEL_ORIGIN_"), ListVersion: l.GetSourceListVersion(), SnapshotID: l.GetSignInSnapshotId(), Author: l.GetAuthorUserId()}
	if l.GetSavedAt() != nil {
		out.SavedAt = l.GetSavedAt().AsTime().Format(time.RFC3339Nano)
	}
	for _, rule := range l.GetTestCounterparts() {
		out.TestCounterparts = append(out.TestCounterparts, md.TestCounterpart{Builder: rule.GetBuilderCanonicalModel(), Effort: rule.GetBuilderEffortId(), TestRungID: rule.GetTestRungId()})
	}
	for _, r := range l.GetRungs() {
		out.Rungs = append(out.Rungs, rung(r))
	}
	return out
}
func ladderPB(l md.Ladder) *v1.ModelLadder {
	out := &v1.ModelLadder{Revision: l.Revision, Origin: origin(l.Origin), SourceListVersion: l.ListVersion, SignInSnapshotId: l.SnapshotID, AuthorUserId: l.Author}
	if at, err := time.Parse(time.RFC3339Nano, l.SavedAt); err == nil {
		out.SavedAt = timestamppb.New(at)
	}
	for _, rule := range l.TestCounterparts {
		out.TestCounterparts = append(out.TestCounterparts, &v1.ModelTestCounterpart{BuilderCanonicalModel: rule.Builder, BuilderEffortId: rule.Effort, TestRungId: rule.TestRungID})
	}
	for _, r := range l.Rungs {
		out.Rungs = append(out.Rungs, rungPB(r))
	}
	return out
}
func slot(s *v1.ModelGroupSlot) md.Slot {
	return md.Slot{Group: md.Group(enumWord(s.GetGroup().String(), "MODEL_DEFAULT_GROUP_")), Area: area(s.GetWorkArea()), Complexity: complexity(s.GetComplexity()), Ladder: ladder(s.GetLadder())}
}
func slotPB(s md.Slot) *v1.ModelGroupSlot {
	k := keyPB(md.Key{Area: s.Area, Complexity: s.Complexity})
	return &v1.ModelGroupSlot{Group: v1.ModelDefaultGroup(v1.ModelDefaultGroup_value["MODEL_DEFAULT_GROUP_"+strings.ToUpper(string(s.Group))]), WorkArea: k.WorkArea, Complexity: k.Complexity, Ladder: ladderPB(s.Ladder)}
}
func scopeKind(s *v1.ModelDefaultsScope) (string, string) {
	switch t := s.GetTarget().(type) {
	case *v1.ModelDefaultsScope_ServiceId:
		return "service", t.ServiceId
	case *v1.ModelDefaultsScope_ProjectId:
		return "project", t.ProjectId
	case *v1.ModelDefaultsScope_RepositoryId:
		return "repository", t.RepositoryId
	}
	return "", ""
}
func scopePB(kind, id string) *v1.ModelDefaultsScope {
	s := &v1.ModelDefaultsScope{}
	switch kind {
	case "service":
		s.Target = &v1.ModelDefaultsScope_ServiceId{ServiceId: id}
	case "project":
		s.Target = &v1.ModelDefaultsScope_ProjectId{ProjectId: id}
	case "repository":
		s.Target = &v1.ModelDefaultsScope_RepositoryId{RepositoryId: id}
	}
	return s
}
func scope(s *v1.ScopedModelOverrides) md.Scope {
	kind, id := scopeKind(s.GetScope())
	out := md.Scope{Kind: kind, ID: id, Revision: s.GetRevision()}
	for _, g := range s.GetGroupSlots() {
		out.Groups = append(out.Groups, slot(g))
	}
	for _, w := range s.GetWorkOverrides() {
		out.Work = append(out.Work, md.WorkOverride{Key: workKey(w.GetKey()), Ladder: ladder(w.GetLadder())})
	}
	return out
}
func sourcePB(s md.Source) *v1.ModelLadderSource {
	out := &v1.ModelLadderSource{ScopeRevision: s.Revision, LadderRevision: s.LadderRevision}
	if s.Kind != "shipped" {
		out.Scope = scopePB(s.Kind, s.ID)
	}
	if s.WorkOverride != nil {
		out.WorkOverrideKey = keyPB(*s.WorkOverride)
	}
	if s.Group != nil {
		out.GroupSlot = slotPB(*s.Group)
		out.GroupSlot.Ladder = nil
	}
	return out
}
func placementPB(p md.Placement) *v1.ModelPlacement {
	return &v1.ModelPlacement{MachineId: p.MachineID, SignInId: p.SignInID, CredentialRevision: p.CredentialRevision, RunMode: p.RunMode, InventoryRevision: p.InventoryRevision}
}
func rejectionCode(s string) v1.ModelRejectionCode {
	if s == "unknown_alias_mapping" {
		return v1.ModelRejectionCode_MODEL_REJECTION_CODE_UNKNOWN_IDENTITY
	}
	return v1.ModelRejectionCode(v1.ModelRejectionCode_value["MODEL_REJECTION_CODE_"+strings.ToUpper(s)])
}
func rejectionsPB(rs []md.Rejection) []*v1.ModelRungRejection {
	var out []*v1.ModelRungRejection
	for _, r := range rs {
		p := &v1.ModelRungRejection{RungId: r.RungID, Rank: uint32(r.Rank), MachineId: r.MachineID, SignInId: r.SignInID, Code: rejectionCode(r.Code)}
		if r.Code == "unknown_alias_mapping" {
			p.Detail = "An advertised model alias has no verified identity mapping for this adapter version. Refresh the supported adapter description or use an exact approved model identifier."
		}
		for _, c := range r.AdditionalCodes {
			p.AdditionalCodes = append(p.AdditionalCodes, rejectionCode(c))
		}
		out = append(out, p)
	}
	return out
}
func resolutionPB(r md.Result, req md.Request, sources *v1.ModelSourceRevisions) *v1.ModelResolution {
	out := &v1.ModelResolution{Key: keyPB(r.Key), ProjectId: req.ProjectID, RepositoryId: req.RepositoryID, Sources: sources, Failure: rejectionCode(r.Failure), Rejections: rejectionsPB(r.Rejections), UnavailableShippedSuggestions: rejectionsPB(r.UnavailableSuggestions)}
	for _, c := range req.Required {
		out.RequiredCapabilities = append(out.RequiredCapabilities, v1.ModelCapability(v1.ModelCapability_value["MODEL_CAPABILITY_"+strings.ToUpper(string(c))]))
	}
	if s := r.Selection; s != nil {
		out.Selection = selectionPB(s.Rung, s.Vendor)
		out.LocalOnly = s.Rung.Harness == "opencode"
		out.WinningSource = sourcePB(s.Source)
		out.RungId = s.Rung.ID
		out.RungRank = uint32(s.Rank)
		out.Placement = placementPB(s.Placement)
		out.Origin = origin(s.Rung.Origin)
		out.ApprovedPolicyRevision = s.PolicyRevision
	}
	for _, f := range r.Fallbacks {
		p := &v1.ModelScopeFallback{Source: sourcePB(f.Source), Rejections: rejectionsPB(f.Rejections)}
		if f.Replacement != nil {
			s := f.Replacement
			p.Replacement = &v1.ModelReplacement{Source: sourcePB(s.Source), RungId: s.Rung.ID, Selection: selectionPB(s.Rung, s.Vendor), Placement: placementPB(s.Placement)}
		}
		out.ScopeFallbacks = append(out.ScopeFallbacks, p)
	}
	return out
}
