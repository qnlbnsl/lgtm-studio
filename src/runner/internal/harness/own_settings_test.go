package harness

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The tests of the machine call ReadOwnSettings, rule 53d of the design of 2026-12-02 on guardrail
// files and harness settings.

// TestOwnSettingsPaths is the fixture of the owner's own settings file of each harness, under the
// owner's home folder, as the pinned releases read them: Claude Code 2.1.331 reads settings.json of
// ~/.claude, Codex 0.172.0 reads config.toml of ~/.codex, Antigravity reads settings.json of ~/.gemini,
// and the Cursor agent reads cli-config.json of ~/.cursor on Linux and macOS.
func TestOwnSettingsPaths(t *testing.T) {
	t.Parallel()
	want := map[Name]string{
		Claude:      ".claude/settings.json",
		Codex:       ".codex/config.toml",
		Antigravity: ".gemini/antigravity-cli/settings.json",
		Cursor:      ".cursor/cli-config.json",
	}
	for _, def := range Definitions() {
		source, ok := OwnSettingsSource(string(def.Name))
		if ok != (def.Name != OpenCode) || source != want[def.Name] {
			t.Fatalf("OwnSettingsSource(%s) = %q, %v, want %q", def.Name, source, ok, want[def.Name])
		}
	}
	if _, ok := OwnSettingsSource("unknown"); ok {
		t.Fatal("an unknown harness has a settings file")
	}
}

func plantOwn(t *testing.T, home, source string, data []byte) {
	t.Helper()
	path := filepath.Join(home, filepath.FromSlash(source))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReadOwnSettingsReadsTheFile(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	document := []byte(`{"hooks":{"Stop":[]},"model":"opus"}`)
	plantOwn(t, home, ".claude/settings.json", document)
	own, err := ReadOwnSettings(home, "claude")
	if err != nil || !own.Found || !bytes.Equal(own.Document, document) || own.Source != ".claude/settings.json" {
		t.Fatalf("ReadOwnSettings = %+v, %v", own, err)
	}
	// A settings file that is a link to the owner's dotfiles is read through the link.
	target := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(target, []byte("model = \"o3\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(home, ".codex", "config.toml")); err != nil {
		t.Fatal(err)
	}
	own, err = ReadOwnSettings(home, "codex")
	if err != nil || !own.Found || string(own.Document) != "model = \"o3\"\n" || own.Source != ".codex/config.toml" {
		t.Fatalf("ReadOwnSettings through a link = %+v, %v", own, err)
	}
}

func TestReadOwnSettingsWithoutAFile(t *testing.T) {
	t.Parallel()
	own, err := ReadOwnSettings(t.TempDir(), "antigravity")
	if err != nil || own.Found || len(own.Document) != 0 || own.Source != ".gemini/antigravity-cli/settings.json" {
		t.Fatalf("ReadOwnSettings without a file = %+v, %v", own, err)
	}
}

func TestReadOwnSettingsLimits(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	plantOwn(t, home, ".cursor/cli-config.json", bytes.Repeat([]byte(" "), OwnSettingsLimit))
	if own, err := ReadOwnSettings(home, "cursor"); err != nil || len(own.Document) != OwnSettingsLimit {
		t.Fatalf("a file of exactly the limit = %d bytes, %v", len(own.Document), err)
	}
	plantOwn(t, home, ".cursor/cli-config.json", bytes.Repeat([]byte(" "), OwnSettingsLimit+1))
	if _, err := ReadOwnSettings(home, "cursor"); !errors.Is(err, ErrOwnSettingsTooLarge) {
		t.Fatalf("a file over the limit = %v, want ErrOwnSettingsTooLarge", err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude", "settings.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadOwnSettings(home, "claude"); !errors.Is(err, ErrOwnSettingsUnreadable) {
		t.Fatalf("a folder in place of the file = %v, want ErrOwnSettingsUnreadable", err)
	}
	if _, err := ReadOwnSettings(home, "opencode"); !errors.Is(err, ErrOwnSettingsHarness) {
		t.Fatalf("an unknown harness = %v, want ErrOwnSettingsHarness", err)
	}
	if _, err := ReadOwnSettings("relative/home", "claude"); !errors.Is(err, ErrOwnSettingsUnreadable) {
		t.Fatalf("a relative home folder = %v, want ErrOwnSettingsUnreadable", err)
	}
}
