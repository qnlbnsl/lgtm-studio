package link

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestBusyFolderReadsGiveACode checks point 1 of issue 1703: while two earlier reads hold both
// permits, for example on a stalled read of the sign-in file, a folder command is refused at once
// and the client writes a diagnostic code. After one read returns, the next command is inspected.
func TestBusyFolderReadsGiveACode(t *testing.T) {
	original := inspectFolder
	t.Cleanup(func() { inspectFolder = original })
	inspectFolder = func(context.Context, string, string, folders.Look) (*linkv1.FolderFacts, linkv1.FolderRefusal) {
		return &linkv1.FolderFacts{}, linkv1.FolderRefusal_FOLDER_REFUSAL_UNSPECIFIED
	}

	var logs bytes.Buffer
	h := newCommandHandler(nil, nil, nil, nil, slog.New(slog.NewJSONHandler(&logs, nil)))
	base := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	clock := serverClock{serverTime: base, proofOK: true, elapsed: func() (time.Duration, error) { return time.Second, nil }}
	action := &linkv1.LookAtFolder{Path: "/fixture", OperationId: "fixture-operation"}
	h.folderReads <- struct{}{}
	h.folderReads <- struct{}{}

	h.startFolder(t.Context(), commandAttempt{id: "busy"}, action, clock, base, base.Add(time.Minute))
	busy := <-h.folderCompleted
	h.folder.cancel()
	if busy.expired || busy.facts != nil || busy.refusal != linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE {
		t.Fatalf("a command without a free permit gave %+v", busy)
	}
	if strings.Count(logs.String(), `"code":"folder_reads_busy"`) != 1 {
		t.Fatalf("a command without a free permit wrote no diagnostic code: %s", logs.String())
	}

	<-h.folderReads
	h.startFolder(t.Context(), commandAttempt{id: "next"}, action, clock, base, base.Add(time.Minute))
	next := <-h.folderCompleted
	h.folder.cancel()
	if next.facts == nil {
		t.Fatalf("the next command after a returned read was not inspected: %+v", next)
	}
	if strings.Count(logs.String(), `"code":"folder_reads_busy"`) != 1 {
		t.Error("an inspected command wrote the diagnostic code of a busy read")
	}
}
