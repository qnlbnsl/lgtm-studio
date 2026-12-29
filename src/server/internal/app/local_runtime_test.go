package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	migratedstore "github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
)

type testUserKeys struct {
	id     string
	key    []byte
	locked bool
	saves  int
}

func (k *testUserKeys) Save(_ context.Context, _, id string, key []byte) error {
	k.saves++
	if k.locked || k.key != nil {
		return errors.New("synthetic key store unavailable")
	}
	k.id, k.key = id, bytes.Clone(key)
	return nil
}

func (k *testUserKeys) Load(_ context.Context, _, id string) ([]byte, error) {
	if k.locked || k.id != id {
		return nil, errors.New("synthetic key store unavailable")
	}
	return bytes.Clone(k.key), nil
}

// localConfig is the configuration of a server whose database already has its tables. The migrations are most of
// the work of a first start, and TestLocalProfileRestart covers them from an absent data folder.
func localConfig(t *testing.T) config.Config {
	t.Helper()
	cfg := firstStartConfig(t)
	sqliteCheck(t, makeWorkspace(cfg.DataFolder))
	migratedstore.SQLiteFile(t, filepath.Join(cfg.DataFolder, "studio.sqlite"), migrations()...)
	return cfg
}

// firstStartConfig is the configuration of a server that never ran. Its data folder does not exist.
func firstStartConfig(t *testing.T) config.Config {
	t.Helper()
	values := map[string]string{
		"LGTM_SERVER_PROFILE": "local",
		"LGTM_DATA_FOLDER":    filepath.Join(t.TempDir(), "server"),
		"LGTM_LISTEN_ADDR":    testAddress(t),
		"LGTM_WEB_PASSWORD":   fixturePassword,
		"LGTM_DISPLAY_PORTS":  "",
	}
	cfg, err := config.Load(func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	})
	if err != nil {
		t.Fatal(err)
	}
	// Each frame takes a free port.
	cfg.DisplayPorts = []int{0}
	return cfg
}

func startLocal(t *testing.T, cfg config.Config, keys *testUserKeys) *Server {
	t.Helper()
	return startLocalWith(t, cfg, keys, Limits{})
}

func startLocalWith(t *testing.T, cfg config.Config, keys *testUserKeys, limits Limits) *Server {
	t.Helper()
	return startLocalOn(t, cfg, keys, limits, "")
}

func startLocalOn(t *testing.T, cfg config.Config, keys *testUserKeys, limits Limits, gitHub string) *Server {
	t.Helper()
	output := &fixtureLog{}
	server, err := StartWithLinkSeams(t.Context(), cfg, slog.New(slog.NewJSONHandler(output, nil)), LinkSeams{LocalKeys: keys, Limits: limits, GitHubAPI: gitHub, GitHubWeb: gitHub})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeApp(t, server) })
	if logs := output.String(); !strings.Contains(logs, `"source":"local"`) || strings.Contains(logs, cfg.Password) || strings.Contains(logs, "openbao") {
		t.Error("Expected a local ready signal without credentials.")
	}
	return server
}

func TestLocalProfileRestart(t *testing.T) {
	t.Parallel()
	cfg, keys := firstStartConfig(t), new(testUserKeys)
	if _, err := CreateLocalJoinToken(t.Context(), cfg, keys, true); err == nil {
		t.Fatal("A join command initialized the local server.")
	}
	server := startLocal(t, cfg, keys)
	pub := server.SigningPublicKey()
	client := appClient(t)
	requireHealthy(t, client, cfg)
	signIn(t, client, cfg)
	settings := lgtmv1connect.NewSettingsServiceClient(client, cfg.PublicURL)
	checkVault := func(expected webv1.VaultState) {
		t.Helper()
		status, err := settings.GetServerStatus(t.Context(), connect.NewRequest(&webv1.GetServerStatusRequest{}))
		if err != nil || !status.Msg.GetLocalStorage() || !status.Msg.GetDatabaseOk() || status.Msg.GetVault() != expected {
			t.Fatalf("The website did not report a healthy database and vault state %v: %v", expected, err)
		}
	}
	checkVault(webv1.VaultState_VAULT_STATE_READY)
	if other, err := StartWithLinkSeams(t.Context(), cfg, nil, LinkSeams{LocalKeys: keys}); err == nil {
		other.Close()
		t.Fatal("Another server acquired the same workspace.")
	} else if !strings.Contains(err.Error(), lineInstanceBusy) {
		t.Fatalf("Unexpected second server failure: %v", err)
	}
	closeApp(t, server)
	client.CloseIdleConnections()
	keys.locked = true
	if other, err := StartWithLinkSeams(t.Context(), cfg, nil, LinkSeams{LocalKeys: keys}); err == nil {
		other.Close()
		t.Fatal("A locked server opened.")
	} else if !strings.Contains(err.Error(), localVaultLine(vault.ErrLocalLocked)) {
		t.Fatalf("Expected unlock guidance: %v", err)
	}
	keys.locked = false
	resumed := startLocal(t, cfg, keys)
	if !bytes.Equal(resumed.SigningPublicKey(), pub) || keys.saves != 1 {
		t.Fatal("The server replaced an established identity.")
	}
	requireSignedIn(t, client, cfg, true)
	requireHealthy(t, client, cfg)
	dir := filepath.Join(cfg.DataFolder, "secrets")
	if err := os.Rename(dir, dir+".offline"); err != nil {
		t.Fatal(err)
	}
	resp, err := client.Get(cfg.PublicURL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Error("The local health probe did not detect the lost vault.")
	}
	checkVault(webv1.VaultState_VAULT_STATE_UNREACHABLE)
	closeApp(t, resumed)
	if other, err := StartWithLinkSeams(t.Context(), cfg, nil, LinkSeams{LocalKeys: keys}); err == nil {
		other.Close()
		t.Fatal("The server created a replacement vault for a pinned database.")
	}
	if keys.saves != 1 {
		t.Fatal("The server attempted to replace a lost key.")
	}
}

