package settings

import "testing"

func TestWindowsWorkspace(t *testing.T) {
	t.Parallel()
	if !validWorkspace("D:\\Work files") || validWorkspace("D:\\foo\\..\\bar") || validWorkspace("D:\\foo:stream") {
		t.Fatal("incorrect Windows workspace validation")
	}
}
