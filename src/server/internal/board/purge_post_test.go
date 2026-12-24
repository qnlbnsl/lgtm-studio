package board_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	webconnect "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agentfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/attachments"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/checkouts"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/labels"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/notify"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/signins"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/changes"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// purgeMarker occurs nowhere else in the fixture, so every column that holds it holds a copy of the
// post's text. It is on the first line, which a notification takes as its title.
const purgeMarker = "purge-marker-7f3a9c41e5"
const originalPost = "Fixture text " + purgeMarker + " marked for removal.\nIts second line."
const purgedPost = "The owner purged this post."

func purgeFixture(t *testing.T) (*store.Store, *board.Board) {
	t.Helper()
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "board_purge"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	// Every part of the server, in the order of the application, so that the search for the marker
	// reads every table that the server has.
	if err := db.Migrate(t.Context(), auth.Migrations(), vault.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), agents.Migrations(), roles.Migrations(), changes.Migrations(), teams.Migrations(), connections.Migrations(),
		usage.Migrations(), board.Migrations(), workflow.Migrations(), requests.Migrations(), signins.Migrations(),
		testruns.Migrations(), attachments.Migrations(), settings.Migrations(), terminals.Migrations(),
		notify.Migrations(), previews.Migrations(), actions.Migrations(), agentfiles.Migrations(),
		harnesssettings.Migrations(), mockups.Migrations(), labels.Migrations(), checkouts.Migrations()); err != nil {
		t.Fatal(err)
	}
	purgeWrite(t, db, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repo', 'Fixture', 'main', true);
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal)
VALUES ('project', 'repo', 'folder', 'machine', 'lead', 'Fixture', 'Keep the board in order.');
INSERT INTO agents (id, project_id, machine_id, name, role, harness, permission_level, state,
                    start_id, last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision)
VALUES ('lead', 'project', 'machine', 'Lead', 'lead', 'codex', 1, 'idle', 'start', 2, false, 3, 3, 3);
INSERT INTO channels (id, project_id, kind, name, member_a, member_b, last_sequence)
VALUES ('channel', 'project', 2, 'Direct', '', 'lead', 2);
`)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO posts (id, project_id, channel_id, sequence, author_agent_id, kind, text, to_agent_ids,
                   to_owner, needs_reply, status, reply_to_post_id)
VALUES ('post', 'project', 'channel', 1, 'lead', 2, $1, '{}', true, true, 2, NULL),
       ('reply', 'project', 'channel', 2, NULL, 8, 'Keep the reply.', '{lead}', false, false, 1, 'post')`, originalPost)
		return err
	})
	return db, board.New(db, nil, nil)
}

func purgeWrite(t *testing.T, db *store.Store, write func(context.Context, *store.Tx) error) {
	t.Helper()
	if err := db.Write(t.Context(), write); err != nil {
		t.Fatal(err)
	}
}

func purge(t *testing.T, db *store.Store, b *board.Board) {
	t.Helper()
	purgeWrite(t, db, func(ctx context.Context, tx *store.Tx) error {
		_, err := b.PurgePost(ctx, tx, "post")
		return err
	})
}

