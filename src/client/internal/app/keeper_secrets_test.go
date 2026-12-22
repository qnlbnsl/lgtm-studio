package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/link"
)

// TestKeeperSecretsCoverTheLinkFilter checks that the keepers of the agents receive every value that
// the link's filter masks: the forms of the machine's key, the connection token of each Welcome, also
// after it rotates, and the sign-in values, also after the sign-in changes. Without the key's forms, a
// keeper sends an agent's print of the key unmasked, the link refuses it, and the agent is ended
// (issue 1866 and finding M3 of the review of the client's link and app).
func TestKeeperSecretsCoverTheLinkFilter(t *testing.T) {
	t.Parallel()
	opts, _ := appOptions(t)
	home := opts.Getenv("HOME")
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal("could not make the Codex home of the fixture")
	}
	writeSignIn := func(token string) {
		auth := `{"tokens":{"id_token":"","access_token":"` + token + `","refresh_token":""}}`
		if os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte(auth), 0o600) != nil {
			t.Fatal("could not write the Codex sign-in fixture")
		}
	}
	writeSignIn("codex-access-token-first-5d1c")
	filter := link.NewCheckedOutgoingFilter(runnerSignInSource(opts))
	linkOptions := link.RunOptions{Filter: filter, Settings: config.Settings{AgentLimit: 1}}
	settings := runnerOptions(&linkOptions, opts, opts.StateDir)
	if settings.Secrets == nil {
		t.Fatal("the runner gives its keepers no secrets")
	}
	// covered reports whether the keeper's list masks the value: one of its secrets is inside it.
	covered := func(value string) bool {
		return slices.ContainsFunc(settings.Secrets(), func(secret string) bool {
			return secret != "" && strings.Contains(value, secret)
		})
	}
	requireCovered := func(stage string, values ...string) {
		t.Helper()
		for _, value := range values {
			output := "agent output " + value + " tail"
			if !filter.ContainsSecret(output) {
				t.Fatalf("%s: the link's filter does not mask %q", stage, value)
			}
			if !covered(output) {
				t.Errorf("%s: the link's filter masks %q, and the keepers do not receive it", stage, value)
			}
		}
	}

	// Run registers the forms of the machine's key as enroll.LoadVerified reads it.
	key := "machine-key-private-bytes-fixture-41c7"
	filter.AddSecrets(secretForms(key)...)
	keyForms := secretForms(key)
	requireCovered("machine key", keyForms...)

	// The link registers the connection token of each Welcome, as the session does.
	filter.AddSecrets("lgtm-connection-token-first-7f3a9c")
	requireCovered("first Welcome", "lgtm-connection-token-first-7f3a9c", "codex-access-token-first-5d1c")

	filter.AddSecrets("lgtm-connection-token-second-2b8e41")
	writeSignIn("codex-access-token-second-e94f")
	requireCovered("rotated token and sign-in",
		"lgtm-connection-token-first-7f3a9c", "lgtm-connection-token-second-2b8e41",
		"codex-access-token-first-5d1c", "codex-access-token-second-e94f")
	requireCovered("rotated token and sign-in", keyForms...)
}
