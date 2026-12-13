package testruns

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"hash"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// chunkBytes is the size of a stored chunk of a source, rule 20.
const chunkBytes = 1 << 20

// The refusals of the calls of test sources. Each crosses the store unwrapped, and sourceError
// gives it its code.
var (
	errNotSourceOwner = store.NewDomainError("The header does not name a current start of an agent of this machine.")
	errRunOwner       = store.NewDomainError("The header does not name a test run that this machine is packing.")
	errSourceMismatch = store.NewDomainError("The source does not match the byte count and the digest of its header.")
	errNotSourceJob   = store.NewDomainError("The machine holds no open job of a run of that tree.")
	errSourceGone     = store.NewDomainError("The server no longer holds the source.")
)

// sourceError gives a refusal of the calls of test sources its code. Link answers every other
// failure with a fixed code.
func sourceError(err error) error {
	switch {
	case errors.Is(err, errNotSourceOwner), errors.Is(err, errRunOwner), errors.Is(err, errNotSourceJob):
		return connect.NewError(connect.CodePermissionDenied, err)
	case errors.Is(err, errSourceMismatch):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, errSourceGone):
		return connect.NewError(connect.CodeNotFound, err)
	}
	return err
}

// checkSourceOwner checks that the machine owns the header's agent start or is packing its run.
func checkSourceOwner(ctx context.Context, q machines.Querier, machineID string, header *linkv1.TestSourceHeader) error {
	agent := header.GetAgent()
	if agent == nil {
		allowed, err := ownsPackingRun(ctx, q, machineID, header.GetRunId())
		if err != nil {
			return err
		}
		if !allowed {
			return errRunOwner
		}
		return nil
	}
	var current bool
	if err := q.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM agents WHERE id = $1 AND start_id = $2 AND machine_id = $3
               AND state IN ('starting', 'working', 'idle'))`,
		agent.GetAgentId(), agent.GetStartId(), machineID).Scan(&current); err != nil {
		return err
	}
	if !current {
		return errNotSourceOwner
	}
	return nil
}

// holdSource binds the tree to the header's agent start or packing run.
func holdSource(ctx context.Context, tx *store.Tx, header *linkv1.TestSourceHeader) error {
	agent := header.GetAgent()
	if agent == nil {
		return holdPackingSource(ctx, tx, header)
	}
	_, err := tx.Exec(ctx, `
INSERT INTO test_source_holders (tree_id, agent_id, start_id) VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING`, header.GetTreeId(), agent.GetAgentId(), agent.GetStartId())
	return err
}

// HasTestSource answers whether the server holds the tree of the header (rule 19). It binds a held
// tree to the header's agent start or packing run. The byte count and the digest are not compared,
// because git archive of a tree stamps its files with the time of the packing, so two packings of
// one tree differ.
func (p *Part) HasTestSource(ctx context.Context, tx *store.Tx, machineID string, header *linkv1.TestSourceHeader) (bool, error) {
	if err := checkSourceOwner(ctx, tx, machineID, header); err != nil {
		return false, sourceError(err)
	}
	var held bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM test_sources WHERE tree_id = $1)`, header.GetTreeId()).Scan(&held)
	if err != nil || !held {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE test_sources SET used_at = clock_timestamp() WHERE tree_id = $1`, header.GetTreeId()); err != nil {
		return false, err
	}
	if err := holdSource(ctx, tx, header); err != nil {
		return false, sourceError(err)
	}
	return true, nil
}

// StoreTestSource stores a source in chunks of 1 MiB, each in its own write, and records it when
// the byte count and the digest match its header. A source of the same tree that another upload
// stored first wins, and this upload's chunks go.
func (p *Part) StoreTestSource(ctx context.Context, machineID string, header *linkv1.TestSourceHeader, next func() ([]byte, bool, error)) (bool, error) {
	stored, err := p.storeTestSource(ctx, machineID, header, next)
	return stored, sourceError(err)
}

func (p *Part) storeTestSource(ctx context.Context, machineID string, header *linkv1.TestSourceHeader, next func() ([]byte, bool, error)) (bool, error) {
	err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return checkSourceOwner(ctx, tx, machineID, header)
	})
	if err != nil {
		return false, err
	}
	uploadID, err := store.NewID()
	if err != nil {
		return false, err
	}
	upload := &sourceUpload{part: p, id: uploadID, limit: header.GetSizeBytes(), digest: sha256.New()}
	if err := upload.receive(ctx, next); err != nil {
		upload.forget(ctx)
		return false, err
	}
	if upload.size != header.GetSizeBytes() || !bytes.Equal(upload.digest.Sum(nil), header.GetSha256()) {
		upload.forget(ctx)
		return false, errSourceMismatch
	}
	var stored bool
	err = p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := checkSourceOwner(ctx, tx, machineID, header); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
INSERT INTO test_sources (tree_id, upload_id, size_bytes, sha256) VALUES ($1, $2, $3, $4)
ON CONFLICT (tree_id) DO NOTHING`, header.GetTreeId(), uploadID, int64(header.GetSizeBytes()), header.GetSha256())
		if err != nil {
			return err
		}
		stored = tag.RowsAffected() == 1
		// Another packing may have a different digest, as in HasTestSource. This upload
		// already matched its own header, so it can bind the canonical tree to its owner.
		return holdSource(ctx, tx, header)
	})
	if err != nil || !stored {
		upload.forget(ctx)
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// sourceUpload collects the parts of one upload into chunks of 1 MiB.
type sourceUpload struct {
	part    *Part
	id      string
	limit   uint64
	size    uint64
	number  int32
	pending []byte
	digest  hash.Hash
}

func (u *sourceUpload) receive(ctx context.Context, next func() ([]byte, bool, error)) error {
	for {
		data, more, err := next()
		if err != nil {
			return err
		}
		if !more {
			break
		}
		u.size += uint64(len(data))
		if u.size > u.limit {
			return errSourceMismatch
		}
		u.digest.Write(data)
		u.pending = append(u.pending, data...)
		if len(u.pending) >= chunkBytes {
			if err := u.flush(ctx, u.pending[:chunkBytes]); err != nil {
				return err
			}
			u.pending = append(u.pending[:0], u.pending[chunkBytes:]...)
		}
	}
	if len(u.pending) > 0 {
		return u.flush(ctx, u.pending)
	}
	return nil
}

func (u *sourceUpload) flush(ctx context.Context, data []byte) error {
	number := u.number
	err := u.part.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO test_source_chunks (upload_id, number, data) VALUES ($1, $2, $3)`,
			u.id, number, data)
		return err
	})
	if err == nil {
		u.number++
	}
	return err
}

// forget removes the chunks of an upload that stored no source. A failure leaves them to the sweep.
func (u *sourceUpload) forget(ctx context.Context) {
	_ = u.part.store.Write(context.WithoutCancel(ctx), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
DELETE FROM test_source_chunks c WHERE c.upload_id = $1
AND NOT EXISTS (SELECT FROM test_sources s WHERE s.upload_id = c.upload_id)`, u.id)
		return err
	})
}

