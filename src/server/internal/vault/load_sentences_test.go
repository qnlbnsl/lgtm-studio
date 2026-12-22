package vault_test

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
)

// switchingKey answers the key reads with a stored key until a scenario replaces the reply.
type switchingKey struct {
	mu     sync.Mutex
	stored persistedKey
	reply  func(http.ResponseWriter)
}

func (s *switchingKey) key(w http.ResponseWriter, r *http.Request, call wireRequest) {
	s.mu.Lock()
	reply := s.reply
	s.mu.Unlock()
	if reply == nil || r.Method != http.MethodGet {
		s.stored.key(w, r, call)
		return
	}
	reply(w)
}

func (s *switchingKey) answer(reply func(http.ResponseWriter)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reply = reply
}

func replyWith(status int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

// Issue 1648, point 1: under a pin, only a key that is gone or differs asks for a restore.
func TestPinnedLoadNamesItsCause(t *testing.T) {
	t.Parallel()
	other := [32]byte{9, 8, 7}
	for _, scenario := range []struct {
		name  string
		reply func(http.ResponseWriter)
		want  error
	}{
		{"refused", replyWith(http.StatusForbidden, `{"errors":["permission denied"]}`), vault.ErrUnavailable},
		{"sealed", replyWith(http.StatusServiceUnavailable, `{"errors":["OpenBao is sealed"]}`), vault.ErrUnavailable},
		{"malformed", replyWith(http.StatusOK, `{"data":"`+sensitiveBody), vault.ErrMalformed},
		{"proxy_page", replyWith(http.StatusNotFound, `<html>`+sensitiveBody+`</html>`), vault.ErrMalformed},
		{"absent", replyAbsent, vault.ErrReplaced},
		{"deleted", replyWith(http.StatusNotFound, `{"errors":[],"data":{"data":null,"metadata":{"version":7,"destroyed":true}}}`), vault.ErrReplaced},
		{"other_key", func(w http.ResponseWriter) { replySeed(w, base64.StdEncoding.EncodeToString(other[:]), 8) }, vault.ErrReplaced},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			s, _ := pinDatabase(t)
			state := &switchingKey{stored: persistedKey{seed: fixtureSeed, version: 7}}
			wire := startWireVault(t, nil, state.key)
			identity, err := vault.LoadLinkIdentity(t.Context(), s, wire.open(t), true)
			assertIdentity(t, identity, err, fixtureSeed, 7)

			state.answer(scenario.reply)
			identity, err = vault.LoadLinkIdentity(t.Context(), s, wire.open(t), false)
			assertVaultFailure(t, identity, err)
			if !errors.Is(err, scenario.want) {
				t.Errorf("The pinned load returned %v, want %v.", err, scenario.want)
			}
		})
	}
}

