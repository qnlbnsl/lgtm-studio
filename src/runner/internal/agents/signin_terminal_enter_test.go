package agents

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

type timedWrites struct {
	writes [][]byte
	at     []time.Time
}

func (w *timedWrites) Write(p []byte) (int, error) {
	w.writes = append(w.writes, bytes.Clone(p))
	w.at = append(w.at, time.Now())
	return len(p), nil
}

// Claude Code 2.1.322 keeps the Enter key of a long code as text when both arrive in one read.
func TestAuthorizationCodeEnterIsWrittenAlone(t *testing.T) {
	t.Parallel()
	code := bytes.Repeat([]byte("A1b2C3d4"), 11)
	var w timedWrites
	if err := writeAuthorizationCode(&w, append(bytes.Clone(code), '\r'), make(chan struct{})); err != nil {
		t.Fatal(err)
	}
	if len(w.writes) != 2 || !bytes.Equal(w.writes[0], code) || !bytes.Equal(w.writes[1], []byte("\r")) {
		t.Fatalf("writes = %q, want the code and then the Enter key alone", w.writes)
	}
	if gap := w.at[1].Sub(w.at[0]); gap < signInEnterPause {
		t.Fatalf("Enter key followed the code after %v, want at least %v", gap, signInEnterPause)
	}
}

func TestAuthorizationCodeEnterIsNotWrittenAfterStop(t *testing.T) {
	t.Parallel()
	stop := make(chan struct{})
	close(stop)
	var w timedWrites
	if err := writeAuthorizationCode(&w, []byte("code\r"), stop); !errors.Is(err, errSignInWriteStopped) {
		t.Fatalf("err = %v, want errSignInWriteStopped", err)
	}
	if len(w.writes) != 1 || !bytes.Equal(w.writes[0], []byte("code")) {
		t.Fatalf("writes = %q, want only the code", w.writes)
	}
}
