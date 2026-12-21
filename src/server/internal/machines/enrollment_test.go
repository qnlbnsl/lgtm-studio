package machines_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

func TestLocalRemoteEnrollmentAndApproval(t *testing.T) {
	t.Parallel()
	var endpoint atomic.Value
	a := machines.FixtureClientAccess(t, t.TempDir(), &endpoint)
	f := newRecordsWithAccess(t, a)
	ctx := t.Context()
	choices, err := f.clients.GetClientEnrollment(ctx, recordRequest(f, &webv1.GetClientEnrollmentRequest{}, ""))
	if err != nil || !choices.Msg.Local || len(choices.Msg.Addresses) != 1 || choices.Msg.ActiveAddress != "" ||
		endpoint.Load() != nil || len(choices.Msg.InstallerSha256) != 64 || choices.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected enrollment options: %v", err)
	}
	address := choices.Msg.Addresses[0]
	issue := func(address *string) (*connect.Response[webv1.CreateClientTokenResponse], error) {
		return f.clients.CreateClientToken(ctx, recordRequest(f, &webv1.CreateClientTokenRequest{ConfirmedAddress: address}, ""))
	}
	for _, v := range []*string{nil, &address} {
		if _, err := issue(v); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("issue before access: %v", err)
		}
	}
	change := func(address string) {
		t.Helper()
		if _, err := f.clients.SetClientAccess(ctx, recordRequest(f, &webv1.SetClientAccessRequest{Address: &address}, "")); err != nil {
			t.Fatal(err)
		}
	}
	change(address)
	if endpoint.Load() == nil {
		t.Fatal("no remote listener")
	}
	choices, err = f.clients.GetClientEnrollment(ctx, recordRequest(f, &webv1.GetClientEnrollmentRequest{}, ""))
	if err != nil || choices.Msg.ActiveAddress != address || !strings.HasPrefix(address, "https://") ||
		strings.Contains(choices.Msg.CertificatePem, "PRIVATE") {
		t.Fatal("missing or unsafe bootstrap material")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(choices.Msg.CertificatePem)) {
		t.Fatal("no bootstrap certificate")
	}
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, endpoint.Load().(string))
	}
	tlsClient := &http.Client{Transport: &http.Transport{DialContext: dial, ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{RootCAs: roots}}, Timeout: 10 * time.Second}
	t.Cleanup(tlsClient.CloseIdleConnections)
	wrongHost := "https://other.example.test:18879"
	if _, err := tlsClient.Get(wrongHost); err == nil {
		t.Fatal("certificate trusted for a different address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "other.example.test"
	wrongAuthority, err := tlsClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	wrongAuthority.Body.Close()
	if wrongAuthority.StatusCode != http.StatusMisdirectedRequest {
		t.Fatal("accepted a different Host header")
	}
	var pin [sha256.Size]byte
	for _, path := range []string{"/", "/healthz", "/internal/website-access", lgtmv1connect.SessionServiceSignInProcedure, lgtmv1connect.ClientServiceCreateClientTokenProcedure, lgtmv1connect.ClientServiceSetClientAccessProcedure} {
		response, err := tlsClient.Post(address+path, "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.ProtoMajor != 2 || response.TLS == nil {
			t.Fatal("client connection did not negotiate encrypted HTTP/2")
		}
		pin = sha256.Sum256(response.TLS.PeerCertificates[0].RawSubjectPublicKeyInfo)
		if response.StatusCode != http.StatusNotFound {
			t.Errorf("website reachable at %s: %d", path, response.StatusCode)
		}
	}
	if _, err := issue(proto.String("http://wrong.test")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("unconfirmed host accepted")
	}
	if count := recordScalar[int](t, f, "SELECT count(*) FROM client_join_tokens"); count != 0 {
		t.Fatal("an unconfirmed address generated a token")
	}
	reply, err := issue(&address)
	if err != nil {
		t.Fatal(err)
	}
	token, err := machines.DecodeToken(reply.Msg.Token)
	if err != nil || token.Address != address || reply.Msg.Address != address {
		t.Fatal("the invitation did not bind the selected address")
	}
	if !bytes.Equal(token.GetCertificateKeySha256(), pin[:]) || choices.Msg.PublicKeyPin != base64.StdEncoding.EncodeToString(pin[:]) {
		t.Fatal("the invitation and installer did not pin the listener key")
	}
	remote := linkv1connect.NewLinkServiceClient(tlsClient, address)
	join := func(key byte) (*connect.Response[linkv1.JoinResponse], error) {
		return remote.Join(ctx, connect.NewRequest(&linkv1.JoinRequest{TokenId: token.TokenId, TokenSecret: token.Secret, MachinePublicKey: bytes.Repeat([]byte{key}, 32), HostName: "builder.example.test"}))
	}
	pending, err := join(1)
	if err != nil {
		t.Fatal(err)
	}
	id := pending.Msg.MachineId
	if got := f.mustGet(t, id); got.Approval != machines.ApprovalWaiting || got.HostsServer {
		t.Fatal("unapproved remote client has privileges")
	}
	if _, err := join(2); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("a different device reused an invitation")
	}
	approved, err := f.clients.ApproveClient(ctx, recordRequest(f, &webv1.ApproveClientRequest{Id: id, Name: "Builder", RunsTests: true}, ""))
	if err != nil || !approved.Msg.Client.RunsTests || approved.Msg.Client.RunsAgents {
		t.Fatalf("approval failed: %v", err)
	}
	change("")
	if _, err := issue(&address); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("issued after disabling")
	}
	if _, err := join(1); err == nil {
		t.Fatal("listener still accepting requests after disable")
	}
	if got := f.mustGet(t, id); got.Approval != machines.ApprovalApproved {
		t.Fatal("disabling access removed the approval")
	}
}

