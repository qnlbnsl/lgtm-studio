package projects

import "testing"

// TestCleanReadOnlyFolder checks the forms of rules 51a and 51b of part 12 without a database.
func TestCleanReadOnlyFolder(t *testing.T) {
	t.Parallel()
	for folder, want := range map[string]string{
		"~/.cargo":       "~/.cargo",
		"~/.cargo/":      "~/.cargo",
		"/opt//tools/":   "/opt/tools",
		"/usr/share/./x": "/usr/share/x",
		"~/.local/state": "~/.local/state",
		"/opt/a..b":      "/opt/a..b",
	} {
		if got, ok := cleanReadOnlyFolder(folder); !ok || got != want {
			t.Errorf("The folder %q cleaned to %q and %v, want %q.", folder, got, ok, want)
		}
	}
	for _, folder := range []string{"", "/", "//", "~", "~/", "~/.", "~user/x", "relative", "./x", "/opt/../etc",
		"~/x/../../etc", "~/.local/state/lgtm-runner", "~/.local/state/lgtm-runner/identity",
		"/srv/sample/.local/state/lgtm-runner", "~/.local/state/lgtm-client", "~/.local/state/lgtm-client/identity",
		"/srv/sample/.local/state/lgtm-client", "/opt/\ttab"} {
		if got, ok := cleanReadOnlyFolder(folder); ok {
			t.Errorf("The folder %q must be refused, got %q.", folder, got)
		}
	}
}
