package runner

import (
	"bytes"
	"context"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Finding m1 of the review of the client of 2026-12-02: a recovered keeper whose lease was free
// holds its end behind its reports, and the client holds the agent's commands until that end is
// read. A connection that closes before the end is read is a keeper lost without a handover, and
// the start ends with "exited", not "client updated", which the server reads as a resume. A
// handover that the client asked for still ends with "client updated".
func TestKeeperLostBeforeItsHeldEndEndsExited(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		heldEnd bool
		want    linkv1.AgentReportReason
	}{
		{name: "held end", heldEnd: true, want: reasonExited},
		{name: "handover", heldEnd: false, want: reasonClientUpdated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := &Runner{ctx: t.Context()}
			link := newKeeperLink(newKeeperConn(nil), &keeperv1.Attached{}, 0)
			link.heldEnd, link.handover = tc.heldEnd, make(chan struct{})
			l := newLead(runnerAgent, runnerStart, runnerRun)
			l.keeper, l.kept = link, true
			// The release is already under way, so that the test reads only the reason.
			l.release = &releaseJob{done: make(chan struct{})}
			r.keeperLost(l, link)
			if l.endReason != tc.want {
				t.Fatalf("the lost keeper ended the start with %s, want %s", l.endReason, tc.want)
			}
		})
	}
}

// Finding m2 of the review of the client of 2026-12-02: a secret that fits a whole frame but not
// the room beside the Attach reaches the keeper, and no secret reaches it twice. Before the fix,
// the Attach skipped that secret, the frames after it began one secret too early, and the client
// recorded the skipped secret as given.
func TestKeeperAttachGivesASecretThatFitsOnlyAWholeFrame(t *testing.T) {
	t.Parallel()
	// The entry of the large secret fills a whole frame of secrets: a tag, a length of three bytes
	// and the value.
	large := "secret-a-" + strings.Repeat("a", keeperSecretsRoom-4-len("secret-a-"))
	secrets := []string{large, "secret-b-value", "secret-c-value", "secret-d-value"}
	dir, err := os.MkdirTemp("", keeperSocketPrefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, keeperSocketName)
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	key := bytes.Repeat([]byte{7}, keeperSecretBytes)
	record := guardJournal{AgentID: "agent-secrets", StartID: "start-secrets", KeeperSocket: socket, KeeperSecret: hex.EncodeToString(key)}

	// The keeper's side counts every secret that it receives, until it has received as many as the
	// client holds.
	received := make(map[string]int)
	var mu sync.Mutex
	got := make(chan struct{})
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		total := 0
		add := func(values [][]byte) {
			mu.Lock()
			defer mu.Unlock()
			for _, value := range values {
				received[string(value)]++
				total++
			}
			if total == len(secrets) {
				close(got)
			}
		}
		first, err := readKeeperFrame(conn)
		if err != nil || first.GetAttach() == nil {
			return
		}
		add(first.GetAttach().GetSecrets().GetSecrets())
		if writeKeeperFrame(conn, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Attached{Attached: &keeperv1.Attached{
			ProtocolVersion: keeperProtocolVersion, AgentId: record.AgentID, StartId: record.StartID,
		}}}) != nil {
			return
		}
		for {
			frame, err := readKeeperFrame(conn)
			if err != nil {
				return
			}
			add(frame.GetFilterSecrets().GetSecrets())
		}
	}()

	r := &Runner{ctx: t.Context(), dir: t.TempDir(), opts: Options{Keepers: true, Secrets: func() []string { return secrets }}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	link, err := r.attachKeeper(ctx, record)
	if err != nil {
		t.Fatalf("the attach failed: %v", err)
	}
	defer link.conn.close()
	select {
	case <-got:
	case <-ctx.Done():
		t.Fatal("the keeper did not receive as many secrets as the client holds")
	}
	mu.Lock()
	defer mu.Unlock()
	for i, secret := range secrets {
		if received[secret] != 1 {
			t.Errorf("secret %d of %d bytes reached the keeper %d times, want once", i, len(secret), received[secret])
		}
	}
}

// Finding m3 of the review of the client of 2026-12-02: while the screening source cannot be
// read, a keeper's output report waits, and the reader of that keeper stands still. Once an end
// of the agent is asked for, such as the owner's stop, the report is given up, so that the reader
// goes on to the stop's outcome and the keeper's end. The output of an ending agent that cannot be
// screened is not sent, and the client records no fault.
func TestKeeperReportWaitingForScreeningGivesWayToAStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := newLead(runnerAgent, runnerStart, runnerRun)
		attempts := 0
		var r *Runner
		r = &Runner{ctx: t.Context(), dir: t.TempDir(), opts: Options{
			Emit: func(context.Context, *linkv1.Event) (uint64, error) {
				attempts++
				if attempts == 3 {
					// The owner stops the agent while the report waits.
					r.mu.Lock()
					l.endReason = reasonStopped
					r.mu.Unlock()
				}
				if attempts >= 20 {
					return 9, nil
				}
				return 0, ErrScreeningUnavailable
			},
		}}
		link := newKeeperLink(newKeeperConn(nil), &keeperv1.Attached{}, 0)
		l.keeper, l.kept = link, true
		report := &keeperv1.Report{Sequence: 1, Report: &keeperv1.Report_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
			AgentId: runnerAgent, StartId: runnerStart, Turn: 1,
		}}}
		if r.takeReport(l, link, report) {
			t.Fatalf("the report was numbered after %d attempts, although the agent was stopped while it waited", attempts)
		}
		if attempts >= 20 || link.taken != 0 {
			t.Fatalf("the report waited %d attempts and the keeper's sequence %d was taken", attempts, link.taken)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.fault != nil || l.endReason != reasonStopped {
			t.Fatalf("the given-up report left the fault %v and the end reason %s, want none and stopped", r.fault, l.endReason)
		}
	})
}
