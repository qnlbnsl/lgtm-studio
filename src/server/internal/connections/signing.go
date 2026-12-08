package connections

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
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
    registered_at = CASE WHEN public_key = $3 THEN registered_at END,
    github_key_id = CASE WHEN public_key = $3 THEN github_key_id END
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
		if err := s.RetireSigningKeys(pass); err != nil && ctx.Err() == nil {
			s.log("The signing keys of removed machines could not be deleted on GitHub.")
		}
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
// registered. The server keeps GitHub's identifier of a key that it posted or that GitHub lists, so
// that it can delete the key later. A key that GitHub answers is in use on another account has no
// identifier, because it is not on the person's account.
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
FROM github_signing_keys k JOIN machines m ON m.id = k.machine_id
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
		keyID, done := registered[signingKeyBlob(key.publicKey)]
		if !done {
			var reply struct {
				ID int64 `json:"id"`
			}
			err := s.github.post(ctx, tokens.Token, "/user/ssh_signing_keys",
				map[string]string{"title": signingKeyTitle + titleName(key.machineName), "key": key.publicKey}, &reply)
			switch {
			case err == nil:
				done, keyID = true, reply.ID
			case hasGitHubStatus(err, http.StatusUnprocessableEntity):
				// GitHub answers 422 when the key is already registered on this or another account.
				done = true
			default:
				failed = err
			}
		}
		var storedID *int64
		if keyID > 0 {
			storedID = &keyID
		}
		if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if done {
				_, err := tx.Exec(ctx, `
UPDATE github_signing_keys SET registered_at = $4, github_key_id = $5
WHERE machine_id = $1 AND login_key = $2 AND public_key = $3`,
					key.machineID, in.loginKey, key.publicKey, s.now(), storedID)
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

// listSigningKeys returns GitHub's identifier of each signing key that GitHub lists for the person,
// by the key's blob.
func (s *Service) listSigningKeys(ctx context.Context, token string) (map[string]int64, error) {
	found := map[string]int64{}
	for page := 1; page <= maxSigningKeyPages; page++ {
		var keys []struct {
			ID  int64  `json:"id"`
			Key string `json:"key"`
		}
		query := url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}
		if err := s.github.get(ctx, token, "/user/ssh_signing_keys", query, maxUserBytes, &keys); err != nil {
			return nil, err
		}
		for _, key := range keys {
			found[signingKeyBlob(key.Key)] = key.ID
		}
		if len(keys) < 100 {
			break
		}
	}
	return found, nil
}

// heldKey is a signing key that GitHub holds on the person's account under an identifier.
type heldKey struct {
	machineID, publicKey string
	id                   int64
}

// deleteSigningKey deletes one key from the person's account. A key that GitHub no longer has
// counts as deleted.
func (s *Service) deleteSigningKey(ctx context.Context, token string, id int64) error {
	err := s.github.delete(ctx, token, "/user/ssh_signing_keys/"+strconv.FormatInt(id, 10))
	if hasGitHubStatus(err, http.StatusNotFound) {
		return nil
	}
	return err
}

// logKeptKey records a key that stays on the person's account, so that the owner can delete it by
// hand. GitHub's settings page shows the same fingerprint.
func (s *Service) logKeptKey(key heldKey) {
	s.log("A signing key stays on the person's GitHub account. Delete it by hand in the SSH and GPG keys settings of the account.",
		"machine_id", key.machineID, "key_id", key.id, "fingerprint", keyFingerprint(key.publicKey))
}

// MachineRemoved wakes the worker when a removed machine has a signing key, so that the worker
// deletes the key on GitHub. It runs in the link's write of the removal.
func (s *Service) MachineRemoved(ctx context.Context, tx *store.Tx, machineID string) error {
	var held bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM github_signing_keys WHERE machine_id = $1)`, machineID).Scan(&held); err != nil {
		return err
	}
	if held {
		s.pokeSigningKeys()
	}
	return nil
}

// RetireSigningKeys deletes on GitHub the keys of the machines that the owner removed, and forgets
// their rows. A key that GitHub does not delete keeps its row, and the next pass tries again.
func (s *Service) RetireSigningKeys(ctx context.Context) error {
	s.signing.mu.Lock()
	defer s.signing.mu.Unlock()
	var in signIn
	var found bool
	var gone []string
	var held []heldKey
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		gone, held = gone[:0], held[:0]
		in, found, err = readSignIn(ctx, tx)
		if err != nil || !found || in.refused {
			return err
		}
		rows, err := tx.Query(ctx, `
