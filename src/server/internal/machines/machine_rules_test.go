package machines_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestNameLookAlikesAreOneName checks that a name written with a combining accent and the same
// name written with a precomposed letter are one name, so that two machines cannot hold both.
func TestNameLookAlikesAreOneName(t *testing.T) {
	t.Parallel()
	const precomposed, combining = "Café", "Café"
	for _, in := range []string{precomposed, combining} {
		if got, err := machines.NormalizeName(in); err != nil || got != precomposed {
			t.Errorf("NormalizeName(%q) = %q, %v, want %q", in, got, err, precomposed)
		}
	}

	e := newRegEnv(t)
	m1 := e.create(t, 1, "box", false)
	m2 := e.create(t, 2, "crate", false)
	approve := func(id, name string) error {
		normal, err := machines.NormalizeName(name)
		if err != nil {
			return err
		}
		return e.write(t, func(ctx context.Context, tx *store.Tx) error {
			return e.reg.SetApproved(ctx, tx, id, normal)
		})
	}
	if err := approve(m1.ID, precomposed); err != nil {
		t.Fatalf("approving the first machine failed: %v", err)
	}
	if err := approve(m2.ID, combining); !errors.Is(err, machines.ErrNameTaken) {
		t.Errorf("approving the look-alike name returned %v, want ErrNameTaken", err)
	}
}

// TestSchemaHoldsTheMachineRules checks that the database itself refuses a row that breaks one of
// three rules that the code keeps: one machine per join token, a name on every approved machine,
// and the three columns of a used token set together.
func TestSchemaHoldsTheMachineRules(t *testing.T) {
	t.Parallel()
	e := newRegEnv(t)
	m := e.create(t, 1, "box", false)
	exec := func(statement string, args ...any) error {
		_, err := e.obs.Exec(t.Context(), statement, args...)
		return err
	}
	requireState := func(what string, err error, state string) {
		t.Helper()
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != state {
			t.Errorf("%s returned %v, want the SQL state %s", what, err, state)
		}
	}

	requireState("a second machine on the same token", exec(`
INSERT INTO machines (id, public_key, host_name, approval, state_revision, token_id)
VALUES ('01930000-0000-7000-8000-000000000001', $1, 'crate', 'waiting', 1, $2)`,
		make([]byte, 32), m.TokenID), "23505")

	requireState("an approved machine without a name", exec(`
UPDATE machines SET approval = 'approved', approved_at = clock_timestamp() WHERE id = $1`, m.ID), "23514")

	if err := exec(`
INSERT INTO runner_join_tokens (id, secret_sha256, created_at, expires_at)
VALUES ('rule-token', $1, clock_timestamp(), clock_timestamp() + interval '15 minutes')`, make([]byte, 32)); err != nil {
		t.Fatalf("making a token failed: %v", err)
	}
	for what, statement := range map[string]string{
		"a use time alone":           `UPDATE runner_join_tokens SET used_at = clock_timestamp() WHERE id = 'rule-token'`,
		"a used key alone":           `UPDATE runner_join_tokens SET used_key = decode(repeat('01', 32), 'hex') WHERE id = 'rule-token'`,
		"a machine alone":            `UPDATE runner_join_tokens SET used_by = 'machine' WHERE id = 'rule-token'`,
		"a use time without machine": `UPDATE runner_join_tokens SET used_at = clock_timestamp(), used_key = decode(repeat('01', 32), 'hex') WHERE id = 'rule-token'`,
	} {
		requireState(what, exec(statement), "23514")
	}
	if err := exec(`
UPDATE runner_join_tokens SET used_at = clock_timestamp(), used_key = decode(repeat('01', 32), 'hex'), used_by = 'machine'
WHERE id = 'rule-token'`); err != nil {
		t.Errorf("setting the three columns together failed: %v", err)
	}
}
