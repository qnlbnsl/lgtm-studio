package serve

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designroom"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
	"google.golang.org/protobuf/proto"
)

func wireFrame(t *testing.T, f *v1.DesignRoomFrame) []byte {
	t.Helper()
	data, err := proto.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(data))), data...)
}

func TestRoomFraming(t *testing.T) {
	one := wireFrame(t, &v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_StateVector{StateVector: []byte{0}}})
	data := bytes.Repeat(one, 3)
	for split := range len(data) {
		var input frameInput
		count := 0
		take := func(f *v1.DesignRoomFrame) error { count++; return nil }
		if input.push(data[:split], take) != nil || input.push(data[split:], take) != nil || count != 3 {
			t.Fatal(split)
		}
	}
	for _, bad := range [][]byte{{0, 0, 0, 0}, {4, 0, 0, 1}, {0, 0, 0, 1, 0xff}} {
		if new(frameInput).push(bad, nil) == nil {
			t.Fatal("bad frame", bad)
		}
	}
}

func TestJoinDesignRoomCredit(t *testing.T) {
	worker := os.Getenv("LGTM_TEST_OPENPENCIL_WORKER")
	if worker == "" {
		t.Skip("Set LGTM_TEST_OPENPENCIL_WORKER to the installed helper")
	}
	engine := designsession.New([]string{worker})
	t.Cleanup(func() { engine.Close() })
	stream, root := startConfigured(t, Options{}, func(opts *Options) {
		opts.Locator.StateDir = t.TempDir()
		rooms := designroom.New(engine, opts.Locator)
		t.Cleanup(rooms.Close)
		opts.Designs = rooms
	})
	seed, err := os.ReadFile("../../../../design/lgtm.fig")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "shop.fig"), seed, 0600); err != nil {
		t.Fatal(err)
	}
	id := callID(42)
	stream.call(&linkv1.MachineCall{CallId: id, CheckoutPath: root, Kind: &linkv1.MachineCall_JoinDesignRoom{JoinDesignRoom: &linkv1.JoinDesignRoom{Path: "shop.fig", MemberId: callID(9), ReadOnly: true}}})
	if r := stream.next(t).GetReply(); r.GetJoinDesignRoom() == nil {
		t.Fatal(r)
	}
	var output frameInput
	var offset uint64
	chunks, syncs := 0, 0
	take := func(frame *linkv1.ServeRequest) {
		t.Helper()
		data := frame.GetBytes()
		if data == nil || data.Offset != offset || len(data.Data) > ChunkBytes {
			t.Fatal("bad chunk", offset)
		}
		offset += uint64(len(data.Data))
		chunks++
		err := output.push(data.Data, func(f *v1.DesignRoomFrame) error {
			switch {
			case chunks == 1:
				if !f.GetWelcome().GetReadOnly() || !validCallID(f.GetWelcome().GetGeneration()) {
					t.Fatal(f)
				}
			case chunks == 2:
				if len(f.GetStateVector()) == 0 {
					t.Fatal(f)
				}
			case len(f.GetSync().GetData()) > 0:
				syncs++
			default:
				t.Fatal(f)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	take(stream.next(t))
	take(stream.next(t))
	request := wireFrame(t, &v1.DesignRoomFrame{Kind: &v1.DesignRoomFrame_StateVector{StateVector: []byte{0}}})
	data := bytes.Repeat(request, 10)
	// Deliberately split the length and coalesce the remaining frames.
	for i, part := range [][]byte{data[:1], data[1:]} {
		stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_Bytes{Bytes: &linkv1.CallBytes{CallId: id, Offset: uint64(i), Data: part}}}
		for {
			frame := stream.next(t)
			if frame.GetCredit().GetChunks() == 1 {
				break
			}
			take(frame)
		}
	}
	for chunks < creditWindow {
		take(stream.next(t))
	}
	stream.quiet(t)
	for syncs < 10 {
		stream.credit(id, 1)
		take(stream.next(t))
	}
	stream.down <- &linkv1.ServeResponse{Down: &linkv1.ServeResponse_End{End: &linkv1.CallEnd{CallId: id}}}
}
