package modelpolicy

import (
	"context"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

type startRefusal struct {
	cause               error
	service             *Service
	launch, attempt     string
	requestIdentity     string
	request, resolution []byte
}

func (e *startRefusal) Error() string { return e.cause.Error() }
func (e *startRefusal) Unwrap() error { return e.cause }
func (e *startRefusal) RetainRefusal(ctx context.Context, tx *store.Tx) error {
	if err := Lock(ctx, tx); err != nil {
		return err
	}
	if e.requestIdentity != "" {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM model_policy_refused_requests WHERE request_identity=$1)`, e.requestIdentity).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return nil
		}
	}
	r := &v1.ModelResolution{}
	if err := proto.Unmarshal(e.resolution, r); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO model_policy_resolutions(id,launch_id,attempt_id,request,resolution) VALUES($1,$2,$3,$4,$5) ON CONFLICT(launch_id,attempt_id) DO NOTHING`, r.Id, e.launch, e.attempt, e.request, e.resolution)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if e.requestIdentity != "" {
		if _, err = tx.Exec(ctx, `INSERT INTO model_policy_refused_requests(request_identity,resolution_id) VALUES($1,$2)`, e.requestIdentity, r.Id); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO model_policy_attempts(resolution_id,state) VALUES($1,'exhausted') ON CONFLICT DO NOTHING`, r.Id); err != nil {
		return err
	}
	if err = e.service.recordFallbacks(ctx, tx, e.launch, e.request, r); err != nil {
		return err
	}
	data, err := proto.Marshal(r)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE model_policy_resolutions SET resolution=$2 WHERE id=$1`, r.Id, data)
	return err
}

// RefusedStart exports only the immutable failure and fallback history across rollback.
// The operation's scope edits, agents, folders, grants, commands and feed changes roll back.
func (s *Service) RefusedStart(ctx context.Context, tx *store.Tx, r *v1.ModelResolution, cause error) error {
	if _, broken := cause.(*store.Error); broken {
		return cause
	}
	if r == nil || r.Selection != nil || r.Failure == 0 {
		return cause
	}
	e := &startRefusal{cause: cause, service: s, requestIdentity: store.RequestIdentity(ctx)}
	if err := tx.QueryRow(ctx, `SELECT launch_id,attempt_id,request,resolution FROM model_policy_resolutions WHERE id=$1`, r.Id).Scan(&e.launch, &e.attempt, &e.request, &e.resolution); err != nil {
		return err
	}
	return e
}
