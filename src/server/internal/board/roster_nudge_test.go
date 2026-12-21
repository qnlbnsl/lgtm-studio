package board

import (
	"context"
	"slices"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestOwnerCanPostToLeadsBeforeATeamStarts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var observed *webv1.Channel
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		channels, err := ownerChannels(ctx, tx, "p1")
		for _, channel := range channels {
			if channel.GetKind() == webv1.ChannelKind_CHANNEL_KIND_LEADS {
				observed = channel
			}
		}
		return err
	})
	if err != nil || observed == nil || !slices.Equal(observed.GetMemberAgentIds(), []string{lead}) {
		t.Fatalf("The fresh project's Leads channel is %v with error %v.", observed, err)
	}
	if f.channels("p1")[observed.Id] != nil {
		t.Fatal("Reading the empty Leads channel created a row.")
	}
	write := func(agent string) (string, error) {
		return call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
			return f.board.ownerCreatePost(ctx, tx, &webv1.CreatePostRequest{
				ProjectId: "p1", ChannelId: &observed.Id, ToAgentIds: []string{agent},
				Kind: webv1.PostKind_POST_KIND_QUESTION, Text: "What is the status?", NeedsReply: true,
			})
		})
	}
	if _, err := write(builder1); err == nil || f.channels("p1")[observed.Id] != nil {
		t.Fatal("A worker who is outside Leads could write to it or leave a channel behind.")
	}
	id, err := write(lead)
	if err != nil {
		t.Fatal(err)
	}
	post := f.loadPost(id)
	if post.GetChannelId() != observed.Id || !slices.Equal(post.GetToAgentIds(), []string{lead}) {
		t.Fatalf("The first post addressed %v in channel %s.", post.GetToAgentIds(), post.GetChannelId())
	}
}
