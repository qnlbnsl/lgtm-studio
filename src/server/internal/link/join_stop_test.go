package link_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
)

// TestJoinStoppedRequestIsNoOutage checks that a Join that is canceled, or that passes its
// deadline, is reported as such and not with the sentence of an unreachable database. The handler
// is called directly, because a Connect client ends a stopped call on its own side.
func TestJoinStoppedRequestIsNoOutage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	service := link.NewService(e.s, e.tokens, e.serverKey)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	cases := []struct {
		name     string
		ctx      context.Context
		code     connect.Code
		sentence string
	}{
		{"canceled", canceled, connect.CodeCanceled, publicerr.Canceled},
		{"deadline", expired, connect.CodeDeadlineExceeded, publicerr.TimedOut},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Serial. The cases share the join service and its records.
			_, msg := e.newToken(t)
			_, err := service.Join(c.ctx, request(msg, keyOf(byte(0x41+i)), "box"))
			ce := requireCode(t, c.name, err, c.code)
			if ce.Message() != c.sentence {
				t.Errorf("the message is %q, want %q", ce.Message(), c.sentence)
			}
			if ce.Meta().Get(refusalKey) != "" {
				t.Errorf("a stopped Join carries the reason %q, want none", ce.Meta().Get(refusalKey))
			}
		})
	}
	if n := e.machineCount(t); n != 0 {
		t.Errorf("the stopped Joins left %d machines, want none", n)
	}
}