func TestPurgePostReplacesEveryStoredCopy(t *testing.T) {
	t.Parallel()
	db, b := purgeFixture(t)
	wake := "Post post from Lead in Direct, a question:\n\n" + originalPost
	// An automatic restart sends a wake again without its post's identifier, here with the line
	// that a post that needs a reply adds.
	resent := wake + "\n\nThe post needs your reply: use the tool post with reply_to_post_id post."
	purgeWrite(t, db, func(ctx context.Context, tx *store.Tx) error {
		for _, setup := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text, start_id, post_id)
VALUES ('lead', 1, 1, now(), 1, 'user', $1, 'start', 'post'),
       ('lead', 2, 2, now(), 2, 'user', $2, 'start', NULL),
       ('lead', 3, 2, now(), 3, 'user', 'Keep the next message.', 'start', NULL)`, []any{wake, resent}},
			{`INSERT INTO agent_waiting_messages (agent_id, item, start_id) VALUES ('lead', 1, 'start')`, nil},
			{`INSERT INTO agent_waiting_notices (machine_id, lead_id, origin, text, post_id)
VALUES ('machine', 'lead', 'owner', $1, 'post'), ('machine', 'lead', 'owner', $2, NULL)`, []any{wake, resent}},
			{`INSERT INTO notifications (id, event, source_id, source_key, title, route, created_at)
VALUES ('notice', 7, 'post', 'post', $1, '/board', now()),
       ('other', 7, 'reply', 'reply', 'Keep the other title.', '/board', now())`, []any{originalPost}},
			{`INSERT INTO notification_carriers (notification_id, carrier, state, reason, at, active)
VALUES ('notice', 1, 2, $1, now(), false)`, []any{originalPost}},
			{`INSERT INTO notification_deliveries (notification_id, carrier, state, reason, at)
VALUES ('notice', 1, 2, $1, now())`, []any{originalPost}},
		} {
			if _, err := tx.Exec(ctx, setup.sql, setup.args...); err != nil {
				return err
			}
		}
		commands := map[string]*linkv1.Command{
			"prompt": {Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{AgentId: "lead", StartId: "start", Turn: 1, Text: wake}}},
			"steer":  {Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{AgentId: "lead", StartId: "start", Turn: 1, Item: 1, Text: wake}}},
			"start_agent": {Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
				AgentId: "lead", Goal: "Restarting.\n\n" + wake + "\n\nKeep the next message.",
			}}},
		}
		for action, command := range commands {
			raw, err := proto.Marshal(command)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
VALUES ($1, 'machine', $1, $2, now(), now() + interval '2 minutes')`, action, raw); err != nil {
				return err
			}
		}
		reply := &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadPosts{ReadPosts: &linkv1.ReadPostsResult{Posts: []*linkv1.PostView{
			{PostId: "post", Text: originalPost}, {PostId: "reply", Text: "Keep the reply."},
		}}}}
		raw, err := proto.Marshal(reply)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO tool_call_receipts (agent_id, start_id, call_id, request_sha256, reply)