// Issue 1648, point 2: each failure of a first load has its own sentence, and a database error is kept.
func TestFirstLoadNamesItsCause(t *testing.T) {
	t.Parallel()
	t.Run("pin_read", func(t *testing.T) {
		t.Parallel()
		// The store lacks the vault part, so the pin cannot be read.
		s := migrated.NewStore(t, "public")
		wire := startWireVault(t, nil, (&persistedKey{}).key)
		identity, err := vault.LoadLinkIdentity(t.Context(), s, wire.open(t), true)
		assertVaultFailure(t, identity, err)
		var database *store.Error
		if !errors.Is(err, vault.ErrPin) || !errors.As(err, &database) || database.SQLState != "42P01" {
			t.Errorf("A failed pin read returned %v, want the pin sentence with the missing table's state.", err)
		}
	})
	t.Run("pin_write", func(t *testing.T) {
		t.Parallel()
		s, observer := pinDatabase(t)
		if _, err := observer.Exec(t.Context(), `
CREATE FUNCTION refuse_pin() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'refused' USING ERRCODE = '42501'; END $$;
CREATE TRIGGER refuse_pin BEFORE INSERT ON server_link_identity FOR EACH ROW EXECUTE FUNCTION refuse_pin();`); err != nil {
			t.Fatal(err)
		}
		wire := startWireVault(t, nil, (&persistedKey{seed: fixtureSeed, version: 1}).key)
		identity, err := vault.LoadLinkIdentity(t.Context(), s, wire.open(t), true)
		assertVaultFailure(t, identity, err)
		var database *store.Error
		if !errors.Is(err, vault.ErrPin) || !errors.As(err, &database) || database.SQLState != "42501" {
			t.Errorf("A failed pin write returned %v, want the pin sentence with the refusal's state.", err)
		}
	})
	t.Run("malformed", func(t *testing.T) {
		t.Parallel()
		s := newVaultStore(t)
		wire := startWireVault(t, nil, func(w http.ResponseWriter, _ *http.Request, _ wireRequest) {
			replyWith(http.StatusOK, `{"data":{"data":{},"metadata":{"version":1}}}`)(w)
		})
		identity, err := vault.LoadLinkIdentity(t.Context(), s, wire.open(t), true)
		assertVaultFailure(t, identity, err)
		if !errors.Is(err, vault.ErrMalformed) {
			t.Errorf("A malformed first read returned %v, want ErrMalformed.", err)
		}
	})
	t.Run("create_left_absent", func(t *testing.T) {
		t.Parallel()
		s := newVaultStore(t)
		wire := startWireVault(t, nil, func(w http.ResponseWriter, r *http.Request, _ wireRequest) {
			if r.Method == http.MethodPost {
				replyCreated(w)
				return
			}
			replyAbsent(w)
		})
		identity, err := vault.LoadLinkIdentity(t.Context(), s, wire.open(t), true)
		assertVaultFailure(t, identity, err)
		if !errors.Is(err, vault.ErrCreate) {
			t.Errorf("A create that left the entry absent returned %v, want ErrCreate.", err)
		}
		assertMethods(t, wire.calls(), loginRequest, readRequest, createRequest, readRequest)
	})
}

// Issue 1648, point 4: a token that OpenBao refused is not used again, and Close drops the token.
func TestRefusedTokenIsForgotten(t *testing.T) {
	t.Parallel()
	t.Run("refused", func(t *testing.T) {
		t.Parallel()
		s, _ := pinDatabase(t)
		state := &switchingKey{stored: persistedKey{seed: fixtureSeed, version: 3}}
		wire := startWireVault(t, nil, state.key)
		client := wire.open(t)
		if _, err := vault.LoadLinkIdentity(t.Context(), s, client, true); err != nil {
			t.Fatalf("The first load failed: %v", err)
		}
		state.answer(replyWith(http.StatusForbidden, `{"errors":["permission denied"]}`))
		if _, err := vault.LoadLinkIdentity(t.Context(), s, client, false); !errors.Is(err, vault.ErrUnavailable) {
			t.Fatalf("The refused load returned %v, want ErrUnavailable.", err)
		}
		state.answer(nil)
		identity, err := vault.LoadLinkIdentity(t.Context(), s, client, false)
		assertIdentity(t, identity, err, fixtureSeed, 3)
		assertMethods(t, wire.calls(), loginRequest, readRequest, readRequest, loginRequest, readRequest)
	})
	t.Run("close", func(t *testing.T) {
		t.Parallel()
		s, _ := pinDatabase(t)
		wire := startWireVault(t, nil, (&persistedKey{seed: fixtureSeed, version: 3}).key)
		client := wire.open(t)
		if _, err := vault.LoadLinkIdentity(t.Context(), s, client, true); err != nil {
			t.Fatalf("The first load failed: %v", err)
		}
		client.Close()
		identity, err := vault.LoadLinkIdentity(t.Context(), s, client, false)
		assertIdentity(t, identity, err, fixtureSeed, 3)
		assertMethods(t, wire.calls(), loginRequest, readRequest, loginRequest, readRequest)
	})
}
