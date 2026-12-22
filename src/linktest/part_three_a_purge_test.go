package linktest

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Issue 326: the owner purges a post, and the purge reaches every copy of the post's text that the
// server made. A builder's question travels to its working lead as a message, the lead reads it with
// read_posts, and a second question waits for the owner. After the owner's purge of both, the case
// searches every column of every table of the server's database for the texts.
//
// What an agent reports back is the agent's own record: the output of its tool calls and what it
// writes. The server stores it without the post's identifier, so the purge does not reach it. The
// case names those columns, and a text in any other column fails it.
//
// The case starts a server, a client, a lead and a worker; it waits for no limit of the product.
func TestPartThreeAPurgePost(t *testing.T) {
	t.Parallel()
	const (
		leadMarker  = "purge-marker-4c1d9a70b2"
		ownerMarker = "purge-marker-e83f05a6d1"
		question    = "Which file holds the grammar " + leadMarker + "?"
		ownerAsk    = "May I rename the package " + ownerMarker + "?"
		statement   = "The owner purged this post."
	)
	f := newPartThreeAFixture(t)
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Parser", "goal": "Parse the language."}}),
				sevenCall(sprintSevenCall{Tool: "add_tasks", Result: "added", ArgumentsFile: "tasks"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments(
					"builder", "Ask your lead where the grammar is.", nil)}),
				sevenWait("asked"),
				sevenCall(sprintSevenCall{Tool: "read_posts", Result: "read-question", Arguments: map[string]any{}}),
				sevenWait("purged"),
				sevenCall(sprintSevenCall{Tool: "read_posts", Result: "read-purged", Arguments: map[string]any{"include_read": true}}),
				sevenText("the lead read its posts"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{
				sevenWait("ask"),
				sevenCall(sprintSevenCall{Tool: "post", Result: "asked", ArgumentsFile: "question"}),
				sevenCall(sprintSevenCall{Tool: "post", Result: "owner-question", Arguments: map[string]any{
					"to_owner": true, "kind": "question", "text": ownerAsk, "needs_reply": true}}),
				sevenText("the builder asked its lead and the owner"),
			}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, "part three purge goal")
	f.agree(t, project, leadStart)
	sprintID := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	f.writeArguments(t, leadStart, "tasks", map[string]any{"sprint_id": sprintID, "tasks": []any{
		partThreeATask("Lexer", "other", []string{"lexer.go"})}})
	f.succeeded(t, leadStart, "added")
	started := f.succeeded(t, leadStart, "started")
	builder := partThreeAText(started, "worker_id")
	builderStart := f.start(t, 1)

	// The question reaches the working lead as a message, and the lead reads it with read_posts.
	f.writeArguments(t, builderStart, "question", partThreeAQuestion(t, started, lead, question))
	f.release(t, builderStart, "ask")
	questionID := partThreeAText(f.succeeded(t, builderStart, "asked"), "post_id")
	ownerQuestionID := partThreeAText(f.succeeded(t, builderStart, "owner-question"), "post_id")
	f.waitPrompt(t, leadStart, "the builder's question in the lead's turn", question)
	f.release(t, leadStart, "asked")
	if !partThreeAPostsHold(t, f.succeeded(t, leadStart, "read-question"), question) {
		t.Fatal("The lead's read_posts did not return the builder's question.")
	}
	before := f.post(t, project, "the question to the lead", func(post *webv1.Post) bool { return post.GetId() == questionID })

	db := openObserver(t, f.server)
	// The notification of a question to the owner is off in this server, so the server test of the
	// Board covers its title.
	for marker, want := range map[string][]string{
		leadMarker:  {"posts.text", "thread_items.text", "tool_call_receipts.reply"},
		ownerMarker: {"posts.text"},
	} {
		held := purgeMarkerPlaces(t, db, marker)
		t.Logf("Before the purge %s is in %v.", marker, held)
		for _, place := range want {
			if !slices.Contains(held, place) {
				t.Fatalf("Before the purge %s is in %v, want it also in %s.", marker, held, place)
			}
		}
	}

	purge := func(postID string) *webv1.Post {
		t.Helper()
		req := connect.NewRequest(&webv1.PurgePostRequest{PostId: postID})
		req.Header().Set("Lgtm-Request-Key", newPairedID())
		reply, err := f.work.PurgePost(t.Context(), req)
		if err != nil {
			t.Fatalf("The owner could not purge the post (%s).", connect.CodeOf(err))
		}
		return reply.Msg.GetPost()
	}
	purged := purge(questionID)
	if !purged.GetPurged() || purged.GetText() != statement || purged.GetSequence() != before.GetSequence() ||
		purged.GetAuthorAgentId() != builder || purged.GetChannelId() != before.GetChannelId() ||
		!purged.GetSentAt().AsTime().Equal(before.GetSentAt().AsTime()) || purged.GetStatus() != before.GetStatus() {
		t.Fatalf("The purge returned %v, want the same post with the fixed statement as its text.", purged)
	}
	purge(ownerQuestionID)
	// A second purge changes nothing.
	if again := purge(questionID); !again.GetPurged() || again.GetText() != statement {
		t.Fatalf("The second purge returned %v, want the purged post.", again)
	}
	f.post(t, project, "the purged question on the watch", func(post *webv1.Post) bool {
		return post.GetId() == questionID && post.GetPurged() && post.GetText() == statement
	})

	// The lead's thread shows the statement in place of the message that the post was.
	f.waitThread(t, lead, "the purged message in the lead's thread", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
			return item.GetPostId() == questionID && item.GetText() == statement
		})
	})
	// A later read_posts returns the statement.
	f.release(t, leadStart, "purged")
	if again := f.succeeded(t, leadStart, "read-purged"); partThreeAPostsHold(t, again, question) || !partThreeAPostsHold(t, again, statement) {
		t.Fatalf("The lead's read_posts after the purge returned %v, want the fixed statement.", again)
	}

	// The agent's own record of its tool calls is the only place that still holds a text.
	agentRecord := []string{"thread_items.tool_preview", "thread_items.tool_title", "thread_tool_outputs.output"}
	for _, marker := range []string{leadMarker, ownerMarker} {
		held := purgeMarkerPlaces(t, db, marker)
		t.Logf("After the purge %s is in %v.", marker, held)
		for _, place := range held {
			if !slices.Contains(agentRecord, place) {
				t.Errorf("After the purge %s is still in %s.", marker, place)
			}
		}
	}
}

