package signing

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSigningHasNoTerminalAndStopsItsGroup(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	cmd := exec.CommandContext(ctx, "sh", "-c", `
		test -t 0 && exit 2
		if read -r line; then exit 3; fi
		if ( : </dev/tty ) 2>/dev/null; then exit 4; fi
		printf 'no terminal\n'
		sleep 60 &
		wait
	`)
	start := time.Now()
	out, _, err := run(ctx, 150*time.Millisecond, cmd)
	// A surviving child keeps the pipes open until the one-second WaitDelay expires.
	if !errors.Is(err, ErrUnlock) || strings.TrimSpace(string(out)) != "no terminal" || time.Since(start) > 900*time.Millisecond {
		t.Fatalf("The command returned %q and %v after %s.", out, err, time.Since(start))
	}
}
