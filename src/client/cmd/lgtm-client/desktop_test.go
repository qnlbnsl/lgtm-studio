package main

import (
	"context"
	"io"
	"testing"
	"time"
)

func TestDesktopStopsOnlyWhenInputCloses(t *testing.T) {
	t.Parallel()
	input, writer := io.Pipe()
	defer input.Close()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	watchDesktop(input, stop)
	if _, err := io.WriteString(writer, "alive"); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil {
		t.Fatal("client stopped before desktop quit")
	}
	writer.Close()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("desktop quit did not stop the client")
	}
}
