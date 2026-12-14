package link

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/sessionbackup"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/sessionrecovery"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type SessionBackupKeys interface {
	ReadSecret(context.Context, string) ([]byte, bool, error)
	WriteSecret(context.Context, string, []byte) error
}

func (s *Service) ListSessionBackupTargets(ctx context.Context, req *connect.Request[linkv1.ListSessionBackupTargetsRequest]) (*connect.Response[linkv1.ListSessionBackupTargetsResponse], error) {
	after := req.Msg.GetAfterAgentId()
	return serveUnaryLink(ctx, s, req.Header().Values(linkTokenHeader), after == "" || runUUID.MatchString(after), func(ctx context.Context, tx *store.Tx, _ *State, machineID, _ string) (*linkv1.ListSessionBackupTargetsResponse, error) {
		rows, err := tx.Query(ctx, `SELECT a.id,a.session_id,a.harness,b.digest,a.start_id,a.sign_in_id FROM agents a
 LEFT JOIN native_session_heads h ON h.agent_id=a.id
 LEFT JOIN native_session_backups b ON b.id=h.backup_id AND b.session_id=a.session_id
     AND b.harness=a.harness AND b.sign_in_id=a.sign_in_id
 WHERE a.machine_id=$1 AND a.id>$2 AND a.harness IN ('claude','codex')
     AND a.start_id IS NOT NULL AND a.session_id IS NOT NULL AND a.sign_in_id IS NOT NULL AND NOT `+sessionrecovery.Claimed+`
 ORDER BY a.id LIMIT $3`, machineID, after, sessionbackup.PageSize)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		reply := new(linkv1.ListSessionBackupTargetsResponse)
		for rows.Next() {
			t := new(linkv1.SessionBackupTarget)
			if err := rows.Scan(&t.AgentId, &t.SessionId, &t.Harness, &t.PreviousSha256, &t.StartId, &t.SignInId); err != nil {
				return nil, err
			}
			reply.Targets = append(reply.Targets, t)
		}
		return reply, rows.Err()
	})
}

