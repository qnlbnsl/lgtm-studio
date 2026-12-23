package board

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// wakeRecorder stands in for the Agents part's delivery. It records each agent that a post woke
// and the text that the agent received.
type wakeRecorder struct {
	woken []string
	texts []string
}

func (w *wakeRecorder) install(f *fixture) {
	f.board.SetWake(func(_ context.Context, _ *store.Tx, machineID, agentID, authorAgentID, postID, text string) (bool, error) {
		w.woken = append(w.woken, agentID)
		w.texts = append(w.texts, text)
		return true, nil
	})
}

func (w *wakeRecorder) take() []string {
	woken := w.woken
	w.woken, w.texts = nil, nil
	return woken
}

func (f *fixture) post(callerID string, req *linkv1.PostRequest) (*linkv1.PostResult, error) {
	f.t.Helper()
	return call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.PostResult, error) {
		return f.board.Post(ctx, tx, callerID, req)
	})
}

func (f *fixture) readPosts(callerID string, includeRead bool) []*linkv1.PostView {
	f.t.Helper()
	return must(f, "read_posts", func(ctx context.Context, tx *store.Tx) (*linkv1.ReadPostsResult, error) {
		return f.board.ReadPosts(ctx, tx, callerID, &linkv1.ReadPostsRequest{IncludeRead: includeRead})
	}).GetPosts()
}

func (f *fixture) loadPost(id string) *webv1.Post {
	f.t.Helper()
	var post *webv1.Post
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		post, _, err = loadPost(ctx, tx, id)
		return err
	}); err != nil || post == nil {
		f.t.Fatalf("The post %s could not be read: %v", id, err)
	}
	return post
}

func (f *fixture) channels(projectID string) map[string]*webv1.Channel {
	f.t.Helper()
	byID := map[string]*webv1.Channel{}
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		list, err := listChannels(ctx, tx, "c.project_id = $1", projectID)
		for _, c := range list {
			byID[c.GetId()] = c
		}
		return err
	}); err != nil {
		f.t.Fatalf("The channels could not be read: %v", err)
	}
	return byID
}

func texts(posts []*linkv1.PostView) []string {
	var out []string
	for _, p := range posts {
		out = append(out, p.GetText())
	}
	return out
}

func TestRepositoryProjectPostAcrossMachines(t *testing.T) {
	t.Parallel()
	f := personalWorkflow(t)
	var wakes wakeRecorder
	wakes.install(f)
	f.write("Set up a repository chat and remote import", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `ALTER TABLE projects ADD COLUMN kind text;
ALTER TABLE projects ADD COLUMN archived boolean DEFAULT false;
UPDATE projects SET kind='repository' WHERE id='p1';
UPDATE projects SET kind='import', machine_id='m2', import_request_id='req' WHERE id='p2';
UPDATE agents SET machine_id='m2' WHERE id='lead-2';
UPDATE agents SET role='repository_chat' WHERE id='builder-1'`)
		return err
	})
	target := "p2"
	question := &linkv1.PostRequest{ToProjectId: &target, Kind: linkv1.PostKind_POST_KIND_QUESTION, Text: "Which products are included?", NeedsReply: true}
	if _, err := f.post(lead, question); err == nil {
		t.Fatal("A different repository received a question")
	}
	f.write("Link the import to the same repository", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET repository_id='r1' WHERE id='p2'")
		return err
	})
	if _, err := f.post(builder2, question); err == nil {
		t.Fatal("A worker addressed another project")
	}
	for _, author := range []string{lead, builder1} {
		q, err := f.post(author, question)
		if err != nil || !slices.Equal(wakes.take(), []string{"lead-2"}) {
			t.Fatalf("Question from %s: %v", author, err)
		}
		_, err = f.post("lead-2", &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_ANSWER, Text: "The website.", ReplyToPostId: &q.PostId})
		if err != nil || !slices.Equal(wakes.take(), []string{author}) {
			t.Fatalf("Answer to %s: %v", author, err)
		}
		if got := texts(f.readPosts(author, false)); !slices.Equal(got, []string{"The website."}) {
			t.Fatalf("Private reply for %s: %v", author, got)
		}
	}
}

