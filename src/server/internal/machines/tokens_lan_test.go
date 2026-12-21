package machines_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The owner decided on 2026-12-06 that plain HTTP on the local network is a normal way to host the
// product. "Add a machine" on a page at a plain HTTP address of the network gives a token that names
// that address, because the server's own setting names loopback.
func TestTokenNamesThePagePlainAddress(t *testing.T) {
	t.Parallel()
	e := newTokEnv(t, loopbackURL)
	for page, want := range map[string]string{
		"http://studio.example.test:8787": "http://studio.example.test:8787",
		"http://192.0.2.10:8787":          "http://192.0.2.10:8787",
		"":                                loopbackURL,
		"ftp://studio.example.test":       loopbackURL,
	} {
		tok, msg := e.create(t, machines.TokenOptions{PageAddress: page})
		if tok.Address != want || msg.GetAddress() != want {
			t.Errorf("a page at %q gave a token for %q and %q, want %q", page, tok.Address, msg.GetAddress(), want)
		}
		if len(msg.GetCertificateKeySha256()) != 0 {
			t.Errorf("a page at %q gave a token with a certificate pin", page)
		}
	}

	// The owner's public address of Remote access comes first, with the path of the owner's proxy.
	e.tokens.SetPublicAddress(func(context.Context) (string, error) { return "https://proxy.example.test/lgtm", nil })
	tok, msg := e.create(t, machines.TokenOptions{PageAddress: "http://studio.example.test:8787"})
	if tok.Address != "https://proxy.example.test/lgtm" || msg.GetAddress() != tok.Address || len(msg.GetCertificateKeySha256()) != 0 {
		t.Errorf("the owner's public address gave a token for %q with a pin of %d bytes, want the proxy's address and no pin",
			msg.GetAddress(), len(msg.GetCertificateKeySha256()))
	}
}

// The website's call from a page over plain HTTP at a name of the network carries the page's address
// through the router into the token. The proxy keeps the Host header, so the request names that host.
func TestCreateClientTokenNamesThePageAddress(t *testing.T) {
	t.Parallel()
	f := newRecordsFixture(t)
	const page = "http://studio.example.test:8787"
	client := &http.Client{Transport: pageTransport{next: f.http.Transport, host: "studio.example.test:8787", origin: page}}
	clients := lgtmv1connect.NewClientServiceClient(client, f.url)
	reply, err := clients.CreateClientToken(t.Context(), recordRequest(f, &webv1.CreateClientTokenRequest{}, ""))
	if err != nil {
		t.Fatalf("Creating a website token failed: %v", err)
	}
	token, err := machines.DecodeToken(reply.Msg.GetToken())
	if err != nil {
		t.Fatal("The website token did not decode.")
	}
	if token.GetAddress() != page || reply.Msg.GetAddress() != page {
		t.Errorf("The token names %q and the reply %q, want the page's address.", token.GetAddress(), reply.Msg.GetAddress())
	}

	// A call without the page's Origin names the server's own setting, as before.
	reply, err = f.clients.CreateClientToken(t.Context(), recordRequest(f, &webv1.CreateClientTokenRequest{}, ""))
	if err != nil || reply.Msg.GetAddress() != recordsIssuerURL {
		t.Errorf("A call without an Origin gave %v, %v, want %q.", reply, err, recordsIssuerURL)
	}
}

// pageTransport sends each request as a browser on the page at origin sends it, through a proxy that
// keeps the page's host.
type pageTransport struct {
	next         http.RoundTripper
	host, origin string
}

func (p pageTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Host = p.host
	request.Header.Set("Origin", p.origin)
	return p.next.RoundTrip(request)
}
