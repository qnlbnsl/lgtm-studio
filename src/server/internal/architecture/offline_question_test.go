package architecture

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestAQuestionToAnOfflineClientNamesTheClient proves the refusal of a question while the client
// of the checkout is offline: the sentence names that client by its current name, no client is
// called, so no source is read, no conversation starts or ends, and a repository whose client is
// online still gets its answer. It runs on SQLite and on PostgreSQL.
func TestAQuestionToAnOfflineClientNamesTheClient(t *testing.T) {
	t.Parallel()
	test := func(t *testing.T, f *fixture) {
		job := f.succeed(false)
		ask := func(repositoryID, graphID string) error {
			_, err := f.svc.AskArchitecture(t.Context(), connect.NewRequest(&lgtmv1.AskArchitectureRequest{
				RepositoryId: repositoryID, GraphId: graphID, Text: "How does a request reach the server?", Harness: "codex", SignInId: "sign-in-2",
			}))
			return err
		}
		// A question while the client is online starts the conversation on that client.
		if err := ask(f.repo, job.graphID); err != nil {
			t.Fatalf("A question to an online client was refused: %v", err)
		}
		// The person renamed the client after the scan. The refusal uses the current name.
		f.write(func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE machines SET name = 'Hall desk' WHERE id = $1`, f.machine)
			return err
		})
		f.hub.set(func(h *fakeHub) { h.offline[f.machine] = true })
		calls := f.hub.count("")
		starts, sends := f.chats.counts()
		const want = "The client Hall desk is offline, so the Architecture agent cannot answer."
		for _, graphID := range []string{job.graphID, ""} {
			err := ask(f.repo, graphID)
			var refusal *connect.Error
			if code(err) != connect.CodeUnavailable || !errors.As(err, &refusal) || refusal.Message() != want {
				t.Fatalf("The refusal does not name the offline client: %v", err)
			}
		}
		if f.hub.count("") != calls {
			t.Fatalf("A refused question called a client.")
		}
		f.chats.mu.Lock()
		stopped := len(f.chats.interrupts)
		f.chats.mu.Unlock()
		if s, m := f.chats.counts(); s != starts || m != sends || stopped != 0 {
			t.Fatalf("A refused question reached the conversations: %d starts, %d sends, %d stopped.", s, m, stopped)
		}
		if state := f.state(f.repo); state.GetChatId() != "chat-1" || state.GetGraph().GetId() != job.graphID {
			t.Fatalf("A refused question changed the conversation or the graph: %v", state)
		}

		// The other repository lives on a client that is online, and its question goes to that client.
		f.hub.set(func(h *fakeHub) { h.next = makeScan("blog1", map[string]string{"post.md": "1"}) })
		started, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(&lgtmv1.StartArchitectureAnalysisRequest{
			RepositoryId: f.other, Checkout: f.checkout(f.otherFolder),
		}))
		if err != nil {
			t.Fatal(err)
		}
		other := f.ended(started.Msg.GetJob().GetId())
		if err := ask(f.other, other.graphID); err != nil {
			t.Fatalf("A question to a repository on an online client was refused: %v", err)
		}
		if last := f.chats.lastStart(); last.repositoryID != f.other || last.choice.ClientID != f.otherMachine {
			t.Fatalf("The question of the online client started elsewhere: %+v", last)
		}

		// A client without a name is called the client that holds the checkout.
		if got := offlineQuestionSentence(" \n"); got != "The client that holds the checkout is offline, so the Architecture agent cannot answer." {
			t.Fatalf("A client without a name gave %q.", got)
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		test(t, newFixture(t))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		test(t, newPostgresFixture(t))
	})
}
