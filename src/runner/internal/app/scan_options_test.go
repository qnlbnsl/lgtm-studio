package app

import (
	"path/filepath"
	"testing"
)

// The scan looks for pinned parts in the cache of the state folder that the runner opened, also
// when Options.StateDir names a folder apart from the environment's (stage 2, part 10, rule 51).
func TestScanOptionsUseTheOpenedStateFolder(t *testing.T) {
	t.Parallel()
	home, state := t.TempDir(), t.TempDir()
	env := map[string]string{"HOME": home, "PATH": filepath.Join(home, "bin")}
	options := scanOptions(func(name string) string { return env[name] }, state)
	if want := filepath.Join(state, "adapter"); options.AdapterCache != want {
		t.Fatalf("AdapterCache = %q, want %q.", options.AdapterCache, want)
	}
	if options.Home != home || len(options.SearchPath) != 1 || options.SearchPath[0] != env["PATH"] {
		t.Fatalf("The scan lost the environment's home or search path: %+v.", options)
	}
}
