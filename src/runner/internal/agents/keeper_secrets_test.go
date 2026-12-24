package agents

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// keeperSecretsList returns count secrets of size bytes each, all different.
func keeperSecretsList(count, size int) []string {
	values := make([]string, count)
	for i := range values {
		prefix := fmt.Sprintf("secret-%03d-", i)
		values[i] = prefix + strings.Repeat(string(rune('a'+i%26)), size-len(prefix))
	}
	return values
}

// Issue 1868: a list of secrets above one keeper frame reaches a keeper whole when the runner
// attaches it. The Attach carries what fits, and FilterSecrets frames carry the rest.
func TestKeeperAttachGivesAListAboveOneFrame(t *testing.T) {
	t.Parallel()
	// Eighty values of 1,500 bytes, the size of a signed web token, are about 120 kibibytes.
	secrets := keeperSecretsList(80, 1500)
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

	// The keeper's side reads the Attach and every frame after it, and gathers the secrets.
	received := make(map[string]struct{})
	var mu sync.Mutex
	got := make(chan struct{})
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		first, err := readKeeperFrame(conn)
		if err != nil || first.GetAttach() == nil {
			return
		}
		add := func(values [][]byte) {
			mu.Lock()
			defer mu.Unlock()
			for _, value := range values {
				received[string(value)] = struct{}{}
			}
			if len(received) == len(secrets) {
				close(got)
			}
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
		t.Fatalf("the attach with %d bytes of secrets failed: %v", len(secrets)*1500, err)
	}
	defer link.conn.close()
	select {
	case <-got:
	case <-ctx.Done():
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("the keeper received %d of %d secrets", len(received), len(secrets))
	}
}

// Issue 1868: the runner gives an attached keeper only the secrets that it does not have yet, each
// frame within the limit, however long the list grows.
func TestKeeperSecretsTravelInFrames(t *testing.T) {
	t.Parallel()
	link := newKeeperLink(newKeeperConn(nil), &keeperv1.Attached{}, 0)
	frames := func() [][][]byte {
		link.conn.mu.Lock()
		defer link.conn.mu.Unlock()
		var lists [][][]byte
		for _, frame := range link.conn.queue {
			if writeKeeperFrame(&bytes.Buffer{}, frame) != nil {
				t.Fatalf("a frame of %d secrets is above the frame limit", len(frame.GetFilterSecrets().GetSecrets()))
			}
			lists = append(lists, frame.GetFilterSecrets().GetSecrets())
		}
		link.conn.queue = nil
		return lists
	}
	secrets := keeperSecretsList(80, 1500)
	link.sendSecrets(secrets[:60])
	first := frames()
	link.sendSecrets(secrets)
	second := frames()
	link.sendSecrets(secrets)
	if len(first) < 2 || len(frames()) != 0 {
		t.Fatalf("the list went out in %d frames, and an unchanged list was sent again", len(first))
	}
	given := make(map[string]int)
	for _, list := range append(first, second...) {
		for _, value := range list {
			given[string(value)]++
		}
	}
	// A secret given twice, or never, fails here: the second call gives only the twenty new ones.
	for i, secret := range secrets {
		if given[secret] != 1 {
			t.Fatalf("secret %d was given %d times", i, given[secret])
		}
	}
}

// Issue 1867: a report that the keeper screened with an older list is screened again with the
// current list, and the agent goes on. The text keeps its byte count and its position, and the
// keeper gets the current list at once.
func TestKeeperReportScreenedAgainWithTheCurrentList(t *testing.T) {
	t.Parallel()
	const rotated = "rotated-sign-in-value-9f2c41d7e0"
	const text = "the new value " + rotated + " and the tail"
	var mu sync.Mutex
	var numbered []*linkv1.Event
	emit := func(_ context.Context, event *linkv1.Event) (uint64, error) {
		mu.Lock()
		defer mu.Unlock()
		// The link's final check refuses agent output that holds a value of its filter.
		if strings.Contains(event.GetThreadOutput().GetText().GetText(), rotated) {
			return 0, ErrStaleOutputScreening
		}
		numbered = append(numbered, event)
		return uint64(len(numbered)), nil
	}
	link := newKeeperLink(newKeeperConn(nil), &keeperv1.Attached{AgentId: "agent-rotated", StartId: "start-rotated"}, 0)
	// No keeper answers here, so every secret counts as confirmed.
	link.held = math.MaxUint64
	l := newLead("agent-rotated", "start-rotated", "run-runner")
	l.keeper, l.kept = link, true
	r := &Runner{
		ctx: t.Context(), dir: t.TempDir(), leads: map[string]*lead{l.id: l},
		opts: Options{Keepers: true, Emit: emit, Secrets: func() []string { return []string{"older-value", rotated} }},
	}
	report := keeperReport(4, &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
		AgentId: "agent-rotated", StartId: "start-rotated", RunId: "run-keeper", Turn: 1, ItemId: "item-rotated",
		Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT,
		Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: text, Position: 120}},
	}}})

	if !r.takeReport(l, link, report) || l.endReason != 0 {
		t.Fatalf("the agent ended with the reason %s", l.endReason)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(numbered) != 1 || link.taken != 4 {
		t.Fatalf("%d reports were numbered, and the keeper's sequence %d was taken", len(numbered), link.taken)
	}
	piece := numbered[0].GetThreadOutput().GetText()
	if strings.Contains(piece.GetText(), rotated) || !strings.Contains(piece.GetText(), keeperRedacted) ||
		len(piece.GetText()) != len(text) || piece.GetPosition() != 120 ||
		!strings.HasPrefix(piece.GetText(), "the new value ") || !strings.HasSuffix(piece.GetText(), " and the tail") {
		t.Fatalf("the report was numbered as %q at %d", piece.GetText(), piece.GetPosition())
	}
	link.conn.mu.Lock()
	defer link.conn.mu.Unlock()
	for _, frame := range link.conn.queue {
		for _, value := range frame.GetFilterSecrets().GetSecrets() {
			if string(value) == rotated {
				return
			}
		}
	}
	t.Fatal("the keeper did not get the current list")
}
