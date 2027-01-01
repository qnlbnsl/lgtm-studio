//go:build !windows

package previews

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The store goes after the installation, unless the installed packages link to it.
func TestPreparationRemovesPackageStore(t *testing.T) {
	for name, linked := range map[string]bool{"copied packages": false, "global virtual store": true} {
		t.Run(name, func(t *testing.T) {
			dir, home, bin := t.TempDir(), t.TempDir(), t.TempDir()
			for file, body := range map[string]string{"package.json": `{"name":"app"}`, "pnpm-lock.yaml": "lockfileVersion: '9.0'\n"} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			folder := "files"
			if linked {
				folder = "links"
			}
			pnpm := "#!/bin/sh\nfor last; do :; done\nmkdir -p \"$last/v11/" + folder + "\" && echo \"$last\" > \"$HOME/used\"\n"
			if err := os.WriteFile(filepath.Join(bin, "pnpm"), []byte(pnpm), 0o700); err != nil {
				t.Fatal(err)
			}
			steps, err := packageSteps(dir, []string{"package.json"}, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "set -eu\n"+strings.Join(steps, "\n"))
			cmd.Dir, cmd.Env = dir, []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin"}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("The preparation ended with %v: %s", err, out)
			}
			store := filepath.Join(home, "package-store")
			if used, _ := os.ReadFile(filepath.Join(home, "used")); strings.TrimSpace(string(used)) != store {
				t.Fatalf("pnpm used the store %q.", used)
			}
			if _, err := os.Stat(store); os.IsNotExist(err) == linked {
				t.Fatalf("The store exists: %v, want %v.", err == nil, linked)
			}
		})
	}
}
