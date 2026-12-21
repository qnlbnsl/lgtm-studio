package board

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const purgedPostText = "The owner purged this post."

var purgePostWakes func(ctx context.Context, tx *store.Tx, machineID, postID, original, replacement string) error

// RegisterPostWakePurger installs the Agents part's purge function at package initialization.
// Agents also uses Board in its tests, so Board cannot import Agents.
func RegisterPostWakePurger(purge func(context.Context, *store.Tx, string, string, string, string) error) {
	purgePostWakes = purge
}

// PurgePost replaces a post's text and its server-generated copies in the caller's owner write.
func (b *Board) PurgePost(ctx context.Context, tx *store.Tx, postID string) (string, error) {
	post, found, err := readPost(ctx, tx, "", postID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ownerError{codeNotFound, "The post was not found."}
	}
	project, found, err := b.lockProject(ctx, tx, post.ProjectID, false)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ownerError{codeNotFound, "The project was not found."}
	}
	// A purge that acquired the machine lock first may already have changed the post.
	post, found, err = readPost(ctx, tx, project.ID, postID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ownerError{codeNotFound, "The post was not found."}
	}
	if post.Purged {
		return post.ID, nil
	}
	if purgePostWakes == nil {
		return "", store.NewDomainError("The agent message purge is unavailable.")
	}
	tag, err := tx.Exec(ctx, "UPDATE posts SET text = $2, purged = true WHERE id = $1 AND NOT purged", post.ID, purgedPostText)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return post.ID, nil
	}
	if err := purgePostWakes(ctx, tx, project.MachineID, post.ID, post.Text, purgedPostText); err != nil {
		return "", err
	}
	rows, err := tx.Query(ctx, "SELECT DISTINCT machine_id FROM agents WHERE id=ANY($1) AND machine_id<>$2 ORDER BY machine_id", post.ToAgents, project.MachineID)
	if err != nil {
		return "", err
	}
	machines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	for _, machine := range machines {
		if b.registry != nil {
			if _, err := b.registry.TryLock(ctx, tx, machine); err != nil {
				return "", err
			}
		}
		if err := purgePostWakes(ctx, tx, machine, post.ID, post.Text, purgedPostText); err != nil {
			return "", err
		}
	}
	if err := purgePostReceipts(ctx, tx, project.ID, post.ID); err != nil {
		return "", err
	}
	if err := purgePostNotification(ctx, tx, post.ID); err != nil {
		return "", err
	}
	return post.ID, recordPost(tx, project.ID, post.ID)
}

func purgePostReceipts(ctx context.Context, tx *store.Tx, projectID, postID string) error {
	type receipt struct {
		AgentID string
		StartID string
		CallID  string
		Reply   []byte
	}
	rows, err := tx.Query(ctx, `
SELECT r.agent_id, r.start_id, r.call_id, r.reply
FROM tool_call_receipts r JOIN agents a ON a.id = r.agent_id
WHERE (a.project_id = $1 OR EXISTS(SELECT 1 FROM channels c JOIN posts p ON p.channel_id=c.id
 WHERE p.id=$2 AND c.kind=2 AND a.id IN (c.member_a,c.member_b))) AND position(convert_to($2, 'UTF8') in r.reply) > 0`, projectID, postID)
	if err != nil {
		return err
	}
	receipts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[receipt])
	if err != nil {
		return err
	}
	for _, saved := range receipts {
		var reply linkv1.CallToolResponse
		if err := proto.Unmarshal(saved.Reply, &reply); err != nil {
			return err
		}
		changed := false
		for _, post := range reply.GetReadPosts().GetPosts() {
			if post.GetPostId() == postID {
				post.Text = purgedPostText
				changed = true
			}
		}
		if !changed {
			continue
		}
		replyBytes, err := proto.Marshal(&reply)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE tool_call_receipts SET reply = $4 WHERE agent_id = $1 AND start_id = $2 AND call_id = $3`,
			saved.AgentID, saved.StartID, saved.CallID, replyBytes); err != nil {
			return err
		}
	}
	return nil
}

func purgePostNotification(ctx context.Context, tx *store.Tx, postID string) error {
	rows, err := tx.Query(ctx, `
UPDATE notifications SET title = $3 WHERE event = $1 AND source_id = $2 RETURNING id`,
		int16(webv1.NotifyEvent_NOTIFY_EVENT_POST_WAITING), postID, purgedPostText)
	if err != nil {
		return err
	}
	id, err := pgx.CollectExactlyOneRow(rows, pgx.RowTo[string])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	// A carrier can echo the submitted text in an error. Keep the attempt and its outcome.
	if _, err := tx.Exec(ctx, `
WITH carriers AS (
    UPDATE notification_carriers SET reason = $2 WHERE notification_id = $1 AND reason <> ''
)
UPDATE notification_deliveries SET reason = $2 WHERE notification_id = $1 AND reason <> ''`, id, purgedPostText); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "notifications", Key: id, Change: store.Saved})
}

// PurgePost is the owner's call to replace a post's text without removing it from its channel.
func (s *Service) PurgePost(ctx context.Context, req *connect.Request[webv1.PurgePostRequest]) (*connect.Response[webv1.PurgePostResponse], error) {
	if !validID(req.Msg.GetPostId()) {
		return nil, errInvalidID
	}
	id, err := s.ownerWrite(ctx, req.Header(), lgtmv1connect.WorkServicePurgePostProcedure, req.Msg,
		func(ctx context.Context, tx *store.Tx) (string, error) {
			return s.board.PurgePost(ctx, tx, req.Msg.GetPostId())
		})
	if err != nil {
		return nil, err
	}
	post, err := readRecord(ctx, s, id, loadPost)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.PurgePostResponse{Post: post}), nil
}
