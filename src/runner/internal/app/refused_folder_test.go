//go:build !windows

package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The desktop builds its message from these fields (src/client/electron/refused-folder.mjs).
func TestARefusedFolderIsNamedWithItsPermissions(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		below       string
		mode        os.FileMode
		permissions string
	}{
		"a folder above the state folder": {"", 0o775, "775"},
		"the state folder":                {"client", 0o750, "750"},
	} {
		for command, start := range map[string]func(Options) bool{
			"join": func(opts Options) bool {
				return Join(t.Context(), opts, "http://127.0.0.1:1", "lgtm1_unused") != nil
			},
			"run":          func(opts Options) bool { return Run(t.Context(), opts) == 1 },
			"check-folder": func(opts Options) bool { return CheckFolder(opts) == 1 },
		} {
			t.Run(name+" at "+command, func(t *testing.T) {
				event := "runner_start_failed"
				if command == "join" {
					event = "join_failed"
				}
				opts, log := appOptions(t)
				folder := filepath.Join(filepath.Dir(opts.StateDir), test.below)
				if err := os.MkdirAll(folder, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(folder, test.mode); err != nil {
					t.Fatal(err)
				}
				if !start(opts) {
					t.Fatal("the runner accepted the folder")
				}
				var line struct {
					Msg, Code, Folder, Permissions string
					Foreign                        bool
				}
				if err := json.Unmarshal(log.Bytes(), &line); err != nil {
					t.Fatalf("%v in %s", err, log)
				}
				if line.Msg != event || line.Code != "folder_refused" || line.Folder != folder ||
					line.Permissions != test.permissions || line.Foreign {
					t.Errorf("the record is %+v, want the folder %s and the permissions %s", line, folder, test.permissions)
				}
			})
		}
	}
}

func TestCheckFolderAcceptsAPrivateFolder(t *testing.T) {
	t.Parallel()
	opts, log := appOptions(t)
	if CheckFolder(opts) != 0 || log.Len() != 0 {
		t.Errorf("the check refused a private folder: %s", log)
	}
}
