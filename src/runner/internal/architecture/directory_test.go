//go:build archscan

package architecture

import (
	"os"
	"strings"
	"testing"
	"time"
)

// Run with -tags archscan and LGTM_ARCH_SCAN_DIR set to a checkout.
// LGTM_ARCH_SCAN_OUT writes a compressed scan for the graph test's LGTM_ARCH_SCAN_FILE.
// LGTM_ARCH_SCAN_DETAIL includes the endpoints, calls, stores and external dependencies.
// LGTM_ARCH_SCAN_STATE keeps the cache between runs.
func TestScanDirectory(t *testing.T) {
	t.Parallel()
	dir := os.Getenv("LGTM_ARCH_SCAN_DIR")
	if dir == "" {
		t.Fatal("Set LGTM_ARCH_SCAN_DIR to the checkout to scan.")
	}
	started := time.Now()
	scan, err := Scan(t.Context(), dir, Options{StateDir: os.Getenv("LGTM_ARCH_SCAN_STATE")})
	if err != nil {
		t.Fatalf("scan of %s: %v", dir, err)
	}
	elapsed := time.Since(started)
	packed, err := Pack(scan, 0)
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	if out := os.Getenv("LGTM_ARCH_SCAN_OUT"); out != "" {
		if err := os.WriteFile(out, packed, 0o600); err != nil {
			t.Fatalf("write %s: %v", out, err)
		}
	}
	t.Logf("scan of %s in %.1f seconds, %d bytes compressed, analyzers for %s\n%s", dir, elapsed.Seconds(), len(packed), strings.Join(Languages(), ", "), summarize(scan, os.Getenv("LGTM_ARCH_SCAN_DETAIL") != ""))
}
