package modelpolicy

import (
	"context"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"time"
)

// InitializeProject validates authenticated initial policy in the project-creation transaction.
func (s *Service) InitializeProject(ctx context.Context, tx *store.Tx, project string, policy *v1.ScopedModelOverrides, harness string, model, effortID *string) error {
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
		canonical, vendor := "", ""
		for _, h := range s.list.HarnessModels {
			if h.Harness == harness && h.ModelID == *model {
				canonical = h.Canonical
				for _, m := range s.list.Models {
					if m.Canonical == canonical {
						vendor = m.Vendor
					}
				}
			}
		}
		if canonical == "" {
			return invalid
		}
		next.GroupSlots = append(next.GroupSlots, &v1.ModelGroupSlot{Group: v1.ModelDefaultGroup_MODEL_DEFAULT_GROUP_LEADS, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_ANY, Complexity: v1.ModelComplexity_MODEL_COMPLEXITY_NONE, Ladder: &v1.ModelLadder{Rungs: []*v1.ModelLadderRung{{RungId: "initial-lead", Selection: &v1.ModelSelection{Harness: harness, ModelId: *model, CanonicalModel: canonical, Vendor: vendor, Effort: effort(e), EffortId: e, LaunchTier: v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}}}}})
	}
	if md.ValidateScope(scope(next)) != nil {
		return invalid
	}
	request, _, err := s.request(ctx, tx, md.Request{ProjectID: project, RunMode: "acp"})
	if err != nil {
		return err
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