func TestDedicatedEnrollmentRejectsStaleConfirmation(t *testing.T) {
	t.Parallel()
	f := newRecordsFixture(t)
	ctx := t.Context()
	choices := func() []string {
		reply, err := f.clients.GetClientEnrollment(ctx, recordRequest(f, &webv1.GetClientEnrollmentRequest{}, ""))
		if err != nil || reply.Msg.Local || reply.Msg.CertificatePem != "" || reply.Msg.PublicKeyPin != "" {
			t.Fatalf("dedicated enrollment failed: %v", err)
		}
		return reply.Msg.Addresses
	}
	if len(choices()) != 0 {
		t.Fatal("loopback was offered as a remote address")
	}
	if _, err := f.clients.SetClientAccess(ctx, recordRequest(f, &webv1.SetClientAccessRequest{Address: proto.String("")}, "")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("dedicated server permitted local network change")
	}
	const proxy = "https://studio.example.test/prefix"
	var address atomic.Value
	address.Store(proxy)
	f.tokens.SetPublicAddress(func(context.Context) (string, error) { return address.Load().(string), nil })
	if !slices.Equal(choices(), []string{proxy}) {
		t.Fatal("missing configured proxy")
	}
	issue := func() (*connect.Response[webv1.CreateClientTokenResponse], error) {
		return f.clients.CreateClientToken(ctx, recordRequest(f, &webv1.CreateClientTokenRequest{ConfirmedAddress: proto.String(proxy)}, ""))
	}
	address.Store("https://other.example.test")
	if _, err := issue(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("stale address accepted: %v", err)
	}
	address.Store(proxy)
	reply, err := issue()
	if err != nil || reply.Msg.Address != proxy {
		t.Fatalf("configured address not preserved: %v", err)
	}
	if token, err := machines.DecodeToken(reply.Msg.Token); err != nil || len(token.CertificateKeySha256) != 0 {
		t.Fatal("a dedicated proxy must keep system trust")
	}
}

func TestDedicatedHostOnlyEnrollmentIsExplicitAndUnprivileged(t *testing.T) {
	t.Parallel()
	f := newRecordsFixture(t)
	ctx := t.Context()
	reply, err := f.clients.GetClientEnrollment(ctx, recordRequest(f, &webv1.GetClientEnrollmentRequest{}, ""))
	if err != nil || reply.Msg.HostAddress != recordsIssuerURL || len(reply.Msg.Addresses) != 0 {
		t.Fatalf("expected a separate host-only address: %v", err)
	}
	choice := &webv1.CreateClientTokenRequest{ConfirmedAddress: proto.String(recordsIssuerURL)}
	if _, err := f.clients.CreateClientToken(ctx, recordRequest(f, choice, "")); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal("loopback offered for a remote machine")
	}
	choice.SameHost = true
	issued, err := f.clients.CreateClientToken(ctx, recordRequest(f, choice, ""))
	if err != nil {
		t.Fatal(err)
	}
	token, err := machines.DecodeToken(issued.Msg.Token)
	if err != nil || token.Address != recordsIssuerURL {
		t.Fatal("unexpected host-only invitation")
	}
	if got := f.mustGet(t, f.join(t, token, 0x2a)); got.HostsServer || got.Approval != machines.ApprovalWaiting {
		t.Fatal("a website request bypassed approval or marked a client as the server")
	}
}
