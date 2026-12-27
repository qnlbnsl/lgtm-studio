package selection

func SupportedHarness(harness string) bool {
	switch harness {
	case "claude", "codex", "antigravity", "cursor", "opencode":
		return true
	}
	return false
}
