package link

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	bolt "go.etcd.io/bbolt"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/statetest"
)

// TestInstallOutputPassesTheFilter: a piece of an installation's output leaves the machine and
// survives a replay. The filter refuses empty pieces, pieces over 32 kibibytes, unknown harnesses,
// and pieces that hold a secret (stage 2, part 10, rule 52).
func TestInstallOutputPassesTheFilter(t *testing.T) {
	t.Parallel()
	piece := func(harness string, output []byte) *linkv1.Event {
		return &linkv1.Event{Number: 1, Report: &linkv1.Event_HarnessInstallOutput{
			HarnessInstallOutput: &linkv1.HarnessInstallOutput{Harness: harness, Output: output},
		}}
	}
	const secret = "fixture-install-secret-0123456789"
	const pieceLimit = 32 << 10
	filter := NewOutgoingFilter()
	filter.AddSecrets(secret)
	progress := piece("codex", nil)
	progress.GetHarnessInstallOutput().CommandId = "bad011ab-2222-7111-8888-0123456789ab"
	progress.GetHarnessInstallOutput().DownloadPercent = proto.Uint32(32)
	invalidPercent := proto.CloneOf(progress)
	invalidPercent.GetHarnessInstallOutput().DownloadPercent = proto.Uint32(101)
	for _, valid := range []*linkv1.Event{
		progress,
		piece("codex", []byte("Codex\nVersion: 0.172.0\nInstalling the pinned parts.\n")),
		piece("claude", bytes.Repeat([]byte("x"), pieceLimit)),
	} {
		if _, err := filter.filterReport(proto.CloneOf(valid)); err != nil {
			t.Fatalf("the filter refused a piece of %d bytes: %v", len(valid.GetHarnessInstallOutput().GetOutput()), err)
		}
		if !validAgentReport(valid) {
			t.Fatalf("the replay refused a piece of %d bytes", len(valid.GetHarnessInstallOutput().GetOutput()))
		}
	}
	for name, invalid := range map[string]*linkv1.Event{
		"empty":   piece("codex", nil),
		"percent": invalidPercent,
		"unknown": piece("unknown", []byte("Installed.\n")),
	} {
		if _, err := filter.filterReport(proto.CloneOf(invalid)); err == nil {
			t.Fatalf("the filter took the %s piece", name)
		}
		if validAgentReport(invalid) {
			t.Fatalf("the replay took the %s piece", name)
		}
	}
	if _, err := filter.filterReport(piece("codex", bytes.Repeat([]byte("x"), pieceLimit+1))); err == nil {
		t.Fatal("the filter took a piece above the 32-kibibyte limit")
	}
	if _, err := filter.filterReport(piece("codex", []byte("token "+secret+"\n"))); err == nil {
		t.Fatal("the filter took a piece that holds a secret")
	}
}

func TestInstallOutputSplitsAtPieceLimit(t *testing.T) {
	t.Parallel()
	const pieceLimit = 32 << 10
	first := bytes.Repeat([]byte("a"), pieceLimit)
	second := bytes.Repeat([]byte("b"), pieceLimit)
	last := []byte("Installed.\n")
	var pieces [][]byte
	write := installOutput(t.Context(), "codex", func(_ context.Context, event *linkv1.Event) (uint64, error) {
		pieces = append(pieces, event.GetHarnessInstallOutput().GetOutput())
		return uint64(len(pieces)), nil
	})
	write(bytes.Join([][]byte{first, second, last}, nil))
	if len(pieces) != 3 || !bytes.Equal(pieces[0], first) || !bytes.Equal(pieces[1], second) || !bytes.Equal(pieces[2], last) {
		t.Fatalf("the writer sent %d pieces, want two full pieces and the final line in order", len(pieces))
	}
}

func TestReplayFitsAnOlderInstallPiece(t *testing.T) {
	t.Parallel()
	const pieceLimit = 32 << 10
	db, err := statetest.Bolt(t, filepath.Join(t.TempDir(), "runner.db"), bolt.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Update(initializeStore); err != nil {
		t.Fatal(err)
	}
	opts, err := withStoreDefaults(StoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	store := &Store{db: db, opts: opts, events: eventSnapshot{next: 1}}
	output := bytes.Repeat([]byte("x"), pieceLimit+1)
	event := &linkv1.Event{
		HappenedAt: timestamppb.New(tNow),
		Report: &linkv1.Event_HarnessInstallOutput{
			HarnessInstallOutput: &linkv1.HarnessInstallOutput{Harness: "codex", Output: output},
		},
	}
	number := appendLinkFixture(t, store, storedReport(t, event))
	report := nextReplay(t, startReplay(t, store, 0), number)
	if got := report.GetHarnessInstallOutput().GetOutput(); !bytes.Equal(got, output[:pieceLimit]) {
		t.Fatalf("replay sent %d output bytes at the original event number, want %d", len(got), pieceLimit)
	}
}
