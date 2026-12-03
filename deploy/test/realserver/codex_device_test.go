package realserver

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

const codexDeviceSpec = "codex-device-sign-in.spec.ts"

// installCodexDevice installs the scan probe and the verified stand-in before the fixture client joins.
func (s *stack) installCodexDevice(t *testing.T, home string, standIn []byte) {
	t.Helper()
	probe := "#!/bin/sh\nprintf '%s\\n' 'codex-cli 0.172.0'\n"
	if os.WriteFile(filepath.Join(home, "bin", "codex"), []byte(probe), 0o700) != nil ||
		os.WriteFile(filepath.Join(s.scripts, "codex"), standIn, 0o700) != nil {
		t.Fatal("Could not install the Codex stand-in.")
	}
	s.writeScript(t, "device-codex.json", map[string]any{
		"verification_url": "https://auth.openai.com/codex/device",
		"user_code":        "BROWSER-7",
		"approve":          s.codexDeviceApproval(),
		"session": map[string]any{
			"OPENAI_API_KEY": nil,
			"tokens": map[string]string{
				"id_token": "browser-fixture-id-0123456789", "access_token": "browser-fixture-access-0123456789",
				"refresh_token": "browser-fixture-refresh-0123456789", "account_id": "browser-fixture-account",
			},
			"last_refresh": "2026-12-02T00:00:00Z",
		},
	})
}

func (s *stack) codexDeviceApproval() string {
	return filepath.Join(s.markers, "codex-device-approved")
}

// approveCodexDevice plays the owner's approval without contacting the vendor.
func (s *stack) approveCodexDevice(w http.ResponseWriter, _ *http.Request) {
	if err := writeJSON(s.codexDeviceApproval(), nil); err != nil {
		http.Error(w, "Could not approve the fixture device sign-in.", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
