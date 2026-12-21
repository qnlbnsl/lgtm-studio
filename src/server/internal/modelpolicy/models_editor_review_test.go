package modelpolicy

import (
	"context"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestRepositoryPreviewSourcesCanSaveRepository(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	save(t, s, "project-first", projectScope(), emptyLead())
	var preview *v1.ResolvedModelDefaults
	err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		preview, err = s.View(ctx, tx, &v1.WatchModelDefaultsRequest{Scope: repoScope(), PreviewProjectId: proto.String("project")})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	req := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: preview.Scope, BaseRevision: preview.Local.Revision, PreviewSources: preview.Sources, Edits: []*v1.ModelDefaultsEdit{emptyLead()}})
	req.Header().Set(store.RequestKeyHeader, "repository-preview-save")
	if _, err = s.SetModelDefaults(t.Context(), req); err != nil {
		t.Fatalf("Repository save with a selected project preview: %v", err)
	}
	if got := view(t, s, repoScope()); got.Local.Revision != 1 {
		t.Fatal("Repository was not saved")
	}
	if got := view(t, s, projectScope()); got.Local.Revision != 1 {
		t.Fatal("Repository save changed project policy")
	}
	if preview.Previews[0].Resolution.Sources.ProjectRevision != 1 {
		t.Fatal("The preview lost its project revision")
	}
}

func TestForbiddenEditorRungNamesItsMissingTag(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	v := view(t, s, serviceScope())
	req := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: serviceScope(), BaseRevision: v.Local.Revision, PreviewSources: v.Sources, Edits: []*v1.ModelDefaultsEdit{{Change: &v1.ModelDefaultsEdit_WorkOverride{WorkOverride: &v1.ModelWorkOverride{
		Key:    keyPB(md.Key{Kind: md.TestWriter, Area: md.Any, Complexity: md.Low}),
		Ladder: &v1.ModelLadder{Rungs: []*v1.ModelLadderRung{{RungId: "forbidden-haiku", Selection: selectionPB(md.Rung{Harness: "claude", ModelID: "claude-haiku-5-5", Canonical: "claude-haiku-5-5", Effort: "medium", Tier: "standard"}, "")}}},
	}}}}})
	req.Header().Set(store.RequestKeyHeader, "forbidden-rung")
	_, err := s.SetModelDefaults(t.Context(), req)
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "forbidden-haiku") || !strings.Contains(err.Error(), "Writes tests") {
		t.Fatalf("Rejection must name the rung and missing tag: %v", err)
	}
}

func TestEditorProjectsAuthoritativeChoicePermissions(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	v := view(t, s, serviceScope())
	// Reflection keeps this regression runnable before the public projection is extended.
	descriptor := v.Previews[0].ProtoReflect().Descriptor().Fields().ByName("editor_choices")
	if descriptor == nil {
		t.Fatal("The public projection omits per-choice editor permissions")
	}
	if v.Previews[0].ProtoReflect().Get(descriptor).List().Len() == 0 {
		t.Fatal("No authoritative editor choices were projected")
	}
}

func editorInventory(t *testing.T, s *Service) {
	t.Helper()
	s.options.Inventory = func(context.Context, Querier) (Inventory, error) {
		inv := Inventory{Revision: "editor-inventory"}
		for _, h := range s.list.HarnessModels {
			if h.Harness != "claude" && h.Harness != "codex" {
				continue
			}
			inv.Placements = append(inv.Placements, md.Placement{MachineID: "machine", SignInID: "local-" + h.Harness, CredentialRevision: 1, Harness: h.Harness, RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: h.ModelID, Canonical: h.Canonical, Efforts: h.Efforts, Tiers: h.Tiers}}})
		}
		return inv, nil
	}
}

