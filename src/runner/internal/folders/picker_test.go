package folders

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestPickerDistinguishesMissingPathFromFile(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	file := filepath.Join(home, "file")
	if err := os.WriteFile(file, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, path string
		want       linkv1.FolderRefusal
	}{
		{"missing", filepath.Join(home, "missing"), linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND},
		{"file", file, folderNotDirectory},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, got := Inspect(context.Background(), tc.path, home)
			if got != tc.want {
				t.Errorf("Inspect refusal = %v, want %v", got, tc.want)
			}
			_, got = ListChildren(context.Background(), tc.path, home, 0)
			if got != tc.want {
				t.Errorf("ListChildren refusal = %v, want %v", got, tc.want)
			}
			_, got = ScanFolder(context.Background(), tc.path, home, ScanOptions{})
			if got != tc.want {
				t.Errorf("ScanFolder refusal = %v, want %v", got, tc.want)
			}
		})
	}
}
