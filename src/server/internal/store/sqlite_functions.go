package store

import (
	"cmp"
	"crypto/sha256"
	"database/sql/driver"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strings"
	"time"

	"modernc.org/sqlite"
)

// Register before any writer or reader opens. Schema expressions use the
// same functions on each connection, including while applying migrations.
func init() {
	sqlite.MustRegisterScalarFunction("lgtm_now", 0, func(_ *sqlite.FunctionContext, _ []driver.Value) (driver.Value, error) {
		return time.Now().UTC().Format(sqliteTimeLayout), nil
	})
	// Like their PostgreSQL equivalents, these functions propagate NULL.
	scalar := func(name string, n int32, f func([]driver.Value) (driver.Value, error)) {
		sqlite.MustRegisterDeterministicScalarFunction(name, n, func(_ *sqlite.FunctionContext, a []driver.Value) (driver.Value, error) {
			for _, v := range a {
				if v == nil {
					return nil, nil
				}
			}
			return f(a)
		})
	}
	scalar("lgtm_lower", 1, func(a []driver.Value) (driver.Value, error) {
		return strings.ToLower(fmt.Sprint(a[0])), nil
	})
	scalar("regexp", 2, func(a []driver.Value) (driver.Value, error) {
		match, err := regexp.MatchString(fmt.Sprint(a[0]), fmt.Sprint(a[1]))
		if match {
			return int64(1), nil
		}
		return int64(0), err
	})
	scalar("lgtm_pair", 1, func(a []driver.Value) (driver.Value, error) {
		return sqliteRepositoryPair(fmt.Sprint(a[0])), nil
	})
	scalar("lgtm_letters", 1, func(a []driver.Value) (driver.Value, error) {
		n, ok := a[0].(int64)
		if !ok {
			return nil, errors.New("expected integer")
		}
		return sqliteIdentifierLetters(n), nil
	})
	scalar("lgtm_sha256", 1, func(a []driver.Value) (driver.Value, error) {
		return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(a[0])))), nil
	})
	scalar("lgtm_base64", 1, func(a []driver.Value) (driver.Value, error) {
		b, ok := a[0].([]byte)
		if !ok {
			return nil, errors.New("expected blob")
		}
		return base64.StdEncoding.EncodeToString(b), nil
	})
	scalar("lgtm_add", 3, sqliteAddTime)
	scalar("lgtm_elapsed", 2, func(a []driver.Value) (driver.Value, error) {
		end, err := time.Parse(sqliteTimeLayout, fmt.Sprint(a[0]))
		if err != nil {
			return nil, err
		}
		start, err := time.Parse(sqliteTimeLayout, fmt.Sprint(a[1]))
		if err != nil {
			return nil, err
		}
		return end.Sub(start).Microseconds(), nil
	})
	for name, dir := range map[string]int{"lgtm_greatest": 1, "lgtm_least": -1} {
		// SQLite's scalar min and max return NULL if any argument is NULL.
		// These calls compare integers or sortable UTC timestamps.
		sqlite.MustRegisterDeterministicScalarFunction(name, -1, func(_ *sqlite.FunctionContext, a []driver.Value) (driver.Value, error) {
			var best driver.Value
			for _, v := range a {
				if v == nil {
					continue
				}
				if best == nil {
					best = v
					continue
				}
				var order int
				switch value := v.(type) {
				case int64:
					x, ok := best.(int64)
					if !ok {
						return nil, errors.New("expected integers")
					}
					order = cmp.Compare(value, x)
				case string:
					x, ok := best.(string)
					if !ok {
						return nil, errors.New("expected timestamps")
					}
					order = cmp.Compare(value, x)
				default:
					return nil, errors.New("unexpected comparison")
				}
				if order == dir {
					best = v
				}
			}
			return best, nil
		})
	}
	for name, micros := range map[string]bool{"lgtm_total": false, "lgtm_micros": true} {
		sqlite.MustRegisterFunction(name, &sqlite.FunctionImpl{NArgs: 1, Deterministic: true, MakeAggregate: func(sqlite.FunctionContext) (sqlite.AggregateFunction, error) {
			return &sqliteUsageSum{micros: micros}, nil
		}})
	}
}

var sqliteTimeUnits = strings.NewReplacer(" hours", "h", " hour", "h", " minutes", "m", " minute", "m", " seconds", "s", " second", "s")

func sqliteAddTime(a []driver.Value) (driver.Value, error) {
	t, err := time.Parse(sqliteTimeLayout, fmt.Sprint(a[0]))
	if err != nil {
		return nil, err
	}
	sign, ok := a[2].(int64)
	if !ok {
		return nil, errors.New("invalid interval sign")
	}
	var delta time.Duration
	switch v := a[1].(type) {
	case int64:
		delta = time.Duration(v) * time.Microsecond
	case float64:
		delta = time.Duration(math.Round(v)) * time.Microsecond
	case string:
		// The server uses constant day/hour/minute/second intervals and a
		// duration string parameter for terminal retention.
		if v == "1 year" {
			prev := t.AddDate(int(sign), 0, 0)
			if prev.Month() != t.Month() {
				prev = prev.AddDate(0, 0, -1)
			}
			return prev.Format(sqliteTimeLayout), nil
		}
		if v == "30 days" {
			delta = 30 * 24 * time.Hour
		} else {
			v = sqliteTimeUnits.Replace(v)
			delta, err = time.ParseDuration(v)
			if err != nil {
				return nil, err
			}
		}
	default:
		return nil, errors.New("invalid interval")
	}
	return t.Add(time.Duration(sign) * delta).Format(sqliteTimeLayout), nil
}

// The ledger can exceed 64 bits. Keep exact integers until the contract's
// saturating conversion, rounding the sum of picodollars only once.
type sqliteUsageSum struct {
	total  big.Int
	count  int
	micros bool
}

func (s *sqliteUsageSum) Step(_ *sqlite.FunctionContext, a []driver.Value) error {
	if a[0] == nil {
		return nil
	}
	v, ok := new(big.Int).SetString(fmt.Sprint(a[0]), 10)
	if !ok {
		return errors.New("invalid usage amount")
	}
	s.total.Add(&s.total, v)
	s.count++
	return nil
}
func (s *sqliteUsageSum) WindowValue(*sqlite.FunctionContext) (driver.Value, error) {
	if s.count == 0 {
		return nil, nil
	}
	if !s.micros {
		return s.total.String(), nil
	}
	rounded := new(big.Int).Add(&s.total, big.NewInt(500000))
	return rounded.Quo(rounded, big.NewInt(1000000)).String(), nil
}
func (*sqliteUsageSum) WindowInverse(*sqlite.FunctionContext, []driver.Value) error {
	return errors.New("usage totals do not support sliding windows")
}
func (*sqliteUsageSum) Final(*sqlite.FunctionContext) {}
