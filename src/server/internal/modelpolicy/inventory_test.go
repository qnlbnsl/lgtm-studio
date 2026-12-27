package modelpolicy_test

import (
	"context"
	"testing"
	"time"

	. "github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/signins"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
	"google.golang.org/protobuf/proto"
)

func TestInventoryBindsAccountsModelsAndAvailability(t *testing.T) {
	t.Parallel()
	db := migrated.NewStore(t, "model_inventory", projects.Migrations(), settings.Migrations(), harnesssettings.Migrations(), agents.Migrations(), machines.Migrations(), signins.Migrations(), usage.Migrations(), Migrations())
	const machine = "019b0000-0000-7000-8000-000000000001"
	const first = "019b0000-0000-7000-8000-000000000002"
	const second = "019b0000-0000-7000-8000-000000000003"
	description := func(model string) *v1.HarnessDescription {
		return &v1.HarnessDescription{SignedIn: true, Models: []*v1.HarnessModel{{Id: model, CanonicalModel: proto.String(model), Efforts: []*v1.HarnessOption{{Id: "high"}, {Id: "medium"}}, LaunchTiers: []v1.ModelLaunchTier{v1.ModelLaunchTier_MODEL_LAUNCH_TIER_STANDARD}}}}
	}
	choice, _ := proto.Marshal(&v1.HarnessChoice{RunnerId: machine, Harness: "codex", SignInId: proto.String(first), Result: &v1.HarnessChoice_Description{Description: description("gpt-6.1-sol")}})
	a, _ := proto.Marshal(description("gpt-6.1-sol"))
	b, _ := proto.Marshal(description("gpt-6-luna"))
	write := func(fn func(context.Context, *store.Tx) error) {
		t.Helper()
		if e := db.Write(t.Context(), fn); e != nil {
			t.Fatal(e)
		}
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO machines(id,public_key,host_name,name,approval,state_revision,token_id) VALUES($1,decode(repeat('00',32),'hex'),'Machine','Machine','approved',1,'token')`, machine)
		if e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `INSERT INTO harness_choices(id,machine_id,harness,present,result) VALUES('choice',$1,'codex',true,$2)`, machine, choice)
		if e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `INSERT INTO sign_ins(id,harness,name,position,has_token,revision,added_at,secret_changed_at) VALUES($1,'codex','First',0,true,1,now(),now()),($2,'codex','Second',1,true,1,now(),now())`, first, second)
		if e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,preferred,harness_description) VALUES($1,'codex',$3,'works',true,$4),($2,'codex',$3,'works',false,$5)`, first, second, machine, a, b)
		return e
	})
	s := New(Options{Store: db, Online: func(string) bool { return true }, ReadUsage: func(_ context.Context, _ Querier, actualMachine, harness, signIn string) (UsageState, bool, error) {
		if actualMachine != machine || harness != "codex" {
			t.Fatal("The quota lookup lost its actual machine or harness.")
		}
		return UsageState{Revision: 7, Blocks: func(_ time.Time, model string) bool {
			return signIn == first && model == "gpt-6.1-sol"
		}}, true, nil
	}})
	read := func() Inventory {
		t.Helper()
		var inv Inventory
		e := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			var e error
			inv, e = s.InventorySnapshot(ctx, tx)
			return e
		})
		if e != nil {
			t.Fatal(e)
		}
		return inv
	}
	inv := read()
	if len(inv.Placements) != 2 || inv.Placements[0].SignInID != first || inv.Placements[1].Models[0].ModelID != "gpt-6-luna" {
		t.Fatal("Accounts borrowed another account's inventory")
	}
	if len(inv.Placements[0].ExhaustedModels) != 1 || len(inv.Placements[1].ExhaustedModels) != 0 || inv.Placements[0].QuotaExhausted {
		t.Fatal("A model-specific quota crossed account or account-wide eligibility boundaries.")
	}
	// Refreshing a shared login changes its portable document independently of its original secret.
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE sign_ins SET registry_id='codex-acp', sync_session=true, document_revision=2 WHERE id=$1`, first)
		return err
	})
	inv = read()
	if got := inv.Placements[0].CredentialRevision; got != 2 {
		t.Fatalf("The synced account will deliver revision 2, but the launch selected %d", got)
	}
	if got := inv.Placements[1].CredentialRevision; got != 1 {
		t.Fatalf("The other account's credential revision changed to %d", got)
	}
	if p := inv.Placements[0]; p.SignedIn || len(p.Models) != 0 {
		t.Fatal("The new document inherited the previous login and model list")
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE sign_in_machines SET state='not_checked', session_revision=2 WHERE sign_in_id=$1", first)
		return err
	})
	if p := read().Placements[0]; p.SignedIn || len(p.Models) != 0 {
		t.Fatal("Delivery alone made the account available for assignment")
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE sign_in_machines SET state='works' WHERE sign_in_id=$1", first)
		return err
	})
	if p := read().Placements[0]; !p.SignedIn || !p.Cut || len(p.Models) != 0 {
		t.Fatal("A verified account borrowed a stale profile or the machine's default description")
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE sign_in_machines SET description_revision=2 WHERE sign_in_id=$1", first)
		return err
	})
	if p := read().Placements[0]; !p.SignedIn || !p.EligibleMachine || len(p.Models) != 1 || p.Models[0].ModelID != "gpt-6.1-sol" {
		t.Fatal("The verified profile failed to restore the current models")
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE machines SET runs_agents=false,runs_tests=true WHERE id=$1", machine)
		return err
	})
	if inv := read(); len(inv.SignedInHarnesses) != 0 || inv.Placements[0].EligibleMachine {
		t.Fatal("A dedicated test runner still advertised an available harness")
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE machines SET runs_agents=true WHERE id=$1", machine)
		return err
	})
	write(func(ctx context.Context, tx *store.Tx) error {
		_, e := tx.Exec(ctx, `UPDATE sign_in_machines SET harness_description=NULL WHERE sign_in_id=$1`, second)
		return e
	})
	inv = read()
	if len(inv.Placements[1].Models) != 0 || !inv.Placements[1].Cut {
		t.Fatal("Missing account inventory borrowed the preferred account's models")
	}

	// A Codex device login renews only the session on this machine.
	const device = "019b0000-0000-7000-8000-000000000004"
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO sign_ins(id,harness,name,position,revision,added_at,secret_changed_at)
			VALUES($1,'codex','Device',2,1,now(),now())`, device)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,state,has_session,session_revision,harness_description)
			VALUES($1,'codex',$2,'works',true,1,$3)`, device, machine, b)
		return err
	})
	before := read()
	if len(before.Placements) != 3 || before.Placements[2].SignInID != device || before.Placements[2].CredentialRevision != 1 {
		t.Fatal("The initial Codex device session was not available at revision 1")
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE sign_in_machines SET session_revision=session_revision+1
			WHERE sign_in_id=$1 AND machine_id=$2`, device, machine)
		return err
	})
	after := read()
	if len(after.Placements) != 3 || after.Placements[2].SignInID != device || after.Placements[2].CredentialRevision != 2 || !after.Placements[2].SignedIn {
		t.Fatal("The next Codex launch did not select the renewed machine session at revision 2")
	}
	if after.Revision == before.Revision {
		t.Fatal("Renewing the Codex session left the inventory revision unchanged")
	}

	write(func(ctx context.Context, tx *store.Tx) error {
		_, e := tx.Exec(ctx, `UPDATE sign_ins SET enabled=false`)
		return e
	})
	if inv = read(); len(inv.Placements) != 0 || len(inv.SignedInHarnesses) != 0 {
		t.Fatal("Disabled server credentials escaped as a local sign-in")
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		_, e := tx.Exec(ctx, `DELETE FROM sign_ins`)
		if e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `UPDATE harness_choices SET result=$1`, func() []byte {
			b, _ := proto.Marshal(&v1.HarnessChoice{RunnerId: machine, Harness: "codex", Result: &v1.HarnessChoice_Description{Description: description("gpt-6.1-sol")}})
			return b
		}())
		return e
	})
	inv = read()
	if len(inv.Placements) != 1 || inv.Placements[0].CredentialRevision == 0 {
		t.Fatal("Working local sign-in was not explicit")
	}
	req := md.Request{Key: md.Key{Kind: md.ProjectLead, Area: md.None, Complexity: md.ComplexityNone}, ServiceID: "service", RunMode: "acp", Inventory: inv.Placements}
	list, e := selection.ShippedModelList()
	if e != nil {
		t.Fatal(e)
	}
	result, e := list.Resolve(req)
	if e != nil || result.Selection == nil {
		t.Fatalf("Local inventory cannot resolve: %v", e)
	}
}
