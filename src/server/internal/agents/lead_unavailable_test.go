package agents

import (
	"context"
	"errors"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// startGate is a connected machine that is ready for a start, or not.
type startGate struct {
	CommandLink
	ready bool
}

func (g startGate) AllowAgentStart(context.Context, *store.Tx, string) (bool, error) {
	return g.ready, nil
}

// A lead that cannot start with its choice hears what Studio knows about the cause.
func TestLeadUnavailableNamesTheCause(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	link := f.service.commands
	f.service.commands = startGate{link, true}
	const unavailable, quota, inventory = webv1.ModelRejectionCode_MODEL_REJECTION_CODE_MODEL_UNAVAILABLE,
		webv1.ModelRejectionCode_MODEL_REJECTION_CODE_QUOTA_EXHAUSTED, webv1.ModelRejectionCode_MODEL_REJECTION_CODE_INCOMPLETE_INVENTORY
	rejected := func(codes ...webv1.ModelRejectionCode) *webv1.ModelResolution {
		r := &webv1.ModelResolution{Failure: webv1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_ELIGIBLE_RUNG}
		for _, code := range codes {
			r.Rejections = append(r.Rejections, &webv1.ModelRungRejection{Code: code})
		}
		return r
	}
	check := func(name, harness string, r *webv1.ModelResolution, want string) {
		t.Helper()
		var got error
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			got = f.service.leadUnavailable(ctx, tx, f.connected, harness, nil, r, false)
			return nil
		})
		var known *projects.LeadUnavailable
		if !errors.As(got, &known) || !errors.Is(got, projects.ErrLeadChoiceUnavailable) {
			t.Fatalf("%s: the refusal is %v.", name, got)
		}
		if known.Reason != want {
			t.Errorf("%s: the reason is %q, want %q.", name, known.Reason, want)
		}
	}
	check("a missing model", "claude", rejected(unavailable), "")
	check("a used up account", "claude", rejected(quota, unavailable), "The account has used up its limit.")
	check("an unread list", "claude", rejected(inventory), "The machine has not reported all models of the account.")
	check("a missing harness", "codex", rejected(), "Codex is not installed on the machine.")
	storetest.Exec(t, f.observer, "UPDATE harness_choices SET result = NULL WHERE machine_id = $1", f.connected)
	check("no list", "claude", nil, "The machine has not reported the models of Claude Code.")
	name := storetest.Scalar[string](t, f.observer, "SELECT name FROM machines WHERE id = $1", f.connected)
	f.service.commands = startGate{link, false}
	check("a machine that is not ready", "claude", rejected(unavailable), "The machine "+name+" is not ready for a start.")
	f.service.commands = nil
	check("a machine that is away", "claude", rejected(unavailable), "The machine "+name+" is not connected.")
}
