package agents

import (
	"context"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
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

func TestCrashShowsUnavailableModel(t *testing.T) {
	check := func(t *testing.T, s *Service, id string) func(context.Context, *store.Tx) error {
		return func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE agents SET state='failed',failure_reason='process_ended',failure_before_start=false,holds_folder=false,active_turn=NULL WHERE id=$1", id); err != nil {
				return err
			}
			if err := s.noteNotStarted(ctx, tx, id, 1, modelpolicy.ErrAssignment); err != nil {
				return err
			}
			var reason string
			if err := tx.QueryRow(ctx, "SELECT failure_reason FROM agents WHERE id=$1", id).Scan(&reason); err != nil {
				return err
			}
			if reason != "model_unavailable" {
				t.Errorf("The failed agent still shows %q after its model was withdrawn.", reason)
			}
			return nil
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		f, id := sqliteImportLead(t)
		if err := f.write(t, check(t, f.service, id)); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("postgres", func(t *testing.T) {
		f := newActionsFixture(t)
		lead := f.lead(t, f.connected, "working", true)
		f.apply(t, lead.machine, check(t, f.service, lead.agent))
	})
}
