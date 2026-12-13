// Package porttest reserves a test port on the loopback interface.
package porttest

import (
	"context"
	"net"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// A bound, non-listening socket reserves the ephemeral port. Only the test
// listener opts into address reuse. Plain net.Listen cannot take this port.
type Port struct{ port int }

func Hold(t testing.TB) *Port {
	t.Helper()
	fd, err := windows.Socket(windows.AF_INET, windows.SOCK_STREAM, windows.IPPROTO_TCP)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.Closesocket(fd) })
	if err := windows.Bind(fd, &windows.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	name, err := windows.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	return &Port{port: name.(*windows.SockaddrInet4).Port}
}
func (p *Port) Address() string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(p.port)) }
func (p *Port) Number() int     { return p.port }
func (p *Port) Listen(network, address string) (net.Listener, error) {
	if address != p.Address() {
		return net.Listen(network, address)
	}
	config := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var err error
		if e := raw.Control(func(fd uintptr) {
			err = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_REUSEADDR, 1)
		}); e != nil {
			return e
		}
		return err
	}}
	return config.Listen(context.Background(), network, address)
}
