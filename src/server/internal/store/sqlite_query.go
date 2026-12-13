package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

const sqliteTimeLayout = "2006-01-02 15:04:05.000000000"

type sqliteTx struct {
	tx      *sql.Tx
	started string
	failed  error
}

func (tx *sqliteTx) sql(query string) string {
	return sqliteSQLAt(query, tx.started)
}

func sqliteArgs(args []any) ([]any, error) {
	bound := make([]any, len(args))
	for i, arg := range args {
		switch v := arg.(type) {
		case time.Time:
			bound[i] = v.UTC().Format(sqliteTimeLayout)
		case *time.Time:
			if v != nil {
				bound[i] = v.UTC().Format(sqliteTimeLayout)
			}
		case pgtype.Timestamptz:
			if v.Valid {
				switch v.InfinityModifier {
				case pgtype.NegativeInfinity:
					bound[i] = "-infinity"
				case pgtype.Infinity:
					bound[i] = "infinity"
				default:
					bound[i] = v.Time.UTC().Format(sqliteTimeLayout)
				}
			}
		case pgtype.Interval:
			if v.Valid {
				if v.Months != 0 || v.Days != 0 {
					return nil, errors.New("unsupported calendar interval")
				}
				bound[i] = v.Microseconds
			}
		case []byte, driver.Valuer:
			bound[i] = v
		default:
			value := reflect.ValueOf(arg)
			if value.Kind() == reflect.Map || value.Kind() == reflect.Struct || value.Kind() == reflect.Slice {
				if value.Kind() != reflect.Slice || !value.IsNil() {
					data, err := json.Marshal(arg)
					if err != nil {
						return nil, err
					}
					bound[i] = string(data)
				}
			} else {
				bound[i] = arg
			}
		}
	}
	return bound, nil
}

// A failed SQLite statement can leave its transaction usable. Preserve the
// PostgreSQL behavior that an ignored write error cannot commit earlier work.
// A child savepoint tracks failures separately and may be rolled back.
func (tx *sqliteTx) fail(err error) {
	if tx.failed == nil && err != nil {
		tx.failed = err
	}
}

func (tx *sqliteTx) Exec(ctx context.Context, query string, args ...any) (pgconn.CommandTag, error) {
	bound, err := sqliteArgs(args)
	if err != nil {
		tx.fail(err)
		return pgconn.CommandTag{}, err
	}
	stmt := tx.sql(query)
	result, err := tx.tx.ExecContext(ctx, stmt, bound...)
	tx.fail(err)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	verb, _, _ := strings.Cut(stmt, " ")
	return pgconn.NewCommandTag(strings.ToUpper(verb) + " " + strconv.FormatInt(n, 10)), nil
}

func (tx *sqliteTx) Query(ctx context.Context, query string, args ...any) (pgx.Rows, error) {
	bound, err := sqliteArgs(args)
	if err != nil {
		tx.fail(err)
		return nil, err
	}
	stmt := tx.sql(query)
	rows, err := tx.tx.QueryContext(ctx, stmt, bound...)
	tx.fail(err)
	if err != nil {
		return nil, err
	}
	columns, err := rows.Columns()
	if err != nil {
		rows.Close()
		return nil, err
	}
	fields := make([]pgconn.FieldDescription, len(columns))
	for i, name := range columns {
		fields[i].Name = name
	}
	return &sqliteRows{rows: rows, fields: fields, tx: tx}, nil
}

func (tx *sqliteTx) QueryRow(ctx context.Context, query string, args ...any) pgx.Row {
	rows, err := tx.Query(ctx, query, args...)
	return sqliteRow{rows: rows, err: err}
}

type sqliteRow struct {
	rows pgx.Rows
	err  error
}

func (r sqliteRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	defer r.rows.Close()
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		return pgx.ErrNoRows
	}
	if err := r.rows.Scan(dest...); err != nil {
		return err
	}
	r.rows.Close()
	return r.rows.Err()
}

// sqliteRows preserves the pgx collection helpers used by the services. SQL
// types with no native SQLite representation are decoded at the scan boundary.
type sqliteRows struct {
	rows   *sql.Rows
	fields []pgconn.FieldDescription
	err    error
	count  int64
	tx     *sqliteTx
}

