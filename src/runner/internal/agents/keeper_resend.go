package agents

import (
	"maps"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
)

// A runner can stop after it took some pieces of a text. The next runner gets the later pieces, but it
// never saw the text before them, and it does not know every secret of the runner before it, such as an
// old connection token. The keeper outlives both and has the texts and the secrets in memory. It masks
// what the attached runner cannot find: a secret that starts in a piece that this runner did not get,
// and a secret that this runner did not name (issue 2575). Everything else stays as it was, because the
// attached runner joins the pieces that it gets. The kept reports stay unmasked in memory, so each
// attach decides again. Nothing of this is written to a file.

// keeperPreviousLimit bounds the wait for the last frames of a runner that stopped.
const keeperPreviousLimit = 250 * time.Millisecond

// awaitPrevious waits until the frames of the runner before were read, because they can hold secrets
// that masked a report which that runner took.
func (k *keeper) awaitPrevious() {
	k.mu.Lock()
	previous := k.conn
	k.mu.Unlock()
	if previous == nil {
		return
	}
	select {
	case <-previous.read:
	case <-time.After(keeperPreviousLimit):
	}
}

func (g *pieceGuard) clone() pieceGuard {
	return pieceGuard{pieces: maps.Clone(g.pieces), full: g.full}
}

// screenLocked prepares reports for the attached runner, as copies.
func (k *keeper) screenLocked(reports ...*keeperv1.Report) []*keeperv1.Report {
	for _, report := range reports {
		length, text := k.screenLengths[report.GetSequence()]
		if text {
			// The report names the frames of this runner that screened it (issue 1876).
			report = proto.CloneOf(report)
			report.SecretFrames = k.filter.framesHeld(length)
		}
		waiting := waitingReport(report)
		waiting.frame, waiting.sent = uint64(length), true
		k.sent.waiting = append(k.sent.waiting, waiting)
	}
	k.sent.longest = k.filter.longest()
	return k.sent.release(k.filter.unseen, true)
}

// leftLocked follows the text of a report that a runner took.
func (k *keeper) leftLocked(report *keeperv1.Report) {
	length := k.screenLengths[report.GetSequence()]
	waiting := waitingReport(report)
	waiting.frame = uint64(length)
	k.left.waiting = append(k.left.waiting, waiting)
	k.left.longest = k.filter.longest()
	k.left.release(func(keeperSegment) []string { return nil }, true)
}

func (f *keeperFilter) longest() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return longestSecret(f.secrets)
}

// unseen lists the secrets that a piece lacked and that the attached runner cannot find in it.
func (f *keeperFilter) unseen(segment keeperSegment) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	lacked := f.secrets[min(segment.frame, uint64(len(f.secrets))):]
	if !segment.sent {
		return slices.Clone(lacked)
	}
	var foreign []string
	for _, secret := range lacked {
		if _, ok := f.foreign[secret]; ok {
			foreign = append(foreign, secret)
		}
	}
	return foreign
}
