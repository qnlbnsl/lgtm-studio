package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/link"
)

// TestCodexSignInValuesAreKnownSecrets checks that the output filter knows the values of a Codex
// sign-in, because the guard keeps the home folder for a Codex agent.
func TestCodexSignInValuesAreKnownSecrets(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	getenv := func(name string) string {
		if name == "HOME" {
			return home
		}
		return ""
	}
	filter := link.NewCheckedOutgoingFilter(runnerSignInSource(Options{Getenv: getenv}))
	if err := filter.Refresh(); err != nil {
		t.Fatal("a home without a Codex sign-in file was treated as an unreadable sign-in")
	}

	values := []string{"sk-codex-api-key-fixture", "codex-id-token-fixture", "codex-access-token-fixture", "codex-refresh-token-fixture"}
	auth := `{"OPENAI_API_KEY":"` + values[0] + `","tokens":{"id_token":"` + values[1] + `","access_token":"` +
		values[2] + `","refresh_token":"` + values[3] + `","account_id":"account"},"last_refresh":"2026-11-30T00:00:00Z"}`
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal("could not make the Codex home of the fixture")
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte(auth), 0o600); err != nil {
		t.Fatal("could not write the Codex sign-in fixture")
	}
	if err := filter.Refresh(); err != nil {
		t.Fatal("the Codex sign-in file could not be read")
	}
	for _, value := range values {
		if !filter.ContainsSecret("output with " + value + " inside") {
			t.Errorf("the filter does not know the Codex sign-in value %q", value)
		}
	}

	if err := os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal("could not damage the Codex sign-in fixture")
	}
	if filter.Refresh() == nil {
		t.Error("a damaged Codex sign-in file was accepted")
	}
}
