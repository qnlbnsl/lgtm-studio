package machines_test

import (
	"bytes"
	"crypto/ed25519"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// TestCreateRunnerTokenNamesAWrongIssuerSetting checks that a wrong setting of the token issuer
// is reported with a sentence about that setting, not with the sentence of a database outage.
// Each case fails before the token service touches the store, so the test needs no database.
func TestCreateRunnerTokenNamesAWrongIssuerSetting(t *testing.T) {
	t.Parallel()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, ed25519.SeedSize)).Public().(ed25519.PublicKey)
	cases := []struct {
		name     string
		issuer   machines.Issuer
		code     connect.Code
		sentence string
	}{
		{"address of another scheme", machines.Issuer{PublicURL: "ftp://192.0.2.10:8080", ServerKey: key},
			connect.CodeFailedPrecondition, "The setting LGTM_PUBLIC_URL does not hold an http address."},
		{"no address", machines.Issuer{ServerKey: key},
			connect.CodeFailedPrecondition, "The setting LGTM_PUBLIC_URL does not hold an http address."},
		{"https address", machines.Issuer{PublicURL: "https://127.0.0.1:8443", ServerKey: key},
			connect.CodeFailedPrecondition, "The setting LGTM_PUBLIC_URL holds an https address, and this server has no certificate to pin."},
		{"short signing key", machines.Issuer{PublicURL: "http://127.0.0.1:8080", ServerKey: key[:16]},
			connect.CodeInternal, "The server's signing public key is not a valid Ed25519 key."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tokens := machines.NewTokens(nil, machines.NewRegistry(), c.issuer)
			clients := machines.NewService(nil, nil, machines.NewRegistry(), tokens)
			_, err := clients.CreateRunnerToken(t.Context(), connect.NewRequest(&webv1.CreateRunnerTokenRequest{}))
			requireRecordError(t, err, c.code, c.sentence)
		})
	}
}
