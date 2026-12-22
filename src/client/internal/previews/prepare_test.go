package previews

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportPreparation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ names, step string }{
		{"package.json pnpm-lock.yaml", "pnpm install --frozen-lockfile --ignore-scripts"},
		{"package.json package-lock.json", "npm ci --ignore-scripts"},
		{"package.json yarn.lock", "yarn install --frozen-lockfile --ignore-scripts"},
		{"requirements.txt", "--only-binary=:all:"}, {"go.mod go.sum", "go mod verify"}, {"uv.lock", "uv sync --frozen"},
		{"package.json pnpm-lock.yaml yarn.lock", "error"}, {"package.json .pnpmfile.cjs pnpm-lock.yaml", "error"}, {"package.json", "error"},
	} {
		dir := t.TempDir()
		for _, name := range strings.Fields(tc.names) {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(""), 0600); err != nil {
				t.Fatal(err)
			}
		}
		plan, err := packageSteps(dir)
		if tc.step == "error" {
			if err == nil {
				t.Fatal(tc.names)
			}
			continue
		}
		if err != nil || !strings.Contains(strings.Join(plan, " "), tc.step) {
			t.Fatal(tc.names, plan, err)
		}
	}
}
