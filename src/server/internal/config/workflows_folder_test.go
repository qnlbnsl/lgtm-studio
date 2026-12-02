package config

import (
	"path/filepath"
	"testing"
)

// The server's settings may name a folder of workflow files (stage 1, part 3, sprint A). The
// setting LGTM_WORKFLOWS_FOLDER names it as an absolute path, as LGTM_ROLES_FOLDER names the folder
// of role files. A relative path is refused, and an absent setting leaves the shipped workflow.
func TestWorkflowsFolderSetting(t *testing.T) {
	secret := writeSecret(t, "password\n", 0o600)
	folder := filepath.Join(t.TempDir(), "workflows")
	cfg := mustLoad(t, map[string]string{"LGTM_POSTGRES_PASSWORD_FILE": secret, "LGTM_WORKFLOWS_FOLDER": folder})
	if cfg.WorkflowsFolder != folder {
		t.Fatalf("The folder of workflow files is %q, want the folder that LGTM_WORKFLOWS_FOLDER names.", cfg.WorkflowsFolder)
	}
	if cfg := mustLoad(t, map[string]string{"LGTM_POSTGRES_PASSWORD_FILE": secret}); cfg.WorkflowsFolder != "" {
		t.Fatalf("Without the setting the folder of workflow files is %q, want none.", cfg.WorkflowsFolder)
	}
	for _, value := range []string{"workflows", "./workflows", "/workflows\x00"} {
		_, err := Load(lookupOf(map[string]string{"LGTM_POSTGRES_PASSWORD_FILE": secret, "LGTM_WORKFLOWS_FOLDER": value}))
		if err == nil || err.Error() != "LGTM_WORKFLOWS_FOLDER must be an absolute path" {
			t.Errorf("The folder %q returned %v, want the refusal of a path that is not absolute.", value, err)
		}
	}
}
