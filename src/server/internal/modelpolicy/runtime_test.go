package modelpolicy

import (
	"context"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestContinuationRetainsAuthorityAndChecksActualAccount(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	var binding *v1.ModelContinuationBinding
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		r, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: "launch", AssignmentID: "assignment"})
		if err != nil {
			return err
		}
		if err = s.BindAssignment(ctx, tx, "agent", "start", r); err != nil {
			return err
		}
		binding = &v1.ModelContinuationBinding{RecipientAgentId: "agent", ActiveLaunchId: "start", AssignmentId: "assignment", AssignmentResolutionId: r.Id}
		if err = s.Observe(ctx, tx, "agent", "start", &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)}); err != nil {
			return err
		}
		_, err = s.ValidateContinuation(ctx, tx, binding)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	save(t, s, "change", projectScope(), emptyLead())
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, e := s.ValidateContinuation(ctx, tx, binding)
		return e
	})
	if err != nil {
		t.Fatalf("preferences changed continuation authority: %v", err)
	}
	load := s.options.Inventory
	s.options.Inventory = func(ctx context.Context, q Querier) (Inventory, error) {
		i, e := load(ctx, q)
		i.Placements[0].SignInID = "other-account"
		return i, e
	}
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, e := s.ValidateContinuation(ctx, tx, binding)
		return e
	})
	if err == nil {
		t.Fatal("another account authorized the running process")
	}
}

func TestObservationBlocksAndMatchingReportCannotRecover(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	var r *v1.ModelResolution
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var e error
		r, e = s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: "launch", AssignmentID: "assignment"})
		if e != nil {
			return e
		}
		return s.BindAssignment(ctx, tx, "agent", "start", r)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"gpt-6-luna", "gpt-6.1-sol"} {
		err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			o := &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)}
			o.Selection.ModelId = model
			o.Selection.CanonicalModel = model
			return s.Observe(ctx, tx, "agent", "start", o)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error { return s.CheckCompletion(ctx, tx, "agent", "") })
	if err == nil {
		t.Fatal("matching later report restored completion credit")
	}
}

func TestCompletionRequiresObservationAndExactTask(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	var r *v1.ModelResolution
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		r, err = s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: "launch", AssignmentID: "assignment"})
		if err != nil {
			return err
		}
		return s.BindAssignment(ctx, tx, "agent", "start", r)
	}); err != nil {
		t.Fatal(err)
	}
	check := func(task string) error {
		return db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error { return s.CheckCompletion(ctx, tx, "agent", task) })
	}
	if check("") == nil {
		t.Fatal("unknown observation established completion")
	}
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return s.Observe(ctx, tx, "agent", "start", &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement)})
	}); err != nil {
		t.Fatal(err)
	}
	if err := check(""); err != nil {
		t.Fatalf("matching observed selection refused: %v", err)
	}
	if check("other-task") == nil {
		t.Fatal("assignment completed another task")
	}
}

