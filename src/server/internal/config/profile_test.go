package config

import (
	"path/filepath"
	"testing"
)

func TestServerProfiles(t *testing.T) {
	// Serial. The test changes the process environment.
	t.Setenv("PGSERVICE", "unusable")
	dir := filepath.Join(t.TempDir(), "server")
	env := map[string]string{"LGTM_SERVER_PROFILE": "local", "LGTM_DATA_FOLDER": dir}
	cfg, err := Load(lookupOf(env))
	if err != nil || cfg.Profile != Local || cfg.Postgres != nil || cfg.DataFolder != dir {
		t.Fatalf("local profile required an external dependency: %v", err)
	}
	for setting, value := range map[string]string{
		"LGTM_SERVER_PROFILE":          "automatic",
		"LGTM_DATA_FOLDER":             "",
		"LGTM_OPENBAO_ADDR":            "https://example.invalid",
		"LGTM_OPENBAO_CREDENTIAL_FILE": filepath.Join(dir, "missing"),
		"LGTM_POSTGRES_HOST":           "localhost",
		"LGTM_POSTGRES_PASSWORD_FILE":  filepath.Join(dir, "missing"),
		"LGTM_ALLOW_PRIVATE_STACK":     "true",
		"LGTM_LISTEN_ADDR":             "0.0.0.0:8000",
		"LGTM_PUBLIC_URL":              "https://example.invalid",
		"LGTM_ALLOWED_ORIGINS":         "https://example.invalid",
		"LGTM_WEB_ADDRESS":             "0.0.0.0",
		"LGTM_WEBSITE_ADMIN_DIGEST":    "not-for-local",
		"LGTM_STOP_ON_STDIN_EOF":       "sometimes",
	} {
		t.Run(setting, func(t *testing.T) {
			// Serial. The test changes the process environment.
			before, present := env[setting]
			env[setting] = value
			if _, err := Load(lookupOf(env)); err == nil {
				t.Error("the server accepted an incompatible local setting")
			}
			if present {
				env[setting] = before
			} else {
				delete(env, setting)
			}
		})
	}
	t.Setenv("PGSERVICE", "")
	password := writeSecret(t, hexPassword, 0600)
	for _, explicit := range []bool{true, false} {
		settings := map[string]string{"LGTM_POSTGRES_PASSWORD_FILE": password}
		if explicit {
			settings["LGTM_SERVER_PROFILE"] = "dedicated"
		}
		if got := mustLoad(t, settings); got.Profile != Dedicated || got.Postgres == nil {
			t.Error("the dedicated profile must keep the existing database")
		}
	}
}
