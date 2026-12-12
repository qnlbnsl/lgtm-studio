package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"os"
	"time"

	"connectrpc.com/connect"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sessionfiles"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/sessionbackup"
)

// Check immediately on connection, then on a fixed clock. Give each failed
// pass one early retry. A busy server or an unreadable file cannot make the
// scans overlap or postpone the next regular checkpoint.
func (c *Calls) backUpSessions(ctx context.Context, state string, logger *slog.Logger) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	retrying := false
	for ctx.Err() == nil {
		deferred, err := c.backUpSessionPageLoop(ctx, state, logger)
		if err != nil && ctx.Err() == nil && connect.CodeOf(err) != connect.CodeUnimplemented {
			logger.Warn("Native session backup pass interrupted")
			deferred = true
		}
		var retry <-chan time.Time
		if deferred && !retrying {
			retry = time.After(30 * time.Second)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			retrying = false
		case <-retry:
			retrying = true
		}
	}
}

func (c *Calls) backUpSessionPageLoop(ctx context.Context, state string, logger *slog.Logger) (bool, error) {
	deferred := false
	after := ""
	for ctx.Err() == nil {
		pageCtx, cancel := context.WithTimeout(ctx, time.Minute)
		reply, err := call(pageCtx, c, &linkv1.ListSessionBackupTargetsRequest{AfterAgentId: after}, func(ctx context.Context, client linkv1connect.LinkServiceClient, req *connect.Request[linkv1.ListSessionBackupTargetsRequest]) (*connect.Response[linkv1.ListSessionBackupTargetsResponse], error) {
			return client.ListSessionBackupTargets(ctx, req)
		})
		cancel()
		if err != nil {
			return deferred, err
		}
		if len(reply.Targets) > sessionbackup.PageSize {
			return deferred, ErrCallRefused
		}
		for _, t := range reply.Targets {
			if t.GetAgentId() <= after || !validLinkCommandID(t.GetAgentId()) {
				return deferred, ErrCallRefused
			}
			after = t.AgentId
			if err := c.backUpSession(ctx, state, t); err != nil {
				if ctx.Err() != nil {
					return deferred, ctx.Err()
				}
				if !errors.Is(err, os.ErrNotExist) {
					deferred = true
					logger.Warn("Native session backup deferred", "agent_id", t.AgentId, "code", connect.CodeOf(err).String())
				}
			}
		}
		if len(reply.Targets) < sessionbackup.PageSize {
			return deferred, nil
		}
	}
	return deferred, ctx.Err()
}

func (c *Calls) backUpSession(ctx context.Context, state string, t *linkv1.SessionBackupTarget) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return c.withToken(ctx, func(ctx context.Context, client linkv1connect.LinkServiceClient, token string) error {
		// An unavailable transport may retry inside withToken. Read the latest
		// complete records on each attempt, including changes during the outage.
		name, data, err := sessionfiles.Snapshot(state, t.AgentId, t.Harness, t.SessionId)
		if err != nil {
			return err
		}
		defer clear(data)
		sum := sha256.Sum256(data)
		if bytes.Equal(sum[:], t.PreviousSha256) {
			return nil
		}
		stream := client.PutSessionBackup(ctx)
		stream.RequestHeader().Set(linkTokenHeader, token)
		h := &linkv1.SessionBackupHeader{Target: t, Filename: name, Sha256: sum[:]}
		if err := stream.Send(&linkv1.PutSessionBackupRequest{Part: &linkv1.PutSessionBackupRequest_Header{Header: h}}); err != nil {
			return err
		}
		for at := 0; at < len(data); at += sessionbackup.ChunkBytes {
			part := data[at:min(len(data), at+sessionbackup.ChunkBytes)]
			if err := stream.Send(&linkv1.PutSessionBackupRequest{Part: &linkv1.PutSessionBackupRequest_Data{Data: part}}); err != nil {
				return err
			}
		}
		_, err = stream.CloseAndReceive()
		return err
	})
}

func (c *Calls) RestoreSession(ctx context.Context, state, agent, start, harness, session, checkout string) error {
	return c.withToken(ctx, func(ctx context.Context, client linkv1connect.LinkServiceClient, token string) error {
		req := connect.NewRequest(&linkv1.GetSessionBackupRequest{AgentId: agent, StartId: start})
		req.Header().Set(linkTokenHeader, token)
		stream, err := client.GetSessionBackup(ctx, req)
		if err != nil {
			return err
		}
		defer stream.Close()
		invalid := errors.New("the native session backup did not match the start")
		if !stream.Receive() {
			if err := stream.Err(); err != nil {
				return err
			}
			return invalid
		}
		h := stream.Msg().GetHeader()
		t := h.GetTarget()
		if _, ok := sessionbackup.RelativeDir(harness, session, h.GetFilename()); !ok || t.GetHarness() != harness || t.GetSessionId() != session || len(h.GetSha256()) != 32 {
			return invalid
		}
		var data []byte
		defer func() { clear(data) }()
		for stream.Receive() {
			part := stream.Msg().GetData()
			if len(part) == 0 || len(part) > sessionbackup.ChunkBytes || len(data)+len(part) > sessionbackup.MaxBytes {
				return invalid
			}
			data = append(data, part...)
		}
		if err := stream.Err(); err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		if !bytes.Equal(sum[:], h.Sha256) {
			return invalid
		}
		return sessionfiles.Restore(state, agent, harness, session, checkout, h.Filename, data)
	})
}
