package connections

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of the signing keys, as the owner decided on 2026-12-07: each machine makes its own
// SSH signing key, and the server registers the public half on the person's GitHub account.
const (
	// askAgain is how long the server waits for a machine's answer to MakeSigningKey before it asks
	// again when the machine next connects.
	askAgain = 10 * time.Minute
	// registerEvery is how often the worker retries the keys that GitHub has not taken yet.
	registerEvery = 5 * time.Minute
	// pokeDelay lets the write that stored a key commit before the worker reads it.
	pokeDelay = 2 * time.Second
	// registerTimeout bounds one pass of registration.
	registerTimeout = time.Minute
	// maxSigningKeyPages bounds the pages of GET /user/ssh_signing_keys.
	maxSigningKeyPages = 10
	// signingKeyTitle starts the title of each key on GitHub.
	signingKeyTitle = "LGTM Studio – "
	// maxTitleName bounds the machine's name in a key's title, in characters.
	maxTitleName = 64
)

// SigningCommands lets the Connections part ask machines for their signing keys without knowing
// the link. Composition provides it.
type SigningCommands struct {
	// Online returns the approved machines whose stream the server holds now.
	Online func(ctx context.Context, tx *store.Tx) ([]string, error)
	// Ask locks the machine, sends MakeSigningKey to it, and returns the command's identifier. It
	// reports false when the machine cannot take the command.
	Ask func(ctx context.Context, tx *store.Tx, machineID string) (string, bool, error)
}

// signingKeys holds the asking and the registration of the machines' signing keys.
type signingKeys struct {
	poke     chan struct{}
	mu       sync.Mutex
	commands SigningCommands
}

// SetSigningCommands installs the link's commands. Composition calls it before traffic.
func (s *Service) SetSigningCommands(commands SigningCommands) { s.signing.commands = commands }

// pokeSigningKeys wakes the registration worker without blocking.
func (s *Service) pokeSigningKeys() {
	select {
	case s.signing.poke <- struct{}{}:
	default:
	}
}

