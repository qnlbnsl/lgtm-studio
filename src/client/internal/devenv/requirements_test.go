package devenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func manifestFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	checkout := t.TempDir()
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(checkout, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return checkout
}

func TestStudioRequirements(t *testing.T) {
	t.Parallel()
	r, err := readRequirements(manifestFixture(t, map[string]string{
		".nvmrc":       "26\n",
		"package.json": `{"engines":{"node":">=26.13 <27"},"packageManager":"pnpm@12.16.1"}`,
		"go.mod":       "module example\n\ngo 1.26.0\n\ntoolchain go1.26.11\n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !r.node.matches("26.13.0") || !r.node.matches("26.14.1") || r.node.matches("24.14.0") ||
		r.node.matches("26.12.9") || r.node.matches("27.0.0") {
		t.Errorf("wrong Node.js range for %s", r.node)
	}
	if r.managerName != "pnpm" || !r.manager.matches("12.16.1") || r.manager.matches("12.16.2") {
		t.Errorf("wrong package manager %s %s", r.managerName, r.manager)
	}
	if !r.goTool.matches("1.26.11") || r.goTool.matches("1.26.9") || r.goTool.matches("1.27.0") {
		t.Errorf("wrong Go pin for %s", r.goTool)
	}
}

func TestCheckoutRequirements(t *testing.T) {
	t.Parallel()
	for _, files := range []map[string]string{
		nil,
		{"package.json": `{"scripts":{"preinstall":"exit 1"}}`, ".envrc": "exit 1"},
	} {
		r, err := readRequirements(manifestFixture(t, files))
		if err != nil || r.node.required() || r.manager.required() || r.goTool.required() {
			t.Fatalf("unexpected requirements %+v, %v", r, err)
		}
	}
	r, err := readRequirements(manifestFixture(t, map[string]string{
		".node-version": "# pin\nv22.14.2  # patch\r\n",
		".nvmrc":        "22.x",
		"package.json":  `{"engines":{"node":"^20.19 || >=22.12"}}`,
		"go.mod":        "module example\ngo 1.22\nrequire (\n go v1.0.0\n)\n",
		"go.work":       "go 1.24.1 // newer\ntoolchain default\nuse .\n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !r.node.matches("22.14.2") || r.node.matches("22.14.3") || r.node.matches("20.19.0") {
		t.Errorf("wrong intersection for %s", r.node)
	}
	if !r.goTool.matches("1.25.0") || r.goTool.matches("1.24.0") || !r.goTool.matches("1.24.1") {
		t.Errorf("wrong Go minimum for %s", r.goTool)
	}
}

func TestGoRequirementsWithoutLanguageDirective(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		contents   string
		allowNewer bool
	}{
		{"module example\n", true},
		{"module example\ntoolchain default\n", true},
		{"module example\ntoolchain go1.20\n", false},
	} {
		r, err := readRequirements(manifestFixture(t, map[string]string{"go.mod": tc.contents}))
		if err != nil || !r.goTool.required() || !r.goTool.matches("1.20.0") || r.goTool.matches("1.20.1") != tc.allowNewer {
			t.Errorf("wrong Go requirement for %q, got %s, %v", tc.contents, r.goTool, err)
		}
	}
}

func TestPackageManagerPins(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"npm", "pnpm", "yarn"} {
		files := map[string]string{"package.json": `{"packageManager":"` + name + "@4.10.0+sha512." + strings.Repeat("ab", 64) + `"}`}
		r, err := readRequirements(manifestFixture(t, files))
		if err != nil || !r.node.required() || r.managerName != name || !r.manager.matches("4.10.0") || r.manager.matches("4.9.0") {
			t.Errorf("wrong requirements for %s, got %+v, %v", name, r, err)
		}
	}
}

func TestInvalidOrConflictingRequirements(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		files map[string]string
		want  []string
	}{
		{map[string]string{".nvmrc": "22", ".node-version": "20.1.0"}, []string{"conflict", ".nvmrc", ".node-version"}},
		{map[string]string{".nvmrc": "24.14.0", "package.json": `{"engines":{"node":">=26.13 <27"}}`}, []string{"conflict", ".nvmrc", "engines.node", "24.14.0", ">=26.13"}},
		{map[string]string{"go.mod": "go 1.24\n", "go.work": "toolchain go1.23.9"}, []string{"conflict", "go.mod", "go.work"}},
		{map[string]string{"go.mod": "toolchain go1.22.0", "go.work": "toolchain go1.22.1"}, []string{"conflict", "toolchain"}},
		{map[string]string{"go.mod": "go 1.26\ngo 1.27"}, []string{"go.mod", "repeated"}},
		{map[string]string{"go.work": "toolchain go1.24-secret"}, []string{"go.work", "toolchain"}},
		{map[string]string{".node-version": ""}, []string{".node-version"}},
		{map[string]string{".nvmrc": "$(secret)"}, []string{".nvmrc"}},
		{map[string]string{".nvmrc": "22\nsecret"}, []string{".nvmrc"}},
		{map[string]string{"package.json": "secret"}, []string{"package.json"}},
		{map[string]string{"package.json": `{"engines":{"node":"20 || secret"}}`}, []string{"engines.node"}},
		{map[string]string{"package.json": `{"packageManager":"pnpm@latest"}`}, []string{"packageManager", "exact"}},
		{map[string]string{"package.json": `{"packageManager":"yarn@1.2.3+sha512.secret"}`}, []string{"Corepack"}},
		{map[string]string{"package.json": `{"packageManager":"secret@1.2.3"}`}, []string{"packageManager"}},
		{map[string]string{"package.json": strings.Repeat(" ", maxManifestBytes+1)}, []string{"package.json", "1 MiB"}},
	} {
		checkout := manifestFixture(t, tc.files)
		_, err := readRequirements(checkout)
		if err == nil {
			t.Fatalf("expected rejection mentioning %v", tc.want)
		}
		for _, part := range tc.want {
			if !strings.Contains(err.Error(), part) {
				t.Errorf("expected %q to contain %q", err, part)
			}
		}
		if strings.Contains(err.Error(), checkout) || strings.Contains(err.Error(), "secret") {
			t.Errorf("checkout details in diagnostic %q", err)
		}
	}
}

func TestManifestMustBeRegular(t *testing.T) {
	t.Parallel()
	checkout := manifestFixture(t, map[string]string{"valid": "22"})
	if err := os.Symlink("valid", filepath.Join(checkout, ".nvmrc")); err != nil {
		t.Fatal(err)
	}
	if _, err := readRequirements(checkout); err == nil || !strings.Contains(err.Error(), "regular") {
		t.Errorf("symlink error = %v", err)
	}
	checkout = t.TempDir()
	if err := os.Mkdir(filepath.Join(checkout, "go.mod"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := readRequirements(checkout); err == nil || !strings.Contains(err.Error(), "regular") {
		t.Errorf("directory error = %v", err)
	}
}
