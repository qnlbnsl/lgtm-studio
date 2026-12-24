package link

import (
	"sync/atomic"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// TestPermissionRequestWaitsForUnreadableSignIn checks the behaviour that issue 1286 asked about:
// while the sign-in file cannot be read, an agent's permission request is neither refused nor
// sent. The emitter answers that the report is not numbered yet, so the runner waits for the
// next space broadcast, and the request is numbered once the file reads again.
func TestPermissionRequestWaitsForUnreadableSignIn(t *testing.T) {
	t.Parallel()
	f, _ := newState(t)
	s := mustCreate(t, f, StoreOptions{})
	t.Cleanup(func() { _ = s.Close() })
	var unreadable atomic.Bool
	filter := NewCheckedOutgoingFilter(func() ([]string, error) {
		if unreadable.Load() {
			return nil, ErrCredentialScreening
		}
		return nil, nil
	})
	r := &runnerRun{
		ctx: t.Context(), store: s, opts: RunOptions{Filter: filter},
		prepared: true, runnerFault: make(chan error, 1),
	}
	r.keptStart = func(string) (bool, bool) { return false, true }
	request := requestAskedEvent(&linkv1.PermissionAsked{
		Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Title: "Run the tests",
		Subject: &linkv1.PermissionAsked_Command{Command: "go test ./..."},
	})

	unreadable.Store(true)
	if number, err := r.emitKept(t.Context(), proto.CloneOf(request)); number != 0 || err != nil {
		t.Fatalf("an unreadable sign-in file gave the permission request %d, %v instead of a wait", number, err)
	}
	if s.Len() != 0 {
		t.Fatal("the permission request was stored while the sign-in file could not be read")
	}
	select {
	case err := <-r.runnerFault:
		t.Fatalf("an unreadable sign-in file stopped the runner: %v", err)
	default:
	}

	unreadable.Store(false)
	if number, err := r.emitKept(t.Context(), proto.CloneOf(request)); number != 1 || err != nil {
		t.Fatalf("the permission request was numbered %d, %v after the sign-in file read again", number, err)
	}
}
