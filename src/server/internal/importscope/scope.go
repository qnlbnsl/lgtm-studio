// Package importscope separates the portable setup from owner deliverables.
package importscope

import (
	"regexp"
	"strings"
)

// MapStopped identifies the persisted interruption that an accepted
// lead start may retry. Other interruptions need their own decisions.
const MapStopped = "The import stopped."

const Correction = "Studio creates and commits .lgtm/studio.json automatically after verification. Omit setup from the deliverables and retry with only the actual work. Test suites stay in .lgtm/tests.json. Studio handles delivery to the selected destination. Keep publishing out of the requirements."

// Match explicit setup references and short task titles. A match returns
// guidance to the agent. Never silently approve or drop a mixed proposal.
func Setup(text string) bool {
	normalized := strings.ToLower(strings.Join(strings.Fields(text), " "))
	if strings.Contains(normalized, ".lgtm/studio.json") {
		return true
	}
	title, _, _ := strings.Cut(normalized, ". ")
	title = strings.TrimRight(title, ".:")
	for _, verb := range []string{"add ", "write ", "save ", "record ", "create ", "commit ", "generate "} {
		if strings.HasPrefix(title, verb) {
			title = strings.TrimPrefix(strings.TrimPrefix(title, verb), "a ")
			break
		}
	}
	switch strings.TrimSuffix(title, " file") {
	case "portable studio settings", "portable studio config", "portable studio configuration", "portable studio setup", "portable settings", "studio.json":
		return true
	}
	return false
}

const HealthCorrection = "Keep test execution and repairs out of the import deliverables. Only an explicit Configure and run choice starts a separate baseline. Use Tests for later checks. Continue with the remaining import work."

// Identify explicit test execution tasks at proposal and Define time.
// The runner independently rejects jobs outside the approved scope.
var testWork = regexp.MustCompile(`(?i)(?:\b(?:run|execute|rerun|fix|repair|verify|exercise|check|baseline)\s+(?:(?:the|all|each|existing|configured|repository|project|of|three|unit|integration|browser|go|web|full|automated|ci|current|baseline)\s+){0,7}(?:tests|test suites?|suites?|ci|playwright|vitest|pytest)\b|(?:^|(?:run|execute|invoke|call)\s+)[\x60"]?(?:run_tests|go test|pnpm test|npm test|test suite execution|repository health check)\b|\[suite:)`)

func TestExecution(text string) bool {
	normalized := strings.Join(strings.Fields(strings.ToLower(text)), " ")
	for _, part := range strings.Split(normalized, ". ") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "do not ") || strings.HasPrefix(part, "never ") {
			continue
		}
		if testWork.MatchString(part) {
			return true
		}
	}
	return false
}