// LA4's server half: a question that needs a reply wakes the lead, and the lead's reply answers it
// and wakes the worker. A team note without a reply wakes no agent, and read_posts returns it once.
func TestPostWakeRule(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var wakes wakeRecorder
	wakes.install(f)

	question, err := f.post(builder1, &linkv1.PostRequest{
		ToLead: true, Kind: linkv1.PostKind_POST_KIND_QUESTION, Text: "Which table holds the claims?", NeedsReply: true,
	})
	if err != nil {
		t.Fatalf("The worker's question failed: %v", err)
	}
	if woken := wakes.texts; !slices.Equal(question.GetWokenAgentIds(), []string{lead}) || len(woken) != 1 ||
		!strings.Contains(woken[0], "Which table holds the claims?") || !strings.Contains(woken[0], question.GetPostId()) {
		t.Errorf("The question woke %v with %q, want the lead with the post.", question.GetWokenAgentIds(), woken)
	}
	wakes.take()
	if got := texts(f.readPosts(lead, false)); !slices.Equal(got, []string{"Which table holds the claims?"}) {
		t.Errorf("The lead reads %q.", got)
	}

	// The lead's reply names no addressee: it is for the worker that asked, and it wakes the worker.
	reply, err := f.post(lead, &linkv1.PostRequest{
		Kind: linkv1.PostKind_POST_KIND_ANSWER, Text: "The table tasks.", ReplyToPostId: &question.PostId,
	})
	if err != nil {
		t.Fatalf("The lead's reply failed: %v", err)
	}
	if !slices.Equal(reply.GetWokenAgentIds(), []string{builder1}) {
		t.Errorf("The reply woke %v, want the worker that asked.", reply.GetWokenAgentIds())
	}
	wakes.take()
	asked := f.loadPost(question.GetPostId())
	if asked.GetStatus() != webv1.PostStatus_POST_STATUS_ANSWERED || asked.GetAnsweredAt() == nil {
		t.Errorf("The question shows %s, want answered.", asked.GetStatus())
	}
	if answer := f.loadPost(reply.GetPostId()); answer.GetChannelId() != asked.GetChannelId() ||
		!slices.Equal(answer.GetToAgentIds(), []string{builder1}) || answer.GetStatus() != webv1.PostStatus_POST_STATUS_NO_REPLY_NEEDED {
		t.Errorf("The answer is in channel %s for %v with %s.", answer.GetChannelId(), answer.GetToAgentIds(), answer.GetStatus())
	}

	note, err := f.post(lead, &linkv1.PostRequest{ToTeam: true, Kind: linkv1.PostKind_POST_KIND_NOTE, Text: "The schema is merged."})
	if err != nil {
		t.Fatalf("The team note failed: %v", err)
	}
	if len(note.GetWokenAgentIds()) != 0 || len(wakes.take()) != 0 {
		t.Errorf("The team note woke %v, want no agent.", note.GetWokenAgentIds())
	}
	if to := f.loadPost(note.GetPostId()).GetToAgentIds(); !slices.Equal(to, []string{builder1, builder2, tester}) {
		t.Errorf("The team note is for %v, want every worker of the team.", to)
	}
	if got := texts(f.readPosts(builder2, false)); !slices.Equal(got, []string{"The schema is merged."}) {
		t.Errorf("The second builder reads %q the first time.", got)
	}
	if got := f.readPosts(builder2, false); len(got) != 0 {
		t.Errorf("The second builder reads %q again, want nothing.", texts(got))
	}
	if got := texts(f.readPosts(builder2, true)); !slices.Equal(got, []string{"The schema is merged."}) {
		t.Errorf("With include_read the second builder reads %q.", got)
	}
	if got := texts(f.readPosts(builder1, false)); !slices.Equal(got, []string{"The table tasks.", "The schema is merged."}) {
		t.Errorf("The first builder reads %q, want the answer, then the note.", got)
	}
}

