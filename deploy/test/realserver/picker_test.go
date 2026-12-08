package realserver

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// pickerControls prepares folders on this fixture's client, and can disconnect only that client.
func (s *stack) pickerControls(t *testing.T, mux *http.ServeMux) {
	root := filepath.Join(filepath.Dir(s.checkout), "picker-folders")
	repo := filepath.Join(root, "nested", "picker-repository")
	for _, dir := range []string{repo, filepath.Join(root, ".hidden")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "file"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "git", "init", "--quiet", "--template=", "--initial-branch=main", repo)
	command.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("Could not prepare the picker repository: %v. %s", err, output)
	}
	mux.HandleFunc("GET /picker", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"root": root})
	})
	mux.HandleFunc("POST /picker-disconnect", func(w http.ResponseWriter, _ *http.Request) {
		s.clientCancel()
		w.WriteHeader(http.StatusNoContent)
	})
}
