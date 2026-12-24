package agents

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestSprint5CheckoutClaim(t *testing.T) {
	t.Parallel()
	t.Run("physical alias", func(t *testing.T) {
		t.Parallel()
		dir := claimTestRoot(t)
		savedPath := filepath.Join(dir, "saved")
		first := newClaimTestDirectory(t, savedPath)
		checkCheckoutClaimUntilBuffered(t, savedPath, first, func() (string, *os.File) {
			alias := filepath.Join(dir, "alias")
			if err := os.Rename(savedPath, alias); err != nil {
				t.Fatal("rename the held fixture directory")
			}
			second := openClaimTestDirectory(t, alias)
			requireClaimTestIdentity(t, first, second, true)
			return alias, second
		})
	})

	t.Run("same path", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(claimTestRoot(t), "saved")
		first := newClaimTestDirectory(t, path)
		checkCheckoutClaimUntilBuffered(t, path, first, func() (string, *os.File) {
			second := openClaimTestDirectory(t, path)
			requireClaimTestIdentity(t, first, second, true)
			return path, second
		})
	})

	t.Run("replacement at held path", func(t *testing.T) {
		t.Parallel()
		dir := claimTestRoot(t)
		path := filepath.Join(dir, "saved")
		first := newClaimTestDirectory(t, path)
		checkCheckoutClaimUntilBuffered(t, path, first, func() (string, *os.File) {
			if err := os.Rename(path, filepath.Join(dir, "moved")); err != nil {
				t.Fatal("rename the held fixture directory")
			}
			second := newClaimTestDirectory(t, path)
			requireClaimTestIdentity(t, first, second, false)
			return path, second
		})
	})

	t.Run("append returns zero without an error", func(t *testing.T) {
		t.Parallel()
		const (
			firstStart = "first-start"
			nextStart  = "next-start"
			accepted   = linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED
			changed    = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
		)
		path := filepath.Join(claimTestRoot(t), "saved")
		first := newClaimTestDirectory(t, path)
		next := openClaimTestDirectory(t, path)
		var claims checkoutClaims
		if reason := claims.claim(firstStart, path, first); reason != accepted {
			t.Fatalf("the first start could not claim the checkout, reason %d", reason)
		}
		number, err := claims.commitRelease(firstStart, func() (uint64, error) { return 0, nil })
		if number != 0 || err == nil {
			t.Error("a release append returning zero must return an error and no number")
		}
		if reason := claims.claim(nextStart, path, next); reason != changed {
			t.Fatalf("an unnumbered release must retain the claim, got reason %d", reason)
		}
		const releaseNumber = 17
		number, err = claims.commitRelease(firstStart, func() (uint64, error) { return releaseNumber, nil })
		if number != releaseNumber || err != nil {
			t.Fatal("the later release append must return its positive number")
		}
		if reason := claims.claim(nextStart, path, next); reason != accepted {
			t.Fatalf("the next start could not claim the checkout after the release was numbered, reason %d", reason)
		}
	})
}

func checkCheckoutClaimUntilBuffered(t *testing.T, path string, first *os.File, conflictingCheckout func() (string, *os.File)) {
	t.Helper()
	const (
		firstStart = "first-start"
		nextStart  = "next-start"
		accepted   = linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED
		changed    = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	)
	var claims checkoutClaims
	if reason := claims.claim(firstStart, path, first); reason != accepted {
		t.Fatalf("the first start could not claim the checkout, reason %d", reason)
	}
	nextPath, next := conflictingCheckout()
	unrelatedPath := filepath.Join(claimTestRoot(t), "unrelated")
	unrelated := newClaimTestDirectory(t, unrelatedPath)
	if reason := claims.claim("unrelated-start", unrelatedPath, unrelated); reason != accepted {
		t.Fatalf("a separate checkout was refused while the first held its claim, reason %d", reason)
	}
	if reason := claims.claim(nextStart, nextPath, next); reason != changed {
		t.Fatalf("a conflicting start must be refused before cleanup, got reason %d", reason)
	}

	// The lifecycle owner has observed group exit when it tries this append.
	full := errors.New("fixture buffer is full")
	attempts := 0
	number, err := claims.commitRelease(firstStart, func() (uint64, error) {
		attempts++
		return 0, full
	})
	if attempts != 1 || number != 0 || !errors.Is(err, full) {
		t.Fatal("one failed release append must return its failure without a number")
	}
	if reason := claims.claim(nextStart, nextPath, next); reason != changed {
		t.Fatalf("group exit without a numbered release must retain the claim, got reason %d", reason)
	}

	const releaseNumber = 17
	number, err = claims.commitRelease(firstStart, func() (uint64, error) {
		attempts++
		return releaseNumber, nil
	})
	if attempts != 2 || number != releaseNumber || err != nil {
		t.Fatal("one successful release append must return its durable number")
	}
	if reason := claims.claim(nextStart, nextPath, next); reason != accepted {
		t.Fatalf("the next start could not claim the checkout after the release was numbered, reason %d", reason)
	}
	if reason := claims.claim("another-unrelated-start", unrelatedPath, unrelated); reason != changed {
		t.Fatalf("the release retired an unrelated claim, got reason %d", reason)
	}
}

func claimTestRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("resolve the claim fixture directory")
	}
	return root
}

func newClaimTestDirectory(t *testing.T, path string) *os.File {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal("make the claim fixture directory")
	}
	return openClaimTestDirectory(t, path)
}

func openClaimTestDirectory(t *testing.T, path string) *os.File {
	t.Helper()
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal("open the claim fixture directory")
	}
	t.Cleanup(func() { _ = dir.Close() })
	return dir
}

func requireClaimTestIdentity(t *testing.T, first, second *os.File, same bool) {
	t.Helper()
	firstInfo, firstErr := first.Stat()
	secondInfo, secondErr := second.Stat()
	if firstErr != nil || secondErr != nil {
		t.Fatal("stat the two claim fixture directories")
	}
	if got := os.SameFile(firstInfo, secondInfo); got != same {
		t.Fatalf("claim test fixture has same physical directory %t, want %t", got, same)
	}
}