// The reach of a post and the limit of open posts.
func TestPostReachAndOpenLimit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	question := func(callerID string, req *linkv1.PostRequest) error {
		req.Kind, req.NeedsReply = linkv1.PostKind_POST_KIND_QUESTION, true
		if req.Text == "" {
			req.Text = "Is the plan right?"
		}
		_, err := f.post(callerID, req)
		return err
	}
	unknownTask := "no-such-task"
	for _, c := range []struct {
		what   string
		caller string
		req    *linkv1.PostRequest
		kind   linkv1.ToolRefusalKind
	}{
		{"A worker's post to a lead of another project", builder1, &linkv1.PostRequest{ToAgentIds: []string{"lead-2"}},
			linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_POST_UNREACHABLE},
		{"A project lead's post to its lead", lead, &linkv1.PostRequest{ToLead: true},
			linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_POST_UNREACHABLE},
		{"A post to its author", builder1, &linkv1.PostRequest{ToAgentIds: []string{builder1}},
			linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{"A post without an addressee", builder1, &linkv1.PostRequest{},
			linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{"A post with a blank text", builder1, &linkv1.PostRequest{ToOwner: true, Text: " "},
			linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{"A post that names an unknown task", builder1, &linkv1.PostRequest{ToOwner: true, TaskId: &unknownTask},
			linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_UNKNOWN},
	} {
		if err := question(c.caller, c.req); !isRefusal(err, c.kind) {
			t.Errorf("%s returned %v, want %s.", c.what, err, c.kind)
		}
	}

	for i := range maxOpenPosts {
		if err := question(builder1, &linkv1.PostRequest{ToOwner: true, Text: fmt.Sprintf("Is part %d right?", i)}); err != nil {
			t.Fatalf("Open question %d failed: %v", i+1, err)
		}
	}
	if err := question(builder1, &linkv1.PostRequest{ToOwner: true}); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TOO_MANY_OPEN_POSTS) {
		t.Errorf("The 17th open question returned %v, want \"too many open posts\".", err)
	}
	if _, err := f.post(builder1, &linkv1.PostRequest{ToOwner: true, Kind: linkv1.PostKind_POST_KIND_NOTE, Text: "Still working."}); err != nil {
		t.Errorf("A note without a reply was refused at the limit: %v", err)
	}
	// The direct channel of a worker and the owner is not the lead's.
	if got := f.readPosts(lead, false); len(got) != 0 {
		t.Errorf("The lead reads the worker's posts to the owner: %q.", texts(got))
	}
}

// LA6's server half: a worker's question to the owner waits for a reply with an unread mark. The
// owner's reply answers it and wakes the worker. The owner marks posts answered and reopens them,
// and pages through older posts of a channel.
func TestOwnerPosts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var wakes wakeRecorder
	wakes.install(f)

	asked, err := f.post(tester, &linkv1.PostRequest{
		ToOwner: true, Kind: linkv1.PostKind_POST_KIND_QUESTION, Text: "May the tests use a real Git?", NeedsReply: true,
	})
	if err != nil {
		t.Fatalf("The question to the owner failed: %v", err)
	}
	if len(asked.GetWokenAgentIds()) != 0 {
		t.Errorf("A question to the owner woke %v.", asked.GetWokenAgentIds())
	}
	question := f.loadPost(asked.GetPostId())
	channel := f.channels("p1")[question.GetChannelId()]
	if channel.GetKind() != webv1.ChannelKind_CHANNEL_KIND_DIRECT || channel.GetOwnerUnread() != 1 || channel.GetWaiting() != 1 ||
		!slices.Equal(channel.GetMemberAgentIds(), []string{tester}) {
		t.Errorf("The question's channel is %v.", channel)
	}
	var watched []*webv1.Post
	f.write("The watched posts could not be read", func(ctx context.Context, tx *store.Tx) error {
		watched, err = watchedPosts(ctx, tx, "p1")
		return err
	})
	if len(watched) != 1 || watched[0].GetStatus() != webv1.PostStatus_POST_STATUS_OPEN {
		t.Errorf("WatchPosts shows %v, want the open question.", watched)
	}

	createPost := func(req *webv1.CreatePostRequest) (string, error) {
		req.ProjectId = "p1"
		return call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
			return f.board.ownerCreatePost(ctx, tx, req)
		})
	}
	answerID, err := createPost(&webv1.CreatePostRequest{
		Kind: webv1.PostKind_POST_KIND_ANSWER, Text: "Yes, a real Git.", ReplyToPostId: &question.Id,
	})
	if err != nil {
		t.Fatalf("The owner's reply failed: %v", err)
	}
	if woken := wakes.take(); !slices.Equal(woken, []string{tester}) {
		t.Errorf("The owner's reply woke %v, want the test writer.", woken)
	}
	if status := f.loadPost(question.GetId()).GetStatus(); status != webv1.PostStatus_POST_STATUS_ANSWERED {
		t.Errorf("The question shows %s after the owner's reply.", status)
	}
	if answer := f.loadPost(answerID); !answer.GetFromOwner() || answer.GetChannelId() != question.GetChannelId() {
		t.Errorf("The owner's reply is %v.", answer)
	}
	if channel := f.channels("p1")[question.GetChannelId()]; channel.GetWaiting() != 0 || channel.GetOwnerUnread() != 1 {
		t.Errorf("After the reply the channel waits for %d and has %d unread.", channel.GetWaiting(), channel.GetOwnerUnread())
	}
	if _, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
		return f.board.ownerMarkChannelRead(ctx, tx, question.GetChannelId(), 100)
	}); err != nil {
		t.Fatal(err)
	}
	if unread := f.channels("p1")[question.GetChannelId()].GetOwnerUnread(); unread != 0 {
		t.Errorf("After the read mark the channel has %d unread.", unread)
	}
	if got := texts(f.readPosts(tester, false)); !slices.Equal(got, []string{"Yes, a real Git."}) {
		t.Errorf("The test writer reads %q.", got)
	}

	// Select one actor even in a channel with several readers.
	ask := webv1.PostKind_POST_KIND_REQUEST
	if _, err := createPost(&webv1.CreatePostRequest{ToAgentIds: []string{builder1, builder2}, Kind: ask, Text: "Broadcast", NeedsReply: true}); err == nil {
		t.Fatal("Broadcast wake allowed")
	}
	teamID, err := createPost(&webv1.CreatePostRequest{ToAgentIds: []string{builder1, builder2}, Kind: webv1.PostKind_POST_KIND_NOTE, Text: "Team update."})
	if err != nil {
		t.Fatal(err)
	}
	channelID := f.loadPost(teamID).ChannelId
	requestID, err := createPost(&webv1.CreatePostRequest{
		ChannelId: &channelID, ToAgentIds: []string{builder1}, Kind: ask, Text: "Rebase on the new schema.", NeedsReply: true,
	})
	if err != nil {
		t.Fatalf("The owner's request failed: %v", err)
	}
	if woken := wakes.take(); !slices.Equal(woken, []string{builder1}) {
		t.Errorf("The owner's request woke %v.", woken)
	}
	team := f.channels("p1")[f.loadPost(requestID).GetChannelId()]
	if team.GetKind() != webv1.ChannelKind_CHANNEL_KIND_TEAM || team.GetLeadAgentId() != lead ||
		!slices.Equal(team.GetMemberAgentIds(), []string{lead, builder1, builder2, tester}) {
		t.Errorf("The request's channel is %v.", team)
	}
	if _, err := createPost(&webv1.CreatePostRequest{ToAgentIds: []string{"lead-2"}, Kind: ask, Text: "Hello."}); !isOwnerCode(err, connect.CodeInvalidArgument) {
		t.Errorf("A post to an agent of another project returned %v.", err)
	}

	setAnswered := func(postID string, answered bool) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
			return f.board.ownerSetPostAnswered(ctx, tx, postID, answered)
		})
		return err
	}
	if err := setAnswered(requestID, true); err != nil || f.loadPost(requestID).GetStatus() != webv1.PostStatus_POST_STATUS_CLOSED_BY_OWNER {
		t.Errorf("The owner's close returned %v and left %s.", err, f.loadPost(requestID).GetStatus())
	}
	if err := setAnswered(requestID, false); err != nil || f.loadPost(requestID).GetStatus() != webv1.PostStatus_POST_STATUS_OPEN {
		t.Errorf("The owner's reopen returned %v and left %s.", err, f.loadPost(requestID).GetStatus())
	}
	if err := setAnswered(question.GetId(), false); !isOwnerCode(err, connect.CodeFailedPrecondition) {
		t.Errorf("The reopen of a post that an agent answered returned %v.", err)
	}

	// The question's channel holds the question and the answer.
	var older []*webv1.Post
	var more bool
	f.write("The older posts could not be read", func(ctx context.Context, tx *store.Tx) error {
		older, more, err = olderPosts(ctx, tx, "p1", question.GetChannelId(), 0, 1)
		return err
	})
	if len(older) != 1 || older[0].GetId() != answerID || older[0].GetSequence() != 2 || !more {
		t.Errorf("The newest page holds %v with older posts %t.", older, more)
	}
}