func TestRunnerPolicyCapabilitiesAreIndependent(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	_ = s
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE link_connections(machine_id text PRIMARY KEY,start_agent_policy_version integer,generate_text_policy_version integer)")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ start, text uint32 }{{0, 0}, {1, 0}, {0, 1}, {1, 1}, {0, 2}, {1, 2}} {
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "INSERT INTO link_connections VALUES('machine',$1,$2) ON CONFLICT(machine_id) DO UPDATE SET start_agent_policy_version=$1,generate_text_policy_version=$2", tc.start, tc.text); err != nil {
				return err
			}
			if (CheckRunner(ctx, tx, "machine", false) == nil) != (tc.start == 1) {
				t.Error("start capability used generation version")
			}
			if (CheckRunner(ctx, tx, "machine", true) == nil) != (tc.text >= 2) {
				t.Error("generation capability used start version")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestContinuationRequiresVerifiedProcess(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		r, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, RunMode: "acp"}, LaunchID: "launch", AssignmentID: "assignment"})
		if err != nil {
			return err
		}
		if err = s.BindAssignment(ctx, tx, "agent", "start", r); err != nil {
			return err
		}
		b, err := s.Binding(ctx, tx, "agent")
		if err != nil {
			return err
		}
		if _, err = s.ValidateContinuation(ctx, tx, b); err == nil {
			t.Error("unobserved process authorized a continuation")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGovernedNativePlacement(t *testing.T) {
	t.Parallel()
	s, db := fixture(t)
	s.options.RequireRunnerPolicy = true
	s.options.Inventory = func(context.Context, Querier) (Inventory, error) {
		return Inventory{Revision: "native", Placements: []md.Placement{{MachineID: "machine", SignInID: "studio-claude", CredentialRevision: 1, Harness: "claude", RunMode: "interactive", EligibleMachine: true, SignedIn: true, Authorized: true, Models: []md.AdvertisedModel{{ModelID: "claude-opus-5-5", Canonical: "claude-opus-5-5", Efforts: []string{"medium", "high"}, Tiers: []string{"standard"}}}}}}, nil
	}
	err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE link_connections(machine_id text PRIMARY KEY,start_agent_policy_version integer,generate_text_policy_version integer); INSERT INTO link_connections VALUES('machine',1,1)`); err != nil {
			return err
		}
		r, err := s.ResolveInTx(ctx, tx, ResolveRequest{Request: md.Request{ProjectID: "project", Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, UseConfiguredRunModes: true}, LaunchID: "native", AssignmentID: "native"})
		if err != nil {
			return err
		}
		if r.Selection == nil || r.Placement.RunMode != "interactive" {
			t.Fatalf("The native placement was excluded: %v", r)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNativeObservationAcceptsOnlyVerifiedHarnessAliases(t *testing.T) {
	t.Parallel()
	s := New(Options{})
	for i, m := range s.list.Models {
		if m.Canonical == "gpt-6.1-sol" {
			s.list.Models[i].Aliases = append(m.Aliases, "verified-sol")
		}
	}
	r := &v1.ModelResolution{Id: "resolution", Selection: &v1.ModelSelection{Harness: "codex", ModelId: "gpt-6.1-sol", CanonicalModel: "gpt-6.1-sol", Effort: v1.ModelEffort_MODEL_EFFORT_MEDIUM, EffortId: "medium", LaunchTier: v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}, Placement: &v1.ModelPlacement{MachineId: "machine", SignInId: "account", CredentialRevision: 1, RunMode: "interactive"}}
	o := &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: r.Placement}
	o.Selection.ModelId = "verified-sol"
	if !s.MatchesObservation(r, o) {
		t.Fatal("verified alias was refused")
	}
	o.Selection.ModelId = "unverified-sol"
	if s.MatchesObservation(r, o) {
		t.Fatal("canonical claim authorised an unverified alias")
	}
}

func TestVersionedAliasObservation(t *testing.T) {
	t.Parallel()
	s, _ := fixture(t)
	r := &v1.ModelResolution{Id: "resolution", AttemptId: "attempt", Selection: &v1.ModelSelection{Harness: "claude", ModelId: "claude-opus-5-5", CanonicalModel: "claude-opus-5-5", Effort: v1.ModelEffort_MODEL_EFFORT_MEDIUM, EffortId: "medium", LaunchTier: v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}, Placement: &v1.ModelPlacement{MachineId: "machine", SignInId: "account", CredentialRevision: 1, RunMode: "acp"}}
	approved, ok := s.catalog().AdvertisedIdentity(r.Selection.Harness, "", r.Selection.ModelId)
	if !ok {
		t.Fatal("The fixture needs a published model.")
	}
	r.ApprovedPolicyRevision = approved.PolicyRevision
	policy, err := s.LaunchPolicy(r)
	if err != nil || len(policy.GetApprovedModel().GetAdapterAliases()) != 1 {
		t.Fatalf("The launch contract lost the verified adapter mapping: %v", err)
	}
	for _, version := range []string{"0.113.0", "0.114.0", ""} {
		observed := &v1.ModelObservedSelection{ResolutionId: r.Id, Selection: proto.CloneOf(r.Selection), Placement: proto.CloneOf(r.Placement), AdapterVersion: version}
		observed.Selection.ModelId = "opus"
		if s.MatchesObservation(r, observed) != (version == "0.113.0") {
			t.Fatalf("Alias observation accepted the wrong version %q.", version)
		}
		observed.Selection.ModelId = "claude-opus-5-5"
		if !s.MatchesObservation(r, observed) {
			t.Fatal("An exact identity depended on its adapter version.")
		}
	}
}

// A database that errors while the refusal is described leaves no refusal to keep.
func TestRefusedStartReturnsADatabaseError(t *testing.T) {
	t.Parallel()
	broken := &store.Error{SQLState: "57014"}
	r := &v1.ModelResolution{Id: "refused", Failure: v1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_ELIGIBLE_RUNG}
	if err := (&Service{}).RefusedStart(t.Context(), nil, r, broken); err != broken {
		t.Errorf("The start errors with %v.", err)
	}
}
