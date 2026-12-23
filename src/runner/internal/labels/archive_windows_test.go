package labels

import "testing"

func TestWindowsLabelRequiresSafeComponents(t *testing.T) {
	t.Parallel()
	for _, name := range []string{`..\outside`, `docs\.git\config`, `C:\work`, "path:stream", "docs/aux.txt", "name."} {
		if ValidPath(name) == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if err := ValidPath("doc/notes.txt"); err != nil {
		t.Fatal(err)
	}
}
