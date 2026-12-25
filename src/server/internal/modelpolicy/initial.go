package modelpolicy

import (
	"cmp"
	"context"
	"slices"
	"time"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// InitializeProject validates authenticated initial policy in the project-creation transaction.
func (s *Service) InitializeProject(ctx context.Context, tx *store.Tx, project, machine string, msg *v1.CreateProjectRequest) error {
	policy, harness, model, effortID := msg.ModelOverrides, msg.Harness, msg.ModelId, msg.EffortId
	if policy == nil && model == nil && effortID == nil {
		return nil
	}
	target := scopePB("project", project)
	actor, err := s.authorize(ctx, tx, target, true)
	if err != nil {
		return err
	}
	if err = Lock(ctx, tx); err != nil {
		return err
	}
	if err = s.lockInventory(ctx, tx); err != nil {
		return err
	}
	request, _, err := s.request(ctx, tx, md.Request{ProjectID: project, RunMode: "acp"})
	if err != nil {
		return err
	}
	next := proto.CloneOf(policy)
	if next == nil {
		next = &v1.ScopedModelOverrides{}
	}
	next.Scope = target
	if model != nil || effortID != nil {
		if model == nil {
			return invalid
		}
		e := "medium"
		if effortID != nil {
			e = *effortID
		}
		modelID := pickerModelID(request.Inventory, machine, msg.GetSignInId(), harness, *model)
		canonical, vendor := "", ""
		for _, h := range s.catalog().HarnessModels {
			if h.Harness == harness && h.ModelID == modelID {
				canonical = h.Canonical
				if effortID == nil && slices.Equal(h.Efforts, []string{"fixed"}) {
					e = "fixed"
				}
				for _, m := range s.catalog().Models {
					if m.Canonical == canonical {
						vendor = m.Vendor
					}
				}
			}
		}
		if canonical == "" {
			return invalid
		}
		next.GroupSlots = append(next.GroupSlots, &v1.ModelGroupSlot{Group: v1.ModelDefaultGroup_MODEL_DEFAULT_GROUP_LEADS, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_ANY, Complexity: v1.ModelComplexity_MODEL_COMPLEXITY_NONE, Ladder: &v1.ModelLadder{Rungs: []*v1.ModelLadderRung{{RungId: "initial-lead", Selection: &v1.ModelSelection{Harness: harness, ModelId: modelID, CanonicalModel: canonical, Vendor: vendor, Effort: effort(e), EffortId: e, LaunchTier: v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}}}}})
	}
	if md.ValidateScope(scope(next)) != nil {
		return invalid
	}
	current := &v1.ScopedModelOverrides{Scope: target}
	for _, g := range next.GroupSlots {
		request.Key = slotWorkKey(slot(g))
		if err = s.validateEditedLadder(request, g.Ladder, current, slot(g), nil); err != nil {
			return err
		}
	}
	for _, w := range next.WorkOverrides {
		request.Key = workKey(w.Key)
		if err = s.validateEditedLadder(request, w.Ladder, current, md.Slot{}, w.Key); err != nil {
			return err
		}
	}
	var now time.Time
	if err = tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&now); err != nil {
		return err
	}
	next.Revision = 1
	next.AuthorUserId = actor
	next.SavedAt = timestamppb.New(now)
	next.SourceListVersion = s.list.ListVersion
	stamp := func(l *v1.ModelLadder) {
		if l != nil {
			l.Revision = 1
			l.AuthorUserId = actor
			l.SavedAt = next.SavedAt
			l.Origin = v1.ModelOrigin_MODEL_ORIGIN_USER_EDIT
			l.SourceListVersion = s.list.ListVersion
		}
	}
	for _, g := range next.GroupSlots {
		stamp(g.Ladder)
	}
	for _, w := range next.WorkOverrides {
		stamp(w.Ladder)
	}
	return s.saveScope(ctx, tx, next, "", nil)
}

// The picker sends the adapter's identifier. Only the target account's verified
// inventory may translate it. Exact identifiers still pass through the same
// policy, effort and placement checks as saved settings.
func pickerModelID(inventory []md.Placement, machine, account, harness, id string) string {
	if id == "" {
		return ""
	}
	var resolved string
	for _, p := range inventory {
		if p.MachineID != machine || p.Harness != harness || account != "" && p.SignInID != account ||
			!p.EligibleMachine || !p.Authorized || !p.SignedIn || p.Blocked {
			continue
		}
		for _, m := range p.Models {
			if m.AdvertisedAlias != id {
				continue
			}
			if resolved != "" && resolved != m.ModelID {
				return ""
			}
			resolved = m.ModelID
		}
	}
	if resolved == "" {
		return id
	}
	return resolved
}

// GovernedOption reports whether this exact pair can serve as a catalog lead.
// Failed checks on a catalog pair must never retry as a manual choice.
func (s *Service) GovernedOption(harness, version, model, effort string) bool {
	approved, ok := s.list.AdvertisedIdentity(harness, version, model)
	return ok && !approved.RequiresInteractive && slices.Contains(approved.Tags, md.Coordinates) && slices.Contains(approved.Efforts, effort)
}

// OfferedOption returns the name under which an account offers a model of the catalog. A saved choice
// names the catalog's model, and the adapter of the account can know the same model by a short name
// only. A start without a launch policy sends the name to the adapter as it is, so it needs the
// account's own name. A model that the account offers by the same name, and one that it does not
// offer, keep their name, so that the check of the choice decides about them.
func (s *Service) OfferedOption(harness string, description *v1.HarnessDescription, model string) string {
	offered := ""
	for _, m := range description.GetModels() {
		if m.GetId() == model {
			return model
		}
		if known, ok := s.catalog().AdvertisedIdentity(harness, description.GetAdapterVersion(), m.GetId()); offered == "" && ok && known.ModelID == model {
			offered = m.GetId()
		}
	}
	return cmp.Or(offered, model)
}
