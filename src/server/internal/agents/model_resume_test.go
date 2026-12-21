package agents

import (
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
)

func TestResumeModelRefusalNeedsExactSignIn(t *testing.T) {
	t.Parallel()
	rejections := []*v1.ModelRungRejection{{
		MachineId: "source", SignInId: "saved", Code: v1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_SIGN_IN,
	}}
	for _, resolution := range []*v1.ModelResolution{
		{Rejections: rejections},
		{UnavailableShippedSuggestions: rejections},
		{ScopeFallbacks: []*v1.ModelScopeFallback{{Rejections: rejections}}},
	} {
		if resumeModelRefusal(resolution, "source", "saved") != errResumeSignedOut {
			t.Error("The refusal lost the original sign-in failure.")
		}
		if resumeModelRefusal(resolution, "other", "saved") != modelpolicy.ErrAssignment ||
			resumeModelRefusal(resolution, "source", "other") != modelpolicy.ErrAssignment {
			t.Error("The refusal blamed an unrelated sign-in failure.")
		}
	}
}
