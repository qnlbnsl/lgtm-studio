package usage

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestAccountUsageClearFencesProviderRefusals(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "usage_restriction_clear")
	id := accountID()
	slot := SlotID(f.machine, "codex")
	observed := time.Now().Add(-time.Minute).Truncate(time.Microsecond)
	reading := &linkv1.AccountUsageObserved{
		Harness: "codex", AccountId: id, ObservedAt: timestamppb.New(observed),
		OrdinaryUsageAllowed: proto.Bool(false), Complete: true,
		Limits: []*linkv1.AccountLimitReading{
			{Key: "meter", UsedBasisPoints: points(2000)},
			{Key: "full", UsedBasisPoints: points(9300)},
			{Key: "refused", Signal: linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED},
		},
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := resetAccount(ctx, tx, f.machine, "codex", id, true); err != nil {
			return err
		}
		return applyReading(ctx, tx, f.machine, reading)
	})
	read := func() Account {
		t.Helper()
		var account Account
		if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			got, found, err := ReadAccount(ctx, tx, f.machine, "codex")
			if err == nil && !found {
				t.Error("The bound account is missing.")
			}
			account = got
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return account
	}
	send := func(a Account, key string) (*webv1.ClearAccountUsageRestrictionResponse, error) {
		view := publicAccount(a)
		req := connect.NewRequest(&webv1.ClearAccountUsageRestrictionRequest{
			AccountRowId: slot, AccountId: view.GetAccountId(), ObservationRevision: view.GetObservationRevision(),
		})
		req.Header().Set(store.RequestKeyHeader, key)
		resp, err := f.service.ClearAccountUsageRestriction(t.Context(), req)
		if err != nil {
			return nil, err
		}
		return resp.Msg, nil
	}
	before := read()
	if !before.Blocks(time.Now(), "") {
		t.Fatal("The refusal fixture does not block an ordinary selection.")
	}
	receipt, err := send(before, "clear")
	if err != nil || !receipt.GetCleared() {
		t.Fatalf("Clear returned %v, %v.", receipt, err)
	}
	cleared := read()
	if cleared.Blocks(time.Now(), "") || !cleared.SignedIn || cleared.AccountID != id ||
		cleared.ObservedAt == nil || !cleared.ObservedAt.Equal(observed) || cleared.OrdinaryUsageAllowed != nil ||
		len(cleared.Limits) != 1 || cleared.Limits[0].Key != "meter" {
		t.Fatalf("Clear yielded %+v. Want the same signed-in account with its unblocked meter and no effective refusal.", cleared)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var storedDecision bool
		var storedWindows int
		err := tx.QueryRow(ctx, `SELECT ordinary_usage_allowed, (SELECT count(*) FROM usage_limits WHERE account_row = $1)
FROM usage_accounts WHERE id = $1`, slot).Scan(&storedDecision, &storedWindows)
		if err == nil && (storedDecision || storedWindows != 3) {
			t.Error("Clear discarded the stored provider evidence.")
		}
		return err
	})
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return markExhausted(ctx, tx, f.machine, "codex", id)
	})
	fresh := read()
	if !fresh.Denied || !fresh.Blocks(time.Now(), "") {
		t.Fatal("A new refusal did not block ordinary selection.")
	}
	replay, err := send(before, "clear")
	if err != nil || !proto.Equal(replay, receipt) || !read().Denied {
		t.Fatalf("The matching retry returned %v, %v, or cleared the new refusal.", replay, err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return markExhausted(ctx, tx, f.machine, "codex", id)
	})
	if _, err := send(fresh, "old-observation"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !read().Denied {
		t.Fatalf("A revision rendered before a repeated refusal returned %v or cleared that refusal.", err)
	}
	previous := read()
	replacement := accountID()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := resetAccount(ctx, tx, f.machine, "codex", replacement, true); err != nil {
			return err
		}
		return markExhausted(ctx, tx, f.machine, "codex", replacement)
	})
	if _, err := send(previous, "old-account"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !read().Denied {
		t.Fatalf("The rendered identity of the previous account returned %v or cleared its replacement.", err)
	}
}

func TestAccountUsageClearFencesWindowlessSignIn(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t, "usage_windowless_clear")
	signInID := newID(t)
	slot, id := SignInSlotID(signInID), windowlessAccountID(signInID)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		// The usage fixture holds the account tables. The sign-in identity is enough for this clear.
		if _, err := tx.Exec(ctx, "CREATE TABLE sign_ins (id text PRIMARY KEY)"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO sign_ins (id) VALUES ($1)", signInID); err != nil {
			return err
		}
		return ensureSignInSlot(ctx, tx, slot, "cursor", &id, false)
	})
	deny := func() {
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return setWindowlessQuota(ctx, tx, signInID, "cursor", true)
		})
	}
	read := func() Account {
		t.Helper()
		var account Account
		if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			rows, err := readAccounts(ctx, tx, "WHERE a.id = $1", slot)
			if err == nil {
				if len(rows) != 1 {
					t.Fatal("The sign-in's account is missing.")
				}
				account = rows[0]
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return account
	}
	clear := func(revision int64) error {
		return f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return clearRestriction(ctx, tx, slot, id, revision)
		})
	}

	deny()
	first := read()
	if !first.Denied || first.ObservedAt == nil {
		t.Fatal("The sign-in's first refusal did not record a timed restriction.")
	}
	deny()
	if err := clear(first.ObservationRevision); err != errClearTarget {
		t.Fatalf("A revision shown before the next quota refusal returned %v.", err)
	}
	latest := read()
	if latest.ObservedAt == nil || !latest.ObservedAt.Equal(*first.ObservedAt) || !latest.Denied {
		t.Fatal("The second refusal changed the first refusal's expiry or let the stale clear through.")
	}
	if err := clear(latest.ObservationRevision); err != nil {
		t.Fatal(err)
	}
	if cleared := read(); cleared.Denied || !cleared.SignedIn || cleared.AccountID != id {
		t.Fatalf("The sign-in's clear yielded %+v.", cleared)
	}
	deny()
	if !read().Denied {
		t.Fatal("A later quota refusal did not restore the sign-in's restriction.")
	}
}