func TestEditorPermissionsRespectEachKindAndWithdrawnTags(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	editorInventory(t, s)
	check := func(withdrawn bool) {
		v := view(t, s, serviceScope())
		for _, preview := range v.Previews {
			var haiku, sol *v1.ModelEditorChoice
			for _, c := range preview.EditorChoices {
				if c.Selection.ModelId == "claude-haiku-5-5" && c.Selection.EffortId == "medium" {
					haiku = c
				}
				if c.Selection.ModelId == "gpt-6.1-sol" && c.Selection.EffortId == "high" {
					sol = c
				}
			}
			if haiku == nil || sol == nil {
				t.Fatal("Signed-in approved choices are absent")
			}
			messages := preview.Key.WorkKind == v1.ModelWorkKind_MODEL_WORK_KIND_GIT_MESSAGES
			if haiku.Allowed != messages {
				t.Fatalf("Haiku permissions widened for %s", preview.Key)
			}
			if !messages && len(haiku.MissingCapabilities) == 0 {
				t.Fatalf("No missing tag for %s", preview.Key)
			}
			tests := preview.Key.WorkKind == v1.ModelWorkKind_MODEL_WORK_KIND_TEST_WRITER
			if sol.Allowed == (withdrawn && tests) {
				t.Fatalf("Sol permissions ignored approved tags for %s", preview.Key)
			}
			if withdrawn && tests && (!slices.Contains(sol.MissingCapabilities, v1.ModelCapability_MODEL_CAPABILITY_WRITES_TESTS) || !strings.Contains(sol.UnavailableReason, "Writes tests")) {
				t.Fatal("Withdrawn tag was not explained")
			}
		}
	}
	check(false)
	for i := range s.list.HarnessModels {
		h := &s.list.HarnessModels[i]
		if h.ModelID == "gpt-6.1-sol" {
			h.Tags = slices.DeleteFunc(h.Tags, func(c md.Capability) bool { return c == md.WritesTests })
		}
	}
	check(true)
}

func TestEditorChoicesDoNotOverflowSaveReceipts(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	editorInventory(t, s)
	v := view(t, s, serviceScope())
	req := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: serviceScope(), BaseRevision: v.Local.Revision, PreviewSources: v.Sources, InitialFill: true})
	req.Header().Set(store.RequestKeyHeader, "editor-receipt")
	first, err := s.SetModelDefaults(t.Context(), req)
	if err != nil {
		t.Fatalf("Signed-in editor choices broke the bounded save receipt: %v", err)
	}
	again, err := s.SetModelDefaults(t.Context(), req)
	if err != nil || !proto.Equal(first.Msg, again.Msg) {
		t.Fatalf("The bounded save receipt did not replay: %v", err)
	}
}

func TestSaveTestCounterpart(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	editorInventory(t, s)
	v := view(t, s, serviceScope())
	var target *v1.ModelGroupSlot
	for _, g := range v.SuggestedUpdates {
		if slot(g).Group == md.TestWriters && slot(g).Complexity == md.Medium {
			target = proto.CloneOf(g)
		}
	}
	if target == nil || len(target.GetLadder().GetRungs()) == 0 {
		t.Fatal("missing test writer order")
	}
	writer := target.Ladder.Rungs[0]
	var builder *v1.ModelSelection
	for _, preview := range v.Previews {
		if workKey(preview.Key).Kind != md.Builder {
			continue
		}
		for _, choice := range preview.EditorChoices {
			if choice.Allowed && choice.Selection.CanonicalModel != writer.Selection.CanonicalModel {
				builder = choice.Selection
				break
			}
		}
		if builder != nil {
			break
		}
	}
	if builder == nil {
		t.Fatal("missing independent builder")
	}
	rule := &v1.ModelTestCounterpart{BuilderCanonicalModel: builder.CanonicalModel, BuilderEffortId: builder.EffortId, TestRungId: writer.RungId}
	target.Ladder.TestCounterparts = []*v1.ModelTestCounterpart{rule}
	edit := &v1.ModelDefaultsEdit{Change: &v1.ModelDefaultsEdit_GroupSlot{GroupSlot: target}}
	save(t, s, "save-counterpart", serviceScope(), edit)
	current := view(t, s, serviceScope())
	if len(current.Local.GroupSlots) != 1 || !proto.Equal(current.Local.GroupSlots[0].Ladder.TestCounterparts[0], rule) {
		t.Fatal("saved model preference did not survive")
	}
	rule.BuilderCanonicalModel = writer.Selection.CanonicalModel
	req := connect.NewRequest(&v1.SetModelDefaultsRequest{Scope: serviceScope(), BaseRevision: current.Local.Revision, PreviewSources: current.Sources, Edits: []*v1.ModelDefaultsEdit{edit}})
	req.Header().Set(store.RequestKeyHeader, "self-test-counterpart")
	if _, err := s.SetModelDefaults(t.Context(), req); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("accepted a builder testing itself: %v", err)
	}
}
