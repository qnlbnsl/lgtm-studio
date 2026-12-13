package machines

import (
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const testClientAddress = "http://192.168.1.10:18879"

// FixtureClientAccess redirects the selected synthetic private address to an ephemeral
// loopback port. The real HTTP server still handles the machine's connection.
func FixtureClientAccess(t *testing.T, folder string, endpoint *atomic.Value) *ClientAccess {
	t.Helper()
	access := NewClientAccess(folder)
	access.addresses = func() []string { return []string{testClientAddress} }
	access.listen = func(network, address string) (net.Listener, error) {
		if network != "tcp" || address != "192.168.1.10:18879" {
			t.Fatalf("unexpected listener %s %s", network, address)
		}
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err == nil {
			endpoint.Store("http://" + listener.Addr().String())
		}
		return listener, err
	}
	t.Cleanup(access.Close)
	return access
}

func TestRemoteEnrollmentAddresses(t *testing.T) {
	for _, address := range []string{
		"http://192.168.1.10:18879", "https://proxy.example.test:4443/studio/ui-1",
		"http://[fd00::1]:8888", "http://host.local", "http://studio",
	} {
		if !remoteAddress(address) {
			t.Errorf("refused %s", address)
		}
	}
	for _, address := range []string{
		"http://127.0.0.1:8787", "https://localhost", "http://LOCALHOST.", "http://foo.localhost",
		"http://[::1]", "http://[::ffff:127.0.0.1]", "http://[::]", "http://0.0.0.0", "http://0.1.2.3",
		"http://169.254.2.3", "http://[fe80::1]", "http://224.0.0.1", "http://255.255.255.255",
		"http://127.1", "http://2130706433", "http://0x7f000001", "http://[not-a-host]",
		"http://studio:0", "http://studio:99999", "http://user@studio", "http://studio/../file",
		"http://studio#fragment", "http://studio?", "http://studio/a%2fb", "ftp://studio", "",
	} {
		if remoteAddress(address) {
			t.Errorf("offered %s", address)
		}
	}
	var addrs []net.Addr
	for _, ip := range []string{"192.168.1.10", "192.168.1.10", "fd00::1", "::1", "0.0.0.0", "192.0.2.12", "fe80::1", "127.0.0.1"} {
		addrs = append(addrs, &net.IPNet{IP: net.ParseIP(ip)})
	}
	if got := clientAddresses(addrs); !slices.Equal(got, []string{testClientAddress, "http://[fd00::1]:18879"}) {
		t.Fatalf("private interfaces = %v", got)
	}
}

func TestClientAccessRequiresConsentAndRestoresOnlyTheSelectedInterface(t *testing.T) {
	folder := t.TempDir()
	var endpoint atomic.Value
	a := FixtureClientAccess(t, folder, &endpoint)
	if err := a.Start(http.NotFoundHandler()); err != nil {
		t.Fatal(err)
	}
	service := new(Service).WithEnrollment(a, "digest")
	call := func(address *string) error {
		_, err := service.SetClientAccess(t.Context(), connect.NewRequest(&lgtmv1.SetClientAccessRequest{Address: address}))
		return err
	}
	if err := call(nil); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("missing choice: %v", err)
	}
	for _, bad := range []string{"http://0.0.0.0:18879", "http://127.0.0.1:18879", "http://192.168.1.10:9", "https://elsewhere.test"} {
		if err := call(&bad); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("unexpected choice: %v", err)
		}
	}
	if endpoint.Load() != nil {
		t.Fatal("a listener opened without confirmation")
	}
	if err := call(proto.String(testClientAddress)); err != nil {
		t.Fatal(err)
	}
	if endpoint.Load() == nil {
		t.Fatal("missing listener")
	}
	first := endpoint.Load()
	if err := call(proto.String(testClientAddress)); err != nil || endpoint.Load() != first {
		t.Fatal("retry replaced the listener")
	}
	a.Close()

	endpoint = atomic.Value{}
	a = FixtureClientAccess(t, folder, &endpoint)
	expected := a.addresses
	a.addresses = func() []string { return []string{"http://10.0.0.5:18879"} }
	if err := a.Start(http.NotFoundHandler()); !errors.Is(err, errAccessAddress) {
		t.Fatalf("missing interface: %v", err)
	}
	_, active, configured := a.snapshot()
	if active != "" || endpoint.Load() != nil || configured != testClientAddress {
		t.Fatal("unexpected fallback or lost configuration")
	}
	if err := a.set("http://10.0.0.5:18879"); err == nil {
		t.Fatal("silently switched interfaces")
	}
	a.addresses = expected
	if err := a.set(testClientAddress); err != nil {
		t.Fatal(err)
	}
	a.Close()

	endpoint = atomic.Value{}
	a = FixtureClientAccess(t, folder, &endpoint)
	if err := a.Start(http.NotFoundHandler()); err != nil || endpoint.Load() == nil {
		t.Fatalf("restart failed: %v", err)
	}
	if err := a.set(""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.path); !os.IsNotExist(err) {
		t.Fatal("disabling did not forget the selection")
	}
	if _, active, configured := a.snapshot(); active != "" || configured != "" {
		t.Fatal("listener still active")
	}
}

func TestClientAccessFailsClosed(t *testing.T) {
	var endpoint atomic.Value
	a := FixtureClientAccess(t, t.TempDir(), &endpoint)
	if err := a.Start(http.NotFoundHandler()); err != nil {
		t.Fatal(err)
	}
	a.listen = func(string, string) (net.Listener, error) { return nil, errors.New("private details") }
	if err := a.set(testClientAddress); err != errAccessBusy {
		t.Fatalf("unexpected listen error: %v", err)
	}
	if _, err := os.Stat(a.path); !os.IsNotExist(err) {
		t.Fatal("a failed bind left a saved choice")
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "elsewhere"), a.path); err != nil {
		t.Skip("no symlinks")
	}
	b := FixtureClientAccess(t, filepath.Dir(a.path), &endpoint)
	if err := b.Start(http.NotFoundHandler()); err != errAccessState || endpoint.Load() != nil {
		t.Fatal("restored an invalid settings file")
	}
}
