package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Static server queries should all compile against the migrated schema.
// EXPLAIN asks SQLite to resolve the SQL without executing the statements.
// The service integration tests exercise dynamically composed queries.
func TestSQLiteServerQueries(t *testing.T) {
	t.Parallel()
	db := openLocalDB(t, filepath.Join(t.TempDir(), "queries.db"))
	if err := db.Migrate(t.Context(), sqliteParts(t)...); err != nil {
		t.Fatal(err)
	}
	// The sweep's first statement creates a connection-local scratch table.
	// EXPLAIN needs that table to resolve the subsequent statements.
	sqliteSchemaExec(t, db, "create temp table lgtm_stamped(id text primary key)")
	dialect := sqliteTx{started: "2026-01-01 00:00:00.000000000"}
	argPattern := regexp.MustCompile(`\?([0-9]+)`)
	seen := map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && strings.HasSuffix(entry.Name(), "test") {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		constants := map[string]ast.Expr{}
		for _, decl := range file.Decls {
			if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.CONST {
				for _, spec := range d.Specs {
					v := spec.(*ast.ValueSpec)
					if len(v.Values) == 1 {
						constants[v.Names[0].Name] = v.Values[0]
					}
				}
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			if d, ok := node.(*ast.FuncDecl); ok && file.Name.Name == "store" {
				// These store methods share queries across both engines.
				// Pool setup, listeners and receipt stamping also contain
				// PostgreSQL-only commands that bypass translation.
				switch d.Name.Name {
				case "readHead", "readFeedPageWithHook", "stampFeed", "deleteFeed",
					"deleteReceipts", "writeOnceKeyed", "RetireReceipt":
				default:
					return false
				}
			}
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			fn, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch fn.Sel.Name {
			case "Query", "Exec", "QueryRow":
			default:
				return true
			}
			q, ok := sqliteConstantSQL(call.Args[1], constants)
			if !ok || seen[q] {
				return true
			}
			seen[q] = true
			for stmt := range strings.SplitSeq(dialect.sql(q), ";") {
				if strings.TrimSpace(stmt) == "" {
					continue
				}
				n := 0
				for _, g := range argPattern.FindAllStringSubmatch(stmt, -1) {
					i, _ := strconv.Atoi(g[1])
					n = max(n, i)
				}
				if _, err := db.sqlite.writer.ExecContext(t.Context(), "EXPLAIN "+stmt, make([]any, n)...); err != nil {
					t.Errorf("%s: %v\n%s", fset.Position(call.Pos()), err, stmt)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) == 0 {
		t.Fatal("no static server queries found")
	}
	t.Logf("checked %d distinct static server queries", len(seen))
}

func sqliteConstantSQL(expr ast.Expr, constants map[string]ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			s, err := strconv.Unquote(e.Value)
			return s, err == nil
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			x, ok := sqliteConstantSQL(e.X, constants)
			y, also := sqliteConstantSQL(e.Y, constants)
			return x + y, ok && also
		}
	case *ast.Ident:
		return sqliteConstantSQL(constants[e.Name], constants)
	}
	return "", false
}
