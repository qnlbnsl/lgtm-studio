package publicerr_test

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// fakeOutcome stands in for a store error whose outcome and retry class a test chooses.
type fakeOutcome struct {
	outcome   store.Outcome
	retryable bool
}

func (f fakeOutcome) Error() string          { return "a database failure" }
func (f fakeOutcome) Outcome() store.Outcome { return f.outcome }
func (f fakeOutcome) Retryable() bool        { return f.retryable }

func TestOfGivesEachOutcomeItsCodeAndSentence(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		err      error
		code     connect.Code
		sentence string
	}{
		{"canceled", fmt.Errorf("wrapped: %w", context.Canceled), connect.CodeCanceled, publicerr.Canceled},
		{"deadline", fmt.Errorf("wrapped: %w", context.DeadlineExceeded), connect.CodeDeadlineExceeded, publicerr.TimedOut},
		{"unknown commit", fakeOutcome{outcome: store.OutcomeUnknown, retryable: true}, connect.CodeUnavailable, publicerr.Unconfirmed},
		{"busy", fakeOutcome{outcome: store.OutcomeRolledBack, retryable: true}, connect.CodeAborted, publicerr.Busy},
		{"outage", fakeOutcome{outcome: store.OutcomeRolledBack}, connect.CodeUnavailable, publicerr.Unreachable},
		{"bare store error", &store.Error{}, connect.CodeUnavailable, publicerr.Unreachable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for _, mapped := range []error{publicerr.Of(c.err), publicerr.OrUnreachable(c.err)} {
				var ce *connect.Error
				if !errors.As(mapped, &ce) {
					t.Fatalf("the error %v is no Connect error", mapped)
				}
				if ce.Code() != c.code || ce.Message() != c.sentence {
					t.Errorf("got %v %q, want %v %q", ce.Code(), ce.Message(), c.code, c.sentence)
				}
			}
		})
	}
}

func TestOfLeavesOtherErrorsToTheCaller(t *testing.T) {
	t.Parallel()
	if got := publicerr.Of(errors.New("a fault of the part")); got != nil {
		t.Errorf("Of of a plain error = %v, want nil", got)
	}
	if got := publicerr.Of(nil); got != nil {
		t.Errorf("Of(nil) = %v, want nil", got)
	}
	if got := publicerr.OrUnreachable(nil); got != nil {
		t.Errorf("OrUnreachable(nil) = %v, want nil", got)
	}
	var ce *connect.Error
	if !errors.As(publicerr.OrUnreachable(errors.New("a fault")), &ce) || ce.Code() != connect.CodeUnavailable || ce.Message() != publicerr.Unreachable {
		t.Errorf("OrUnreachable of a plain error = %v, want the unreachable database", ce)
	}
}

func TestSentencesAreStatements(t *testing.T) {
	t.Parallel()
	for _, sentence := range []string{publicerr.Canceled, publicerr.TimedOut, publicerr.Unconfirmed, publicerr.Busy, publicerr.Unreachable} {
		lower := strings.ToLower(sentence)
		for _, instruction := range []string{"retry", "try again", "please", "sign in"} {
			if strings.Contains(lower, instruction) {
				t.Errorf("the sentence %q holds the instruction %q", sentence, instruction)
			}
		}
	}
}

// TestNoOtherPartWritesTheSentences reads the server's code. A part that writes one of the five
// sentences, or one of the two instructions they replaced, keeps a copy that a change here misses.
// The store's own diagnostic text is not a public sentence and stays out of the scan.
func TestNoOtherPartWritesTheSentences(t *testing.T) {
	t.Parallel()
	forbidden := map[string]bool{
		publicerr.Canceled: true, publicerr.TimedOut: true, publicerr.Unconfirmed: true,
		publicerr.Busy: true, publicerr.Unreachable: true,
		"The database was busy, retry the request.":        true,
		"The server cannot reach its database, try again.": true,
	}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case "publicerr", "store", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			if value, err := strconv.Unquote(literal.Value); err == nil && forbidden[value] {
				t.Errorf("%s writes the sentence %q; use the publicerr package", path, value)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("reading the server's code failed: %v", err)
	}
}