func (r *sqliteRows) Close() {
	if err := r.rows.Close(); r.err == nil {
		r.err = err
		r.tx.fail(err)
	}
}
func (r *sqliteRows) Err() error {
	if r.err != nil {
		return r.err
	}
	r.tx.fail(r.rows.Err())
	return r.rows.Err()
}
func (r *sqliteRows) CommandTag() pgconn.CommandTag {
	return pgconn.NewCommandTag("SELECT " + strconv.FormatInt(r.count, 10))
}
func (r *sqliteRows) FieldDescriptions() []pgconn.FieldDescription { return r.fields }
func (r *sqliteRows) Next() bool {
	if r.rows.Next() {
		r.count++
		return true
	}
	r.tx.fail(r.rows.Err())
	return false
}
func (r *sqliteRows) Conn() *pgx.Conn      { return nil }
func (r *sqliteRows) TypeMap() *pgtype.Map { return nil }
func (r *sqliteRows) Scan(dest ...any) error {
	if len(dest) == 1 {
		if scan, ok := dest[0].(pgx.RowScanner); ok {
			return scan.ScanRow(r)
		}
	}
	targets := make([]any, len(dest))
	for i, v := range dest {
		switch v.(type) {
		case nil:
			targets[i] = new(any)
		case *time.Time, **time.Time, *pgtype.Timestamptz, *[]time.Time:
			targets[i] = sqliteScanner{v}
		case *[]byte, sql.Scanner:
			targets[i] = v
		default:
			typ := reflect.TypeOf(v)
			if typ.Kind() == reflect.Pointer && (typ.Elem().Kind() == reflect.Slice || typ.Elem().Kind() == reflect.Map || typ.Elem().Kind() == reflect.Struct) {
				targets[i] = sqliteScanner{v}
			} else {
				targets[i] = v
			}
		}
	}
	if err := r.rows.Scan(targets...); err != nil {
		r.tx.fail(err)
		r.err = err
		r.Close()
		return err
	}
	return nil
}
func (r *sqliteRows) Values() ([]any, error) {
	values := make([]any, len(r.fields))
	targets := make([]any, len(values))
	for i := range values {
		targets[i] = &values[i]
	}
	if err := r.Scan(targets...); err != nil {
		return nil, err
	}
	return values, nil
}
func (r *sqliteRows) RawValues() [][]byte {
	raw := make([][]byte, len(r.fields))
	targets := make([]any, len(raw))
	for i := range raw {
		targets[i] = &raw[i]
	}
	if err := r.Scan(targets...); err != nil {
		return nil
	}
	return raw
}

type sqliteScanner struct{ dest any }

func (s sqliteScanner) Scan(src any) error {
	if src == nil {
		if _, required := s.dest.(*time.Time); required {
			return errors.New("missing timestamp")
		}
		reflect.ValueOf(s.dest).Elem().SetZero()
		return nil
	}
	var text string
	switch v := src.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return errors.New("expected text")
	}
	switch d := s.dest.(type) {
	case *time.Time, **time.Time, *pgtype.Timestamptz:
		t, err := parseSQLiteTime(text)
		if err != nil {
			return err
		}
		switch dest := d.(type) {
		case *time.Time:
			*dest = t
		case **time.Time:
			*dest = &t
		case *pgtype.Timestamptz:
			*dest = pgtype.Timestamptz{Time: t, Valid: true}
		}
		return nil
	case *[]time.Time:
		var values []string
		if err := json.Unmarshal([]byte(text), &values); err != nil {
			return err
		}
		times := make([]time.Time, len(values))
		for i, v := range values {
			t, err := parseSQLiteTime(v)
			if err != nil {
				return err
			}
			times[i] = t
		}
		*d = times
		return nil
	default:
		return json.Unmarshal([]byte(text), s.dest)
	}
}

func parseSQLiteTime(text string) (time.Time, error) {
	t, err := time.Parse("2006-01-02 15:04:05", text)
	if err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339Nano, text)
}
