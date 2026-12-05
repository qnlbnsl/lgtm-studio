package runner

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
)

func nativeToolDetails(ctx context.Context, kind string, input json.RawMessage) *toolDetails {
	frame := toolFrame{kind: kind, seen: true}
	if len(input) != 0 {
		decoder := acpDecoder{ctx: ctx, reader: bufio.NewReader(bytes.NewReader(input)), skipRecording: true}
		_ = decoder.toolInput(&frame, 0)
	}
	details := frame.details()
	details.text = true
	return details
}

func nativeToolEdit(ctx context.Context, checkout, path string, fields json.RawMessage) []byte {
	var input struct {
		Old *string `json:"old_string"`
		New *string `json:"new_string"`
	}
	if json.Unmarshal(fields, &input) != nil || input.Old == nil || input.New == nil {
		// A write or notebook operation can omit the previous content. Only
		// inputs naming both sides let the transcript describe a replacement.
		return nil
	}
	if checkout != "" {
		path = toolCheckoutPath(checkout, path)
	}
	path = cmp.Or(path, "(path unavailable)")
	// The ACP renderer streams its diff to a sink. Collect just enough to
	// let the shared sender cut the output at its normal byte limit.
	sink := &outputSink{ctx: ctx, requests: make(chan outputRequest)}
	go func() {
		defer close(sink.requests)
		writer := toolText{d: &acpDecoder{ctx: ctx}, sink: sink}
		if writeUnifiedDiff(&writer, path, true, []byte(*input.Old), []byte(*input.New)) == nil {
			_ = writer.end()
		}
	}()
	const limit = toolOutputLimit + maxOutputPiece
	var diff []byte
	for request := range sink.requests {
		if request.kind == outputToolText && len(diff) < limit {
			n := outputPrefix(request.bytes, limit-len(diff))
			diff = append(diff, request.bytes[:n]...)
		}
		request.done <- nil
	}
	return diff
}
