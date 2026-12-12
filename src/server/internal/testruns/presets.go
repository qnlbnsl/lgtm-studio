package testruns

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

//go:embed presets/go.json presets/node-playwright.json presets/python.json
var presetFiles embed.FS

type presetSuite struct {
	Key   string   `json:"key"`
	Kind  string   `json:"kind"`
	OS    []string `json:"os,omitempty"`
	Needs struct {
		Tools []string `json:"tools"`
	} `json:"needs"`
	Prepare []string        `json:"prepare"`
	Paths   []string        `json:"paths,omitempty"`
	Network string          `json:"network,omitempty"`
	Go      json.RawMessage `json:"go,omitempty"`
}

// selectPreset builds the fallback definition for the markers of a source (rules 29, 35 and 36).
func selectPreset(markers []string) (approvedDefinition, bool, error) {
	has := make(map[string]bool, len(markers))
	for _, marker := range markers {
		has[marker] = true
	}
	var chosen []string
	if has["go.mod"] {
		chosen = append(chosen, "go")
	}
	if has["package.json"] && has["playwright"] {
		chosen = append(chosen, "node-playwright")
	}
	if has["pyproject.toml"] || has["requirements.txt"] {
		chosen = append(chosen, "python")
	}
	if len(chosen) == 0 {
		return approvedDefinition{}, false, nil
	}

	var definition struct {
		Suites []presetSuite `json:"suites"`
	}
	for _, name := range chosen {
		data, err := presetFiles.ReadFile("presets/" + name + ".json")
		if err != nil {
			return approvedDefinition{}, false, err
		}
		var suite presetSuite
		if err := testdefinition.StrictDecode(data, &suite); err != nil {
			return approvedDefinition{}, false, fmt.Errorf("read the %s preset: %w", name, err)
		}
		switch name {
		case "go":
			if has["go-darwin"] {
				suite.OS = []string{"linux", "macos"}
			}
		case "node-playwright":
			switch {
			case has["pnpm-lock.yaml"]:
				suite.Prepare[0] = "pnpm install --frozen-lockfile"
				suite.Needs.Tools = []string{"node", "pnpm"}
			case has["package-lock.json"]:
				suite.Prepare[0] = "npm ci"
			}
		case "python":
			if has["uv.lock"] {
				suite.Prepare = []string{"uv sync"}
				suite.Needs.Tools = []string{"uv"}
			} else if !has["requirements.txt"] {
				suite.Prepare[0] = `python3 -m venv "$HOME/venv" && "$HOME/venv/bin/pip" install .`
			}
		}
		definition.Suites = append(definition.Suites, suite)
	}
	data, err := json.MarshalIndent(definition, "", "  ")
	if err != nil {
		return approvedDefinition{}, false, err
	}
	sum := sha256.Sum256(data)
	return approvedDefinition{Text: string(data), SHA256: sum[:]}, true, nil
}

// rememberSourcePreset chooses the fallback for this source and saves the same choice for Settings.
func rememberSourcePreset(ctx context.Context, tx *store.Tx, repositoryID string, markers []string) (approvedDefinition, bool, error) {
	preset, found, err := selectPreset(markers)
	if err != nil {
		return approvedDefinition{}, false, err
	}
	var definition *string
	if found {
		definition = &preset.Text
	}
	_, err = tx.Exec(ctx, `
INSERT INTO test_repository_presets (repository_id, definition, sha256) VALUES ($1, $2, $3)
ON CONFLICT (repository_id) DO UPDATE SET definition = EXCLUDED.definition, sha256 = EXCLUDED.sha256
WHERE test_repository_presets.sha256 IS DISTINCT FROM EXCLUDED.sha256`, repositoryID, definition, preset.SHA256)
	return preset, found, err
}

func readRecordedPreset(ctx context.Context, q machines.Querier, repositoryID string) (approvedDefinition, bool, error) {
	var preset approvedDefinition
	err := q.QueryRow(ctx, `SELECT definition, sha256 FROM test_repository_presets WHERE repository_id = $1 AND definition IS NOT NULL`,
		repositoryID).Scan(&preset.Text, &preset.SHA256)
	if errors.Is(err, pgx.ErrNoRows) {
		return approvedDefinition{}, false, nil
	}
	return preset, err == nil, err
}
