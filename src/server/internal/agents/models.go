package agents

import (
	"slices"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func supportsLeadSelection(description *webv1.HarnessDescription, modelID, effortID string) bool {
	if !description.GetSignedIn() || description.GetAdapterVersion() == "" ||
		!hasHarnessOption(description.GetModes(), "auto") {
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
