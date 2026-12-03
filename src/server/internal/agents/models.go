package agents

import (
	"slices"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func supportsLeadSelection(harness string, description *webv1.HarnessDescription, modelID, effortID string) bool {
	if !description.GetSignedIn() || description.GetAdapterVersion() == "" ||
		!hasHarnessOption(description.GetModes(), defaultLeadMode(harness)) {
		return false
	}
	if modelID == "" {
		return effortID == "" || hasHarnessOption(description.GetDefaultModelEfforts(), effortID)
	}
	for _, model := range description.GetModels() {
		if model.GetId() == modelID {
			return effortID == "" || hasHarnessOption(model.GetEfforts(), effortID)
		}
	}
	return false
}

func hasHarnessOption(options []*webv1.HarnessOption, id string) bool {
	return slices.ContainsFunc(options, func(option *webv1.HarnessOption) bool {
		return option.GetId() == id
	})
}

// leadHarnesses are the harnesses that a lead can run on, in the order of the scan.
var leadHarnesses = []string{"claude", "codex", "gemini", "cursor"}

func leadHarness(name string) bool {
	return slices.Contains(leadHarnesses, name)
}

// defaultLeadMode is the mode of the level "Automatic review" on the harness. A description
// that is signed in must offer it, because a new lead without a saved level gets it.
func defaultLeadMode(harness string) string {
	switch harness {
	case "codex", "cursor":
		return "agent"
	case "gemini":
		return "autoEdit"
	default:
		return "auto"
	}
}

type resumeLead struct {
	state, harness, failureReason, projectID string
	sessionID, modelID, effortID             *string
	permission                               webv1.PermissionLevel
	holdsFolder, beforeStart                 bool
	// archived is true when the agent's project is archived. Its agents are never resumed.
	archived bool
	lastTurn int64
}

// resumeOpensNewSession reports whether a resume starts a new session with the original goal: when
// no session is saved, or the saved one is gone. A first start that failed before it began has no
// session. A resumed start that failed before it began still names its saved session, which the
// next resume continues (review conform2 of full survival, finding m1).
func (lead resumeLead) resumeOpensNewSession() bool {
	return lead.sessionID == nil || lead.failureReason == "session_missing"
}
