package harness

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestScanAcceptsNvmCheckout(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	nvm := filepath.Join(home, ".nvm")
	if err := os.MkdirAll(filepath.Join(nvm, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(nvm, "versions", "node", "v22.0.0", "bin")
	claude := writeFake(t, bin, "claude", standinVersion)
	got := Scan(context.Background(), ScanOptions{SearchPath: []string{bin}, Home: home})
	if f := find(t, got, Claude); !f.Installed || f.Version != "2.1.325" || f.Path != claude {
		t.Errorf("claude is %+v, want installed from nvm's checkout", f)
	}

	// The exemption covers the prefix and below, not a checkout above it.
	if err := os.Mkdir(filepath.Join(home, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	got = Scan(context.Background(), ScanOptions{SearchPath: []string{bin}, Home: home})
	if f := find(t, got, Claude); f.Installed || f.Problem != ProblemUntrusted {
		t.Errorf("claude is %+v, want %q in a home that is a checkout", f, ProblemUntrusted)
	}
}