func isOwnerCode(err error, code connect.Code) bool {
	var refusal ownerError
	return errors.As(err, &refusal) && refusal.code == code
}

func TestImportOwnerQuestionsGoThroughLead(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var wakes wakeRecorder
	wakes.install(f)
	f.write("mark import", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET import_request_id='request' WHERE id='p1'")
		return err
	})
	question := &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_QUESTION, ToOwner: true, Text: "Share the design?", NeedsReply: true}
	if _, err := f.post(builder1, question); err == nil || !strings.Contains(err.Error(), "Only the import lead") {
		t.Fatalf("worker owner request: %v", err)
	}
	if _, err := f.post(lead, question); err != nil {
		t.Fatal(err)
	}
	question.ToOwner, question.ToLead = false, true
	if _, err := f.post(builder1, question); err != nil || !slices.Equal(wakes.take(), []string{lead}) {
		t.Fatalf("worker could not escalate to lead: %v", err)
	}
}

func TestOnlyAnAddressedAnswerClosesItsOwnRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var wakes wakeRecorder
	wakes.install(f)
	for _, req := range []*linkv1.PostRequest{
		{ToTeam: true, Kind: linkv1.PostKind_POST_KIND_QUESTION, NeedsReply: true, Text: "Anyone?"},
		{ToAgentIds: []string{builder1, builder2}, Kind: linkv1.PostKind_POST_KIND_HANDOFF, ActionRequired: true, Text: "Both."},
	} {
		if _, err := f.post(lead, req); err == nil {
			t.Fatal("Broadcast action was accepted.")
		}
	}
	post := func(actor string, req *linkv1.PostRequest, want ...string) string {
		t.Helper()
		r, err := f.post(actor, req)
		if err != nil {
			t.Fatal(err)
		}
		if got := wakes.take(); !slices.Equal(got, want) {
			t.Fatalf("woke %v want %v", got, want)
		}
		return r.PostId
	}
	q := post(lead, &linkv1.PostRequest{ToTeam: true, ToAgentIds: []string{builder1}, Kind: linkv1.PostKind_POST_KIND_QUESTION, NeedsReply: true, Text: "Which file?"}, builder1)
	a := func(parent string) *linkv1.PostRequest {
		return &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_ANSWER, ReplyToPostId: &parent, Text: "Here."}
	}
	post(builder2, a(q))
	note := post(builder1, &linkv1.PostRequest{ReplyToPostId: &q, Kind: linkv1.PostKind_POST_KIND_NOTE, NeedsReply: true, Text: "Looking."})
	post(lead, a(note))
	if f.loadPost(q).Status != webv1.PostStatus_POST_STATUS_OPEN {
		t.Fatal("A bystander or comment closed the request.")
	}
	answer := post(builder1, a(q), lead)
	post(builder1, a(q))
	follow := post(lead, &linkv1.PostRequest{ReplyToPostId: &answer, Kind: linkv1.PostKind_POST_KIND_QUESTION, NeedsReply: true, Text: "Which line?"}, builder1)
	post(builder1, a(follow), lead)
	for _, id := range []string{q, follow} {
		if !slices.ContainsFunc(f.readPosts(lead, true), func(p *linkv1.PostView) bool {
			return p.PostId == id && !p.NeedsReply && p.Status == webv1.PostStatus_POST_STATUS_ANSWERED && slices.Equal(p.ToAgentIds, []string{builder1})
		}) {
			t.Fatal("The author could not inspect the resolved request.")
		}
	}
}
