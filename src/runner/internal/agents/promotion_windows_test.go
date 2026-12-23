package agents

import (
	"errors"
	"os"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestNativeWindowsRefusesPromotionWithoutState(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if reply, refusal := StageChatPromotion(t.Context(), dir, dir, dir, nil); reply != nil || refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
		t.Fatal("staging did not refuse unsupported promotion")
	}
	if err := completeChatPromotion(t.Context(), dir, dir, nil); !errors.Is(err, errPromotionUnsupported) {
		t.Fatal("completion did not refuse unsupported promotion")
	}
	opts := Options{StateDir: dir}
	if ledger, err := opts.startPromotionLedger(t.Context(), "fixture", nil); ledger != nil || !errors.Is(err, errPromotionUnsupported) {
		t.Fatal("the native client opened a promotion ledger")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("promotion changed state")
	}
}