// purgeMarkerPlaces searches every column of every table of the server's database for the marker,
// and returns the columns that hold it as "table.column", in order. A column of bytes is searched
// for the marker's bytes, and every other column as text.
func purgeMarkerPlaces(t *testing.T, db *pgx.Conn, marker string) []string {
	t.Helper()
	type column struct{ Schema, Table, Name, Type string }
	rows, err := db.Query(t.Context(), `
SELECT c.table_schema::text, c.table_name::text, c.column_name::text, c.data_type::text
FROM information_schema.columns c
JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name
WHERE t.table_type = 'BASE TABLE' AND c.table_schema NOT IN ('pg_catalog', 'information_schema')
ORDER BY c.table_name, c.column_name`)
	if err != nil {
		t.Fatal("The columns of the server's database could not be listed.")
	}
	columns, err := pgx.CollectRows(rows, pgx.RowToStructByPos[column])
	if err != nil || len(columns) < 100 {
		t.Fatalf("The search found %d columns, so it does not read the server's tables.", len(columns))
	}
	var places []string
	for _, column := range columns {
		table, name := pgx.Identifier{column.Schema, column.Table}.Sanitize(), pgx.Identifier{column.Name}.Sanitize()
		holds := "position($1 in " + name + "::text) > 0"
		if column.Type == "bytea" {
			holds = "position(convert_to($1, 'UTF8') in " + name + ") > 0"
		}
		if scalar[bool](t, db, "SELECT EXISTS (SELECT FROM "+table+" WHERE "+holds+")", marker) {
			places = append(places, column.Table+"."+column.Name)
		}
	}
	if strings.Contains(strings.Join(places, " "), "feed.") {
		t.Fatal("The feed of changes holds a text of a post.")
	}
	return places
}
