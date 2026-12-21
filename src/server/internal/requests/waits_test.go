package requests

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestWaitsReadOldestOpenRequest checks what list_workers and the wait notices read of the
// Requests part, issue 1904: the open requests of each agent, oldest first, with their identifiers
// and the title that the website shows, and no entry once every request closed.
func TestWaitsReadOldestOpenRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	builder := f.agent(t, lead.id, levelAsk)
	reviewer := f.agent(t, lead.id, levelAsk)
	idle := f.agent(t, lead.id, levelAsk)
	first := f.ask(t, builder, 1, command("make release"))
	f.ask(t, builder, 1, command("make deploy"))
	question := f.ask(t, reviewer, 1, &linkv1.RequestAsked_Question{Question: &linkv1.QuestionAsked{
		Message: "Two things.", Questions: []*linkv1.Question{{Header: "Branch", Text: "Which branch?"}}}})
	f.requireOpen(t, first)
	f.requireOpen(t, question)

	read := func() map[string][]agents.RequestWait {
		t.Helper()
		var waits map[string][]agents.RequestWait
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var err error
			waits, err = f.service.Waits(ctx, tx, []string{builder.id, reviewer.id, idle.id})
			return err
		})
		return waits
	}
	waits := read()
	if len(waits) != 2 {
		t.Fatalf("Waits returned %d agents, want the builder and the reviewer.", len(waits))
	}
	if open := waits[builder.id]; len(open) != 2 || open[0].Question || open[0].Action != linkv1.RequestAction_REQUEST_ACTION_EXECUTE ||
		open[0].Text != "Run a command" || open[0].ID != first || open[0].AskedAt.IsZero() || open[1].AskedAt.Before(open[0].AskedAt) {
		t.Fatalf("The builder's waits are %+v, want its 2 commands, the oldest first.", open)
	}
	if open := waits[reviewer.id]; len(open) != 1 || !open[0].Question || open[0].Action != linkv1.RequestAction_REQUEST_ACTION_UNSPECIFIED ||
		open[0].Text != "Branch" || open[0].ID != question {
		t.Fatalf("The reviewer's waits are %+v, want its question's header.", open)
	}

	f.answer(t, "allow", first, allow(0))
	f.answer(t, "answer", question, &webv1.AnswerRequestRequest{Answer: &webv1.AnswerRequestRequest_Answers{
		Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{{Text: new("main")}}}}})
	waits = read()
	if _, ok := waits[reviewer.id]; ok {
		t.Fatal("The reviewer still waits after its question was answered.")
	}
	if open := waits[builder.id]; len(open) != 1 || open[0].ID == first {
		t.Fatalf("The builder's waits are %+v after one answer, want its second request alone.", open)
	}
}

// TestWaitTextFollowsTheWebsite checks the short text of each shape of request.
func TestWaitTextFollowsTheWebsite(t *testing.T) {
	t.Parallel()
	permission := mustMarshal(t, &linkv1.PermissionAsked{Title: "Edit main.go"})
	one := mustMarshal(t, &linkv1.QuestionAsked{Message: "m", Questions: []*linkv1.Question{{Text: "Which one?"}}})
	several := mustMarshal(t, &linkv1.QuestionAsked{Message: "Two questions", Questions: []*linkv1.Question{{Text: "a"}, {Text: "b"}}})
	noMessage := mustMarshal(t, &linkv1.QuestionAsked{Questions: []*linkv1.Question{{Text: "a"}, {Text: "b"}}})
	for _, c := range []struct {
		kind string
		body []byte
		want string
	}{
		{permissionKind, permission, "Edit main.go"},
		{questionKind, one, "Which one?"},
		{questionKind, several, "Two questions"},
		{questionKind, noMessage, "a"},
		{questionKind, []byte{0xff}, ""},
	} {
		if got := waitText(c.kind, c.body); got != c.want {
			t.Errorf("waitText(%s) = %q, want %q", c.kind, got, c.want)
		}
	}
}

func mustMarshal(t *testing.T, message proto.Message) []byte {
	t.Helper()
	body, err := proto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return body
}
