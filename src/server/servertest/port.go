package servertest

import (
	"context"
	"net"
	"strconv"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// portHold keeps a fixture's loopback port bound for the fixture's whole life, across stops and restarts.
// Its socket never listens, so a connection to the port is refused while the application is stopped.
// The kernel never gives a bound port to another socket that asks for any free port, nor to an outgoing
// connection, so no other test process can take it between the choice and a bind of the application.
// The hold and each listener of the fixture set SO_REUSEPORT, which lets them share the port.
// The hold also sets SO_REUSEADDR. On Linux, a bound socket with SO_REUSEADDR that does not listen lets
// another listener with SO_REUSEADDR, as Go opens every listener, bind the same address. A test can therefore
// stop the fixture and start its own application at the fixture's address. A request for any free port
// still never gets the held port. On macOS, such a listener would also need SO_REUSEPORT.
type portHold struct {
	fd   int
	addr string
}

// holdLoopbackPort binds a free loopback port and keeps it until the test's cleanup.
func holdLoopbackPort(t testing.TB) *portHold {
	t.Helper()
	syscall.ForkLock.RLock()
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, unix.IPPROTO_TCP)
	if err == nil {
		unix.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatalf("The fixture could not open the socket that holds its port: %v", err)
	}
	hold := &portHold{fd: fd}
	t.Cleanup(hold.close)
	for _, option := range []int{unix.SO_REUSEADDR, unix.SO_REUSEPORT} {
		if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, option, 1); err != nil {
			t.Fatalf("The fixture could not share the socket that holds its port: %v", err)
		}
	}
	if err := unix.Bind(fd, &unix.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatalf("The fixture could not bind a loopback port: %v", err)
	}
	name, err := unix.Getsockname(fd)
	inet, ok := name.(*unix.SockaddrInet4)
	if err != nil || !ok {
		t.Fatalf("The fixture could not read its loopback port: %v", err)
	}
	hold.addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(inet.Port))
	return hold
}

// listen opens a listener on the held port for one launch of the application. The application calls it at its
// own listen step, so a connection is still refused until every prerequisite of the start is met.
func (h *portHold) listen(network, address string) (net.Listener, error) {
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

func (h *portHold) close() {
	_ = unix.Close(h.fd)
}
