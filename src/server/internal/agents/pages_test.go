package agents

import (
	"context"
	"math"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestToolOutputPagesStoreWholeOutput(t *testing.T) {
	t.Parallel()
	f := newThreadOutputFixture(t)
	itemID := recordsID(t)
	beforeBinding := f.state(t)
	f.apply(t, f.machine, toolOutputChunk(itemID, 0, "Unbound output."))
	f.requireUnchanged(t, beforeBinding)

	update := toolOutput(itemID, "Read a file", 1, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS)
	update.GetTool().Kind = linkv1.ToolKind_TOOL_KIND_READ
	update.GetTool().Preview = "First line."
	f.apply(t, f.machine, update)

	var expected strings.Builder
	for i := range 19 {
		chunk := strings.Repeat(string(rune('a'+i)), 16_384)
		f.apply(t, f.machine, toolOutputChunk(itemID, uint32(expected.Len()), chunk))
		expected.WriteString(chunk)
	}
	beforeReplay := f.state(t)
	f.apply(t, f.machine, toolOutputChunk(itemID, 16_383, "ab"))
	f.requireUnchanged(t, beforeReplay)

	reply := readSavedToolOutput(t, f, 2)
	if reply.GetText() != expected.String() || reply.GetCut() {
		t.Errorf("The running tool returned %d bytes and cut=%t, want %d exact bytes and no cut.", len(reply.GetText()), reply.GetCut(), expected.Len())
	}

	// A bad offset must preserve the stored output and report a gap in the thread.
	f.apply(t, f.machine, toolOutputChunk(itemID, uint32(expected.Len()+1), "A gap."))
	f.apply(t, f.machine, toolOutputChunk(itemID, math.MaxUint32, "Outside the cap."))
	f.apply(t, f.machine, toolOutputChunk(itemID, uint32(expected.Len()), "café"))
	expected.WriteString("café")
	for expected.Len() < 1_048_576 {
		chunk := strings.Repeat("z", min(16_384, 1_048_576-expected.Len()))
		f.apply(t, f.machine, toolOutputChunk(itemID, uint32(expected.Len()), chunk))
		expected.WriteString(chunk)
	}
	f.apply(t, f.machine, toolOutputChunk(itemID, uint32(expected.Len()), "Beyond the cap."))
	update.GetTool().Revision = 2
	update.GetTool().Status = linkv1.ToolStatus_TOOL_STATUS_COMPLETED
	update.GetTool().OutputBytes = uint64(expected.Len())
	update.GetTool().OutputCut = true
	f.apply(t, f.machine, update)

	reply = readSavedToolOutput(t, f, 2)
	if reply.GetText() != expected.String() || !reply.GetCut() {
		t.Errorf("The completed tool returned %d bytes and cut=%t, want %d exact bytes and a cut.", len(reply.GetText()), reply.GetCut(), expected.Len())
	}

	items := readSavedThreadPage(t, f, 4).GetItems()
	if len(items) != 3 || items[1].GetNumber() != 2 || items[2].GetNote().GetKind() != webv1.ThreadNoteKind_THREAD_NOTE_KIND_OUTPUT_MISSING {
		t.Fatal("The page did not retain the tool followed by one gap note.")
	}
	tool := items[1].GetTool()
	if tool.GetTitle() != "Read a file" || tool.GetKind() != webv1.ToolKind_TOOL_KIND_READ ||
		tool.GetPreview() != "First line." || tool.GetStatus() != webv1.ToolStatus_TOOL_STATUS_COMPLETED ||
		tool.GetOutputBytes() != uint64(expected.Len()) || !tool.GetOutputCut() {
		t.Fatalf("The page did not project the stored tool details. Got %v.", tool)
	}

	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		_, err := readToolOutput(ctx, tx, f.agentID, 1)
		return err
	})
	if err == nil || err.Error() != "The tool call was not found." {
		t.Errorf("Reading the goal as a tool returned %v.", err)
	}
}

func TestToolOutputPagesReturnContiguousStoredItems(t *testing.T) {
	t.Parallel()
	f := newThreadOutputFixture(t)
	seedThreadWatchWindow(t, f, 1299, "Answer", "Goal", "", false)

	before := uint64(math.MaxUint64)
	for last := uint64(1300); last != 0; {
		page := readSavedThreadPage(t, f, before)
		items := page.GetItems()
		wantCount := int(min(last, 200))
		if len(items) != wantCount || page.GetHasOlderItems() != (last > 200) {
			t.Fatalf("The page ending at %d returned %d items and older=%t.", last, len(items), page.GetHasOlderItems())
		}
		first := last - uint64(wantCount) + 1
		for offset, item := range items {
			if want := first + uint64(offset); item.GetNumber() != want || item.GetThreadRevision() != want {
				t.Fatalf("Item %d has number %d and revision %d.", want, item.GetNumber(), item.GetThreadRevision())
			}
		}
		before, last = first, first-1
	}
	if page := readSavedThreadPage(t, f, before); len(page.GetItems()) != 0 || page.GetHasOlderItems() {
		t.Fatal("The cursor at the first item returned older items.")
	}

	err := f.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		_, err := tx.Exec(ctx, "UPDATE thread_items SET text = $2 WHERE agent_id = $1 AND number >= 1269",
			f.agentID, strings.Repeat("é", 16_384))
		return err
	})
	requireRecordsWrite(t, err, "The fixture could not write the full-size answers.")
	update := toolOutput(recordsID(t), "", 1, linkv1.ToolStatus_TOOL_STATUS_PENDING)
	update.GetTool().Preview = "é"
	f.apply(t, f.machine, update)

	page := readSavedThreadPage(t, f, 1302)
	items := page.GetItems()
	if len(items) != 32 || items[0].GetNumber() != 1270 || items[31].GetNumber() != 1301 || !page.GetHasOlderItems() {
		t.Fatal("The byte-limited page did not count the preview against its allowance.")
	}
}

func TestToolOutputPagesRequireSession(t *testing.T) {
	t.Parallel()
	service := &Service{}
	_, err := service.GetToolOutput(t.Context(), connect.NewRequest(&webv1.GetToolOutputRequest{}))
	requireThreadRPCError(t, err, connect.CodeUnauthenticated, "Sign in to continue.")
	_, err = service.ListThreadItems(t.Context(), connect.NewRequest(&webv1.ListThreadItemsRequest{}))
	requireThreadRPCError(t, err, connect.CodeUnauthenticated, "Sign in to continue.")
}

func toolOutputChunk(itemID string, position uint32, text string) *linkv1.ThreadOutput {
	return &linkv1.ThreadOutput{
		ItemId: itemID, Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOL_OUTPUT,
		Part: &linkv1.ThreadOutput_ToolOutput{ToolOutput: &linkv1.OutputToolOutput{Position: position, Text: text}},
	}
}

func readSavedToolOutput(t *testing.T, f *threadOutputFixture, item uint64) *webv1.GetToolOutputResponse {
	t.Helper()
	var reply *webv1.GetToolOutputResponse
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		reply, err = readToolOutput(ctx, tx, f.agentID, item)
		return err
	})
	if err != nil {
		t.Fatalf("Reading the stored tool failed: %v.", err)
	}
	return reply
}

func readSavedThreadPage(t *testing.T, f *threadOutputFixture, before uint64) *webv1.ListThreadItemsResponse {
	t.Helper()
	var reply *webv1.ListThreadItemsResponse
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		reply, err = readThreadPage(ctx, tx, f.agentID, before)
		return err
	})
	if err != nil {
		t.Fatalf("Reading the stored page failed: %v.", err)
	}
	return reply
}
