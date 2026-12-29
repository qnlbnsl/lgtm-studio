package mockups

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
)

type waitingEditor struct {
	entered chan string
	release chan struct{}
}

func (e waitingEditor) RoundTrip(req *http.Request) (*http.Response, error) {
	e.entered <- req.FormValue("request")
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-e.release:
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
	}
}

func TestEditorQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		peer := waitingEditor{make(chan string, 8), make(chan struct{})}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		service := New(Options{EditorToolsURL: "http://editor", EditorTransport: peer})
		start := func(ctx context.Context, operation string) <-chan error {
			done := make(chan error, 1)
			go func() {
				_, _, err := service.runOpenPencil(ctx, openPencilInput{Operation: operation}, ".fig", []byte("drawing"))
				done <- err
			}()
			synctest.Wait()
			return done
		}
		expect := func(operation string) {
			t.Helper()
			select {
			case got := <-peer.entered:
				if !strings.Contains(got, operation) {
					t.Errorf("expected %s, got %s", operation, got)
				}
			default:
				t.Errorf("%s did not start", operation)
			}
		}
		first := start(ctx, "call")
		expect("call")
		waiting, stop := context.WithCancel(ctx)
		second := start(waiting, "call")
		start(ctx, "inspect_fonts")
		if len(peer.entered) != 0 {
			t.Error("reads and fonts took the slot reserved for drawing work")
		}
		stop()
		synctest.Wait()
		select {
		case <-second:
		default:
			t.Error("cancelled call stayed queued")
		}
		start(ctx, "ui_import")
		expect("ui_import")
		start(ctx, "ui_import")
		if len(peer.entered) != 0 {
			t.Error("a third operation reached the editor")
		}
		close(peer.release)
		if err := <-first; !errors.Is(err, errPencilUnavailable) {
			t.Errorf("real editor failure lost: %v", err)
		}
		synctest.Wait()
		if len(peer.entered) != 2 {
			t.Error("queued work did not resume")
		}
	})
}

func TestEditorQueueDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		peer := waitingEditor{make(chan string, 1), make(chan struct{})}
		service := New(Options{EditorToolsURL: "http://editor", EditorTransport: peer})
		for range cap(service.editorSlots) {
			service.editorSlots <- struct{}{}
		}
		start := time.Now()
		_, _, err := service.runOpenPencil(t.Context(), openPencilInput{Operation: "ui_import"}, ".fig", []byte("drawing"))
		if !errors.Is(err, errEditorWait) || len(peer.entered) != 0 || time.Since(start) != 330*time.Second {
			t.Fatalf("waiting for a drawing slot took %v, returned %v and sent %d requests", time.Since(start), err, len(peer.entered))
		}
	})
}

func TestDrawingLockTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(Options{})
		release, err := s.lockUI(t.Context(), &uiJob{Path: "example.fig"})
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		ctx, q := link.WithQuestions(t.Context())
		defer q.Close()
		attempt := func() error {
			_, err := outsideDesign(ctx, s, designWork{}, "editor", "example.fig", func(context.Context) (bool, error) { t.Error("unexpected editor call"); return false, nil }, "example.fig")
			return err
		}
		if err := attempt(); err != nil {
			t.Fatal(err)
		}
		wait, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		q.Answer(wait)
		if err := attempt(); err == nil || !strings.Contains(err.Error(), "drawing") || strings.Contains(err.Error(), "context deadline") {
			t.Errorf("unhelpful wait error: %v", err)
		}
	})
}
