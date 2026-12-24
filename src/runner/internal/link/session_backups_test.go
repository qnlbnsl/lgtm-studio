package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/sessionbackup"
	"google.golang.org/protobuf/proto"
)

type backupPeer struct {
	linkv1connect.UnimplementedLinkServiceHandler
	mu             sync.Mutex
	target         *linkv1.SessionBackupTarget
	head           *linkv1.SessionBackupHeader
	saved          []byte
	lists, uploads int
	refuse         connect.Code
}

func (p *backupPeer) ListSessionBackupTargets(ctx context.Context, req *connect.Request[linkv1.ListSessionBackupTargetsRequest]) (*connect.Response[linkv1.ListSessionBackupTargetsResponse], error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lists++
	return connect.NewResponse(&linkv1.ListSessionBackupTargetsResponse{Targets: []*linkv1.SessionBackupTarget{proto.CloneOf(p.target)}}), nil
}

func (p *backupPeer) PutSessionBackup(ctx context.Context, stream *connect.ClientStream[linkv1.PutSessionBackupRequest]) (*connect.Response[linkv1.PutSessionBackupResponse], error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !stream.Receive() || !proto.Equal(stream.Msg().GetHeader().GetTarget(), p.target) {
		return nil, connect.NewError(connect.CodeAborted, errors.New("stale head"))
	}
	h := stream.Msg().GetHeader()
	var data []byte
	for stream.Receive() {
		data = append(data, stream.Msg().GetData()...)
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if !bytes.Equal(h.Sha256, sum[:]) {
		return nil, errors.New("incorrect digest")
	}
	p.uploads++
	if p.refuse != 0 {
		code := p.refuse
		p.refuse = 0
		return nil, connect.NewError(code, errors.New("try again"))
	}
	p.head, p.saved = h, data
	p.target.PreviousSha256 = sum[:]
	return connect.NewResponse(&linkv1.PutSessionBackupResponse{}), nil
}

func (p *backupPeer) GetSessionBackup(ctx context.Context, req *connect.Request[linkv1.GetSessionBackupRequest], stream *connect.ServerStream[linkv1.GetSessionBackupResponse]) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if req.Msg.AgentId != sprint5ID(202) || req.Msg.StartId != sprint5ID(203) {
		return errors.New("wrong destination")
	}
	if err := stream.Send(&linkv1.GetSessionBackupResponse{Part: &linkv1.GetSessionBackupResponse_Header{Header: p.head}}); err != nil {
		return err
	}
	for data := p.saved; len(data) > 0; {
		n := min(sessionbackup.ChunkBytes, len(data))
		if err := stream.Send(&linkv1.GetSessionBackupResponse{Part: &linkv1.GetSessionBackupResponse_Data{Data: data[:n]}}); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func TestAutomaticSessionBackupHandoff(t *testing.T) {
	t.Parallel()
	const session = "22222222-2222-4222-8222-222222222222"
	for _, tc := range []struct{ harness, dir, destination, name string }{
		{"claude", "projects/-old", "projects/-new-checkout", session + ".jsonl"},
		{"codex", "sessions/2026/12/12", "sessions/2026/12/12", "rollout-2026-12-12T01-02-03-" + session + ".jsonl"},
	} {
		t.Run(tc.harness, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				source, dest := t.TempDir(), t.TempDir()
				agent, next := sprint5ID(201), sprint5ID(202)
				dir := filepath.Join(source, "harness-homes", agent, tc.dir)
				home := filepath.Join(dest, "harness-homes", next)
				for _, d := range []string{dir, home} {
					if err := os.MkdirAll(d, 0700); err != nil {
						t.Fatal(err)
					}
				}
				write := func(contents string) {
					t.Helper()
					if err := os.WriteFile(filepath.Join(dir, tc.name), []byte(contents), 0600); err != nil {
						t.Fatal(err)
					}
				}
				peer := &backupPeer{target: &linkv1.SessionBackupTarget{AgentId: agent, SessionId: session, Harness: tc.harness}}
				client := newWireClient(t, protocol{}, peer)
				calls := NewCalls()
				calls.client = client
				calls.setToken("first")
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				first := "{\"turn\":1}\n"
				write(first)
				go calls.backUpSessions(ctx, source, slog.New(slog.DiscardHandler))
				advance := func(elapsed time.Duration, lists, uploads int, want string) {
					t.Helper()
					time.Sleep(elapsed)
					synctest.Wait()
					peer.mu.Lock()
					defer peer.mu.Unlock()
					if peer.lists != lists || peer.uploads != uploads || string(peer.saved) != want {
						t.Fatalf("after %v got %d passes, %d uploads, %d saved bytes, want %d, %d, %d", elapsed, peer.lists, peer.uploads, len(peer.saved), lists, uploads, len(want))
					}
				}
				advance(0, 1, 1, first)
				advance(5*time.Minute, 2, 1, first)
				second := first + "{\"turn\":2}\n"
				write(second)
				peer.mu.Lock()
				peer.refuse = connect.CodeResourceExhausted
				peer.mu.Unlock()
				advance(5*time.Minute-time.Second, 2, 1, first)
				advance(time.Second, 3, 2, first)
				latest := second + "{\"text\":\"" + string(bytes.Repeat([]byte("x"), sessionbackup.ChunkBytes)) + "\"}\n"
				write(latest + "{")
				advance(30*time.Second, 4, 3, latest)
				advance(4*time.Minute+30*time.Second, 5, 3, latest)
				peer.mu.Lock()
				peer.refuse = connect.CodeUnavailable
				peer.mu.Unlock()
				write(latest + "{}\n")
				advance(5*time.Minute, 6, 4, latest)
				latest += "{}\n{}\n"
				write(latest)
				advance(callRetryFirst, 6, 5, latest)
				cancel()
				advance(5*time.Minute, 6, 5, latest)

				other := NewCalls()
				other.client = client
				other.setToken("second")
				restore := func() error {
					return other.RestoreSession(t.Context(), dest, next, sprint5ID(203), tc.harness, session, "/new/checkout")
				}
				for range 2 {
					if err := restore(); err != nil {
						t.Fatal(err)
					}
				}
				got, err := os.ReadFile(filepath.Join(home, tc.destination, tc.name))
				if err != nil || string(got) != latest {
					t.Fatalf("wrong restored records (%d bytes): %v", len(got), err)
				}
			})
		})
	}
}

