package store

import (
	"context"
	"net"
	"sync"
	"syscall"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// Issue 1645: every pooled connection keeps TCP keepalive on with 30 seconds of idle time.
func TestOpenSetsTCPKeepalive(t *testing.T) {
	t.Parallel()
	cfg := storetest.NewDatabase(t, "keepalive")
	cfg.MaxConns = 8
	var mu sync.Mutex
	var dialed []*net.TCPConn
	cfg.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{KeepAlive: -1}).DialContext(ctx, network, address)
		if tcp, ok := conn.(*net.TCPConn); ok {
			mu.Lock()
			dialed = append(dialed, tcp)
			mu.Unlock()
		}
		return conn, err
	}
	s, err := Open(t.Context(), cfg, ConnectionPolicy{})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	t.Cleanup(s.Close)

	mu.Lock()
	defer mu.Unlock()
	if len(dialed) == 0 {
		t.Fatal("The fixture's database endpoint is not TCP, so the keepalive cannot be observed.")
	}
	for _, conn := range dialed {
		raw, err := conn.SyscallConn()
		if err != nil {
			t.Fatal(err)
		}
		var enabled, idle int
		var sockErr error
		if err := raw.Control(func(fd uintptr) {
			enabled, sockErr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_KEEPALIVE)
			if sockErr == nil {
				idle, sockErr = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_KEEPIDLE)
			}
		}); err != nil || sockErr != nil {
			t.Fatalf("Reading the socket options failed: %v %v", err, sockErr)
		}
		if enabled != 1 || idle != 30 {
			t.Errorf("A pooled connection has keepalive %d with %d seconds of idle time, want on with 30.", enabled, idle)
		}
	}
}
