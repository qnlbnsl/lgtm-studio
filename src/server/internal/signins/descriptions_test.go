package signins

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
)

func TestSignInChangeRefreshesHarnessAndRetiresMachineUsage(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "signins_descriptions")
	machine := f.addMachine(t, "Studio", HarnessClaude)
	queue := &heldLink{}
	service := agents.NewService(f.store, nil, machines.NewRegistry(), queue, nil, nil, t.Context())
	service.SetSignIns(AgentHooks(nil))
	f.service.ConnectAgents(service)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO usage_accounts (id, machine_id, harness, account_id, signed_in) VALUES ($1, $2, $3, '', false)`,
			usage.SlotID(machine, HarnessClaude), machine, HarnessClaude); err != nil {
			return err
		}
		return service.ApplyHarnessesFound(ctx, tx, machine, &linkv1.HarnessesFound{
			Harnesses: []*linkv1.Harness{{Name: HarnessClaude, Version: new("1")}},
		})
	})
	first := f.add(t, HarnessClaude, "First", firstToken)
	var legacy bool
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM usage_accounts WHERE id = $1)", usage.SlotID(machine, HarnessClaude)).Scan(&legacy)
	})
	if legacy {
		t.Error("The signed-out usage row stayed after the sign-in covered the machine.")
	}
	if got := queue.commands[len(queue.commands)-1].GetDescribeHarness().GetSignInId(); got != first.GetId() {
		t.Errorf("Adding the first sign-in queued a description with %q, want %q.", got, first.GetId())
	}
	count := len(queue.commands)
	second := f.add(t, HarnessClaude, "Second", secondToken)
	if len(queue.commands) != count {
		t.Error("Adding a sign-in that did not change the preference queued a description.")
	}
	if _, err := f.service.SetMachinePreferred(t.Context(), request(f, &webv1.SetMachinePreferredRequest{
		SignInId: second.GetId(), RunnerId: machine, Preferred: true,
	})); err != nil {
		t.Fatal(err)
	}
	if got := queue.commands[len(queue.commands)-1].GetDescribeHarness().GetSignInId(); got != second.GetId() {
		t.Errorf("Changing the preferred sign-in queued a description with %q, want %q.", got, second.GetId())
	}
}

// A check that runs already may have read the harness before the owner signed in and asked for a
// scan. The requested scan gets a check of its own, and a passive one reuses the check that runs.
func TestRequestedScanDoesNotReuseAnEarlierDescription(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "signins_requested_scan")
	machine := f.addMachine(t, "Studio", HarnessClaude)
	queue := &heldLink{}
	service := agents.NewService(f.store, nil, machines.NewRegistry(), queue, nil, nil, t.Context())
	service.SetSignIns(AgentHooks(nil))
	command := func(action string, payload []byte) string {
		t.Helper()
		id, err := store.NewID()
		if err != nil {
			t.Fatal(err)
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
VALUES ($1, $2, $3, $4, now(), now() + interval '5 minutes')`, id, machine, action, payload)
			return err
		})
		return id
	}
	// describe stores the newest description as a command that runs.
	describe := func(install bool) {
		t.Helper()
		payload, err := proto.Marshal(&linkv1.Command{Action: &linkv1.Command_DescribeHarness{
			DescribeHarness: &linkv1.DescribeHarness{Harness: HarnessClaude, Install: install},
		}})
		if err != nil {
			t.Fatal(err)
		}
		id := command("describe_harness", payload)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE harness_choices SET describe_command_id = $2 WHERE machine_id = $1", machine, id)
			return err
		})
	}
	// found applies an inventory and returns how many descriptions it queued.
	found := func() int {
		t.Helper()
		before := len(queue.commands)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return service.ApplyHarnessesFound(ctx, tx, machine, &linkv1.HarnessesFound{
				Harnesses: []*linkv1.Harness{{Name: HarnessClaude, Version: new("1")}},
			})
		})
		return len(queue.commands) - before
	}
	if got := found(); got != 1 {
		t.Fatalf("The first inventory queued %d descriptions, want 1.", got)
	}
	describe(false)
	if got := found(); got != 0 {
		t.Errorf("A passive scan queued %d descriptions beside the one that runs, want 0.", got)
	}
	scan := command("scan_harnesses", []byte{})
	if got := found(); got != 1 {
		t.Errorf("A requested scan queued %d descriptions after an earlier one, want 1.", got)
	}
	describe(false)
	if got := found(); got != 0 {
		t.Errorf("The requested scan queued %d descriptions beside the one that followed it, want 0.", got)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE link_commands SET outcome = 'done', finished_at = now(), payload = NULL, dispatched = true, handoff_started = true, sent_stream_id = 'fixture' WHERE id = $1", scan)
		return err
	})
	describe(true)
	command("scan_harnesses", []byte{})
	if got := found(); got != 0 {
		t.Errorf("A requested scan queued %d descriptions beside an installation, want 0.", got)
	}
}

