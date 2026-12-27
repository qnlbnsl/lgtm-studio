package checkouts

import (
	"bytes"
	"context"
	"testing"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestGeneratedCommitMessageRequiresVerifiedPolicyObservation(t *testing.T) {
	t.Parallel()
	for _, observation := range []string{"matching", "missing", "different"} {
		t.Run(observation, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.exec("ALTER TABLE repositories ADD COLUMN removed boolean NOT NULL DEFAULT false; CREATE TABLE link_connections(machine_id text PRIMARY KEY,start_agent_policy_version integer,generate_text_policy_version integer)")
			f.exec("INSERT INTO link_connections VALUES($1,0,2)", machine)
			if err := f.db.Migrate(t.Context(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
				t.Fatal(err)
			}
			p := modelpolicy.New(modelpolicy.Options{Store: f.db, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
				return modelpolicy.Inventory{Revision: "inventory", Placements: []md.Placement{{MachineID: machine, SignInID: "local:" + machine + ":codex", CredentialRevision: 1, Harness: "codex", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "gpt-6-luna", Canonical: "gpt-6-luna", Efforts: []string{"high"}, Tiers: []string{"standard"}}}}}}, nil
			}})
			f.git.SetModelPolicy(p)
			f.machines.answer = func(c machineCall) (machinecalls.Result, error) {
				result := &linkv1.CallReply{}
				switch {
				case c.req.Call.GetGitStatus() != nil:
					result.Result = &linkv1.CallReply_GitStatus{GitStatus: &linkv1.GitStatusReply{Changes: []*linkv1.GitChange{{Path: "parser.go", Index: "M", Worktree: " "}}}}
				case c.req.Call.GetGitDiff() != nil:
					result.Result = &linkv1.CallReply_GitDiff{GitDiff: &linkv1.GitDiffReply{Binary: true}}
				case c.req.Call.GetGenerateText() != nil:
					q := c.req.Call.GetGenerateText()
					if q.LaunchPolicy == nil || q.ModelId != "gpt-6-luna" || q.GetEffortId() != "high" {
						t.Fatalf("The Git call did not carry its resolved selection: %v", q)
					}
					o := &v1.ModelObservedSelection{ResolutionId: q.LaunchPolicy.ResolutionId, Selection: proto.CloneOf(q.LaunchPolicy.ApprovedModel.Model), Placement: proto.CloneOf(q.LaunchPolicy.Placement)}
					if observation == "missing" {
						o = nil
					} else if observation == "different" {
						o.Selection.CanonicalModel = "gpt-6.1-sol"
						o.Selection.ModelId = "gpt-6.1-sol"
					}
					result.Result = &linkv1.CallReply_GenerateText{GenerateText: &linkv1.GenerateTextReply{Text: "Update the parser.", ObservedSelection: o}}
				default:
					t.Fatalf("Unexpected generation call: %v", c.req.Call)
				}
				return machinecalls.Result{Reply: result}, nil
			}
			response, err := f.git.GenerateCommitMessage(t.Context(), connect.NewRequest(&v1.GenerateCommitMessageRequest{Checkout: agentRef(lead)}))
			if observation == "matching" {
				if err != nil || response.Msg.Message != "Update the parser" || response.Msg.ModelResolution == nil {
					t.Fatalf("A verified message was not returned: %v, %v", response, err)
				}
			} else if connect.CodeOf(err) != connect.CodeFailedPrecondition || response != nil {
				t.Fatalf("An unverifiable generated message escaped: %v, %v", response, err)
			}
			if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				var blocked bool
				if err := tx.QueryRow(ctx, "SELECT blocked FROM model_policy_generations").Scan(&blocked); err != nil {
					return err
				}
				if blocked != (observation != "matching") {
					t.Fatal("The generation outcome lost its discrepancy evidence.")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if observation == "matching" {
				for _, repo := range []string{"r1", ""} {
					text, err := f.git.GenerateReview(t.Context(), machine, repo, "Review the supplied reports.")
					if err != nil || text != "Update the parser." {
						t.Fatalf("review %q: %q %v", repo, text, err)
					}
					calls := f.machines.took()
					call := calls[len(calls)-1].req.Call
					if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
						var raw []byte
						if err := tx.QueryRow(ctx, "SELECT request FROM model_policy_generations WHERE call_id=$1", call.CallId).Scan(&raw); err != nil {
							return err
						}
						if bytes.Contains(raw, []byte("Review the supplied reports.")) {
							t.Error("private report text persisted in generation history")
						}
						return nil
					}); err != nil {
						t.Fatal(err)
					}
					if call.CheckoutPath != "" || call.GetGenerateText().Prompt != "Review the supplied reports." {
						t.Fatal("review read the checkout or changed the prompt")
					}
				}
			}
		})
	}
}

