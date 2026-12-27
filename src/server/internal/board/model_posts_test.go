package board

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestGovernedPostValidatesEachRecipientAndKeepsOriginalReplyAuthority(t *testing.T) {
	t.Parallel()
	f := newFixtureAt(t, workflow.Migrations(), roles.Migrations(), Migrations(), settings.Migrations(), modelpolicy.Migrations())
	policy := modelpolicy.New(modelpolicy.Options{Store: f.db, ProcessBinding: func(context.Context, modelpolicy.Querier, string, string, *v1.ModelResolution) error { return nil }, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
		return modelpolicy.Inventory{Revision: "inventory", Placements: []md.Placement{{MachineID: "m1", SignInID: "local", CredentialRevision: 1, Harness: "codex", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}}}}, nil
	}})
	f.board.SetModelPolicy(policy)
	bind := func(agent, assignment string) *v1.ModelContinuationBinding {
		var binding *v1.ModelContinuationBinding
		f.write("Bind a verified post participant", func(ctx context.Context, tx *store.Tx) error {
			r, err := policy.ResolveInTx(ctx, tx, modelpolicy.ResolveRequest{Request: md.Request{ProjectID: "p1", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: assignment, AssignmentID: assignment})
			if err != nil {
				return err
			}
			if err = policy.BindAssignment(ctx, tx, agent, assignment, r); err != nil {
				return err
			}
			if err = policy.Observe(ctx, tx, agent, assignment, &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)}); err != nil {
				return err
			}
			binding, err = policy.Binding(ctx, tx, agent)
			return err
		})
		return binding
	}
	author := bind(builder1, "original-author")
	recipient := bind(lead, "lead-assignment")
	bind(builder2, "other-assignment")
	var wakes wakeRecorder
	wakes.install(f)
	question, err := f.post(builder1, &linkv1.PostRequest{ToAgentIds: []string{lead}, Kind: linkv1.PostKind_POST_KIND_QUESTION, Text: "Check this saved boundary.", NeedsReply: true, AuthorContinuation: author, Continuations: []*v1.ModelContinuationBinding{recipient}})
	if err != nil {
		t.Fatal(err)
	}
	if len(question.WokenAgentIds) != 1 || question.WokenAgentIds[0] != lead || len(question.WakeOutcomes) != 1 {
		t.Fatalf("The post did not validate each recipient separately: %v", question)
	}
	for _, outcome := range question.WakeOutcomes {
		if outcome.Binding == nil && outcome.Refusal == 0 {
			t.Fatal("A missing recipient binding was accepted.")
		}
	}
	wakes.take()
	fresh := bind(builder1, "replacement-author")
	reply, err := f.post(lead, &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_ANSWER, Text: "Keep the original author binding.", ReplyToPostId: &question.PostId, AuthorContinuation: recipient, Continuations: []*v1.ModelContinuationBinding{fresh}})
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.WokenAgentIds) != 0 || len(wakes.take()) != 0 || len(reply.WakeOutcomes) != 1 || reply.WakeOutcomes[0].Refusal == 0 || !proto.Equal(reply.WakeOutcomes[0].Binding, author) {
		t.Fatalf("A reply acquired the author's newer assignment: %v", reply)
	}
	if f.loadPost(question.PostId).GetStatus() != v1.PostStatus_POST_STATUS_ANSWERED {
		t.Fatal("The refused executable wake lost the stored answer.")
	}

	// Owner posts return the exact binding shown by the agent watch. They follow the
	// same validation as agent posts, including a refusal after reassignment.
	for _, tc := range []struct {
		name     string
		bindings []*v1.ModelContinuationBinding
		wantWake bool
	}{
		{"missing", nil, false},
		{"duplicate", []*v1.ModelContinuationBinding{recipient, recipient}, false},
		{"valid", []*v1.ModelContinuationBinding{recipient}, true},
		{"stale", []*v1.ModelContinuationBinding{recipient}, false},
	} {
		if tc.name == "stale" {
			bind(lead, "replacement-lead")
		}
		postID, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
			return f.board.ownerCreatePost(ctx, tx, &v1.CreatePostRequest{ProjectId: "p1", ToAgentIds: []string{lead},
				Kind: v1.PostKind_POST_KIND_QUESTION, Text: "What is the status?", NeedsReply: true, Continuations: tc.bindings})
		})
		if err != nil {
			t.Fatal(err)
		}
		delivered := wakes.take()
		if (len(delivered) == 1) != tc.wantWake {
			t.Fatalf("The %s owner binding delivered %d wakes.", tc.name, len(delivered))
		}
		f.write("Read the owner's wake outcome", func(ctx context.Context, tx *store.Tx) error {
			outcomes, err := policy.WakeOutcomes(ctx, tx, postID)
			if err != nil {
				return err
			}
			if len(outcomes) != 1 || (outcomes[0].Refusal == 0) != tc.wantWake {
				t.Fatalf("The %s owner binding lost its durable outcome: %v", tc.name, outcomes)
			}
			return nil
		})
	}
}
