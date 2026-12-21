package runner

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHarnessDownloadIdle(t *testing.T) {
	t.Parallel()
	const idle = 250 * time.Millisecond
	for _, stage := range []string{"headers", "body", "progress", "cancel"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if stage != "headers" {
					w.Write([]byte("a"))
					w.(http.Flusher).Flush()
				}
				if stage == "progress" {
					for range 5 {
						time.Sleep(idle / 3)
						w.Write([]byte("b"))
						w.(http.Flusher).Flush()
					}
					return
				}
				<-r.Context().Done()
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			body, err := openHarnessDownload(server.Client(), req, idle)
			if stage == "headers" {
				if err == nil || ctx.Err() != nil {
					t.Fatal("stalled headers did not hit the idle deadline")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer body.Close()
			if stage == "cancel" {
				cancel()
			}
			data, err := io.ReadAll(body)
			switch stage {
			case "progress":
				if err != nil || string(data) != "abbbbb" {
					t.Fatalf("active transfer interrupted: %v", err)
				}
			case "body":
				if err == nil || string(data) != "a" || ctx.Err() != nil {
					t.Fatal("stalled body did not hit the idle deadline")
				}
			case "cancel":
				if err == nil {
					t.Fatal("parent cancellation ignored")
				}
			}
		})
	}
}