func TestCheckSignInDescriptionRecordsUsage(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "signins_check_usage")
	machine := f.addMachine(t, "Studio", HarnessClaude)
	signIn := f.add(t, HarnessClaude, "Personal", firstToken)
	commandID, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := proto.Marshal(&linkv1.Command{Action: &linkv1.Command_DescribeHarness{
		DescribeHarness: &linkv1.DescribeHarness{Harness: HarnessClaude, SignInId: new(signIn.GetId())},
	}})
	if err != nil {
		t.Fatal(err)
	}
	accountID := strings.Repeat("1", 64)
	report := describedReport(commandID, accountID)
	report.GetDescription().AccountUsage = &linkv1.AccountUsageObserved{
		Harness: HarnessClaude, AccountId: accountID, ObservedAt: timestamppb.Now(), OrdinaryUsageAllowed: new(false),
	}
	service := usage.NewService(f.store, nil, nil, t.Context())
	var account usage.Account
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
VALUES ($1, $2, 'describe_harness', $3, now(), now() + interval '5 minutes')`, commandID, machine, payload); err != nil {
			return err
		}
		if err := service.ApplyHarnessDescribed(ctx, tx, machine, report); err != nil {
			return err
		}
		var err error
		account, _, _, err = usage.ReadSignInAccount(ctx, tx, machine, signIn.GetId())
		return err
	})
	if account.AccountID != accountID || account.OrdinaryUsageAllowed == nil || *account.OrdinaryUsageAllowed {
		t.Errorf("Check sign-in did not store the reported account and its usage decision: %v.", account)
	}
}

func TestNamedProfileAfterTokenReplacement(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "named_profile_rotation")
	machine := f.addMachine(t, "Studio", HarnessClaude)
	id := f.add(t, HarnessClaude, "Personal", firstToken).GetId()
	agentService := agents.NewService(f.store, nil, machines.NewRegistry(), &heldLink{}, nil, nil, t.Context())
	agentService.SetSignIns(AgentHooks(nil))
	usageService := usage.NewService(f.store, nil, nil, t.Context())
	payload, err := proto.Marshal(&linkv1.Command{Action: &linkv1.Command_DescribeHarness{
		DescribeHarness: &linkv1.DescribeHarness{Harness: HarnessClaude, SignInId: &id},
	}})
	if err != nil {
		t.Fatal(err)
	}
	queue := func() string {
		t.Helper()
		key, err := store.NewID()
		if err != nil {
			t.Fatal(err)
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO link_commands (id,machine_id,action,payload,created_at,expires_at)
				VALUES ($1,$2,'describe_harness',$3,clock_timestamp(),now()+interval '5 minutes')`, key, machine, payload)
			return err
		})
		return key
	}
	reply := func(key, model, account string) {
		t.Helper()
		report := describedReport(key, account)
		report.GetDescription().AdapterVersion = "fixture"
		report.GetDescription().Modes = []*linkv1.HarnessOption{{Id: "auto", Label: "Auto"}}
		report.GetDescription().Models = []*linkv1.HarnessModel{{Id: model, Label: model}}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if err := usageService.ApplyHarnessDescribed(ctx, tx, machine, report); err != nil {
				return err
			}
			return agentService.ApplyHarnessDescribed(ctx, tx, machine, report)
		})
	}
	old := queue()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE sign_ins SET revision=revision+1,secret_changed_at=clock_timestamp() WHERE id=$1", id)
		return err
	})
	current := strings.Repeat("2", 64)
	reply(queue(), "claude-sonnet-5-5", current)
	reply(old, "claude-opus-5-5", strings.Repeat("1", 64))
	var data []byte
	var account usage.Account
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var err error
		account, _, _, err = usage.ReadSignInAccount(ctx, tx, machine, id)
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT harness_description FROM sign_in_machines WHERE machine_id=$1 AND sign_in_id=$2", machine, id).Scan(&data)
	})
	var profile webv1.HarnessDescription
	if proto.Unmarshal(data, &profile) != nil || len(profile.Models) != 1 || profile.Models[0].Id != "claude-sonnet-5-5" || account.AccountID != current {
		t.Fatal("the new credential did not keep its own inventory and usage account")
	}
}

