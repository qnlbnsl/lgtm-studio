package realserver

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
	// The stand-in's app-server answers initialize and the account reads from usage-codex.json, so
	// the device sign-in needs it as the paired check of the device code has it.
	s.writeScript(t, "usage-codex.json", map[string]any{"type": "chatgpt", "limits": map[string]any{}})
	// One description serves both harnesses, so it offers Codex's modes beside Claude Code's, as the
	// paired check's description does. Codex's description then reports the signed-in machine.
	describe := s.config("describe")
	modes := append(slices.Clone(claudeModes), [][2]string{{"read-only", "Read-only"},
		{"workspace-write", "Workspace access"}, {"agent", "Auto review"}, {"agent-full-access", "Full access"}}...)
	describe["options"].([]map[string]any)[0] = selectOption("mode", "Mode", "mode", "default", modes)
	s.writeScript(t, "describe.json", describe)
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
