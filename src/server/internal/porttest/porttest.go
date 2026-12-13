//go:build !windows

// Package porttest gives tests a loopback port that no other process can take while the test uses it.
package porttest

import (
	"context"
	"net"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// Port keeps a loopback port bound for the whole life of a test, across stops and restarts of what listens on it.
// Its socket never listens, so a connection to the port is refused until a listener of the test opens.
// The kernel never gives a bound port to another socket that asks for any free port, nor to an outgoing
// connection, so no other test process can take it between the choice and a bind of the program under test.
// A port that a test reserves and closes before use has that gap, and a held port has not.
//
// The hold sets SO_REUSEADDR and SO_REUSEPORT. On Linux, a bound socket with SO_REUSEADDR that does not listen
// lets another listener with SO_REUSEADDR bind the same address, and Go opens every listener with that option.
// A program under test can therefore bind the held address with a plain net.Listen, in the test process or in a
// process of its own. On macOS, such a listener would also need SO_REUSEPORT, which Listen sets.
type Port struct {
	fd      int
	address string
	port    int
}

// Hold binds a free loopback port and keeps it until the test's cleanup.
func Hold(t testing.TB) *Port {
	t.Helper()
	syscall.ForkLock.RLock()
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, unix.IPPROTO_TCP)
	if err == nil {
		unix.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatalf("The test could not open the socket that holds its port: %v", err)
	}
	hold := &Port{fd: fd}
	t.Cleanup(hold.close)
	for _, option := range []int{unix.SO_REUSEADDR, unix.SO_REUSEPORT} {
		if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, option, 1); err != nil {
			t.Fatalf("The test could not share the socket that holds its port: %v", err)
		}
	}
	if err := unix.Bind(fd, &unix.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatalf("The test could not bind a loopback port: %v", err)
	}
	name, err := unix.Getsockname(fd)
	inet, ok := name.(*unix.SockaddrInet4)
	if err != nil || !ok {
		t.Fatalf("The test could not read its loopback port: %v", err)
	}
	hold.port = inet.Port
	hold.address = net.JoinHostPort("127.0.0.1", strconv.Itoa(inet.Port))
	return hold
}

// Address returns the held address as host and port, such as 127.0.0.1:41234.
func (p *Port) Address() string { return p.address }

// Number returns the held port number.
func (p *Port) Number() int { return p.port }

// Listen opens a listener on the held port. It has the signature of net.Listen, so a test can hand it to a
// program that takes its listen function as a seam.
func (p *Port) Listen(network, address string) (net.Listener, error) {
	config := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var optErr error
		if err := raw.Control(func(fd uintptr) {
			optErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
		}); err != nil {
			return err
		}
		return optErr
	}}
	return config.Listen(context.Background(), network, address)
}

func (p *Port) close() {
	_ = unix.Close(p.fd)
}
