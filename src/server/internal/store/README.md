# How the Go server stores local state

On 2026-12-12, the owner chose SQLite for the desktop installation.
The [deployment modes](../../../../docs/modes.md) describe where the server runs and how many runners connect.
In both local modes, the desktop server can keep its SQLite database when another runner joins.
Only the server computer opens that file.
A dedicated server uses PostgreSQL with one or many runners, whether the server runs locally or remotely.

## How the server opens a database

The runtime passes a private directory and an absolute file name to `OpenSQLite`.
The store creates a new file with owner permissions.
The file name cannot supply driver options.
The server acquires `AcquireServerInstance` before applying migrations.
The operating system holds the exclusive lock on a separate file beside the database.
A second server must wait for the first to release that lock.
A local token command can open a second handle without starting another server.

The store enables foreign keys and write-ahead logging.
The writer uses full synchronization and starts an immediate transaction before the callback can read a record.
This serializes competing claims across handles.
Readers use separate read-only connections.
PostgreSQL keeps its connection pools, advisory locks and row locks.
A server holds its PostgreSQL instance lock on a connection of its own and checks it every second.
If an answer takes longer than five seconds, the writes stop.
A commit that is on its way at that moment is canceled, and its outcome is unknown.
The late answer does not start the writes again, because the lock may have been lost after PostgreSQL sent it.
The writes start again when a later check on the same connection is answered within five seconds.
Reads continue meanwhile.
After one minute without an answer, or when the connection breaks, the server ends.

## How changes survive a restart

A write saves its records, receipt and feed positions in the same transaction.
SQLite allocates positions from an automatically increasing integer key.
A rollback removes the entire write.
A committed change wakes every follower on that store.
Each follower also checks the database every two seconds.
This covers changes from other handles and missed notifications.
After a restart, a new subscription takes its snapshot and position from the same read transaction.
A subscription that falls behind the retained history must reopen.

For a consistent database snapshot, the migration test runs `VACUUM INTO` and reopens the resulting file.
Copying only the main file while the server runs can omit committed changes still in the log.
A database snapshot excludes the separately protected identity and account secrets.
It cannot transfer an installation to another computer by itself.

## How to change a query or migration

The services still supply PostgreSQL queries.
The local adapter translates the Structured Query Language (SQL) expressions used by those services.
It binds the original values separately by position.
The adapter supports the server's query patterns.
It does not implement the entire PostgreSQL dialect.

Each directory in `sqlite_schema` holds the local schema for one part.
Its first file builds the complete schema at the numbered version.
Earlier PostgreSQL versions predate the local store.
Later changes run in the same order as the part's embedded migration files.
Simple additions can use the shared migration.
For a different representation, trigger or constraint, supply a SQLite file with the same name and number as its PostgreSQL counterpart.
A failed migration rolls back the manifest and its version records together.

Run `go test ./src/server/internal/store ./src/server/internal/app -run '^TestSQLite'` from the repository root.
The static query test prepares the statements it can resolve in the service code.
Add execution tests for queries built at runtime and for differences in ordering, types or constraint behavior.
Run `deploy/test/with-postgres.sh -- go test ./src/server/internal/store/...` to check the dedicated backend on a disposable database.
