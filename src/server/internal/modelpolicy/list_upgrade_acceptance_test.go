package modelpolicy

import (
	"context"
	"errors"
	"slices"
	"testing"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestStaleInventoryReturnsFreshContractProjectionWithoutWrites(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	before := view(t, s, projectScope())
	load := s.options.Inventory
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		inv, err := load(ctx, q)
		inv.Revision = "new-inventory"
		return inv, err
	}
	req := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: projectScope(), PreviewSources: before.Sources, Edits: []*v1.ModelDefaultsEdit{emptyLead()}})
	req.Header().Set(store.RequestKeyHeader, "stale-contract")
	_, err := s.SetModelDefaults(t.Context(), req)
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("Expected an inventory conflict, got %v", err)
	}
	var fresh *v1.ResolvedModelDefaults
	for _, detail := range ce.Details() {
		value, err := detail.Value()
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := value.(*v1.ResolvedModelDefaults); ok {
			fresh = v
		}
	}
	if fresh == nil || fresh.Sources.InventoryRevision != "new-inventory" || !proto.Equal(fresh.Local, before.Local) || len(fresh.Previews[0].EditorChoices) == 0 {
		t.Fatal("The conflict lost its fresh evidence, unchanged policy or editor permissions")
	}
}

func TestEmptyBuilderGroupSaveKeepsBoundedReplayReceipt(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	editorInventory(t, s)
	var edits []*v1.ModelDefaultsEdit
	for _, slot := range view(t, s, serviceScope()).SuggestedUpdates {
		edits = append(edits, &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_GroupSlot{GroupSlot: slot}})
	}
	save(t, s, "service-all-slots", serviceScope(), edits...)
	edits = nil
	for _, slot := range view(t, s, projectScope()).SuggestedUpdates {
		if slot.Group == v1.ModelDefaultGroup_MODEL_DEFAULT_GROUP_BUILDERS {
			slot.Ladder = &v1.ModelLadder{}
			edits = append(edits, &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_GroupSlot{GroupSlot: slot}})
		}
	}
	before := view(t, s, projectScope())
	req := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: projectScope(), BaseRevision: before.Local.Revision, PreviewSources: before.Sources, Edits: edits})
	req.Header().Set(store.RequestKeyHeader, "empty-builder-slots")
	first, err := s.SetModelDefaults(t.Context(), req)
	if err != nil {
		t.Fatalf("A valid empty Builders group could not save: %v", err)
	}
	again, err := s.SetModelDefaults(t.Context(), req)
	if err != nil || !proto.Equal(first.Msg, again.Msg) {
		t.Fatalf("The bounded receipt changed on replay: %v", err)
	}
	if proto.Size(first.Msg) > 65536 {
		t.Fatal("The save receipt exceeded its budget")
	}
	full := view(t, s, projectScope())
	if len(full.Local.GroupSlots) != 27 || len(full.Previews) != 64 || len(full.Guide) == 0 {
		t.Fatal("The complete projection lost its saved slots or display data")
	}
}

func TestListUpgradeChangesGuideBeforeSelectiveDefaultsAcceptance(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	editorInventory(t, s)
	before := view(t, s, serviceScope())
	leads := proto.CloneOf(before.SuggestedUpdates[0])
	key := keyPB(md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone})
	work := &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_WorkOverride{WorkOverride: &v1.ModelWorkOverride{Key: key, Ladder: proto.CloneOf(leads.Ladder)}}}
	saved := save(t, s, "save-before-upgrade", serviceScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_GroupSlot{GroupSlot: leads}}, work)
	immutable := proto.CloneOf(saved.Local)

	// A reviewed release changes evaluation and its ranked seed independently.
	s.list.ListVersion = "acceptance-next-release"
	for i := range s.list.Guide {
		c := &s.list.Guide[i]
		if c.Harness == "claude" && c.Key == (md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}) {
			c.Best.Effort = "medium"
		}
	}
	for i := range s.list.GroupDefaults {
		g := &s.list.GroupDefaults[i]
		if g.Group == md.Leads {
			// The next release prefers Codex, wherever this release ranks it.
			rungs := g.Ladder.Rungs
			codex := slices.IndexFunc(rungs, func(r md.Rung) bool { return r.Harness == "codex" })
			if codex < 1 {
				t.Fatal("The Leads defaults hold no Codex rung below the first")
			}
			rungs[0], rungs[codex] = rungs[codex], rungs[0]
		}
	}
	upgraded := view(t, s, serviceScope())
	if !proto.Equal(immutable, upgraded.Local) {
		t.Fatal("Reading an upgraded list rewrote saved defaults")
	}
	var changedGuide bool
	for _, c := range upgraded.Guide {
		if proto.Equal(c.Key, key) && c.Harness == "claude" {
			changedGuide = c.Best.Selection.EffortId == "medium"
		}
	}
	if !changedGuide || upgraded.Sources.ListVersion != s.list.ListVersion || upgraded.SuggestedUpdates[0].Ladder.Rungs[0].Selection.Harness != "codex" {
		t.Fatal("The new Guide and unapplied suggestion did not reach the contract")
	}
	accepted := save(t, s, "accept-leads-only", serviceScope(), &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_GroupSlot{GroupSlot: upgraded.SuggestedUpdates[0]}})
	if !proto.Equal(accepted.Local.WorkOverrides[0], immutable.WorkOverrides[0]) {
		t.Fatal("Accepting a group suggestion changed its explicit work override")
	}
	for _, p := range view(t, s, serviceScope()).Previews {
		if proto.Equal(p.Key, key) && p.Resolution.Selection.Harness != "claude" {
			t.Fatal("The explicit work choice lost precedence after group acceptance")
		}
		if p.Key.WorkKind == v1.ModelWorkKind_MODEL_WORK_KIND_TEAM_LEAD && p.Key.WorkArea == v1.ModelWorkArea_MODEL_WORK_AREA_NONE && p.Resolution.Selection.Harness != "codex" {
			t.Fatal("Inheriting work did not receive the accepted group")
		}
	}
}