// The agent row serializes key creation and publishing. Losing a key for an
// existing snapshot must never cause its replacement with a different key.
func (s *Service) sessionCipher(ctx context.Context, agent string, create bool) (cipher.AEAD, error) {
	if s.backupKeys == nil {
		return nil, errors.New("session backup storage unavailable")
	}
	name := "session-backup-keys/" + agent
	key, found, err := s.backupKeys.ReadSecret(ctx, name)
	if err != nil {
		return nil, err
	}
	if !found {
		if !create {
			return nil, errors.New("session backup key unavailable")
		}
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		if err = s.backupKeys.WriteSecret(ctx, name, key); err != nil {
			clear(key)
			return nil, err
		}
	}
	defer clear(key)
	if len(key) != 32 {
		return nil, errors.New("invalid session backup key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *Service) PutSessionBackup(ctx context.Context, stream *connect.ClientStream[linkv1.PutSessionBackupRequest]) (*connect.Response[linkv1.PutSessionBackupResponse], error) {
	tokens := stream.RequestHeader().Values(linkTokenHeader)
	_, err := s.linkCaller(ctx, tokens, agentCaller)
	if err != nil {
		return nil, err
	}
	invalid := connect.NewError(connect.CodeInvalidArgument, ErrInvalidMessage)
	if !stream.Receive() {
		return nil, invalid
	}
	h := stream.Msg().GetHeader()
	t := h.GetTarget()
	if _, ok := sessionbackup.RelativeDir(t.GetHarness(), t.GetSessionId(), h.GetFilename()); !ok || !runUUID.MatchString(t.GetAgentId()) || len(h.GetSha256()) != 32 || (len(t.PreviousSha256) != 0 && len(t.PreviousSha256) != 32) {
		return nil, invalid
	}
	select {
	case s.backupSlots <- struct{}{}:
		defer func() { <-s.backupSlots }()
	default:
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("session backup receiver is busy"))
	}
	var data []byte
	defer func() { clear(data) }()
	for stream.Receive() {
		part := stream.Msg().GetData()
		if len(part) == 0 || len(part) > sessionbackup.ChunkBytes || len(data)+len(part) > sessionbackup.MaxBytes {
			return nil, invalid
		}
		data = append(data, part...)
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if len(data) == 0 || data[len(data)-1] != '\n' || !bytes.Equal(h.Sha256, sum[:]) {
		return nil, invalid
	}
	// Revalidate the connection under the machine lock after receiving the body.
	// A superseded stream must not publish while waiting for the agent lock.
	return serveUnaryLink(ctx, s, tokens, true, func(ctx context.Context, tx *store.Tx, _ *State, machine, _ string) (*linkv1.PutSessionBackupResponse, error) {
		if err := s.publishSession(ctx, tx, machine, h, data); err != nil {
			return nil, err
		}
		return &linkv1.PutSessionBackupResponse{}, nil
	})
}

func (s *Service) publishSession(ctx context.Context, tx *store.Tx, machine string, h *linkv1.SessionBackupHeader, data []byte) error {
	t := h.Target
	sum := h.Sha256
	var acct string
	err := tx.QueryRow(ctx, `SELECT sign_in_id FROM agents WHERE id=$1 AND machine_id=$2 AND session_id=$3 AND harness=$4 AND start_id=$5 AND sign_in_id=$6 FOR UPDATE`, t.AgentId, machine, t.SessionId, t.Harness, t.StartId, t.SignInId).Scan(&acct)
	if errors.Is(err, pgx.ErrNoRows) {
		return wrongUnaryStart()
	}
	if err != nil {
		return err
	}
	var oldID, oldSession, oldHarness, oldAccount string
	var claimed bool
	var old []byte
	err = tx.QueryRow(ctx, `SELECT b.id,b.session_id,b.harness,b.sign_in_id,b.digest,`+sessionrecovery.Claimed+`
 FROM native_session_heads h JOIN native_session_backups b ON b.id=h.backup_id
 WHERE h.agent_id=$1`, t.AgentId).Scan(&oldID, &oldSession, &oldHarness, &oldAccount, &old, &claimed)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if oldSession == t.SessionId && claimed {
		return wrongUnaryStart()
	}
	if oldSession != t.SessionId || oldHarness != t.Harness || oldAccount != acct {
		old = nil
	}
	if bytes.Equal(old, sum[:]) {
		return nil
	}
	if !bytes.Equal(old, t.PreviousSha256) {
		return connect.NewError(connect.CodeAborted, errors.New("a newer session backup is available"))
	}
	aead, err := s.sessionCipher(ctx, t.AgentId, oldID == "")
	if err != nil {
		return err
	}
	id, err := store.NewID()
	if err != nil {
		return err
	}
	sealed := aead.Seal(nil, nil, data, []byte(id))
	if _, err = tx.Exec(ctx, `INSERT INTO native_session_backups(id,agent_id,session_id,harness,sign_in_id,filename,digest,ciphertext) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, t.AgentId, t.SessionId, t.Harness, acct, h.Filename, sum[:], sealed); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO native_session_heads VALUES($1,$2) ON CONFLICT(agent_id) DO UPDATE SET backup_id=EXCLUDED.backup_id`, t.AgentId, id); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM native_session_backups WHERE id=$1 AND NOT EXISTS(SELECT FROM native_session_restores WHERE backup_id=$1)`, oldID)
	return err
}

const restoreCheckpoint = `SELECT b.id,b.agent_id,b.session_id,b.harness,b.filename,b.digest,b.ciphertext FROM agents a
 JOIN native_session_restores r ON r.agent_id=a.id JOIN native_session_backups b ON b.id=r.backup_id
 WHERE a.id=$1 AND a.machine_id=$2 AND a.start_id=$3 AND a.harness=b.harness AND a.sign_in_id=b.sign_in_id
     AND a.state='starting' AND a.holds_folder AND a.session_id IS NULL AND NOT b.transferred`

func (s *Service) openCheckpoint(ctx context.Context, agent, backup string, digest, data []byte) ([]byte, error) {
	aead, err := s.sessionCipher(ctx, agent, false)
	if err != nil {
		return nil, err
	}
	if len(data) <= aead.Overhead() || len(data) > sessionbackup.MaxBytes+aead.Overhead() {
		return nil, errors.New("invalid backup")
	}
	plain, err := aead.Open(nil, nil, data, []byte(backup))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(plain)
	if !bytes.Equal(sum[:], digest) {
		clear(plain)
		return nil, errors.New("session backup digest mismatch")
	}
	return plain, nil
}

// SeedRestoredSession runs under the destination machine lock in the same
// transaction that retires the source. Preserve the time of the original
// snapshot until the new writer publishes more history.
func (s *Service) SeedRestoredSession(ctx context.Context, tx *store.Tx, machine string, report *linkv1.AgentStarted) error {
	var backup, source, session, harness, filename string
	var digest, data []byte
	err := tx.QueryRow(ctx, restoreCheckpoint+`
     AND b.session_id=$4 AND b.agent_id<>a.id
     AND NOT EXISTS (SELECT FROM native_session_heads WHERE agent_id=a.id)`,
		report.AgentId, machine, report.StartId, report.SessionId).Scan(&backup, &source, &session, &harness, &filename, &digest, &data)
	if err != nil {
		return err
	}
	if _, ok := sessionbackup.RelativeDir(harness, session, filename); !ok {
		return errors.New("invalid restored session filename")
	}
	plain, err := s.openCheckpoint(ctx, source, backup, digest, data)
	if err != nil {
		return err
	}
	defer clear(plain)
	aead, err := s.sessionCipher(ctx, report.AgentId, true)
	if err != nil {
		return err
	}
	id, err := store.NewID()
	if err != nil {
		return err
	}
	sealed := aead.Seal(nil, nil, plain, []byte(id))
	if _, err = tx.Exec(ctx, `INSERT INTO native_session_backups
        (id,agent_id,session_id,harness,sign_in_id,filename,digest,ciphertext,saved_at)
        SELECT $1,$2,session_id,harness,sign_in_id,filename,digest,$3,saved_at
        FROM native_session_backups WHERE id=$4`, id, report.AgentId, sealed, backup); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO native_session_heads VALUES($1,$2)`, report.AgentId, id)
	return err
}

func (s *Service) GetSessionBackup(ctx context.Context, req *connect.Request[linkv1.GetSessionBackupRequest], stream *connect.ServerStream[linkv1.GetSessionBackupResponse]) error {
	handle, err := s.linkCaller(ctx, req.Header().Values(linkTokenHeader), agentCaller)
	if err != nil {
		return err
	}
	var backup string
	var data []byte
	h := &linkv1.SessionBackupHeader{Target: new(linkv1.SessionBackupTarget)}
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, restoreCheckpoint,
			req.Msg.GetAgentId(), handle.machineID, req.Msg.GetStartId()).Scan(&backup, &h.Target.AgentId, &h.Target.SessionId, &h.Target.Harness, &h.Filename, &h.Sha256, &data)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return wrongUnaryStart()
	}
	if err != nil {
		return linkCallError(err)
	}
	plain, err := s.openCheckpoint(ctx, h.Target.AgentId, backup, h.Sha256, data)
	if err != nil {
		return linkCallError(err)
	}
	defer clear(plain)
	if err := stream.Send(&linkv1.GetSessionBackupResponse{Part: &linkv1.GetSessionBackupResponse_Header{Header: h}}); err != nil {
		return err
	}
	for len(plain) > 0 {
		n := min(len(plain), sessionbackup.ChunkBytes)
		if err := stream.Send(&linkv1.GetSessionBackupResponse{Part: &linkv1.GetSessionBackupResponse_Data{Data: plain[:n]}}); err != nil {
			return err
		}
		plain = plain[n:]
	}
	return nil
}
