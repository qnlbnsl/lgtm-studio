// Package testnet supplies network listeners for client tests.
package testnet

import (
	"errors"
	"net"
	"os"
	"runtime"
	"testing"
	"time"
)

// ListenLAN listens on a non-loopback IPv4 address for a client integration test.
func ListenLAN(t *testing.T) net.Listener {
	t.Helper()
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Skipf("the interface addresses cannot be read: %v", err)
	}
	for _, address := range addresses {
		ip, ok := address.(*net.IPNet)
		if !ok || ip.IP.To4() == nil || ip.IP.IsLoopback() || ip.IP.IsLinkLocalUnicast() {
			continue
		}
		listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip.IP})
		if err != nil {
			t.Fatalf("cannot listen on a network address: %v", err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		if runtime.GOOS == "darwin" {
			checkMacLANListener(t, listener)
		}
		return listener
	}
	t.Skip("this machine has no IPv4 address outside loopback")
	return nil
}

func checkMacLANListener(t *testing.T, listener *net.TCPListener) {
	t.Helper()
	// The application firewall can let Dial succeed while withholding the connection from Accept.
	const budget = 2 * time.Second
	if err := listener.SetDeadline(time.Now().Add(budget)); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := listener.SetDeadline(time.Time{}); err != nil {
			t.Error(err)
		}
	}()
	conn, err := net.DialTimeout("tcp4", listener.Addr().String(), budget)
	if err == nil {
		defer conn.Close()
		var incoming net.Conn
		incoming, err = listener.AcceptTCP()
		if err == nil {
			_ = incoming.Close()
			return
		}
	}
	var netErr net.Error
	if errors.Is(err, os.ErrPermission) || (errors.As(err, &netErr) && netErr.Timeout()) {
		t.Skipf("macOS did not allow the test listener to accept a local-network connection: %v. Check the application firewall and Local Network permission for the test process.", err)
	}
	t.Fatalf("the macOS local-network listener probe failed: %v", err)
}
