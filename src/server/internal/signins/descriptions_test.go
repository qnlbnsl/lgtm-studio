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
		SignInId: second.GetId(), ClientId: machine, Preferred: true,
	})); err != nil {
		t.Fatal(err)
	}
	if got := queue.commands[len(queue.commands)-1].GetDescribeHarness().GetSignInId(); got != second.GetId() {
		t.Errorf("Changing the preferred sign-in queued a description with %q, want %q.", got, second.GetId())
	}
}

func TestCheckSignInDescriptionRecordsUsage(t *testing.T) {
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
