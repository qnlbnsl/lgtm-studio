package connections_test

import (
	"context"
	"encoding/json"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

type pageOriginKey struct{}

// GitHub returns the browser to the plain page that started the App, where the owner is signed in:
// not the stack's loopback address for a tab on the network, and not a saved address of another
// name. A call without a plain page keeps the public address.
func TestGitHubAppReturnsToThePlainPageThatStartedIt(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "github_app_plain_return", connections.Migrations(), settings.Migrations())
	service, err := connections.NewService(db, &memorySecrets{values: make(map[string][]byte)}, connections.Options{
		PublicAddress: "http://127.0.0.1:8790", WebBase: "http://127.0.0.1:9999",
		PageOrigin: func(ctx context.Context) (string, bool) {
			origin, ok := ctx.Value(pageOriginKey{}).(string)
			return origin, ok
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	returnTo := func(t *testing.T, ctx context.Context) string {
		t.Helper()
		reply, err := service.StartGitHubApp(ctx, connect.NewRequest(&webv1.StartGitHubAppRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		var manifest struct {
			Redirect  string   `json:"redirect_url"`
			Setup     string   `json:"setup_url"`
			Callbacks []string `json:"callback_urls"`
		}
		if err := json.Unmarshal([]byte(reply.Msg.GetManifest()), &manifest); err != nil {
			t.Fatal(err)
		}
		origin := manifest.Redirect[:len(manifest.Redirect)-len("/github/app/created")]
		if manifest.Setup != origin+"/github/app/installed" || len(manifest.Callbacks) != 1 || manifest.Callbacks[0] != origin+"/github/app/authorized" {
			t.Fatalf("The manifest's addresses do not share one origin: %s.", reply.Msg.GetManifest())
		}
		return origin
	}
	network := context.WithValue(t.Context(), pageOriginKey{}, "http://studio.example.test:8790")
	if got := returnTo(t, network); got != "http://studio.example.test:8790" {
		t.Errorf("A network tab on the stack's default returns to %s.", got)
	}
	if got := returnTo(t, t.Context()); got != "http://127.0.0.1:8790" {
		t.Errorf("A call without a plain page returns to %s.", got)
	}

	saved, err := proto.Marshal(&webv1.ServiceSettings{PublicAddress: "http://lgtm.example.test:8790"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE service_settings SET settings = $1 WHERE id = 1", saved)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := returnTo(t, network); got != "http://studio.example.test:8790" {
		t.Errorf("A network tab with another saved name returns to %s.", got)
	}
	if got := returnTo(t, t.Context()); got != "http://lgtm.example.test:8790" {
		t.Errorf("A call without a plain page ignores the saved address and returns to %s.", got)
	}
}
