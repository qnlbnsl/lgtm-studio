//go:build !windows

package porttest_test

import (
	"errors"
	"net"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/porttest"
)

// TestHeldPortStaysTaken checks the three promises of a held port: no other socket can claim it, a connection to
// it is refused while nothing listens, and the program under test can still listen on it.
func TestHeldPortStaysTaken(t *testing.T) {
	t.Parallel()
	held := porttest.Hold(t)

	// A socket without address reuse is refused the held port, as a request for any free port skips it.
	// A port that was reserved and closed before use would be given to this socket.
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, unix.IPPROTO_TCP)
	if err != nil {
		t.Fatalf("The test could not open a second socket: %v", err)
	}
	defer unix.Close(fd)
	err = unix.Bind(fd, &unix.SockaddrInet4{Port: held.Number(), Addr: [4]byte{127, 0, 0, 1}})
	if !errors.Is(err, unix.EADDRINUSE) {
		t.Fatalf("Another socket bound the held port with result %v, want the address in use.", err)
	}

	conn, err := net.DialTimeout("tcp", held.Address(), 5*time.Second)
	if err == nil {
		_ = conn.Close()
		t.Fatal("A connection reached the held port although nothing listens on it.")
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("A connection to the held port failed with %v, want a refusal.", err)
	}

	for _, listen := range []struct {
		label string
		open  func(network, address string) (net.Listener, error)
	}{
		{"a plain listener", net.Listen},
		{"the listen seam", held.Listen},
	} {
		listener, err := listen.open("tcp4", held.Address())
		if err != nil {
			t.Fatalf("%s could not open on the held port: %v", listen.label, err)
		}
		accepted := make(chan error, 1)
		go func() {
			conn, err := listener.Accept()
			if err == nil {
				_ = conn.Close()
			}
			accepted <- err
		}()
		conn, err := net.DialTimeout("tcp", held.Address(), 5*time.Second)
		if err != nil {
			t.Fatalf("A connection to %s on the held port failed: %v", listen.label, err)
		}
		_ = conn.Close()
		if err := <-accepted; err != nil {
			t.Fatalf("%s on the held port did not accept: %v", listen.label, err)
		}
		_ = listener.Close()
	}
}