// askSigningKeys asks each machine of the list that has no key yet for its signing key, unless the
// server asked it recently.
func (s *Service) askSigningKeys(ctx context.Context, tx *store.Tx, loginKey string, machineIDs []string) error {
	if s.signing.commands.Ask == nil {
		return nil
	}
	now := s.now()
	for _, machineID := range machineIDs {
		var hasKey bool
		var askedAt time.Time
		err := tx.QueryRow(ctx, `
SELECT public_key IS NOT NULL, asked_at FROM github_signing_keys WHERE machine_id = $1 AND login_key = $2 FOR UPDATE`,
			machineID, loginKey).Scan(&hasKey, &askedAt)
		switch {
		case isNoRows(err):
		case err != nil:
			return err
		case hasKey || now.Sub(askedAt) < askAgain:
			continue
		}
		commandID, asked, err := s.signing.commands.Ask(ctx, tx, machineID)
		if err != nil {
			return err
		}
		if !asked {
			continue
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO github_signing_keys (machine_id, login_key, command_id, asked_at) VALUES ($1, $2, $3, $4)
ON CONFLICT (machine_id, login_key) DO UPDATE SET command_id = EXCLUDED.command_id, asked_at = EXCLUDED.asked_at`,
			machineID, loginKey, commandID, now); err != nil {
			return err
		}
	}
	return nil
}

// AskSigningKeys asks every machine online for its signing key while a sign-in exists. A sign-in
// that succeeded calls it, in a write of its own.
func (s *Service) AskSigningKeys(ctx context.Context) error {
	if s.signing.commands.Online == nil {
		return nil
	}
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		in, found, err := readSignIn(ctx, tx)
		if err != nil || !found || in.refused {
			return err
		}
		online, err := s.signing.commands.Online(ctx, tx)
		if err != nil {
			return err
		}
		return s.askSigningKeys(ctx, tx, in.loginKey, online)
	})
}

// SigningKeyAdmitted asks a machine that just connected for its signing key while a sign-in
// exists. It runs in the link's write of the admission.
func (s *Service) SigningKeyAdmitted(ctx context.Context, tx *store.Tx, machineID string) error {
	in, found, err := readSignIn(ctx, tx)
	if err != nil || !found || in.refused {
		return err
	}
	return s.askSigningKeys(ctx, tx, in.loginKey, []string{machineID})
}

// ApplySigningKeyMade stores the public key of a machine's answer to the server's MakeSigningKey.
// An answer to a command that the server no longer waits for is ignored. It runs in the link's
// write, so the registration on GitHub follows in the worker.
func (s *Service) ApplySigningKeyMade(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.SigningKeyMade) error {
	if report.GetPublicKey() == "" {
		tag, err := tx.Exec(ctx, `
UPDATE github_signing_keys SET command_id = NULL WHERE machine_id = $1 AND command_id = $2`, machineID, report.GetCommandId())
		if err == nil && tag.RowsAffected() > 0 {
			s.log("A machine could not make its signing key.", "machine_id", machineID, "refusal", report.GetRefusal().String())
		}
		return err
	}
	tag, err := tx.Exec(ctx, `
UPDATE github_signing_keys SET public_key = $3, command_id = NULL, attempted_at = NULL,
    registered_at = CASE WHEN public_key = $3 THEN registered_at END
WHERE machine_id = $1 AND command_id = $2`, machineID, report.GetCommandId(), report.GetPublicKey())
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		s.log("A machine made its signing key.", "machine_id", machineID)
		s.pokeSigningKeys()
	}
	return nil
}

// RunSigningKeys registers the waiting keys when a key arrives and every few minutes, until the
// context ends.
func (s *Service) RunSigningKeys(ctx context.Context) {
	ticker := time.NewTicker(registerEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.signing.poke:
			select {
			case <-ctx.Done():
				return
			case <-time.After(pokeDelay):
			}
		}
		pass, cancel := context.WithTimeout(ctx, registerTimeout)
		if err := s.RegisterSigningKeys(pass); err != nil && ctx.Err() == nil {
			s.log("The signing keys could not be registered on GitHub.")
		}
		cancel()
	}
}

// pendingKey is a signing key that waits for its registration.
type pendingKey struct {
	machineID, publicKey, machineName string
}

// RegisterSigningKeys registers on GitHub each stored key of the sign-in that GitHub has not taken
// yet. A key that GitHub already lists, or that GitHub answers is already in use, counts as
// registered.
func (s *Service) RegisterSigningKeys(ctx context.Context) error {
	s.signing.mu.Lock()
	defer s.signing.mu.Unlock()
	var in signIn
	var found bool
	var pending []pendingKey
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		pending = pending[:0]
		in, found, err = readSignIn(ctx, tx)
		if err != nil || !found || in.refused {
			return err
		}
		rows, err := tx.Query(ctx, `
SELECT k.machine_id, k.public_key, coalesce(nullif(m.name, ''), m.host_name, '')
FROM github_signing_keys k LEFT JOIN machines m ON m.id = k.machine_id
WHERE k.login_key = $1 AND k.public_key IS NOT NULL AND k.registered_at IS NULL
ORDER BY k.machine_id`, in.loginKey)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key pendingKey
			if err := rows.Scan(&key.machineID, &key.publicKey, &key.machineName); err != nil {
				return err
			}
			pending = append(pending, key)
		}
		return rows.Err()
	})
	if err != nil || !found || in.refused || len(pending) == 0 {
		return err
	}
	tokens, err := s.signInToken(ctx, in.loginKey)
	if errors.Is(err, errSignInEnded) {
		return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return markSignInRefused(ctx, tx, in.loginKey)
		})
	}
	if err != nil {
		return err
	}
	registered, err := s.listSigningKeys(ctx, tokens.Token)
	if err != nil {
		return err
	}
	var failed error
	for _, key := range pending {
		done := registered[signingKeyBlob(key.publicKey)]
		if !done {
			var reply struct {
				ID int64 `json:"id"`
			}
			err := s.github.post(ctx, tokens.Token, "/user/ssh_signing_keys",
				map[string]string{"title": signingKeyTitle + titleName(key.machineName), "key": key.publicKey}, &reply)
			switch {
			case err == nil, hasGitHubStatus(err, http.StatusUnprocessableEntity):
				// GitHub answers 422 when the key is already registered on this or another account.
				done = true
			default:
				failed = err
			}
		}
		if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if done {
				_, err := tx.Exec(ctx, `
UPDATE github_signing_keys SET registered_at = $4 WHERE machine_id = $1 AND login_key = $2 AND public_key = $3`,
					key.machineID, in.loginKey, key.publicKey, s.now())
				return err
			}
			_, err := tx.Exec(ctx, `
UPDATE github_signing_keys SET attempted_at = $4 WHERE machine_id = $1 AND login_key = $2 AND public_key = $3`,
				key.machineID, in.loginKey, key.publicKey, s.now())
			return err
		}); err != nil {
			return err
		}
		if done {
			s.log("A machine's signing key is registered on GitHub.", "machine_id", key.machineID)
		}
	}
	return failed
}

// listSigningKeys returns the blobs of the signing keys that GitHub lists for the person.
func (s *Service) listSigningKeys(ctx context.Context, token string) (map[string]bool, error) {
	found := map[string]bool{}
	for page := 1; page <= maxSigningKeyPages; page++ {
		var keys []struct {
			Key string `json:"key"`
		}
		query := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}
		if err := s.github.get(ctx, token, "/user/ssh_signing_keys", query, maxUserBytes, &keys); err != nil {
			return nil, err
		}
		for _, key := range keys {
			found[signingKeyBlob(key.Key)] = true
		}
		if len(keys) < 100 {
			break
		}
	}
	return found, nil
}

// signingKeyBlob returns the type and the base64 blob of a public key, without a comment.
func signingKeyBlob(key string) string {
	fields := strings.Fields(key)
	if len(fields) < 2 {
		return key
	}
	return fields[0] + " " + fields[1]
}

// titleName shortens a machine's name for a key's title.
func titleName(name string) string {
	if name == "" {
		return "machine"
	}
	if utf8.RuneCountInString(name) <= maxTitleName {
		return name
	}
	return string([]rune(name)[:maxTitleName])
}
