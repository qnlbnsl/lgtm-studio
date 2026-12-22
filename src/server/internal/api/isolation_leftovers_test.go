package api

import (
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func TestLinkOpenDecodesStartWithSkippedFolders(t *testing.T) {
	t.Parallel()
	started := &linkv1.AgentStarted{
		WorktreePath:           proto.String("/" + strings.Repeat("w", 8191)),
		RepositoryFile:         &linkv1.RepositoryFile{Text: proto.String(strings.Repeat("x", 32768))},
		SkippedReadOnlyFolders: slices.Repeat([]string{"/" + strings.Repeat("s", 1023)}, 16),
	}
	event := &linkv1.Event{Number: 1, Report: &linkv1.Event_AgentStarted{AgentStarted: started}}
	codec := linkOpenProto{}
	decode := func() *linkv1.Event {
		t.Helper()
		data, err := codec.Marshal(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}})
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > linkReadLimit {
			t.Fatalf("the start fixture uses %d bytes, above the %d-byte frame limit", len(data), linkReadLimit)
		}
		var received linkv1.OpenRequest
		if err := codec.Unmarshal(data, &received); err != nil {
			t.Fatal(err)
		}
		return received.GetEvent()
	}
	if received := decode(); !proto.Equal(received, event) {
		t.Error("the link decoder stripped a start report with a full skipped-folder list")
	}
	// Cross the event limit while keeping the same 16 names and fitting in an Open frame.
	started.RepositoryFile.Text = proto.String(strings.Repeat("x", 37<<10))
	if proto.Size(event) <= startWithSkippedFoldersLimit {
		t.Fatal("the oversized start fixture fits in the event budget")
	}
	if received := decode(); received.GetNumber() != 1 || received.GetReport() != nil {
		t.Error("the link decoder admitted a start report over the event limit")
	}
}
