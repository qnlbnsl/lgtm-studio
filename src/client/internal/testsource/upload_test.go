package testsource

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// fakeSender records the source calls of an upload.
type fakeSender struct {
	held   bool
	stored bool
	err    error

	asked  []*linkv1.TestSourceHeader
	put    []*linkv1.TestSourceHeader
	opened int
	data   []byte
}

func (f *fakeSender) HasTestSource(_ context.Context, request *linkv1.HasTestSourceRequest) (*linkv1.HasTestSourceResponse, error) {
	f.asked = append(f.asked, proto.CloneOf(request.GetHeader()))
	return &linkv1.HasTestSourceResponse{Held: f.held}, nil
}

func (f *fakeSender) PutTestSource(_ context.Context, header *linkv1.TestSourceHeader, open func() (io.ReadCloser, error)) (*linkv1.PutTestSourceResponse, error) {
	f.put = append(f.put, proto.CloneOf(header))
	reader, err := open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	f.opened++
	if f.data, err = io.ReadAll(reader); err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	return &linkv1.PutTestSourceResponse{Stored: f.stored}, nil
}

func packedSource(t *testing.T) *Source {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.tar.gz")
	if err := os.WriteFile(path, []byte("packed bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &Source{TreeID: "0123456789abcdef0123456789abcdef01234567", Archive: path, Size: 12, SHA256: bytes.Repeat([]byte{7}, 32)}
}

var agentOwner = &linkv1.AgentStartRef{AgentId: "agent", StartId: "start"}

// TestUploadSkipsHeldSource checks rule 19: a source that the server holds is not sent again.
func TestUploadSkipsHeldSource(t *testing.T) {
	t.Parallel()
	sender := &fakeSender{held: true}
	source := packedSource(t)
	if err := Upload(context.Background(), sender, source, AgentOwner(agentOwner)); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if len(sender.asked) != 1 || len(sender.put) != 0 {
		t.Fatalf("the upload asked %d times and sent %d times, want one question and no send", len(sender.asked), len(sender.put))
	}
	header := sender.asked[0]
	if header.GetTreeId() != source.TreeID || header.GetSizeBytes() != 12 || !bytes.Equal(header.GetSha256(), source.SHA256) ||
		header.GetAgent().GetAgentId() != "agent" || header.GetAgent().GetStartId() != "start" {
		t.Fatalf("the header is %v", header)
	}
}

// TestUploadSendsSource checks rule 19: a source that the server lacks is sent whole with its
// header, and a refusal to store it is an error.
func TestUploadSendsSource(t *testing.T) {
	t.Parallel()
	sender := &fakeSender{stored: true}
	source := packedSource(t)
	if err := Upload(context.Background(), sender, source, RunOwner("run")); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if len(sender.put) != 1 || string(sender.data) != "packed bytes" || sender.put[0].GetRunId() != "run" ||
		sender.put[0].GetTreeId() != source.TreeID {
		t.Fatalf("the server received %v with %q", sender.put, sender.data)
	}

	refused := &fakeSender{stored: false}
	if err := Upload(context.Background(), refused, source, RunOwner("run")); !errors.Is(err, ErrNotStored) {
		t.Fatalf("a source that the server did not store gave %v, want ErrNotStored", err)
	}
	failing := &fakeSender{err: errors.New("unavailable")}
	if err := Upload(context.Background(), failing, source, RunOwner("run")); !errors.Is(err, ErrNotStored) {
		t.Fatalf("a failed send gave %v, want ErrNotStored", err)
	}
}

// TestChunks checks that a source is cut into pieces of 1 to 32 KiB in order.
func TestChunks(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte("0123456789"), 7000)
	var got []byte
	pieces := 0
	err := Chunks(bytes.NewReader(data), func(piece []byte) error {
		if len(piece) == 0 || len(piece) > ChunkBytes {
			t.Fatalf("a piece has %d bytes", len(piece))
		}
		pieces++
		got = append(got, piece...)
		return nil
	})
	if err != nil || !bytes.Equal(got, data) || pieces != 3 {
		t.Fatalf("the pieces were %d with error %v, and equal %v", pieces, err, bytes.Equal(got, data))
	}
}