func TestAntigravityChecksKeepChoicesByAccountAndMachine(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "antigravity_descriptions")
	machine := f.addMachine(t, "Studio", HarnessAntigravity)
	otherMachine := f.addMachine(t, "Laptop", HarnessAntigravity)
	first := f.add(t, HarnessAntigravity, "Personal", "")
	second := f.add(t, HarnessAntigravity, "Business", "")
	agentService := agents.NewService(f.store, nil, machines.NewRegistry(), &heldLink{}, nil, nil, t.Context())
	agentService.SetSignIns(AgentHooks(nil))

	check := func(machine, id, model string) {
		t.Helper()
		commandID, err := store.NewID()
		if err != nil {
			t.Fatal(err)
		}
		payload, err := proto.Marshal(&linkv1.Command{Action: &linkv1.Command_DescribeHarness{
			DescribeHarness: &linkv1.DescribeHarness{Harness: HarnessAntigravity, SignInId: &id},
		}})
		if err != nil {
			t.Fatal(err)
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
VALUES ($1, $2, 'describe_harness', $3, now(), now() + interval '5 minutes')`, commandID, machine, payload); err != nil {
				return err
			}
			return agentService.ApplyHarnessDescribed(ctx, tx, machine, &linkv1.HarnessDescribed{
				CommandId: commandID, Harness: HarnessAntigravity,
				Result: &linkv1.HarnessDescribed_Description{Description: &linkv1.HarnessDescription{
					AdapterVersion: "1.5.23", SignedIn: true,
					Modes: []*linkv1.HarnessOption{{Id: "accept-edits", Label: "Accept edits"}},
					Models: []*linkv1.HarnessModel{{Id: model, Label: model,
						Efforts: []*linkv1.HarnessOption{{Id: "high", Label: "High"}}}},
				}},
			})
		})
	}
	check(machine, first.GetId(), "gemini-4-hydrogen")
	check(machine, second.GetId(), "business-model")
	check(otherMachine, first.GetId(), "other-machine-model")

	for _, tc := range []struct{ machine, id, model string }{
		{machine, first.GetId(), "gemini-4-hydrogen"},
		{machine, second.GetId(), "business-model"},
		{otherMachine, first.GetId(), "other-machine-model"},
	} {
		var data []byte
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, `SELECT harness_description FROM sign_in_machines
WHERE sign_in_id = $1 AND machine_id = $2 AND state = 'works'`, tc.id, tc.machine).Scan(&data)
		})
		var description webv1.HarnessDescription
		if err := proto.Unmarshal(data, &description); err != nil {
			t.Fatal(err)
		}
		models := description.GetModels()
		if len(models) != 1 || models[0].GetId() != tc.model || len(models[0].GetEfforts()) != 1 ||
			models[0].GetEfforts()[0].GetId() != "high" {
			t.Errorf("The account's checked choice did not preserve %q at High.", tc.model)
		}
	}
}

func TestNativeProfileDoesNotRefuseAVerifiedRegistryAccount(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "signins_native_profile")
	machine := f.addMachine(t, "Studio", HarnessClaude)
	service := agents.NewService(f.store, nil, machines.NewRegistry(), &heldLink{}, nil, nil, t.Context())
	service.SetSignIns(AgentHooks(nil))

	for _, tc := range []struct{ name, registry, want string }{
		{"Registry", "claude-acp", "works"},
		{"Native", "", "refused"},
	} {
		id := f.add(t, HarnessClaude, tc.name, firstToken).GetId()
		command, err := store.NewID()
		if err != nil {
			t.Fatal(err)
		}
		var state string
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE sign_ins SET registry_id=$2 WHERE id=$1", id, tc.registry); err != nil {
				return err
			}
			if err := RecordOutcome(ctx, tx, machine, id, true, nil); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO harness_choices (id, machine_id, harness, present, describe_command_id, sign_in_id)
VALUES ($1, $2, 'claude', true, $1, $3)
ON CONFLICT (machine_id, harness) DO UPDATE SET describe_command_id=$1, sign_in_id=$3`, command, machine, id); err != nil {
				return err
			}
			if err := service.ApplyHarnessDescribed(ctx, tx, machine, &linkv1.HarnessDescribed{
				CommandId: command, Harness: HarnessClaude,
				Result: &linkv1.HarnessDescribed_Failure{Failure: linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT},
			}); err != nil {
				return err
			}
			return tx.QueryRow(ctx, "SELECT state FROM sign_in_machines WHERE machine_id=$1 AND sign_in_id=$2", machine, id).Scan(&state)
		})
		if state != tc.want {
			t.Errorf("%s account after signed-out profile discovery: got %q, want %q", tc.name, state, tc.want)
		}
	}
}

