package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sysinfo"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestStateDirRule(t *testing.T) {
	got, err := StateDir(env(map[string]string{
		"LGTM_CLIENT_STATE_DIR": "/a/b", "XDG_STATE_HOME": "/x", "HOME": "/h",
	}))
	if err != nil || got != "/a/b" {
		t.Fatalf("with the variable: got %q, %v; want /a/b", got, err)
	}

	got, err = StateDir(env(map[string]string{"XDG_STATE_HOME": "/x", "HOME": "/h"}))
	if err != nil || got != "/h/.local/state/lgtm-client" {
		t.Fatalf("without the variable: got %q, %v; want /h/.local/state/lgtm-client", got, err)
	}

	got, err = StateDir(env(map[string]string{"LGTM_CLIENT_STATE_DIR": "", "HOME": "/h"}))
	if err != nil || got != "/h/.local/state/lgtm-client" {
		t.Fatalf("with an empty variable: got %q, %v; want the default", got, err)
	}

	if got, err = StateDir(env(map[string]string{"LGTM_CLIENT_STATE_DIR": "rel", "HOME": "/h"})); err == nil {
		t.Fatalf("a relative variable gave %q and no error", got)
	}
	if got, err = StateDir(env(map[string]string{"LGTM_CLIENT_STATE_DIR": "rel/dir"})); err == nil {
		t.Fatalf("a relative variable gave %q and no error", got)
	}

	for name, m := range map[string]map[string]string{
		"relative home": {"HOME": "rel"},
		"no variable":   {},
		"empty home":    {"HOME": ""},
	} {
		got, err := StateDir(env(m))
		if !errors.Is(err, ErrNoStateDir) {
			t.Errorf("%s: got %q, %v; want ErrNoStateDir", name, got, err)
		}
	}
}

func writeSettings(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDefaultAgentLimit(t *testing.T) {
	for _, tc := range []struct {
		bytes uint64
		want  uint32
	}{
		{0, 4},
		{1, 1},
		{256 << 20, 1},
		{(512 << 20) - 1, 1},
		{512 << 20, 2},
		{(768 << 20) - 1, 2},
		{768 << 20, 4},
		{8 << 30, 62},
		{16 << 30, 126},
		{64 << 30, 510},
		{1 << 40, 8190},
		{^uint64(0), 8192},
	} {
		if got := defaultAgentLimit(tc.bytes); got != tc.want {
			t.Errorf("%d bytes gave %d slots, want %d", tc.bytes, got, tc.want)
		}
	}
}

func TestLoadSettings(t *testing.T) {
	const home = "/home/u"

	facts, _ := sysinfo.ReadFacts("")
	def := Settings{RepositoriesFolder: "/home/u/studio-test", AgentLimit: defaultAgentLimit(facts.MemoryBytes)}
	got, err := LoadSettings(filepath.Join(t.TempDir(), "missing.json"), home)
	if err != nil || !reflect.DeepEqual(got, def) {
		t.Fatalf("missing file: got %+v, %v; want the defaults %+v", got, err, def)
	}

	got, err = LoadSettings(writeSettings(t, `{"version":1,"repositories_folder":"~/repos","agent_limit":8}`), home)
	if err != nil || got.RepositoriesFolder != "/home/u/repos" || got.AgentLimit != 8 {
		t.Fatalf("full file: got %+v, %v; want /home/u/repos and 8", got, err)
	}

	got, err = LoadSettings(writeSettings(t, `{"version":1,"repositories_folder":"/srv/repos","agent_limit":8192}`), home)
	if err != nil || got.RepositoriesFolder != "/srv/repos" || got.AgentLimit != 8192 {
		t.Fatalf("absolute folder: got %+v, %v; want /srv/repos and 8192", got, err)
	}

	got, err = LoadSettings(writeSettings(t, `{"version":1,"agent_limit":1}`), home)
	if err != nil || got.RepositoriesFolder != def.RepositoriesFolder || got.AgentLimit != 1 {
		t.Fatalf("only the limit: got %+v, %v; want the default folder and 1", got, err)
	}

	got, err = LoadSettings(writeSettings(t, `{"version":1}`), home)
	if err != nil || !reflect.DeepEqual(got, def) {
		t.Fatalf("version only: got %+v, %v; want the defaults", got, err)
	}

	bad := map[string]string{
		"not json":        `this is not json`,
		"empty file":      ``,
		"version 2":       `{"version":2}`,
		"no version":      `{"agent_limit":4}`,
		"unknown field":   `{"version":1,"agentLimit":4}`,
		"relative folder": `{"version":1,"repositories_folder":"repos"}`,
		"limit 0":         `{"version":1,"agent_limit":0}`,
		"limit 8193":      `{"version":1,"agent_limit":8193}`,
	}
	for name, text := range bad {
		got, err := LoadSettings(writeSettings(t, text), home)
		if !errors.Is(err, ErrSettingsInvalid) {
			t.Errorf("%s: got %+v, %v; want ErrSettingsInvalid", name, got, err)
		}
	}
}

// TestRepositoriesFolderDefault checks the default of 2026-12-10: a new install uses ~/studio-test,
// an install whose ~/lgtm/repositories exists keeps that folder, and a saved setting always wins.
func TestRepositoriesFolderDefault(t *testing.T) {
	home := t.TempDir()
	missing := filepath.Join(t.TempDir(), "missing.json")
	// A pre-existing projects folder must not capture the new default.
	if err := os.Mkdir(filepath.Join(home, "projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSettings(missing, home)
	if err != nil || got.RepositoriesFolder != filepath.Join(home, "studio-test") {
		t.Fatalf("a new install: got %+v, %v; want ~/studio-test", got, err)
	}
	legacy := filepath.Join(home, "lgtm", "repositories")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"no file": missing, "no field": writeSettings(t, `{"version":1}`)} {
		got, err := LoadSettings(path, home)
		if err != nil || got.RepositoriesFolder != legacy {
			t.Fatalf("%s with the earlier default: got %+v, %v; want %s", name, got, err, legacy)
		}
	}
	got, err = LoadSettings(writeSettings(t, `{"version":1,"repositories_folder":"~/elsewhere"}`), home)
	if err != nil || got.RepositoriesFolder != filepath.Join(home, "elsewhere") {
		t.Fatalf("a saved setting: got %+v, %v; want ~/elsewhere", got, err)
	}
	if DefaultSettings(home).RepositoriesFolder != filepath.Join(home, "studio-test") || LegacyRepositoriesFolder("relative") != "" {
		t.Fatal("The defaults of a new install changed.")
	}
}
