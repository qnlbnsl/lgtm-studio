package agentfiles

import (
	"context"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Secrets keeps a value by name in OpenBao. A value is never logged, stored in a table or returned
// in a reply of the public interface.
type Secrets interface {
	WriteSecret(ctx context.Context, name string, value []byte) error
	ReadSecret(ctx context.Context, name string) ([]byte, bool, error)
	DeleteSecret(ctx context.Context, name string) error
}

// MaxSecrets is the most secrets of tool servers that the server keeps (rule 15b).
const MaxSecrets = 64

// secretsTopic is the feed topic of the secrets' names. A change's key is the name.
const secretsTopic = "agent_tool_secrets"

var (
	errVault         = store.NewDomainError("The server could not reach OpenBao.")
	errTooManySecret = store.NewDomainError("The server keeps at most 64 secrets.")
	errNoSecret      = store.NewDomainError("No secret has that name.")
	errSecretInUse   = store.NewDomainError("A document names the secret.")
)

// secretPath names the OpenBao entry of a secret of tool servers. OpenBao's names hold lowercase
// letters, digits and dashes, and a secret's name holds capitals, digits and underscores, so the
// name is written in lowercase with dashes; no two names meet.
func secretPath(name string) string {
	return "agent-secrets/" + strings.ToLower(strings.ReplaceAll(name, "_", "-"))
}

// secretNames returns the names of the stored secrets.
func secretNames(ctx context.Context, q machines.Querier) (map[string]bool, error) {
	rows, err := q.Query(ctx, "SELECT name FROM agent_tool_secrets")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names[name] = true
	}
	return names, rows.Err()
}

// readSecrets returns the names of the stored secrets with their times of change, or the one
// secret of a name.
func readSecrets(ctx context.Context, q machines.Querier, name string) ([]*lgtmv1.ToolSecret, error) {
	query := "SELECT name, changed_at FROM agent_tool_secrets"
	var args []any
	if name != "" {
		query += " WHERE name = $1"
		args = append(args, name)
	}
	rows, err := q.Query(ctx, query+" ORDER BY name", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	secrets := []*lgtmv1.ToolSecret{}
	for rows.Next() {
		var secret lgtmv1.ToolSecret
		var changed time.Time
		if err := rows.Scan(&secret.Name, &changed); err != nil {
			return nil, err
		}
		secret.ChangedAt = timestamppb.New(changed)
		secrets = append(secrets, &secret)
	}
	return secrets, rows.Err()
}

// storeSecret records a secret's name in the write that stores its value in OpenBao.
func (s *Service) storeSecret(ctx context.Context, tx *store.Tx, name, value string) error {
	if err := lockLevels(ctx, tx); err != nil {
		return err
	}
	var count int
	var exists bool
	if err := tx.QueryRow(ctx, `
SELECT count(*)::integer, coalesce(bool_or(name = $1), false) FROM agent_tool_secrets`, name).Scan(&count, &exists); err != nil {
		return err
	}
	if !exists && count >= MaxSecrets {
		return errTooManySecret
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO agent_tool_secrets (name, changed_at) VALUES ($1, clock_timestamp())
ON CONFLICT (name) DO UPDATE SET changed_at = EXCLUDED.changed_at`, name); err != nil {
		return err
	}
	if s.secrets == nil {
		return errVault
	}
	if err := s.secrets.WriteSecret(ctx, secretPath(name), []byte(value)); err != nil {
		return errVault
	}
	return tx.Record(store.ChangeRef{Topic: secretsTopic, Key: name, Change: store.Saved})
}

// removeSecret removes a secret that no document names.
func (s *Service) removeSecret(ctx context.Context, tx *store.Tx, name string) error {
	if err := lockLevels(ctx, tx); err != nil {
		return err
	}
	named, err := secretNamedByAnyLevel(ctx, tx, name)
	if err != nil {
		return err
	}
	if named {
		return errSecretInUse
	}
	tag, err := tx.Exec(ctx, "DELETE FROM agent_tool_secrets WHERE name = $1", name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNoSecret
	}
	if s.secrets == nil {
		return errVault
	}
	if err := s.secrets.DeleteSecret(ctx, secretPath(name)); err != nil {
		return errVault
	}
	return tx.Record(store.ChangeRef{Topic: secretsTopic, Key: name, Change: store.Removed})
}

// secretNamedByAnyLevel reports whether a document of any level names the secret.
func secretNamedByAnyLevel(ctx context.Context, q machines.Querier, name string) (bool, error) {
	rows, err := q.Query(ctx, "SELECT content FROM agent_file_levels")
	if err != nil {
		return false, err
	}
	var contents [][]byte
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			rows.Close()
			return false, err
		}
		contents = append(contents, data)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, data := range contents {
		level, err := decode(data)
		if err != nil {
			return false, err
		}
		for _, document := range level.GetDocuments() {
			table, err := parseDocument(document.GetHarness(), document.GetText())
			if err != nil {
				continue
			}
			for _, named := range references(document.GetHarness(), table) {
				if named == name {
					return true, nil
				}
			}
		}
	}
	return false, nil
}
