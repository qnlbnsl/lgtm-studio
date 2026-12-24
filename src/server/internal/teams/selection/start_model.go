package selection

func SupportedHarness(harness string) bool {
	switch harness {
	case "claude", "codex", "antigravity", "cursor":
		return true
	}
	return false
}

// ResolveStartModel fills a missing model with the model of the sign-in when the machine offers it.
func ResolveStartModel(candidate Candidate, signIn string, supports func(string, string) bool) Candidate {
	if candidate.Model == "" && signIn != "" && supports(signIn, candidate.Effort) {
		candidate.Model = signIn
	}
	return candidate
}
