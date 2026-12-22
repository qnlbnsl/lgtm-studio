package config

import "testing"

// TestGitHubAppOverride checks the settings that replace the shared GitHub App of the device
// sign-in, as the owner decided on 2026-12-07.
func TestGitHubAppOverride(t *testing.T) {
	t.Parallel()
	cfg := mustLoad(t, gapValues(t))
	if cfg.GitHubAppClientID != "" || cfg.GitHubAppSlug != "" {
		t.Fatal("Without the settings the shared App must be used.")
	}
	values := gapValues(t)
	values["LGTM_GITHUB_APP_CLIENT_ID"] = "Iv23liOwnApp000000"
	values["LGTM_GITHUB_APP_SLUG"] = "own-studio"
	cfg = mustLoad(t, values)
	if cfg.GitHubAppClientID != "Iv23liOwnApp000000" || cfg.GitHubAppSlug != "own-studio" {
		t.Fatal("The settings must replace the shared App.")
	}
	for name, bad := range map[string]string{"LGTM_GITHUB_APP_CLIENT_ID": "has space", "LGTM_GITHUB_APP_SLUG": "Upper-Case"} {
		values := gapValues(t)
		values[name] = bad
		if _, err := Load(lookupOf(values)); err == nil {
			t.Errorf("%s=%q must be refused.", name, bad)
		}
	}
}
