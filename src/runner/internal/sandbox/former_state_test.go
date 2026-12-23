package sandbox

import "testing"

// TestSafeReadOnlyRefusesFormerStateFolders: a machine that ran the program under its former name
// can still hold its keys there, so no agent sees those folders or a folder that holds them.
func TestSafeReadOnlyRefusesFormerStateFolders(t *testing.T) {
	t.Parallel()
	const home, app = "/srv/sample", "/home/sample/.config/lgtm-studio"
	for _, tc := range []struct {
		state, path string
		safe        bool
	}{
		{home + "/.local/state/lgtm-runner", home + "/.local/state/lgtm-client", false},
		{home + "/.local/state/lgtm-runner", home + "/.local/state/lgtm-client/keys", false},
		{home + "/.local/state/lgtm-runner", home + "/.local/state", false},
		{home + "/.local/state/lgtm-runner", home + "/.local/state/lgtm-client-notes", true},
		{"/srv/custom", home + "/.local/state/lgtm-client", false},
		{app + "/native/runner", app + "/native/client", false},
		{app + "/native/runner", app + "/native/clients", true},
		{app + "/runners/0a1b", app + "/clients/2c3d", false},
		{app + "/runners/0a1b", app + "/themes", true},
	} {
		if got := safeReadOnly(tc.path, home, tc.state); got != tc.safe {
			t.Errorf("With the state in %s, the folder %s is safe: %v, want %v.", tc.state, tc.path, got, tc.safe)
		}
	}
}
