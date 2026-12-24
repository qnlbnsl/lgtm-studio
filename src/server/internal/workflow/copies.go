package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"errors"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Migrations provides the embedded schema of the Workflow part to the store. Its table refers to
// no other part's table.
func Migrations() store.Migrations {
	files, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "workflow", Files: files}
}

// ErrNoCopy reports that no kept copy has the given SHA-256.
var ErrNoCopy = errors.New("The sprint's copy of its workflow was not found.")

// Querier reads one row. Both a write and a read transaction of the store are one.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Keep stores the effective workflow as a copy that sprints keep, in the write that plans the
// sprint, and returns the SHA-256 that the sprint stores. Keeping the same bytes again is a no-op.
func Keep(ctx context.Context, tx *store.Tx, e Effective) ([]byte, error) {
	if e.Workflow == nil || len(e.Body) == 0 || len(e.Body) > MaxFileBytes || sha256.Sum256(e.Body) != e.SHA256 {
		return nil, errors.New("The workflow cannot be kept.")
	}
	_, err := tx.Exec(ctx, `
INSERT INTO workflow_copies (sha256, body) VALUES ($1, $2)
ON CONFLICT (sha256) DO NOTHING`, e.SHA256[:], e.Body)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), e.SHA256[:]...), nil
}

// Kept returns the kept copy of the given SHA-256, parsed. It returns ErrNoCopy when no copy
// has that SHA-256.
func Kept(ctx context.Context, q Querier, sum []byte) (*webv1.Workflow, error) {
	if len(sum) != sha256.Size {
		return nil, ErrNoCopy
	}
	var body []byte
	err := q.QueryRow(ctx, "SELECT body FROM workflow_copies WHERE sha256 = $1", sum).Scan(&body)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoCopy
	}
	if err != nil {
		return nil, err
	}
	if got := sha256.Sum256(body); !bytes.Equal(got[:], sum) {
		return nil, errors.New("The sprint's copy of its workflow does not match its SHA-256.")
	}
	// The copy was checked when it was kept. A copy from before a change of the format still opens.
	w := &webv1.Workflow{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(body, w); err != nil {
		return nil, errors.New("The sprint's copy of its workflow cannot be read.")
	}
	return w, nil
}