// Recheck the assignment with each stored chunk. A role change, stop or move
// during a download revokes the runner's access to the remaining chunks.
const sourceJob = `
SELECT j.run_id FROM test_jobs j JOIN test_runs r ON r.id = j.run_id
JOIN machines m ON m.id = j.machine_id
WHERE j.id = $1 AND j.machine_id = $2 AND j.state = 'sent' AND r.tree_id = $3
  AND NOT j.stop_requested AND r.finished_at IS NULL AND m.approval = 'approved' AND m.runs_tests`

// SendTestSource sends the source of a job's run to the runner that holds the job: the header,
// then the data in parts of 32 KiB, one stored chunk at a time.
func (p *Part) SendTestSource(ctx context.Context, machineID, jobID, treeID string, send func(*linkv1.GetTestSourceResponse) error) error {
	return sourceError(p.sendTestSource(ctx, machineID, jobID, treeID, send))
}

func (p *Part) sendTestSource(ctx context.Context, machineID, jobID, treeID string, send func(*linkv1.GetTestSourceResponse) error) error {
	var runID, uploadID string
	var size int64
	var digest []byte
	var chunks int32
	err := p.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		err := tx.QueryRow(ctx, sourceJob,
			jobID, machineID, treeID).Scan(&runID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotSourceJob
		}
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `
UPDATE test_sources SET used_at = clock_timestamp() WHERE tree_id = $1
RETURNING upload_id, size_bytes, sha256, (SELECT count(*)::integer FROM test_source_chunks c WHERE c.upload_id = test_sources.upload_id)`,
			treeID).Scan(&uploadID, &size, &digest, &chunks)
		if errors.Is(err, pgx.ErrNoRows) {
			return errSourceGone
		}
		return err
	})
	if err != nil {
		return err
	}
	header := &linkv1.TestSourceHeader{
		Owner:  &linkv1.TestSourceHeader_RunId{RunId: runID},
		TreeId: treeID, SizeBytes: uint64(size), Sha256: digest,
	}
	if err := send(&linkv1.GetTestSourceResponse{Part: &linkv1.GetTestSourceResponse_Header{Header: header}}); err != nil {
		return err
	}
	for number := range chunks {
		var data []byte
		err := p.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, `
SELECT CASE WHEN EXISTS (`+sourceJob+`) THEN data END FROM test_source_chunks WHERE upload_id = $4 AND number = $5`,
				jobID, machineID, treeID, uploadID, number).Scan(&data)
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return errSourceGone
		}
		if err != nil {
			return err
		}
		if data == nil {
			return errNotSourceJob
		}
		for len(data) > 0 {
			piece := data[:min(len(data), link.TestSourceChunkLimit)]
			data = data[len(piece):]
			if err := send(&linkv1.GetTestSourceResponse{Part: &linkv1.GetTestSourceResponse_Data{Data: piece}}); err != nil {
				return err
			}
		}
	}
	return nil
}
