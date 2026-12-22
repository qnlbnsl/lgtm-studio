package linktest

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The check LA4 of sprint A, and the owner's part of LA6 without the browser: agents post to each
// other and to the owner, only a post that needs a reply wakes an agent, the wake of the owner's
// reply waits while the agent's client is disconnected and reaches it after the reconnect (issue
// 1893), and a message of the owner that names a task gives the agent the task's title and state.
//
// The case starts a server, a client, a lead and a worker; it waits for no limit of the product.
func TestPartThreeAPosts(t *testing.T) {
	t.Parallel()
	const (
		question      = "Which file holds the grammar?"
		answer        = "The grammar is in grammar.go."
		note          = "The lexer is half done."
		ownerQuestion = "May I rename the package?"
		ownerAnswer   = "Keep the package name."
	)
	f := newPartThreeAFixture(t)
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			// The lead works in one turn, so that no notice can begin a turn of its script early. The
			// builder's question reaches it while it works; it reads and answers the question, and
			// later reads the team's note twice.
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
				sevenCall(sprintSevenCall{Tool: "post", Result: "ack", ArgumentsFile: "acknowledge"}),
				sevenCall(sprintSevenCall{Tool: "post", Result: "replied", ArgumentsFile: "reply"}),
				sevenCall(sprintSevenCall{Tool: "post", Result: "later", ArgumentsFile: "later-reply"}),
				sevenWait("noted"),
				sevenCall(sprintSevenCall{Tool: "read_posts", Result: "read-note", Arguments: map[string]any{}}),
				sevenCall(sprintSevenCall{Tool: "read_posts", Result: "read-again", Arguments: map[string]any{}}),
				sevenText("the lead read its posts"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{
				{sevenWait("ask"),
					sevenCall(sprintSevenCall{Tool: "post", Result: "asked", ArgumentsFile: "question"}),
					sevenText("the builder asked its lead")},
				// The lead's answer begins this turn. The builder writes a note to its team and asks the
				// owner.
				{sevenCall(sprintSevenCall{Tool: "post", Result: "note", Arguments: map[string]any{
					"to_team": true, "kind": "note", "text": note}}),
					sevenCall(sprintSevenCall{Tool: "post", Result: "owner-question", Arguments: map[string]any{
						"to_owner": true, "kind": "question", "text": ownerQuestion, "needs_reply": true}}),
					sevenText("the builder asked the owner")},
			}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, "part three posts goal")
	f.agree(t, project, leadStart)
	sprintID := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	f.writeArguments(t, leadStart, "tasks", map[string]any{"sprint_id": sprintID, "tasks": []any{
		partThreeATask("Lexer", "other", []string{"lexer.go"})}})
	taskID := partThreeATaskIDs(t, f.succeeded(t, leadStart, "added"))["1.1"]
	started := f.succeeded(t, leadStart, "started")
	builder := partThreeAText(started, "worker_id")
	builderStart := f.start(t, 1)
	if id, _ := f.startAgentOf(t, builder); id != builderStart {
		t.Fatal("The builder's start was not the second start, so the plan of the starts does not hold.")
	}

	// A question to the lead that needs a reply wakes the working lead: it reaches the lead as a
	// message from the builder.
	f.writeArguments(t, builderStart, "question", partThreeAQuestion(t, started, lead, question))
	f.release(t, builderStart, "ask")
	asked := f.succeeded(t, builderStart, "asked")
	questionID := partThreeAText(asked, "post_id")
	if woken, _ := asked["woken_agent_ids"].([]any); questionID == "" || !slices.Contains(woken, any(lead)) {
		t.Fatalf("post returned %v, want the post and the lead among the woken agents.", asked)
	}
	f.waitPrompt(t, leadStart, "the builder's question in the lead's turn", question)
	if !slices.ContainsFunc(f.thread(t, lead), func(item *webv1.ThreadItem) bool {
		return item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT && item.GetOriginAgentId() == builder &&
			strings.Contains(item.GetText(), question)
	}) {
		t.Fatal("The lead's thread does not hold the question as a message from the builder.")
	}
	f.release(t, leadStart, "asked")
	if !partThreeAPostsHold(t, f.succeeded(t, leadStart, "read-question"), question) {
		t.Fatal("The lead's read_posts did not return the builder's question.")
	}

	// The lead's reply answers the question and begins the idle builder's next turn.
	f.idle(t, builder)
	f.writeArguments(t, leadStart, "acknowledge", map[string]any{"kind": "note", "text": "Checking the file.", "reply_to_post_id": questionID})
	f.succeeded(t, leadStart, "ack")
	if status := scalar[int](t, f.db, "SELECT status FROM posts WHERE id=$1", questionID); status != int(webv1.PostStatus_POST_STATUS_OPEN) {
		t.Fatal("A linked note closed the question.")
	}
	f.writeArguments(t, leadStart, "reply", map[string]any{"to_agent_ids": []string{builder}, "kind": "answer",
		"text": answer, "reply_to_post_id": questionID})
	answerID := partThreeAText(f.succeeded(t, leadStart, "replied"), "post_id")
	f.writeArguments(t, leadStart, "later-reply", map[string]any{"kind": "answer", "text": "Another answer.", "reply_to_post_id": questionID})
	f.succeeded(t, leadStart, "later")
	for _, pair := range [][3]string{{lead, builder, questionID}, {builder, lead, answerID}} {
		if count := scalar[int](t, f.db, `SELECT count(*) FROM thread_items WHERE agent_id=$1 AND origin_agent_id=$2 AND post_id=$3`, pair[0], pair[1], pair[2]); count != 1 {
			t.Fatalf("Got %d deliveries for a board post, want one.", count)
		}
		if count := scalar[int](t, f.db, `SELECT count(*) FROM thread_items WHERE agent_id=$1 AND origin_agent_id=$2 AND post_id IS NOT NULL AND number>1`, pair[0], pair[1]); count != 1 {
			t.Fatalf("A comment or later answer produced an extra turn or steer. Got %d deliveries.", count)
		}
	}
	f.waitPrompt(t, builderStart, "the builder's turn that the lead's answer begins", answer)
	if prompts := sprintSixCalls(f.journal(t, builderStart), "session/prompt"); len(prompts) < 2 ||
		!strings.Contains(prompts[1].text(t), answer) {
		t.Fatal("The lead's answer did not reach the idle builder as the prompt of its next turn.")
	}
	f.post(t, project, "the question answered", func(post *webv1.Post) bool {
		return post.GetId() == questionID && post.GetStatus() == webv1.PostStatus_POST_STATUS_ANSWERED
	})

	// A team note without a reply wakes no agent, and the lead's read_posts returns it once.
	noted := f.succeeded(t, builderStart, "note")
	if woken, _ := noted["woken_agent_ids"].([]any); len(woken) != 0 {
		t.Fatalf("A team note without a reply woke %v, want no agent.", woken)
	}
	f.release(t, leadStart, "noted")
	if !partThreeAPostsHold(t, f.succeeded(t, leadStart, "read-note"), note) {
		t.Fatal("The lead's read_posts did not return the team's note.")
	}
	if partThreeAPostsHold(t, f.succeeded(t, leadStart, "read-again"), note) {
		t.Fatal("The lead's second read_posts returned the team's note again.")
	}
	if slices.ContainsFunc(f.prompts(t, leadStart), func(text string) bool { return strings.Contains(text, note) }) {
		t.Fatal("The team note without a reply reached the lead as a message.")
	}

	// LA6 without the browser. The builder's question to the owner waits for a reply, with an unread
	// mark on its channel. The owner's reply begins the builder's next turn and answers the question.
	ownerQuestionID := partThreeAText(f.succeeded(t, builderStart, "owner-question"), "post_id")
	waiting := f.post(t, project, "the question to the owner", func(post *webv1.Post) bool { return post.GetId() == ownerQuestionID })
	if !waiting.GetToOwner() || !waiting.GetNeedsReply() || waiting.GetStatus() != webv1.PostStatus_POST_STATUS_OPEN ||
		waiting.GetAuthorAgentId() != builder {
		t.Fatal("WatchPosts did not show the builder's question to the owner as open and waiting for a reply.")
	}
	channels := f.channels(t, project)
	channel := slices.IndexFunc(channels, func(channel *webv1.Channel) bool { return channel.GetId() == waiting.GetChannelId() })
	if channel < 0 || channels[channel].GetWaiting() == 0 || channels[channel].GetOwnerUnread() == 0 {
		t.Fatal("WatchChannels did not mark the question's channel as unread and waiting for a reply.")
	}
	channelID := waiting.GetChannelId()
	f.idle(t, builder)
	// Issue 1893. The owner replies while the stand-in's client is disconnected, so the builder
	// cannot receive the wake. The wake waits in the queue of notices, and the builder's next turn
	// begins with the answer once the client is back.
	f.cut(t)
	waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_OFFLINE)
	reply := connect.NewRequest(&webv1.CreatePostRequest{ProjectId: project, ChannelId: &channelID,
		Kind: webv1.PostKind_POST_KIND_ANSWER, Text: ownerAnswer, ReplyToPostId: &ownerQuestionID})
	reply.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.work.CreatePost(t.Context(), reply); err != nil {
		t.Fatalf("The owner could not reply to the builder's question (%s).", connect.CodeOf(err))
	}
	if waits := scalar[int64](t, f.db, `
SELECT count(*) FROM agent_waiting_notices WHERE lead_id = $1 AND post_id IS NOT NULL AND strpos(text, $2) > 0`, builder, ownerAnswer); waits != 1 {
		t.Fatalf("%d wakes of the owner's reply wait for the builder while its client is disconnected, want 1.", waits)
	}
	if prompts := sprintSixCalls(f.journal(t, builderStart), "session/prompt"); len(prompts) != 2 {
		t.Fatalf("The builder received %d prompts while its client was disconnected, want the 2 from before.", len(prompts))
	}
	f.reopen(t)
	waitForClient(t, f.page, f.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	f.waitPrompt(t, builderStart, "the builder's turn that the owner's reply begins after the reconnect", ownerAnswer)
	if prompts := sprintSixCalls(f.journal(t, builderStart), "session/prompt"); len(prompts) < 3 ||
		!strings.Contains(prompts[2].text(t), ownerAnswer) {
		t.Fatal("The owner's reply did not reach the idle builder as the prompt of its next turn.")
	}
	f.post(t, project, "the question to the owner answered", func(post *webv1.Post) bool {
		return post.GetId() == ownerQuestionID && post.GetStatus() == webv1.PostStatus_POST_STATUS_ANSWERED
	})

	// A message of the owner that names a task gives the agent the task's title and state.
	f.idle(t, builder)
	message := connect.NewRequest(&webv1.SendMessageRequest{AgentId: builder, Text: "Look at this task.",
		References: []*webv1.MessageReference{{Target: &webv1.MessageReference_TaskId{TaskId: taskID}}}})
	message.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.agents.SendMessage(t.Context(), message); err != nil {
		t.Fatalf("The owner's message that names a task was refused (%s).", connect.CodeOf(err))
	}
	f.waitPrompt(t, builderStart, "the builder's message with the task's title and state", "Look at this task.", "1.1", "Lexer", "queued")
}

// The builder addresses the lead's current assignment using the binding
// returned by the tool that started the builder.
func partThreeAQuestion(t *testing.T, started map[string]any, lead, question string) map[string]any {
	t.Helper()
	bindings, _ := started["model_bindings"].([]any)
	for _, entry := range bindings {
		binding, _ := entry.(map[string]any)
		if binding["recipient_agent_id"] == lead {
			return map[string]any{"to_lead": true, "kind": "question", "text": question, "needs_reply": true,
				"continuations": []any{binding}}
		}
	}
	t.Fatal("The worker start did not return the lead's continuation binding.")
	return nil
}

// partThreeAPostsHold reports whether a read_posts result holds a post with the text.
func partThreeAPostsHold(t *testing.T, fields map[string]any, text string) bool {
	t.Helper()
	posts, ok := fields["posts"].([]any)
	if !ok {
		body, _ := json.Marshal(fields)
		t.Fatalf("read_posts returned no list of posts: %s", body)
	}
	return slices.ContainsFunc(posts, func(entry any) bool {
		post, _ := entry.(map[string]any)
		return post["text"] == text
	})
}
