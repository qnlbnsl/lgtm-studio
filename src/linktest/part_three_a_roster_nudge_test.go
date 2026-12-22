package linktest

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestPartThreeARosterNudge uses the board fixture's harness stand-in. The browser check
// covers transport loss, and this check discards the first receipt after the real server
// accepts the write. The replay arrives while the first question's turn is still open.
func TestPartThreeARosterNudge(t *testing.T) {
	t.Parallel()
	const question = "Status check: what are you on, and is anything in your way?"
	const answer = "The parser is ready for review."
	f := newPartThreeAFixture(t)
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{
			{sevenText("Ready for work.")},
			{
				sevenWait("nudge-replayed"),
				sevenCall(sprintSevenCall{Tool: "post", Result: "nudge-reply", ArgumentsFile: "nudge-reply-args"}),
				sevenText(answer),
			},
		}
		return config
	}
	lead, start, project := f.createLead(t, "Track the parser's progress.")
	binding := f.idle(t, lead).GetModelSelection().GetContinuationBinding()
	channels := f.channels(t, project)
	i := slices.IndexFunc(channels, func(c *webv1.Channel) bool {
		return c.GetKind() == webv1.ChannelKind_CHANNEL_KIND_LEADS && slices.Contains(c.GetMemberAgentIds(), lead)
	})
	if i < 0 {
		t.Fatal("WatchChannels did not report a lead channel with the project lead.")
	}
	channel := channels[i].GetId()
	key := newPairedID()
	nudge := func() (*connect.Response[webv1.CreatePostResponse], error) {
		req := connect.NewRequest(&webv1.CreatePostRequest{
			ProjectId: project, ChannelId: &channel, ToAgentIds: []string{lead},
			Kind: webv1.PostKind_POST_KIND_QUESTION, Text: question, NeedsReply: true,
			Continuations: []*webv1.ModelContinuationBinding{binding},
		})
		req.Header().Set("Lgtm-Request-Key", key)
		return f.work.CreatePost(t.Context(), req)
	}
	if _, err := nudge(); err != nil {
		t.Fatalf("CreatePost refused the first nudge (%s).", connect.CodeOf(err))
	}
	posted := f.post(t, project, "the owner question", func(post *webv1.Post) bool {
		return post.GetText() == question
	})
	f.waitPrompt(t, start, "the nudge waking the idle lead", question)
	receipt, err := nudge()
	if err != nil {
		t.Fatalf("CreatePost refused the replay (%s).", connect.CodeOf(err))
	}
	saved := receipt.Msg.GetPost()
	if saved.GetId() != posted.GetId() || saved.GetChannelId() != channel ||
		!slices.Equal(saved.GetToAgentIds(), []string{lead}) || !saved.GetNeedsReply() {
		t.Fatal("The replay did not return the original addressed question.")
	}
	f.writeArguments(t, start, "nudge-reply-args", map[string]any{
		"to_owner": true, "kind": "answer", "text": answer, "reply_to_post_id": posted.GetId(),
	})
	f.release(t, start, "nudge-replayed")
	f.succeeded(t, start, "nudge-reply")
	f.idle(t, lead)
	f.post(t, project, "the nudge marked answered", func(post *webv1.Post) bool {
		return post.GetId() == posted.GetId() && post.GetStatus() == webv1.PostStatus_POST_STATUS_ANSWERED
	})
	var questions, answers, wakes int
	for _, post := range f.posts(t, project) {
		if post.GetText() == question {
			questions++
		}
		if post.GetText() == answer && post.GetReplyToPostId() == posted.GetId() && post.GetAuthorAgentId() == lead {
			answers++
		}
	}
	for _, prompt := range f.prompts(t, start) {
		if strings.Contains(prompt, question) {
			wakes++
		}
	}
	if questions != 1 || answers != 1 || wakes != 1 {
		t.Fatalf("Got %d questions, %d replies and %d prompt deliveries. Want one of each.", questions, answers, wakes)
	}
}
