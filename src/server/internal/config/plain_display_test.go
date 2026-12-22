package config

import (
	"slices"
	"testing"
)

// The plain display ports name one plain port of the web server for each display port, in order.
func TestPlainDisplayPorts(t *testing.T) {
	t.Parallel()
	secret := writeSecret(t, hexPassword, 0o600)
	cfg := mustLoad(t, map[string]string{"LGTM_POSTGRES_PASSWORD_FILE": secret,
		"LGTM_DISPLAY_PORTS": "8790-8791", "LGTM_DISPLAY_PLAIN_PORTS": "8810-8812"})
	if !slices.Equal(cfg.PlainDisplayPorts, []int{8810, 8811, 8812}) {
		t.Fatalf("The plain display ports were %v.", cfg.PlainDisplayPorts)
	}
	if cfg := mustLoad(t, map[string]string{"LGTM_POSTGRES_PASSWORD_FILE": secret}); cfg.PlainDisplayPorts != nil {
		t.Fatalf("Without the setting, the plain display ports were %v.", cfg.PlainDisplayPorts)
	}
	for _, plain := range []string{"8810", "8810-8805", "x", "8810-8840"} {
		_, err := Load(lookupOf(map[string]string{"LGTM_POSTGRES_PASSWORD_FILE": secret,
			"LGTM_DISPLAY_PORTS": "8790-8791", "LGTM_DISPLAY_PLAIN_PORTS": plain}))
		if err == nil {
			t.Errorf("The plain display ports %q were accepted beside two display ports.", plain)
		}
	}
}