SELECT k.machine_id, coalesce(k.public_key, ''), coalesce(k.github_key_id, 0)
FROM github_signing_keys k
WHERE k.login_key = $1 AND NOT EXISTS (SELECT FROM machines m WHERE m.id = k.machine_id)
ORDER BY k.machine_id`, in.loginKey)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key heldKey
			if err := rows.Scan(&key.machineID, &key.publicKey, &key.id); err != nil {
				return err
			}
			if key.id > 0 {
				held = append(held, key)
			} else {
				gone = append(gone, key.machineID)
			}
		}
		return rows.Err()
	})
	if err != nil || !found || in.refused {
		return err
	}
	var failed error
	if len(held) > 0 {
		tokens, err := s.signInToken(ctx, in.loginKey)
		if errors.Is(err, errSignInEnded) {
			return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				return markSignInRefused(ctx, tx, in.loginKey)
			})
		}
		if err != nil {
			return err
		}
		for _, key := range held {
			if err := s.deleteSigningKey(ctx, tokens.Token, key.id); err != nil {
				failed = err
				s.logKeptKey(key)
				continue
			}
			gone = append(gone, key.machineID)
			s.log("The signing key of a removed machine was deleted on GitHub.", "machine_id", key.machineID)
		}
	}
	if len(gone) == 0 {
		return failed
	}
	if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
DELETE FROM github_signing_keys k
WHERE k.login_key = $1 AND k.machine_id = ANY ($2) AND NOT EXISTS (SELECT FROM machines m WHERE m.id = k.machine_id)`,
			in.loginKey, gone)
		return err
	}); err != nil {
		return err
	}
	return failed
}

// deleteSignInKeys deletes on GitHub every signing key that the server holds an identifier of for
// the sign-in, while the sign-in's token still works. A key that GitHub does not delete is logged
// and does not stop the sign-out. The caller holds signing.mu.
func (s *Service) deleteSignInKeys(ctx context.Context, loginKey string) {
	var held []heldKey
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		held = held[:0]
		rows, err := tx.Query(ctx, `
SELECT machine_id, public_key, github_key_id FROM github_signing_keys
WHERE login_key = $1 AND github_key_id IS NOT NULL ORDER BY machine_id`, loginKey)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key heldKey
			if err := rows.Scan(&key.machineID, &key.publicKey, &key.id); err != nil {
				return err
			}
			held = append(held, key)
		}
		return rows.Err()
	}); err != nil {
		s.log("The signing keys of the GitHub sign-in could not be read, so none was deleted on GitHub.")
		return
	}
	if len(held) == 0 {
		return
	}
	tokens, err := s.signInToken(ctx, loginKey)
	if err != nil {
		for _, key := range held {
			s.logKeptKey(key)
		}
		return
	}
	var deleted []string
	for _, key := range held {
		if err := s.deleteSigningKey(ctx, tokens.Token, key.id); err != nil {
			s.logKeptKey(key)
			continue
		}
		deleted = append(deleted, key.machineID)
	}
	if len(deleted) == 0 {
		return
	}
	s.log("The signing keys of the GitHub sign-in were deleted on GitHub.", "count", len(deleted))
	// The rows lose their registration, so that a sign-out that fails after this point leaves keys
	// that the worker registers again.
	if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
UPDATE github_signing_keys SET registered_at = NULL, github_key_id = NULL WHERE login_key = $1 AND machine_id = ANY ($2)`,
			loginKey, deleted)
		return err
	}); err != nil {
		s.log("The deleted signing keys could not be recorded.")
	}
}

// keyFingerprint returns the SHA-256 fingerprint of a public key in the form that GitHub and
// ssh-keygen show, or an empty string for a key that cannot be read.
func keyFingerprint(key string) string {
	fields := strings.Fields(key)
	if len(fields) < 2 {
		return ""
	}
	blob, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(blob)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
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