func TestLocalIdentityMismatch(t *testing.T) {
	t.Parallel()
	cfg, original := localConfig(t), new(testUserKeys)
	server := startLocal(t, cfg, original)
	key := server.SigningPublicKey()
	closeApp(t, server)
	dir := filepath.Join(cfg.DataFolder, "secrets")
	if err := os.Rename(dir, dir+".original"); err != nil {
		t.Fatal(err)
	}
	other := new(testUserKeys)
	replacement, err := vault.OpenLocal(t.Context(), dir, other, true)
	if err != nil {
		t.Fatal(err)
	}
	replacement.Close()
	if token, err := CreateLocalJoinToken(t.Context(), cfg, other, true); token != "" || err == nil || err.Error() != vault.ErrLocalMismatch.Error() {
		t.Fatal("The join command accepted an unrelated signing key.")
	}
	if server, err := StartWithLinkSeams(t.Context(), cfg, nil, LinkSeams{LocalKeys: other}); err == nil {
		server.Close()
		t.Fatal("Startup accepted an unrelated signing key.")
	} else if err.Error() != vault.ErrLocalMismatch.Error() {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".replacement"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir+".original", dir); err != nil {
		t.Fatal(err)
	}
	if resumed := startLocal(t, cfg, original); !bytes.Equal(resumed.SigningPublicKey(), key) {
		t.Fatal("Startup changed the original public pin.")
	}
}

func TestLocalAccountSecretsSurviveRestart(t *testing.T) {
	t.Parallel()
	cfg, keys := localConfig(t), new(testUserKeys)
	server := startLocal(t, cfg, keys)
	client := appClient(t)
	signIn(t, client, cfg)
	accounts := lgtmv1connect.NewSignInServiceClient(client, cfg.PublicURL)
	expected := make(map[string]string)
	for _, name := range []string{"first", "second"} {
		secret := rand.Text()
		req := connect.NewRequest(&webv1.AddSignInRequest{
			Harness: "codex", Name: name, Secret: &webv1.AddSignInRequest_ApiKey{ApiKey: secret},
		})
		req.Header().Set(store.RequestKeyHeader, "add-"+name)
		res, err := accounts.AddSignIn(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		id := res.Msg.GetSignIn().GetId()
		if id == "" || expected[id] != "" {
			t.Fatal("Expected distinct sign-in identifiers.")
		}
		expected[id] = secret
	}
	closeApp(t, server)
	client.CloseIdleConnections()
	server = startLocal(t, cfg, keys)
	requireSignedIn(t, client, cfg, true)
	closeApp(t, server)
	db, err := os.ReadFile(filepath.Join(cfg.DataFolder, "studio.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	local, err := vault.OpenLocal(t.Context(), filepath.Join(cfg.DataFolder, "secrets"), keys, false)
	if err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	for id, secret := range expected {
		if bytes.Contains(db, []byte(secret)) || bytes.Contains(db, keys.key) {
			t.Fatal("The database contains plaintext secret material.")
		}
		got, found, err := local.ReadSecret(t.Context(), "sign-ins/"+id)
		if err != nil || !found || string(got) != secret {
			t.Fatal("The protected credential no longer belongs to its original sign-in.")
		}
	}
}

// A start that cannot read the change feed says so and logs what the database answered.
func TestLocalStartNamesTheFeed(t *testing.T) {
	t.Parallel()
	cfg, keys := localConfig(t), new(testUserKeys)
	server := startLocal(t, cfg, keys)
	closeApp(t, server)
	db, err := store.OpenSQLite(t.Context(), filepath.Join(cfg.DataFolder, "studio.sqlite"))
	sqliteCheck(t, err)
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "ALTER TABLE feed_retention RENAME TO feed_retention_gone")
		return err
	})
	db.Close()
	sqliteCheck(t, err)
	output := &fixtureLog{}
	server, err = StartWithLinkSeams(t.Context(), cfg, slog.New(slog.NewJSONHandler(output, nil)), LinkSeams{LocalKeys: keys})
	if err == nil {
		closeApp(t, server)
		t.Fatal("The server started without its change feed.")
	}
	if err.Error() != "The server could not follow its SQLite change feed." {
		t.Errorf("The start ended with %q.", err)
	}
	if !strings.Contains(output.String(), "The first read of the change feed errored: The database operation failed.") {
		t.Errorf("The log does not name the cause: %s", output.String())
	}
}
