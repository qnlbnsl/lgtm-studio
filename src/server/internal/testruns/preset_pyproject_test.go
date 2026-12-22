package testruns

import (
	"strings"
	"testing"
)

func TestPythonPresetPreparesAPyprojectWithoutARequirementsFile(t *testing.T) {
	t.Parallel()
	preset, found, err := selectPreset([]string{"pyproject.toml"})
	if err != nil || !found {
		t.Fatalf("The Python preset was not selected: %v.", err)
	}
	definition, err := ParseDefinition(preset.Text)
	if err != nil {
		t.Fatal(err)
	}
	commands := definition.Suites[0].Prepare
	if len(commands) != 1 || !strings.HasSuffix(commands[0], "install .") {
		t.Errorf("The preset needs to install the project described by pyproject.toml: %v.", commands)
	}
}
