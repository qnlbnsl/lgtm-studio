package usage

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestWindowlessHarnessSubscriptionRecovers(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "usage_windowless_harnesses")
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE sign_ins (id text PRIMARY KEY, harness text, kind text, enabled boolean DEFAULT true,
			registry_id text DEFAULT '', document_revision bigint DEFAULT 0);
			CREATE TABLE sign_in_machines (sign_in_id text, machine_id text, session_revision bigint, state text)`)
		return err
	})
	for _, harness := range []string{"antigravity", "cursor"} {
		t.Run(harness, func(t *testing.T) {
			// Serial. The cases share the usage fixture and its records.
			signInID := newID(t)
			first := f.seedAgent(t, harness, "First")
			second := f.seedAgent(t, harness, "Second")
			third := f.seedAgent(t, harness, "Third")
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, "INSERT INTO sign_ins (id,harness,kind) VALUES ($1, $2, 'subscription')", signInID, harness); err != nil {
					return err
				}
				for _, a := range []ledgerAgent{first, second, third} {
					if _, err := tx.Exec(ctx, "UPDATE agents SET sign_in_id = $2, sign_in_revision = 1 WHERE id = $1", a.agent, signInID); err != nil {
						return err
					}
					start := &linkv1.StartAgent{AgentId: a.agent, Harness: harness, SignInId: &signInID}
					if err := f.service.AgentStartEnqueued(ctx, tx, f.machine, a.start, start); err != nil {
						return err
					}
				}
				return nil
			})
			check := func(wantDenied bool) {
				t.Helper()
				err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
					account, id, found, err := ReadSignInAccount(ctx, tx, f.machine, signInID)
					if err == nil && (!found || id != "" || len(account.Limits) != 0 || account.Blocks(time.Now(), "") != wantDenied) {
						t.Errorf("The shared account was found=%t, has binding=%t, has %d windows and denied=%t. Want unknown windows and denied=%t.",
							found, id != "", len(account.Limits), account.Denied, wantDenied)
					}
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if harness == "antigravity" {
				report := func(machine string, window *uint32) {
					t.Helper()
					f.write(t, func(ctx context.Context, tx *store.Tx) error {
						return f.service.ApplyAccountUsageObserved(ctx, tx, machine, &linkv1.Event{
							Report: &linkv1.Event_AccountUsageObserved{AccountUsageObserved: &linkv1.AccountUsageObserved{
								Harness: harness, SignInId: &signInID, AccountId: windowlessAccountID(signInID),
								ObservedAt: timestamppb.Now(), Limits: []*linkv1.AccountLimitReading{{
									Key: "quota", Signal: linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED, WindowMinutes: window,
								}},
							}},
						})
					})
				}
				report("unbound", nil)
				report(f.machine, new(uint32(5)))
				check(false)
				report(f.machine, nil)
				check(true)
			}
			f.endTurn(t, first, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
			check(true)
			f.endTurn(t, second, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			check(false)
			f.endTurn(t, third, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
			check(true)
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "UPDATE usage_accounts SET observed_at = clock_timestamp() - interval '1 hour' WHERE id = $1", SignInSlotID(signInID))
				return err
			})
			check(false)
		})
	}
}
