package importpaths

import (
	"path"
	"testing"
)

func TestScannerOwnership(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ file, group, excluded string }{
		{"main.go", "Root", "src"},
		{"src/main.go", "src", "Root"},
		{"src/web/App.tsx", "src/web", "src"},
		{"apps/site/pages/home.tsx", "apps/site", "apps"},
		{"clients/web/pages/home.tsx", "clients", "clients/mobile"},
	} {
		dir := path.Dir(tc.file)
		if got := Group(tc.file); got != tc.group || !OwnsDirectory(got, dir) || OwnsDirectory(tc.excluded, dir) {
			t.Errorf("%s belongs only to %s among these groups, scanner returned %s", tc.file, tc.group, got)
		}
	}
}
