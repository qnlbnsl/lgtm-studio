package agents

import (
	"cmp"
	"context"
	"log/slog"
	"slices"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// HarnessNames are the names of the harnesses in the reasons of a refused start.
var HarnessNames = map[string]string{"claude": "Claude Code", "codex": "Codex", "antigravity": "Antigravity CLI", "cursor": "Cursor", "opencode": "OpenCode"}

// leadReasons are the rejections of a model that say more than that the machine does not offer it.
var leadReasons = map[webv1.ModelRejectionCode]string{
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_SIGN_IN:           "No account for the model is signed in on the machine.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_ACCOUNT_BLOCKED:      "The account is refused or signed out on the machine.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_QUOTA_EXHAUSTED:      "The account has used up its limit.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_INCOMPLETE_INVENTORY: "The machine has not reported all models of the account.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_UNSUPPORTED_RUN_MODE: "The harness does not support the run mode.",
}

// leadUnavailable refuses the choice of a lead with the reason that Studio knows, and logs what the machine
// offered. The harness is the one that the owner chose, or empty. The description is what the start
// read of it, and the resolution is nil when no model of an order was tried. A start that waits
// asks again every few seconds, so it logs nothing while a list of models is on its way. The caller holds the lock of the machine.
func (s *Service) leadUnavailable(ctx context.Context, tx *store.Tx, machine, harness, signIn string, known *webv1.HarnessDescription, r *webv1.ModelResolution, waits bool) error {
	reason, err := s.LockForStart(ctx, tx, machine)
	if err != nil {
		return err
	}
	var installed, described bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM harness_choices WHERE machine_id = $1 AND ($2 = '' OR harness = $2) AND present),
    EXISTS (SELECT 1 FROM harness_choices WHERE machine_id = $1 AND ($2 = '' OR harness = $2) AND present AND result IS NOT NULL)`,
		machine, harness).Scan(&installed, &described); err != nil {
		return err
	}
	arrives, err := s.ModelListArrives(ctx, tx, machine, harness)
	if err != nil {
		return err
	}
	var codes []string
	var rejected webv1.ModelRejectionCode
	for _, one := range slices.Concat(r.GetRejections(), r.GetUnavailableShippedSuggestions()) {
		// An account that the start does not use says nothing about it.
		other := signIn != "" && one.GetSignInId() != "" && one.GetSignInId() != signIn
		if !other && rejected == 0 && leadReasons[one.GetCode()] != "" {
			rejected = one.GetCode()
		}
		if code := one.GetCode().String(); !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	// A model that is unavailable was looked up in the list of an account.
	described = described || known != nil || slices.Contains(codes, webv1.ModelRejectionCode_MODEL_REJECTION_CODE_MODEL_UNAVAILABLE.String())
	if known != nil && !known.GetSignedIn() {
		rejected = webv1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_SIGN_IN
	}
	name := cmp.Or(HarnessNames[harness], harness)
	// The log gets a code, because the sentence can hold the name of the machine.
	code := rejected.String()
	switch {
	case reason != "":
		code = "MACHINE_NOT_READY"
	case !installed && harness != "":
		code = "NOT_INSTALLED"
		reason = name + " is not installed on the machine."
	case !installed:
		code = "NOT_INSTALLED"
		reason = "No harness is installed on the machine."
	case harness != "" && rejected == 0 && (arrives || !described):
		code = "NO_MODEL_LIST"
		reason = "The machine has not reported the models of " + name + "."
	default:
		// Without a reason the machine lacks the model or the effort, which the refusal names itself.
		reason = leadReasons[rejected]
	}
	if !waits || !arrives {
		slog.WarnContext(ctx, "A lead cannot start with its choice.", "machine", machine, "harness", harness, "reason", code,
			"failure", r.GetFailure().String(), "rejections", codes, "installed", installed, "described", described, "models_arrive", arrives)
	}
	return &projects.LeadUnavailable{Reason: reason}
}
