package machines

import (
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const testClientAddress = "https://192.168.1.10:18879"

// FixtureClientAccess redirects the selected synthetic private address to an ephemeral
// loopback port. The real HTTPS server still handles the machine's connection.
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
			endpoint.Store(listener.Addr().String())
		}
		return listener, err
	}
	t.Cleanup(access.Close)
	return access
}

func TestRemoteEnrollmentAddresses(t *testing.T) {
	t.Parallel()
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
	if got := clientAddresses(addrs); !slices.Equal(got, []string{testClientAddress, "https://[fd00::1]:18879"}) {
		t.Fatalf("private interfaces = %v", got)
	}
}

func TestClientAccessRequiresConsentAndRestoresOnlyTheSelectedInterface(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	var endpoint atomic.Value
	a := FixtureClientAccess(t, folder, &endpoint)
	if err := a.Start(t.Context(), http.NotFoundHandler()); err != nil {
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
	for _, bad := range []string{"http://192.168.1.10:18879", "http://0.0.0.0:18879", "http://127.0.0.1:18879", "http://192.168.1.10:9", "https://elsewhere.test"} {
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
	a.addresses = func() []string { return []string{"https://10.0.0.5:18879"} }
	if err := a.Start(t.Context(), http.NotFoundHandler()); !errors.Is(err, errAccessAddress) {
		t.Fatalf("missing interface: %v", err)
	}
	_, active, configured, _ := a.snapshot()
	if active != "" || endpoint.Load() != nil || configured != testClientAddress {
		t.Fatal("unexpected fallback or lost configuration")
	}
	if err := a.set("https://10.0.0.5:18879"); err == nil {
		t.Fatal("silently switched interfaces")
	}
	a.addresses = expected
	if err := a.set(testClientAddress); err != nil {
		t.Fatal(err)
	}
	a.Close()

	endpoint = atomic.Value{}
	a = FixtureClientAccess(t, folder, &endpoint)
	if err := a.Start(t.Context(), http.NotFoundHandler()); err != nil || endpoint.Load() == nil {
		t.Fatalf("restart failed: %v", err)
	}
	if err := a.set(""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.path); !os.IsNotExist(err) {
		t.Fatal("disabling did not forget the selection")
	}
	if _, active, configured, _ := a.snapshot(); active != "" || configured != "" {
		t.Fatal("listener still active")
	}
}

func TestClientAccessFailsClosed(t *testing.T) {
	t.Parallel()
	var endpoint atomic.Value
	a := FixtureClientAccess(t, t.TempDir(), &endpoint)
	if err := a.Start(t.Context(), http.NotFoundHandler()); err != nil {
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
	if err := b.Start(t.Context(), http.NotFoundHandler()); err != errAccessState || endpoint.Load() != nil {
		t.Fatal("restored an invalid settings file")
	}
}

func TestClientAccessUpgradesOnlyToTLSAndKeepsItsIdentity(t *testing.T) {
	t.Parallel()
	var endpoint atomic.Value
	folder := t.TempDir()
	a := FixtureClientAccess(t, folder, &endpoint)
	if err := os.WriteFile(a.path, []byte("http://192.168.1.10:18879\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) })
	if err := a.Start(t.Context(), handler); err != nil {
		t.Fatal(err)
	}
	_, active, _, first := a.snapshot()
	saved, err := os.ReadFile(a.path)
	if err != nil || string(saved) != testClientAddress+"\n" || active != testClientAddress || first == nil {
		t.Fatal("preview choice was not upgraded to TLS")
	}
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	http2 := &http.Client{Transport: &http.Transport{Protocols: protocols}, Timeout: 5 * time.Second}
	defer http2.CloseIdleConnections()
	if _, err := http2.Get("http://" + endpoint.Load().(string)); err == nil || calls.Load() != 0 {
		t.Fatal("served a cleartext client")
	}
	a.Close()
	b := FixtureClientAccess(t, folder, &endpoint)
	if err := b.Start(t.Context(), handler); err != nil {
		t.Fatal(err)
	}
	_, _, _, second := b.snapshot()
	if second == nil || !first.Equal(second) {
		t.Fatal("restart changed the certificate")
	}
	if err := b.set(""); err != nil {
		t.Fatal(err)
	}
	if err := b.set(testClientAddress); err != nil {
		t.Fatal(err)
	}
	_, _, _, again := b.snapshot()
	if again == nil || !first.Equal(again) {
		t.Fatal("reenabling access changed the certificate")
	}
	b.Close()
	path := a.path + ".pem"
	next, err := b.certificate("fd00::1", true)
	if err != nil || next.Leaf.VerifyHostname("fd00::1") != nil || next.Leaf.VerifyHostname("192.168.1.10") == nil || !slices.Equal(clientPin(first), clientPin(next.Leaf)) {
		t.Fatal("address change did not preserve the key with a new host")
	}
	other, err := NewClientAccess(t.TempDir()).certificate("fd00::1", true)
	if err != nil || slices.Equal(clientPin(first), clientPin(other.Leaf)) {
		t.Fatal("installations shared an identity")
	}
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	c := FixtureClientAccess(t, folder, &endpoint)
	if err := c.Start(t.Context(), handler); err != errClientIdentity {
		t.Fatalf("invalid key was replaced: %v", err)
	}
	if _, active, _, leaf := c.snapshot(); active != "" || leaf != nil {
		t.Fatal("served without a valid identity")
	}
	if err := c.set(testClientAddress); err != errClientIdentity {
		t.Fatal("retry replaced the damaged key")
	}
}

func TestClientAccessRefusesMissingOrExposedIdentity(t *testing.T) {
	t.Parallel()
	var endpoint atomic.Value
	a := FixtureClientAccess(t, t.TempDir(), &endpoint)
	if err := os.WriteFile(a.path, []byte(testClientAddress+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.Start(t.Context(), http.NotFoundHandler()); err != errClientIdentity {
		t.Fatalf("missing identity: %v", err)
	}
	if err := a.set(testClientAddress); err != errClientIdentity {
		t.Fatal("retry silently generated a new identity")
	}
	path := a.path + ".pem"
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("retry created a key")
	}
	otherAccess := NewClientAccess(t.TempDir())
	other := otherAccess.path + ".pem"
	if _, err := otherAccess.certificate("127.0.0.1", true); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(other); err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("TLS key is not private")
		}
		if err := os.Chmod(other, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := otherAccess.certificate("127.0.0.1", true); err != errClientIdentity {
			t.Fatal("read a world-readable TLS key")
		}
		if err := os.Chmod(other, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(other, path); err != nil {
		t.Skip("no symlinks")
	}
	if err := a.set(testClientAddress); err != errClientIdentity {
		t.Fatal("followed a symlink for the key")
	}
}

func TestClientAccessSyncsKeyBeforeAddress(t *testing.T) {
	t.Parallel()
	var endpoint atomic.Value
	a := FixtureClientAccess(t, t.TempDir(), &endpoint)
	if err := a.Start(t.Context(), http.NotFoundHandler()); err != nil {
		t.Fatal(err)
	}
	key := a.path + ".pem"
	var synced []string
	a.syncDir = func(path string) error {
		if _, err := os.Stat(path); err != nil {
			t.Fatal("synced before rename")
		}
		synced = append(synced, path)
		if len(synced) == 1 {
			return errors.New("directory sync failed")
		}
		return syncAccessDir(path)
	}
	if err := a.set(testClientAddress); err != errClientIdentity {
		t.Fatalf("failed key sync: %v", err)
	}
	if _, err := os.Stat(a.path); !os.IsNotExist(err) {
		t.Fatal("published an address without a durable key")
	}
	if _, active, _, _ := a.snapshot(); active != "" {
		t.Fatal("listener active after failed key sync")
	}
	if err := a.set(testClientAddress); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(synced, []string{key, key, a.path}) {
		t.Fatalf("directory sync order: %v", synced)
	}
}

func TestClientAccessFailedAddressSyncDoesNotEnableOnRestart(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	var endpoint atomic.Value
	a := FixtureClientAccess(t, folder, &endpoint)
	if err := a.Start(t.Context(), http.NotFoundHandler()); err != nil {
		t.Fatal(err)
	}
	var synced []string
	a.syncDir = func(path string) error {
		synced = append(synced, path)
		if path == a.path && len(synced) == 2 {
			if _, err := os.Stat(path); err != nil {
				t.Fatal("address not published before sync")
			}
			return errors.New("address sync failed")
		}
		return syncAccessDir(path)
	}
	if err := a.set(testClientAddress); err == nil {
		t.Fatal("ignored failed address sync")
	}
	if _, active, configured, _ := a.snapshot(); active != "" || configured != "" {
		t.Fatal("failed enable remained active or configured")
	}
	if _, err := os.Stat(a.path); !os.IsNotExist(err) {
		t.Fatal("failed enable left an address on disk")
	}
	if !slices.Equal(synced, []string{a.path + ".pem", a.path, a.path}) {
		t.Fatal("did not sync removal of the address")
	}
	a.Close()
	var after atomic.Value
	b := FixtureClientAccess(t, folder, &after)
	if err := b.Start(t.Context(), http.NotFoundHandler()); err != nil || after.Load() != nil {
		t.Fatalf("restart after failed enable: %v", err)
	}
	if err := b.set(testClientAddress); err != nil {
		t.Fatal(err)
	}
}

func TestClientAccessReportsUncertainRemoval(t *testing.T) {
	t.Parallel()
	for _, rollback := range []bool{false, true} {
		name := "disable"
		if rollback {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var endpoint atomic.Value
			a := FixtureClientAccess(t, t.TempDir(), &endpoint)
			if err := a.Start(t.Context(), http.NotFoundHandler()); err != nil {
				t.Fatal(err)
			}
			if !rollback {
				if err := a.set(testClientAddress); err != nil {
					t.Fatal(err)
				}
			}
			a.syncDir = func(path string) error {
				if path == a.path {
					return errors.New("directory sync failed")
				}
				return syncAccessDir(path)
			}
			choice := ""
			if rollback {
				choice = testClientAddress
			}
			if err := a.set(choice); err != errAccessOffUnsynced {
				t.Fatalf("missing crash warning: %v", err)
			}
			if _, active, configured, leaf := a.snapshot(); active != "" || configured != "" || leaf != nil {
				t.Fatal("access was not turned off")
			}
			if _, err := os.Stat(a.path); !os.IsNotExist(err) {
				t.Fatal("address file still present")
			}
			a.syncDir = syncAccessDir
			if err := a.set(""); err != nil {
				t.Fatalf("retry disabling: %v", err)
			}
		})
	}
}
