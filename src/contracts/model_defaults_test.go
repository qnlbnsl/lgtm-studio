package contracts_test

import (
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"strings"
	"testing"
)

func TestModelDefaultsContract(t *testing.T) {
	t.Parallel()
	for name, fields := range map[string][]string{
		"ModelWorkKey":             {"work_kind", "work_area", "complexity"},
		"ScopedModelOverrides":     {"scope", "revision", "group_slots", "work_overrides"},
		"ModelScopeFallback":       {"source", "rejections", "replacement", "attention_item_id", "occurrence_id", "history_entry_id"},
		"ModelResolution":          {"key", "sources", "selection", "scope_fallbacks", "assignment_id", "classification_revision", "user_model_grant_id"},
		"ModelContinuationBinding": {"recipient_agent_id", "assignment_id", "classification_revision", "assignment_resolution_id", "active_launch_id"},
		"ModelOverrideGrant":       {"user_id", "scope", "selection", "expires_at", "revoked_at", "consumed_resolution_id", "authority_surface"},
	} {
		d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName("lgtm.v1." + name))
		if err != nil {
			t.Error(err)
			continue
		}
		m := d.(protoreflect.MessageDescriptor)
		for _, field := range fields {
			if m.Fields().ByName(protoreflect.Name(field)) == nil {
				t.Errorf("%s lacks %s", name, field)
			}
		}
	}
}

func TestModelPolicyTransportFields(t *testing.T) {
	t.Parallel()
	for name, fields := range map[string][]string{
		"lgtm.link.v1.Hello":                {"start_agent_model_policy_version", "generate_text_model_policy_version"},
		"lgtm.link.v1.StartAgent":           {"launch_policy"},
		"lgtm.link.v1.GenerateText":         {"launch_policy"},
		"lgtm.link.v1.GenerateTextReply":    {"observed_selection"},
		"lgtm.link.v1.ThreadOutput":         {"observed_selection"},
		"lgtm.link.v1.HarnessModel":         {"canonical_model", "model_provider", "normalized_effort", "launch_tiers", "fixed_effort_semantics"},
		"lgtm.link.v1.PostRequest":          {"continuations", "author_continuation"},
		"lgtm.link.v1.MessageWorkerRequest": {"continuation"},
		"lgtm.v1.ServiceSettings":           {"model_defaults"},
		"lgtm.v1.CreateProjectRequest":      {"model_overrides", "work_area"},
		"lgtm.v1.Agent":                     {"model_selection"},
	} {
		d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(name))
		if err != nil {
			t.Fatal(err)
		}
		m := d.(protoreflect.MessageDescriptor)
		for _, field := range fields {
			if m.Fields().ByName(protoreflect.Name(field)) == nil {
				t.Errorf("%s lacks %s", name, field)
			}
		}
	}
}

func TestModelPolicyBudgetsAndRoundTrip(t *testing.T) {
	t.Parallel()
	policy := &lgtmv1.ModelLaunchPolicy{Version: 1, ResolutionId: strings.Repeat("r", 128), CanonicalModel: strings.Repeat("m", 128), NormalizedEffort: lgtmv1.ModelEffort_MODEL_EFFORT_HIGH, RequiredTier: lgtmv1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD, ApprovedPolicyRevision: strings.Repeat("p", 128), AttemptId: strings.Repeat("a", 128), Placement: &lgtmv1.ModelPlacement{MachineId: strings.Repeat("m", 128), SignInId: strings.Repeat("s", 128), CredentialRevision: ^uint64(0), RunMode: "interactive", InventoryRevision: strings.Repeat("i", 128)}}
	for i := 1; i <= 6; i++ {
		policy.RequiredCapabilities = append(policy.RequiredCapabilities, lgtmv1.ModelCapability(i))
	}
	if size := proto.Size(policy); size > 2048 {
		t.Fatalf("policy is %d bytes, budget 2048", size)
	}
	generation := &linkv1.GenerateText{Harness: strings.Repeat("h", 32), ModelId: strings.Repeat("m", 128), Prompt: strings.Repeat("p", 57344), SignInId: proto.String(strings.Repeat("s", 128)), EffortId: proto.String("high"), LaunchPolicy: policy}
	if size := proto.Size(generation); size > 65536 {
		t.Fatalf("generation is %d bytes, budget 65536", size)
	}
	start := &linkv1.StartAgent{AgentId: strings.Repeat("a", 36), Harness: strings.Repeat("h", 32), ResolvedPath: strings.Repeat("w", 8192), Goal: strings.Repeat("g", 32768), ModelId: proto.String(strings.Repeat("m", 128)), EffortId: proto.String("high"), LaunchPolicy: policy}
	if size := proto.Size(start); size > 49152 {
		t.Fatalf("start is %d bytes, budget 49152", size)
	}
	requested := &lgtmv1.AgentModelSelection{Requested: &lgtmv1.ModelResolution{Selection: &lgtmv1.ModelSelection{CanonicalModel: "requested"}}, Observations: []*lgtmv1.ModelObservedSelection{{Selection: &lgtmv1.ModelSelection{CanonicalModel: "observed"}}}, ModelDiscrepancy: true, BlockingReason: "The observed identity differs."}
	data, err := proto.Marshal(requested)
	if err != nil {
		t.Fatal(err)
	}
	var decoded lgtmv1.AgentModelSelection
	if err := proto.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Requested.Selection.CanonicalModel != "requested" || decoded.Observations[0].Selection.CanonicalModel != "observed" || !decoded.ModelDiscrepancy {
		t.Fatal("observation overwrote requested history")
	}
}

func TestModelThreadAuthorityFields(t *testing.T) {
	t.Parallel()
	for name, fields := range map[string][]string{
		"lgtm.v1.ThreadItem":               {"model_override_grant", "model_resolution", "continuation_validation"},
		"lgtm.v1.ModelResolution":          {"review_exception_grant_id"},
		"lgtm.link.v1.MessageWorkerResult": {"continuation_validation"},
	} {
		d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(name))
		if err != nil {
			t.Fatal(err)
		}
		m := d.(protoreflect.MessageDescriptor)
		for _, field := range fields {
			if m.Fields().ByName(protoreflect.Name(field)) == nil {
				t.Errorf("%s lacks %s", name, field)
			}
		}
	}
}
