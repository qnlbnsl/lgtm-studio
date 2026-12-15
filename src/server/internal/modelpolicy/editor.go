package modelpolicy

import (
	"slices"
	"strings"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

func capabilityPB(tag md.Capability) v1.ModelCapability {
	return v1.ModelCapability(v1.ModelCapability_value["MODEL_CAPABILITY_"+upper(string(tag))])
}

func capabilityLabel(tag v1.ModelCapability) string {
	switch tag {
	case v1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE:
		return "Writes code"
	case v1.ModelCapability_MODEL_CAPABILITY_WRITES_TESTS:
		return "Writes tests"
	case v1.ModelCapability_MODEL_CAPABILITY_WRITES_MESSAGES:
		return "Writes messages"
	case v1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING:
		return "Read-only scouting"
	case v1.ModelCapability_MODEL_CAPABILITY_COORDINATES:
		return "Coordinates"
	case v1.ModelCapability_MODEL_CAPABILITY_REVIEWS:
		return "Reviews"
	}
	return "Unknown capability"
}

func (s *Service) choiceCapabilities(req md.Request, r md.Rung) (tags, missing []v1.ModelCapability) {
	for _, h := range s.catalog().HarnessModels {
		if h.Harness == r.Harness && h.ModelID == r.ModelID && h.Canonical == r.Canonical {
			for _, tag := range h.Tags {
				tags = append(tags, capabilityPB(tag))
			}
			break
		}
	}
	for _, tag := range capabilitiesPB(req) {
		if !slices.Contains(tags, tag) {
			missing = append(missing, tag)
		}
	}
	return
}

func missingCapabilityLabels(tags []v1.ModelCapability) string {
	labels := make([]string, 0, len(tags))
	for _, tag := range tags {
		labels = append(labels, capabilityLabel(tag))
	}
	return strings.Join(labels, ", ")
}

// Editor permissions use the same policy and positive inventory checks as a new save.
// Choices come from approved metadata, never from a browser's interpretation of model names.
func (s *Service) editorChoices(req md.Request, signedIn []string) []*v1.ModelEditorChoice {
	var out []*v1.ModelEditorChoice
	for _, h := range s.catalog().HarnessModels {
		if !slices.Contains(signedIn, h.Harness) {
			continue
		}
		vendor := ""
		for _, m := range s.catalog().Models {
			if m.Canonical == h.Canonical {
				vendor = m.Vendor
				break
			}
		}
		for _, effort := range h.Efforts {
			if len(out) >= 512 {
				return out
			}
			r := md.Rung{ID: "editor-choice", Harness: h.Harness, ModelID: h.ModelID, Canonical: h.Canonical, Effort: effort, Tier: "standard"}
			tags, missing := s.choiceCapabilities(req, r)
			c := &v1.ModelEditorChoice{Selection: selectionPB(r, vendor), Capabilities: tags, MissingCapabilities: missing}
			if len(missing) > 0 {
				c.UnavailableReason = "Missing: " + missingCapabilityLabels(missing)
			} else if s.catalog().ValidateNewLadder(req, md.Ladder{Rungs: []md.Rung{r}}) != nil {
				c.UnavailableReason = "Not available for this work with the selected inventory."
			} else {
				c.Allowed = true
			}
			out = append(out, c)
		}
	}
	return out
}
