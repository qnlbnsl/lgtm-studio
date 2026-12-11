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

func (c *Calls) backUpSessions(ctx context.Context, state string, logger *slog.Logger) {
	timer := time.NewTicker(5 * time.Minute)
	defer timer.Stop()
	for ctx.Err() == nil {
		if err := c.backUpSessionPageLoop(ctx, state, logger); err != nil && ctx.Err() == nil && connect.CodeOf(err) != connect.CodeUnimplemented {
			logger.Warn("Native session backup pass interrupted")
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

func (c *Calls) backUpSessionPageLoop(ctx context.Context, state string, logger *slog.Logger) error {
	after := ""
	for ctx.Err() == nil {
		reply, err := call(ctx, c, &linkv1.ListSessionBackupTargetsRequest{AfterAgentId: after}, func(ctx context.Context, client linkv1connect.LinkServiceClient, req *connect.Request[linkv1.ListSessionBackupTargetsRequest]) (*connect.Response[linkv1.ListSessionBackupTargetsResponse], error) {
			return client.ListSessionBackupTargets(ctx, req)
		})
		if err != nil {
			return err
		}
		if len(reply.Targets) > sessionbackup.PageSize {
			return ErrCallRefused
		}
		for _, t := range reply.Targets {
			if t.GetAgentId() <= after || !validLinkCommandID(t.GetAgentId()) {
				return ErrCallRefused
			}
			after = t.AgentId
			if err := c.backUpSession(ctx, state, t); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if !errors.Is(err, os.ErrNotExist) {
					logger.Warn("Native session backup deferred", "agent_id", t.AgentId, "code", connect.CodeOf(err).String())
				}
			}
		}
		if len(reply.Targets) < sessionbackup.PageSize {
			return nil
		}
	}
	return ctx.Err()
}

func (c *Calls) backUpSession(ctx context.Context, state string, t *linkv1.SessionBackupTarget) error {
	name, data, err := sessionfiles.Snapshot(state, t.AgentId, t.Harness, t.SessionId)
	if err != nil {
		return err
	}
	defer clear(data)
	sum := sha256.Sum256(data)
	if bytes.Equal(sum[:], t.PreviousSha256) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return c.withToken(ctx, func(ctx context.Context, client linkv1connect.LinkServiceClient, token string) error {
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
		_, err := stream.CloseAndReceive()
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
