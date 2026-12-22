package settings_test

import (
	"testing"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// The owner decided on 2026-12-06 that plain HTTP on the local network is a normal way to host the
// product. The public address of Remote access takes a plain HTTP address of the network, and an
// https address of the owner's proxy keeps the path under which the proxy serves the product.
func TestPublicAddressTakesPlainHTTPAndAProxyPath(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "settings_public_lan", settings.Migrations())
	service := settings.NewService(db, nil, nil, t.Context(), settings.Options{FallbackAddress: "http://127.0.0.1:9000"})
	revision := uint64(1)
	for address, want := range map[string]string{
		"http://Studio.Example.Test:8787": "http://studio.example.test:8787",
		"http://192.0.2.10:8787/":         "http://192.0.2.10:8787",
		"https://proxy.example.test/lgtm": "https://proxy.example.test/lgtm",
		"https://proxy.example.test/a/b/": "https://proxy.example.test/a/b",
	} {
		saved, err := service.SetServiceSettings(t.Context(), setRequest("key-"+address, revision, &lgtmv1.ServiceSettings{PublicAddress: address}))
		if err != nil {
			t.Fatalf("The address %s answered %v.", address, err)
		}
		revision = saved.Msg.GetSettings().GetRevision()
		if got := saved.Msg.GetSettings().GetPublicAddress(); got != want {
			t.Errorf("The address %s was saved as %q, want %q.", address, got, want)
		}
	}
	for _, address := range []string{"https://proxy.example.test/a//b", "https://proxy.example.test/a%2Fb", "https://proxy.example.test/./a"} {
		_, err := service.SetServiceSettings(t.Context(), setRequest("key-"+address, revision, &lgtmv1.ServiceSettings{PublicAddress: address}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("The address %s answered %v, want invalid_argument.", address, err)
		}
	}
}
