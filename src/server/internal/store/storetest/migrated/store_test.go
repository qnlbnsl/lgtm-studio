package migrated

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestNewMigratedStore(t *testing.T) {
	t.Parallel()
	maintenanceURL := os.Getenv("LGTM_TEST_POSTGRES")
	if maintenanceURL == "" {
		t.Skip("LGTM_TEST_POSTGRES is not set; run through deploy/test/with-postgres.sh")
	}
	part := store.Migrations{Part: "widgets", Files: fstest.MapFS{
		"0001_widgets.sql": &fstest.MapFile{Data: []byte("CREATE TABLE widgets (id integer PRIMARY KEY);")},
	}}

	var databaseName string
	// The inner test ends first, so its cleanups have run when the outer test looks again.
	t.Run("use", func(t *testing.T) {
		// Serial. The parent checks the database after this cleanup runs.
		s := NewStore(t, "migrated_fixture", part)
		if s == nil {
			t.Fatal("NewStore returned no store")
		}
		var hasTable bool
		var ledger int
		err := s.Read(context.Background(), func(ctx context.Context, tx *store.ReadTx) error {
			if err := tx.QueryRow(ctx, "SELECT current_database()").Scan(&databaseName); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, "SELECT to_regclass('widgets') IS NOT NULL").Scan(&hasTable); err != nil {
				return err
			}
			return tx.QueryRow(ctx, "SELECT version FROM schema_migrations WHERE part = 'widgets'").Scan(&ledger)
		})
		if err != nil {
			t.Fatalf("reading the migrated store failed: %v", err)
		}
		if !hasTable || ledger != 1 {
			t.Fatalf("part table present = %v, ledger version = %d, want true and 1", hasTable, ledger)
		}
	})

	if databaseName == "" {
		t.Fatal("the database name was not observed")
	}
	cfg, err := pgx.ParseConfig(maintenanceURL)
	if err != nil {
		t.Fatalf("the maintenance connection setting is not valid: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("the maintenance database is not reachable: %v", err)
	}
	defer conn.Close(context.Background())
	var exists bool
	if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)", databaseName).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatalf("database %q still exists after the test finished", databaseName)
	}
}

// A change of the store's own migrations changes the schema too, so the key covers them.
func TestKeyCoversTheStoresOwnMigrations(t *testing.T) {
	t.Parallel()
	key, err := Key()
	if err != nil {
		t.Fatal(err)
	}
	nothing := sha256.Sum256(nil)
	if key == hex.EncodeToString(nothing[:])[:32] {
		t.Fatal("the key without other parts names no contents, want the store's own migrations in it")
	}
}

// Two processes hold two Template values. Equal migrations lead both to one database at the server.
func TestTemplatesOfEqualMigrationsShareOneDatabase(t *testing.T) {
	t.Parallel()
	storetest.SkipWithoutDatabase(t)
	table := "gadgets_" + strings.ToLower(rand.Text())
	part := func(sql string) store.Migrations {
		return store.Migrations{Part: "gadgets", Files: fstest.MapFS{"0001_gadgets.sql": &fstest.MapFile{Data: []byte(sql)}}}
	}
	create := "CREATE TABLE " + table + " (id integer PRIMARY KEY);"
	key, err := Key(part(create))
	if err != nil {
		t.Fatal(err)
	}
	changed, err := Key(part(create + " -- changed"))
	if err != nil || changed == key {
		t.Fatalf("changed migrations have the key %q and the error %v, want another key than %q", changed, err, key)
	}

	maintenance, err := pgx.Connect(t.Context(), os.Getenv("LGTM_TEST_POSTGRES"))
	if err != nil {
		t.Fatal(err)
	}
	defer maintenance.Close(context.Background())
	name := "lgtm_template_" + key
	// A process that ended during the preparation left a database without the tables.
	if _, err := maintenance.Exec(t.Context(), "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn, err := pgx.Connect(context.Background(), os.Getenv("LGTM_TEST_POSTGRES"))
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
			t.Error(err)
		}
	})

	var prepared atomic.Int32
	t.Run("copies", func(t *testing.T) {
		for range 4 {
			template := Template(part(create))
			prepare := template.Prepare
			template.Prepare = func(ctx context.Context, config *pgxpool.Config) error {
				prepared.Add(1)
				return prepare(ctx, config)
			}
			t.Run("process", func(t *testing.T) {
				t.Parallel()
				conn, err := pgx.ConnectConfig(t.Context(), template.NewDatabase(t).ConnConfig)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close(context.Background())
				if _, err := conn.Exec(t.Context(), "INSERT INTO "+table+" VALUES (1)"); err != nil {
					t.Fatalf("the copy has no table of its own: %v", err)
				}
			})
		}
	})
	if n := prepared.Load(); n != 1 {
		t.Fatalf("the template was prepared %d times, want 1", n)
	}
}

func TestKeyIgnoresTheOrderOfTheParts(t *testing.T) {
	t.Parallel()
	part := func(name string) store.Migrations {
		return store.Migrations{Part: name, Files: fstest.MapFS{"0001_" + name + ".sql": &fstest.MapFile{Data: []byte("CREATE TABLE " + name + " (id text);")}}}
	}
	first, err := Key(part("gadgets"), part("widgets"))
	if err != nil {
		t.Fatal(err)
	}
	if second, err := Key(part("widgets"), part("gadgets")); err != nil || second != first {
		t.Fatalf("the parts in another order have the key %q and the error %v, want %q", second, err, first)
	}
}