type stalledBackupList struct {
	linkv1connect.LinkServiceClient
	attempts chan time.Time
}

func (p *stalledBackupList) ListSessionBackupTargets(ctx context.Context, _ *connect.Request[linkv1.ListSessionBackupTargetsRequest]) (*connect.Response[linkv1.ListSessionBackupTargetsResponse], error) {
	p.attempts <- time.Now()
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestAutomaticSessionBackupStalledListing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		peer := &stalledBackupList{attempts: make(chan time.Time, 8)}
		calls := NewCalls()
		calls.client = peer
		calls.setToken("fixture")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		go calls.backUpSessions(ctx, t.TempDir(), slog.New(slog.DiscardHandler))
		time.Sleep(5*time.Minute + time.Second)
		cancel()
		synctest.Wait()
		close(peer.attempts)
		// A stalled page expires after one minute. Its one early retry can
		// stall too, without a retry loop or drift in the original schedule.
		want := []time.Duration{0, 90 * time.Second, 5 * time.Minute}
		if len(peer.attempts) != len(want) {
			t.Fatalf("got %d listing attempts, want %d", len(peer.attempts), len(want))
		}
		for _, delay := range want {
			if got := (<-peer.attempts).Sub(start); got != delay {
				t.Fatalf("listing at %v, want %v", got, delay)
			}
		}
	})
}
