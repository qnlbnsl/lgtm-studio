package modelpolicy

import (
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestGitCompatibilityEffortPresence(t *testing.T) {
	t.Parallel()
	for _, effort := range []string{"", "high"} {
		chosen := &v1.GitMessagesModel{Harness: "codex", ModelId: "gpt-6-luna"}
		if effort != "" {
			chosen.EffortId = proto.String(effort)
		}
		got := gitCompatibility(&v1.ModelDefaults{WorkOverrides: []*v1.ModelWorkOverride{{Key: &v1.ModelWorkKey{WorkKind: v1.ModelWorkKind_MODEL_WORK_KIND_GIT_MESSAGES}, Ladder: &v1.ModelLadder{Rungs: []*v1.ModelLadderRung{{Selection: &v1.ModelSelection{Harness: chosen.Harness, ModelId: chosen.ModelId, EffortId: effort}}}}}}})
		if !proto.Equal(got, chosen) {
			t.Errorf("Compatibility changed effort presence: got %v, want %v", got, chosen)
		}
	}
}
