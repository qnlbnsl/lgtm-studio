package settings

import (
	"context"
	"slices"
	"strings"
	"time"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// firstRunModels translates the current website's completion write into Small jobs.
// The caller holds the settings row lock and saves completion in this transaction.
func firstRunModels(ctx context.Context, tx *store.Tx, next *v1.ServiceSettings) error {
	list, err := selection.ShippedModelList()
	if err != nil {
		return err
	}
	var at time.Time
	if err := tx.QueryRow(ctx, `SELECT transaction_timestamp()`).Scan(&at); err != nil {
		return err
	}
	chosen := next.GitMessages
	canonical := chosen.ModelId
	var vendor string
	for _, model := range list.HarnessModels {
		if model.Harness == chosen.Harness && model.ModelID == chosen.ModelId {
			canonical = model.Canonical
			break
		}
	}
	for _, model := range list.Models {
		if model.Canonical == canonical {
			vendor = model.Vendor
			break
		}
	}
	// Omitted effort stays omitted for today's generator. The policy screen can request
	// a valid effort later, without guessing a different launch choice here.
	effort := v1.ModelEffort(v1.ModelEffort_value["MODEL_EFFORT_"+strings.ToUpper(chosen.GetEffortId())])
	ladder := &v1.ModelLadder{Revision: next.Revision + 1, Origin: v1.ModelOrigin_MODEL_ORIGIN_USER_EDIT,
		SourceListVersion: list.ListVersion, AuthorUserId: "owner", SavedAt: timestamppb.New(at),
		Rungs: []*v1.ModelLadderRung{{RungId: "first-run-git", Origin: v1.ModelOrigin_MODEL_ORIGIN_USER_EDIT,
			Selection: &v1.ModelSelection{Harness: chosen.Harness, ModelId: chosen.ModelId, CanonicalModel: canonical, Vendor: vendor,
				EffortId: chosen.GetEffortId(), Effort: effort, LaunchTier: v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}}}}
	if next.ModelDefaults == nil {
		next.ModelDefaults = &v1.ModelDefaults{}
	}
	next.ModelDefaults.GroupSlots = slices.DeleteFunc(next.ModelDefaults.GroupSlots, func(g *v1.ModelGroupSlot) bool { return g.Group == v1.ModelDefaultGroup_MODEL_DEFAULT_GROUP_SMALL_JOBS })
	next.ModelDefaults.GroupSlots = append(next.ModelDefaults.GroupSlots, &v1.ModelGroupSlot{Group: v1.ModelDefaultGroup_MODEL_DEFAULT_GROUP_SMALL_JOBS,
		WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_NONE, Complexity: v1.ModelComplexity_MODEL_COMPLEXITY_NONE, Ladder: ladder})
	policy := &v1.ScopedModelOverrides{Scope: &v1.ModelDefaultsScope{Target: &v1.ModelDefaultsScope_ServiceId{ServiceId: "service"}},
		Revision: next.Revision + 1, GroupSlots: next.ModelDefaults.GroupSlots, WorkOverrides: next.ModelDefaults.WorkOverrides,
		SourceListVersion: list.ListVersion, AuthorUserId: "owner", SavedAt: timestamppb.New(at)}
	data, err := proto.Marshal(policy)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO model_policy_edits(scope_kind,scope_id,revision,author_user_id,list_version,policy) VALUES('service','service',$1,'owner',$2,$3)`, policy.Revision, list.ListVersion, data); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "model_defaults", Key: "service:service", Change: store.Saved})
}