VALUES ('lead', 'start', 'read', $1, $2)`, make([]byte, 32), raw)
		return err
	})

	// Before the purge the marker is in each place that the server copies a post's text to. The
	// search reads every column of every table, so a copy in a place that this list does not name
	// fails here, and a copy that the purge leaves fails below.
	stored := []string{
		"agent_waiting_notices.text", "link_commands.payload", "notification_carriers.reason",
		"notification_deliveries.reason", "notifications.title", "posts.text", "thread_items.text",
		"tool_call_receipts.reply",
	}
	if got := markerPlaces(t, db); !slices.Equal(got, stored) {
		t.Fatalf("Before the purge the marker is in %v. Want %v.", got, stored)
	}

	purge(t, db, b)

	if got := markerPlaces(t, db); len(got) != 0 {
		t.Errorf("After the purge the marker is still in %v. Want it in no column of any table.", got)
	}
	// A second purge changes nothing.
	purge(t, db, b)

	err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		for _, source := range []struct {
			table, text string
			copies      int
		}{
			{"posts", "text", 1},
			{"thread_items", "text", 2},
			{"agent_waiting_messages w JOIN thread_items i ON i.agent_id = w.agent_id AND i.number = w.item", "i.text", 1},
			{"agent_waiting_notices", "text", 2},
			{"link_commands", "encode(payload, 'escape')", 3},
			{"tool_call_receipts", "encode(reply, 'escape')", 1},
			{"notifications", "title", 1},
			{"notification_carriers", "reason", 1},
			{"notification_deliveries", "reason", 1},
		} {
			table, field := source.table, source.text
			var original, replacements int
			err := tx.QueryRow(ctx, "SELECT count(*) FILTER (WHERE strpos("+field+", $1) > 0), "+
				"count(*) FILTER (WHERE strpos("+field+", $2) > 0) FROM "+table, originalPost, purgedPost).Scan(&original, &replacements)
			if err != nil {
				return err
			}
			if original != 0 || replacements != source.copies {
				t.Errorf("%s holds %d copies of the original and %d replacements. Want zero original and %d replacements.", table, original, replacements, source.copies)
			}
		}
		var intact bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (
    SELECT FROM posts p JOIN posts r ON r.reply_to_post_id = p.id
    WHERE p.id = 'post' AND p.sequence = 1 AND p.author_agent_id = 'lead' AND p.status = 2
      AND r.id = 'reply' AND r.sequence = 2 AND r.text = 'Keep the reply.'
) AND EXISTS (
    SELECT FROM link_commands WHERE id = 'start_agent'
      AND strpos(encode(payload, 'escape'), 'Keep the next message.') > 0
) AND EXISTS (SELECT FROM notifications WHERE id = 'other' AND title = 'Keep the other title.')`).Scan(&intact)
		if err == nil && !intact {
			t.Error("The purge changed an unrelated record or the place of the post.")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// markerPlaces searches every column of every table of the test database for the marker, and
// returns the columns that hold it as "table.column", in order. A column of bytes is searched for
// the marker's bytes, which is how a stored command or reply holds a text. Every other column is
// searched as text, which also reads arrays and structured values.
func markerPlaces(t *testing.T, db *store.Store) []string {
	t.Helper()
	var places []string
	err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT c.table_schema::text, c.table_name::text, c.column_name::text, c.data_type::text
FROM information_schema.columns c
JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name
WHERE t.table_type = 'BASE TABLE' AND c.table_schema NOT IN ('pg_catalog', 'information_schema')
ORDER BY c.table_name, c.column_name`)
		if err != nil {
			return err
		}
		type column struct{ Schema, Table, Name, Type string }
		columns, err := pgx.CollectRows(rows, pgx.RowToStructByPos[column])
		if err != nil {
			return err
		}
		if len(columns) < 100 {
			t.Fatalf("The search found only %d columns, so it does not read the server's tables.", len(columns))
		}
		for _, column := range columns {
			table, name := pgx.Identifier{column.Schema, column.Table}.Sanitize(), pgx.Identifier{column.Name}.Sanitize()
			holds := "position($1 in " + name + "::text) > 0"
			if column.Type == "bytea" {
				holds = "position(convert_to($1, 'UTF8') in " + name + ") > 0"
			}
			var found bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM "+table+" WHERE "+holds+")", purgeMarker).Scan(&found); err != nil {
				return err
			}
			if found {
				places = append(places, column.Table+"."+column.Name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return places
}

func TestPurgePostUpdatesAnOpenWatch(t *testing.T) {
	t.Parallel()
	db, b := purgeFixture(t)
	follower, err := store.StartFollower(t.Context(), db, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(follower.Close)
	password, err := auth.NewPassword("fixture-password-for-a-board-watch")
	if err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewSessions(db, password)
	token, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	service := board.NewService(b, nil, sessions, follower, t.Context())
	cookie := auth.CookieMode{Name: "fixture_session"}
	server := httptest.NewServer(api.NewHandler(api.Options{
		Sessions: sessions, Work: service,
		CheckOrigin: func(*http.Request) (auth.CookieMode, error) { return cookie, nil },
	}))
	t.Cleanup(server.Close)
	client := webconnect.NewWorkServiceClient(server.Client(), server.URL)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req := connect.NewRequest(&webv1.WatchPostsRequest{ProjectId: "project"})
	req.Header().Set("Cookie", cookie.Name+"="+token)
	stream, err := client.WatchPosts(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Receive() {
		t.Fatalf("The board watch did not send its first list: %v", stream.Err())
	}
	before := stream.Msg().GetAll().GetPosts()[0]
	if before.GetText() != originalPost {
		t.Fatalf("The initial post has text %q.", before.GetText())
	}

	purge(t, db, b)

	if !stream.Receive() {
		t.Fatalf("The board watch did not publish the purge: %v", stream.Err())
	}
	after := stream.Msg().GetSaved()
	expected := proto.CloneOf(before)
	expected.Text, expected.Purged = purgedPost, true
	if !proto.Equal(after, expected) {
		t.Errorf("The watch sent %v. Want the same post with replacement text: %v.", after, expected)
	}
}
