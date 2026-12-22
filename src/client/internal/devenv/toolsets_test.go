package devenv

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestToolsetDeclarationsAndDisabledInstall(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("The client resolves tools inside the Linux worker on Windows.")
	}
	checkout := manifestFixture(t, map[string]string{
		".nvmrc":              "987654321",
		".python-version":     "987654322",
		"pyproject.toml":      "[project]\nrequires-python = \">=987654322, <987654323\"\n",
		"rust-toolchain.toml": "[toolchain]\nchannel = '987654323.0.0'\n",
		"rust-toolchain":      "987654323.0.0\n",
		".java-version":       "987654324\n",
		".tool-versions":      "golang 987654325\nbun 987654326\nruby 9.0\n",
		"mise.toml":           "[tools]\ndeno = { version = '987654327' }\npnpm = '987654328'\n[env]\nnode = '0.0.0'\n",
	})
	state := t.TempDir()
	env := []string{"HOME=" + t.TempDir(), "PATH=/fixture-tools/bin",
		"LGTM_CLIENT_STATE_DIR=" + state, "LGTM_CLIENT_INSTALL_TOOLS=0"}
	_, err := Resolve(t.Context(), checkout, env)
	if err == nil {
		t.Fatal("missing tools were accepted")
	}
	for _, expected := range []string{"node (", "python (", "rust (", "java (", "go (", "bun (", "deno (", "pnpm (",
		".python-version", "pyproject.toml", "rust-toolchain.toml", ".java-version", ".tool-versions", "mise.toml",
		"client tools", "/opt/homebrew/bin", "installation is disabled"} {
		if !strings.Contains(err.Error(), expected) {
			t.Errorf("missing %q from %q", expected, err)
		}
	}
	if strings.Contains(err.Error(), "ruby") {
		t.Errorf("reported an unsupported tool: %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "tools")); !os.IsNotExist(err) {
		t.Fatalf("the disabled installer touched the state folder: %v", err)
	}
}

func TestManagedToolSelectionMountsOnlyTheVersion(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("The client resolves tools inside the Linux worker on Windows.")
	}
	state := t.TempDir()
	node := filepath.Join(state, "tools", "node", "26.14.2")
	put(t, filepath.Join(node, "bin", "node"), "#!/bin/sh\necho v26.14.2\n")
	checkout := manifestFixture(t, map[string]string{".nvmrc": "26"})
	env := []string{"HOME=" + t.TempDir(), "PATH=", "LGTM_CLIENT_STATE_DIR=" + state, "LGTM_CLIENT_INSTALL_TOOLS=0"}
	selected, err := Resolve(t.Context(), checkout, env)
	if err != nil || !slices.Equal(selected.ReadOnly, []string{node}) || selected.Versions["node"] != "26.14.2" {
		t.Fatalf("selected %v: %v", selected, err)
	}
}
