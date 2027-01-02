package serve

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestNextDebugStream(t *testing.T) {
	const id = "abcdefghijklmnopqrstu"
	frame := func(op byte, b []byte) []byte {
		return append([]byte{op, 126, byte(len(b) >> 8), byte(len(b))}, b...)
	}
	end := append([]byte{0, byte(len(id))}, id...)
	data := append(bytes.Clone(end), bytes.Repeat([]byte("x"), 256)...)
	last := append([]byte{130, byte(len(end))}, end...)
	stream := bytes.Join([][]byte{frame(129, []byte("update")), frame(130, []byte{1, 0}), frame(130, data), last}, nil)
	if chunks := readNextDebug(bytes.NewReader(stream), id); len(chunks) != 2 || !bytes.Equal(chunks[0], data) || !bytes.Equal(chunks[1], end) {
		t.Fatal(chunks)
	}
	for _, bad := range [][]byte{stream[:len(stream)-1], {130, 127, 0, 0, 0, 1, 0, 0, 0, 0}, {2, 0}, {130, 128}, {136, 0}, bytes.Repeat([]byte{129, 0}, 260)} {
		if chunks := readNextDebug(bytes.NewReader(bad), id); chunks != nil {
			t.Fatal("accepted incomplete or unsupported data", chunks)
		}
	}
	if readNextDebug(bytes.NewReader(stream), "abcdefghijklmnopqrstx") != nil {
		t.Fatal("wrong request")
	}
	large := append(bytes.Clone(end), bytes.Repeat([]byte("x"), 65536)...)
	header := binary.BigEndian.AppendUint64([]byte{130, 127}, uint64(len(large)))
	if chunks := readNextDebug(bytes.NewReader(bytes.Join([][]byte{header, large, last}, nil)), id); len(chunks) != 2 {
		t.Fatal("missing large frame")
	}
}

func TestNextDebugScope(t *testing.T) {
	const id = "abcdefghijklmnopqrstu"
	fake := &fakePreviews{}
	p := uiExchange{fake}
	for _, request := range []string{"", id + "/", id + "?other", "../foo", id + "#"} {
		p.nextDebug(t.Context(), "preview", request)
		if fake.request != nil {
			t.Fatal("invalid debug request")
		}
	}
	p.nextDebug(t.Context(), "preview", id)
	if req := fake.request; req == nil || !req.Websocket || req.PreviewId != "preview" || req.Target != "/_next/webpack-hmr?id="+id || len(req.Headers) != 2 || req.Method != "GET" {
		t.Fatal(req)
	}
}
