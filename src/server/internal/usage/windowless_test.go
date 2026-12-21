package usage

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestWindowlessQuotaClearsAfterSuccessAndExpiry(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "usage_windowless_quota")
	signInID := newID(t)
	id, binding := SignInSlotID(signInID), windowlessAccountID(signInID)
	alpha := f.seedAgent(t, "codex", "Alpha")
	beta := f.seedAgent(t, "codex", "Beta")
	gamma := f.seedAgent(t, "codex", "Gamma")
	subscription := f.seedAgent(t, "claude", "Subscription")
	ordinaryAccount := accountID()
	f.describe(t, "claude", &linkv1.HarnessDescription{AdapterVersion: "1", SignedIn: true, AccountId: &ordinaryAccount})
	f.bind(t, subscription, "claude")
	f.endTurn(t, subscription, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := bindSignInAccount(ctx, tx, signInID, f.machine, "codex", &binding); err != nil {
			return err
		}
		for _, a := range []ledgerAgent{alpha, beta, gamma} {
			if _, err := tx.Exec(ctx, `UPDATE agents SET sign_in_id = $2, sign_in_revision = 1 WHERE id = $1`, a.agent, signInID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO usage_starts (start_id, agent_id, machine_id, harness, account_id)
VALUES ($1, $2, $3, 'codex', $4)`, a.start, a.agent, f.machine, binding); err != nil {
				return err
			}
		}
		return nil
	})
	read := func() (denied bool, position int64) {
		t.Helper()
		err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, `SELECT denied, (SELECT max(position) FROM feed WHERE topic = $2 AND key IN ($1, $3) AND change = 'saved')
FROM usage_accounts WHERE id = $1`, id, accountTopic, accountRefreshKey).Scan(&denied, &position)
		})
		if err != nil {
			t.Fatal(err)
		}
		return denied, position
	}
	f.endTurn(t, alpha, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
	denied, first := read()
	if !denied {
		t.Fatal("A quota refusal did not deny the sign-in.")
	}
	f.endTurn(t, beta, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	denied, recovered := read()
	if denied || recovered <= first {
		t.Error("A successful turn did not clear the denial and publish the change.")
	}
	f.endTurn(t, gamma, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
	f.endTurn(t, beta, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	denied, second := read()
	if !denied {
		t.Error("A replay of an old success cleared a newer quota denial.")
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE usage_accounts SET observed_at = clock_timestamp() - interval '61 minutes'
WHERE id IN ($1, $2)`, id, SlotID(f.machine, "claude")); err != nil {
			return err
		}
		return expireWindowlessQuota(ctx, tx)
	})
	denied, expired := read()
	if denied || expired <= second {
		t.Error("The expiry sweep did not clear the stored denial and publish the change.")
	}
	if !f.account(t, "claude").Denied {
		t.Error("The windowless quota sweep cleared a subscription denial.")
	}
}