func TestGeneratedCommitMessageRetriesOnlyDefinitiveRefusals(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"quota", "missing model", "disconnect"} {
		t.Run(outcome, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.exec("ALTER TABLE repositories ADD COLUMN removed boolean NOT NULL DEFAULT false; CREATE TABLE link_connections(machine_id text PRIMARY KEY,start_agent_policy_version integer,generate_text_policy_version integer)")
			f.exec("INSERT INTO link_connections VALUES($1,0,2)", machine)
			if err := f.db.Migrate(t.Context(), settings.Migrations(), modelpolicy.Migrations()); err != nil {
				t.Fatal(err)
			}
			p := modelpolicy.New(modelpolicy.Options{Store: f.db, Inventory: func(context.Context, modelpolicy.Querier) (modelpolicy.Inventory, error) {
				return modelpolicy.Inventory{Revision: "inventory", Placements: []md.Placement{{MachineID: machine, SignInID: "local:" + machine + ":codex", CredentialRevision: 1, Harness: "codex", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{
					{ModelID: "gpt-6-luna", Canonical: "gpt-6-luna", Efforts: []string{"high"}, Tiers: []string{"standard"}},
					{ModelID: "gpt-6.1-sol", Canonical: "gpt-6.1-sol", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}},
				}}, {MachineID: machine, SignInID: "studio-claude", CredentialRevision: 1, Harness: "claude", RunMode: "acp", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "claude-haiku-5-5", Canonical: "claude-haiku-5-5", Efforts: []string{"medium"}, Tiers: []string{"standard"}}}}}}, nil
			}})
			f.git.SetModelPolicy(p)
			var first *linkv1.MachineCall
			generations, queries := 0, 0
			f.machines.answer = func(c machineCall) (machinecalls.Result, error) {
				result := &linkv1.CallReply{}
				switch {
				case c.req.Call.GetGitStatus() != nil:
					result.Result = &linkv1.CallReply_GitStatus{GitStatus: &linkv1.GitStatusReply{Changes: []*linkv1.GitChange{{Path: "parser.go", Index: "M", Worktree: " "}}}}
				case c.req.Call.GetGitDiff() != nil:
					result.Result = &linkv1.CallReply_GitDiff{GitDiff: &linkv1.GitDiffReply{Binary: true}}
				default:
					call := c.req.Call
					if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error { return p.ValidateGeneration(ctx, tx, machine, call) }); err != nil {
						t.Fatal(err)
					}
					q := call.GetGenerateText()
					if query := call.GetGenerationOutcome(); query != nil {
						queries++
						if outcome != "disconnect" || first == nil || query.OriginalCallId != first.CallId || !proto.Equal(query.OriginalRequest, first.GetGenerateText()) {
							t.Fatal("reconciliation lost its original request")
						}
						q = query.OriginalRequest
					} else {
						generations++
						if first == nil {
							first = proto.CloneOf(call)
							if outcome == "disconnect" {
								return machinecalls.Result{}, machinecalls.NotConnected()
							}
							kind := linkv1.CallErrorKind_CALL_ERROR_KIND_MODEL_QUOTA_EXHAUSTED
							if outcome == "missing model" {
								kind = linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND
							}
							return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: kind}}}}, nil
						}
						if call.CallId == first.CallId || q.LaunchPolicy.ResolutionId == first.GetGenerateText().LaunchPolicy.ResolutionId || q.ModelId == first.GetGenerateText().ModelId {
							t.Fatal("retry reused the refused attempt")
						}
					}
					result.Result = &linkv1.CallReply_GenerateText{GenerateText: &linkv1.GenerateTextReply{Text: "Update the parser.", ObservedSelection: &v1.ModelObservedSelection{ResolutionId: q.LaunchPolicy.ResolutionId, Selection: proto.CloneOf(q.LaunchPolicy.ApprovedModel.Model), Placement: proto.CloneOf(q.LaunchPolicy.Placement)}}}
				}
				return machinecalls.Result{Reply: result}, nil
			}
			request := connect.NewRequest(&v1.GenerateCommitMessageRequest{Checkout: agentRef(lead)})
			response, err := f.git.GenerateCommitMessage(t.Context(), request)
			if outcome == "disconnect" {
				if connect.CodeOf(err) != connect.CodeUnavailable {
					t.Fatalf("disconnect = %v", err)
				}
				response, err = f.git.GenerateCommitMessage(t.Context(), request)
			}
			if err != nil || response.Msg.Message != "Update the parser" {
				t.Fatalf("generation = %v, %v", response, err)
			}
			want := 2
			if outcome == "disconnect" {
				want = 1
				if queries != 1 {
					t.Fatal("uncertain outcome was not reconciled")
				}
			}
			if generations != want {
				t.Fatalf("executed %d generations, want %d", generations, want)
			}
			if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				var attempts, launches int
				if err := tx.QueryRow(ctx, "SELECT count(*),count(DISTINCT launch_id) FROM model_policy_resolutions").Scan(&attempts, &launches); err != nil {
					return err
				}
				if attempts != want || launches != 1 {
					t.Fatalf("saved %d attempts across %d launches", attempts, launches)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
