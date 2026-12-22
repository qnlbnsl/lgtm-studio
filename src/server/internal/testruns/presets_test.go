package testruns

import (
	"crypto/sha256"
	"encoding/json"
	"slices"
	"testing"
)

func TestShippedTestSettings(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name    string
		markers []string
		want    []string
	}{
		{"unmatched", []string{"package.json", "go-darwin", "uv.lock"}, nil},
		{"all", []string{"uv.lock", "pyproject.toml", "package.json", "playwright", "go.mod", "pnpm-lock.yaml", "go-darwin"}, []string{"go", "browser", "python"}},
		{"other lockfiles", []string{"go.mod", "requirements.txt", "package.json", "playwright", "package-lock.json"}, []string{"go", "browser", "python"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			chosen, found, err := selectPreset(tt.markers)
			if err != nil || found != (len(tt.want) > 0) {
				t.Fatalf("preset found = %v, error = %v", found, err)
			}
			if !found {
				return
			}
			sum := sha256.Sum256([]byte(chosen.Text))
			if !slices.Equal(chosen.SHA256, sum[:]) {
				t.Fatal("the digest does not match the definition sent to the runner")
			}
			definition, err := ParseDefinition(chosen.Text)
			if err != nil {
				t.Fatalf("the shipped definition is invalid: %v", err)
			}
			var keys []string
			for _, suite := range definition.Suites {
				keys = append(keys, suite.Key)
			}
			if !slices.Equal(keys, tt.want) {
				t.Fatalf("suites = %v, want %v", keys, tt.want)
			}
			goSuite, browser, python := definition.Suites[0], definition.Suites[1], definition.Suites[2]
			wantOS := []string{"linux"}
			wantNode := "npm ci"
			wantPython := `python3 -m venv "$HOME/venv" && "$HOME/venv/bin/pip" install -r requirements.txt`
			if tt.name == "all" {
				wantOS = append(wantOS, "macos")
				wantNode = "pnpm install --frozen-lockfile"
				wantPython = "uv sync"
			}
			var raw struct {
				Suites []struct {
					Go struct {
						Packages []string `json:"packages"`
					} `json:"go"`
				} `json:"suites"`
			}
			if err := json.Unmarshal([]byte(chosen.Text), &raw); err != nil {
				t.Fatal(err)
			}
			if goSuite.Kind != "go" || !slices.Equal(goSuite.OS, wantOS) ||
				!slices.Equal(goSuite.Prepare, []string{"go mod download"}) ||
				!slices.Equal(raw.Suites[0].Go.Packages, []string{"./..."}) ||
				!slices.Equal(goSuite.Paths, []string{"*.go", "go.mod", "go.sum", "testdata", "**/testdata/**"}) {
				t.Errorf("Go suite = %+v", goSuite)
			}
			if browser.Kind != "playwright" || browser.Network != "loopback" ||
				!slices.Equal(browser.Prepare, []string{wantNode, `PATH="$PWD/node_modules/.bin:$PATH" playwright install chromium`}) {
				t.Errorf("browser suite = %+v", browser)
			}
			if python.Kind != "pytest" || !slices.Equal(python.Prepare, []string{wantPython}) {
				t.Errorf("Python suite = %+v", python)
			}
			slices.Reverse(tt.markers)
			reordered, _, err := selectPreset(tt.markers)
			if err != nil || chosen.Text != reordered.Text {
				t.Errorf("reordering the markers changed the definition: %v", err)
			}
		})
	}
}
