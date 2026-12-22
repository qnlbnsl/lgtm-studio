package config

import (
	"strings"
	"testing"
)

// Issue 1651, point 1: driver variables that change the session's defaults are refused, and a
// variable that only labels the session is accepted.
func TestDriverSessionVariablesAreRefused(t *testing.T) {
	// Serial. The test changes the process environment.
	for _, name := range []string{"PGOPTIONS", "PGTZ"} {
		t.Run(name, func(t *testing.T) {
			// Serial. The test changes the process environment.
			t.Setenv(name, "-c search_path=elsewhere")
			if cfg, err := Load(lookupOf(gapValues(t))); err == nil || cfg.Postgres != nil {
				t.Fatalf("Load accepted %s and returned a database configuration.", name)
			}
		})
	}
	t.Run("PGAPPNAME", func(t *testing.T) {
		// Serial. The test changes the process environment.
		t.Setenv("PGAPPNAME", "a-label")
		if cfg := mustLoad(t, gapValues(t)); cfg.Postgres == nil {
			t.Fatal("Load refused PGAPPNAME, which only labels the session.")
		}
	})
}

// Issue 1651, point 2: a standalone password file longer than one password line is refused.
func TestLongStandalonePasswordFileIsRefused(t *testing.T) {
	t.Parallel()
	values := map[string]string{
		"LGTM_POSTGRES_PASSWORD_FILE": writeSecret(t, strings.Repeat("p", maxPasswordFileBytes+1)+"\n", 0o600),
	}
	if _, err := Load(lookupOf(values)); err == nil {
		t.Fatal("Load accepted a password file longer than its bound.")
	}
	values["LGTM_POSTGRES_PASSWORD_FILE"] = writeSecret(t, strings.Repeat("p", maxPasswordFileBytes-1)+"\n", 0o600)
	if cfg := mustLoad(t, values); dbPassword(cfg) != strings.Repeat("p", maxPasswordFileBytes-1) {
		t.Error("Load did not read a password line that fits the bound.")
	}
}

// Issue 1666, point 3: an invalid private-stack value is recorded, so the application names that setting.
func TestInvalidPrivateStackValueIsRecorded(t *testing.T) {
	t.Parallel()
	values := gapValues(t)
	values["LGTM_ALLOW_PRIVATE_STACK"] = "True"
	cfg, err := Load(lookupOf(values))
	if err == nil || !cfg.PrivateStackInvalid {
		t.Fatalf("Load returned %v with PrivateStackInvalid %v, want an error and the record.", err, cfg.PrivateStackInvalid)
	}
	if cfg := mustLoad(t, gapValues(t)); cfg.PrivateStackInvalid {
		t.Error("A valid private-stack value was recorded as invalid.")
	}
}
