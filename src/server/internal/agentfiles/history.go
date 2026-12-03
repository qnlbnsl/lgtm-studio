package agentfiles

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// listHistory returns a level's revisions, newest first, with the parts that each changed (rule
// 38b).
func listHistory(ctx context.Context, q machines.Querier, ref LevelRef) ([]*lgtmv1.LevelRevision, error) {
	rows, err := q.Query(ctx, `
SELECT revision, changed_at, changed FROM agent_file_level_revisions
WHERE level_key = $1 ORDER BY revision DESC LIMIT $2`, ref.key(), MaxRevisions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	revisions := []*lgtmv1.LevelRevision{}
	for rows.Next() {
		var revision int64
		var changedAt time.Time
		var changed []string
		if err := rows.Scan(&revision, &changedAt, &changed); err != nil {
			return nil, err
		}
		revisions = append(revisions, &lgtmv1.LevelRevision{Revision: uint64(revision), ChangedAt: timestamppb.New(changedAt), Changed: changed})
	}
	return revisions, rows.Err()
}

// readRevision returns a level as it was at a revision of its history (rule 38c).
func readRevision(ctx context.Context, q machines.Querier, ref LevelRef, revision uint64) (*lgtmv1.Level, error) {
	var data []byte
	var changedAt time.Time
	err := q.QueryRow(ctx, `
SELECT content, changed_at FROM agent_file_level_revisions WHERE level_key = $1 AND revision = $2`,
		ref.key(), int64(revision)).Scan(&data, &changedAt)
	if errors.Is(err, pgx.ErrNoRows) || revision == 0 {
		return nil, errNoRevision
	}
	if err != nil {
		return nil, err
	}
	level, err := decode(data)
	if err != nil {
		return nil, err
	}
	level.Revision = revision
	level.ChangedAt = timestamppb.New(changedAt)
	stamp(level, ref)
	return level, nil
}

// restoreRevision saves the content of an old revision as the level's next revision, from the
// current revision as its base (rule 38d). The content is checked again, because a secret that it
// names may be gone.
func (s *Service) restoreRevision(ctx context.Context, tx *store.Tx, ref LevelRef, base, revision uint64) (uint64, error) {
	old, err := readRevision(ctx, tx, ref, revision)
	if err != nil {
		return 0, err
	}
	return s.saveLevel(ctx, tx, ref, base, func(*lgtmv1.Level) (*lgtmv1.Level, error) {
		return proto.Clone(content(old)).(*lgtmv1.Level), nil
	})
}
