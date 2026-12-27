package diagnostics

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
)

type permit struct{}

func (permit) Admit() error { return nil }

func TestBoundedScreenedHistory(t *testing.T) {
	owner := auth.Verifier{1}
	s := New(t.Context(), nil, func(context.Context) (auth.Verifier, bool) { return owner, true })
	s.generation = 2
	c := &capture{owner: owner, permit: permit{}, expiry: time.NewTimer(time.Hour)}
	s.active = c
	query := func(seconds uint32) *web.QueryDiagnosticsResponse {
		t.Helper()
		reply, err := s.QueryDiagnostics(t.Context(), connect.NewRequest(&web.QueryDiagnosticsRequest{Component: web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_RUNNER, LastSeconds: seconds}))
		if err != nil {
			t.Fatal(err)
		}
		return reply.Msg
	}
	sample := &linkv1.RunnerDiagnostic{Generation: 1, Goroutines: 17, ReplayHeld: true}
	// A stale heartbeat and unknown incoming bytes must not cross sessions.
	sample.ProtoReflect().SetUnknown([]byte("\x52\x06secret"))
	if s.Heartbeat("runner", sample) != 2 || len(query(60).Records) != 0 {
		t.Fatal("accepted a previous generation")
	}
	sample.Generation = 2
	for i := 1; i <= capacity+5; i++ {
		sample.LastSentEvent = uint64(i)
		s.Heartbeat("runner", sample)
	}
	rows := query(60).Records
	if len(rows) != capacity || rows[0].EventNumber != capacity+5 || rows[capacity-1].EventNumber != 6 {
		t.Fatal("incorrect retention order")
	}
	if rows[0].Event != web.DiagnosticEvent_DIAGNOSTIC_EVENT_REPLAY_HELD || len(rows[0].ProtoReflect().GetUnknown()) != 0 {
		t.Fatal("unfiltered event")
	}
	rows[0].UnixMillis = time.Now().Add(-2 * time.Minute).UnixMilli()
	if len(query(60).Records) != capacity-1 || len(query(180).Records) != capacity {
		t.Fatal("time window ignored")
	}
	s.stop()
	if s.Heartbeat("runner", sample) != 0 || query(60).Enabled {
		t.Fatal("subscription survived disabling")
	}
}

func TestFilterRequired(t *testing.T) {
	s := New(t.Context(), nil, func(context.Context) (auth.Verifier, bool) { return auth.Verifier{1}, true })
	for _, req := range []*web.QueryDiagnosticsRequest{
		{LastSeconds: 1}, {Component: web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_SERVER},
		{Component: web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_SERVER, LastSeconds: 1801},
	} {
		if _, err := s.QueryDiagnostics(t.Context(), connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatal("invalid filter accepted")
		}
	}
}

func TestRunnerRetentionAndScreening(t *testing.T) {
	owner := auth.Verifier{1}
	s := New(t.Context(), nil, func(context.Context) (auth.Verifier, bool) { return owner, true })
	s.generation = 3
	s.active = &capture{owner: owner, permit: permit{}, expiry: time.NewTimer(time.Hour)}
	const quiet = "12345678-1234-1234-1234-123456789abc"
	entry := &web.DiagnosticLog{Name: "link_disconnected", Code: "/private", AgentId: "private", Level: "private"}
	entry.ProtoReflect().SetUnknown([]byte("\x52\x07private"))
	s.Heartbeat(quiet, &linkv1.RunnerDiagnostic{Generation: 3, Goroutines: 2, Logs: []*web.DiagnosticLog{entry, {Name: "private output"}}})
	s.Closed(quiet, true, "peer_closed")
	slog.New(s.Handler()).With("machine_id", quiet).Error("link_error", "code", "event_gap", "cause", "private")
	for range capacity + 9 {
		s.Heartbeat("busy", &linkv1.RunnerDiagnostic{Generation: 3, Goroutines: 3})
	}
	for _, component := range []web.DiagnosticComponent{web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_SERVER, web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_RUNNER} {
		read := func(runner string) *web.QueryDiagnosticsResponse {
			reply, err := s.QueryDiagnostics(t.Context(), connect.NewRequest(&web.QueryDiagnosticsRequest{Component: component, LastSeconds: 60, RunnerId: runner}))
			if err != nil {
				t.Fatal(err)
			}
			return reply.Msg
		}
		if r := read("busy"); len(r.Records) != capacity || r.Dropped != 9 {
			t.Fatal("incorrect busy runner retention")
		}
		r := read(quiet)
		if r.Dropped != 0 || strings.Contains(r.String(), "private") {
			t.Fatal("lost or unscreened quiet records")
		}
		if component == web.DiagnosticComponent_DIAGNOSTIC_COMPONENT_SERVER {
			if len(r.Records) != 3 || r.Records[0].Log.GetCode() != "event_gap" || r.Records[1].Log.GetCode() != "peer_closed" {
				t.Fatal("missing server failures")
			}
		} else if len(r.Records) != 2 || len(r.Records[1].Log.ProtoReflect().GetUnknown()) != 0 {
			t.Fatal("runner supplied unknown data")
		}
	}
}
