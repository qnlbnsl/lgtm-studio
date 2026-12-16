// Package importscope separates the portable setup from owner deliverables.
package importscope

import "strings"

const Correction = "Studio creates and commits .lgtm/studio.json automatically after verification. Omit setup from the deliverables and retry with only the actual work. Test suites stay in .lgtm/tests.json. Publishing and merging are separate owner decisions."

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
