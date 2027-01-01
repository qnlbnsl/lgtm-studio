package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkAntigravityProfileSecrets(b *testing.B) {
	state := b.TempDir()
	for i := range 506 {
		home := filepath.Join(state, harnessHomesName, fmt.Sprintf("agent-%d", i))
		if err := os.MkdirAll(filepath.Join(home, ".config"), 0o700); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		if _, err := AntigravityProfileSecrets(state); err != nil {
			b.Fatal(err)
		}
	}
}