// The link observes usage before it applies the profile to the sign-in.
// Both consumers must reject a late check, even when it names the same account.
func TestRegistryUsageRequiresCurrentDelivery(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "registry_usage")
	machine := f.addMachine(t, "Studio", HarnessClaude)
	id := f.add(t, HarnessClaude, "Personal", firstToken).GetId()
	svc := usage.NewService(f.store, nil, nil, t.Context())
	agentService := agents.NewService(f.store, nil, machines.NewRegistry(), &heldLink{}, nil, nil, t.Context())
	agentService.SetSignIns(AgentHooks(nil))
	command := func(revision uint64) string {
		cmd := describe(HarnessClaude, id)
		cmd.GetDescribeHarness().AccountRevision = revision
		return f.enqueue(t, machine, cmd, "describe_harness")
	}
	old, current := command(1), command(2)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE sign_ins SET registry_id='claude-acp',sync_session=true,document_revision=2 WHERE id=$1", id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,session_revision,registry_check_id)
			VALUES ($1,'claude',$2,'works',2,$3)`, id, machine, current)
		return err
	})
	apply := func(report *linkv1.HarnessDescribed) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if err := svc.ApplyHarnessDescribed(ctx, tx, machine, report); err != nil {
				return err
			}
			return agentService.ApplyHarnessDescribed(ctx, tx, machine, report)
		})
	}
	account := strings.Repeat("1", 64)
	profile := describedReport(current, account)
	profile.GetDescription().AdapterVersion = "fixture"
	profile.GetDescription().Modes = []*linkv1.HarnessOption{{Id: "auto", Label: "Auto"}}
	apply(profile)
	observe := func(revision uint64, allowed bool) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return svc.ApplyAccountUsageObserved(ctx, tx, machine, &linkv1.Event{
				Report: &linkv1.Event_AccountUsageObserved{AccountUsageObserved: &linkv1.AccountUsageObserved{
					Harness: HarnessClaude, AccountId: account, SignInId: &id, CredentialRevision: revision,
					OrdinaryUsageAllowed: &allowed, ObservedAt: timestamppb.Now(),
				}},
			})
		})
	}
	observe(2, true)
	observe(1, false)
	observe(0, false)
	observe(3, false)
	apply(describedReport(old, strings.Repeat("2", 64)))
	apply(&linkv1.HarnessDescribed{CommandId: old, Harness: HarnessClaude, Result: &linkv1.HarnessDescribed_Failure{Failure: linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT}})
	if !f.machineState(t, id, machine).GetDescription().GetSignedIn() {
		t.Fatal("A stale profile changed the current sign-in")
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		record, bound, found, err := usage.ReadSignInAccount(ctx, tx, machine, id)
		if err != nil {
			return err
		}
		if !found || bound != account || record.OrdinaryUsageAllowed == nil || !*record.OrdinaryUsageAllowed {
			t.Fatal("A stale report changed the account binding or its usage decision")
		}
		return nil
	})
}
