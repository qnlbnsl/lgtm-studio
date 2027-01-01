package repositoryimport

import (
	"context"
	"crypto/sha256"
	"errors"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"os"
	"path/filepath"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func TestResumedImport(t *testing.T) {
	root := t.TempDir()
	data := []byte("inventory")
	hash := sha256.Sum256(data)
	op := &link.ImportOperation{Version: 1, ProjectId: "project", RunnerId: "runner", OperationId: "compose", CheckoutGeneration: 1, LeaseGeneration: 3, AttemptId: "a", AssignmentId: "grant", ScopeRevision: "scope", SourceCommit: "rev", InventorySize: uint64(len(data)), InventorySha256: hash[:], ExpiresUnixMs: time.Now().Add(time.Minute).UnixMilli()}
	name := filepath.Join(root, "drawing")
	writes := 0
	interrupted := errors.New("interrupted before the receipt")
	run := func(o *link.ImportOperation) (string, error) {
		r := Coordinator{Dir: root, Runner: "runner"}
		receipt, result, err := r.Run(t.Context(), o, "checkout", data, func(ctx context.Context, recovering, complete bool) ([]byte, error) {
			if complete && !recovering {
				t.Fatal("missing intent")
			}
			if recovering {
				return os.ReadFile(name)
			}
			writes++
			if err := os.WriteFile(name, []byte("saved"), 0600); err != nil {
				return nil, err
			}
			return nil, interrupted
		})
		if err == nil && !proto.Equal(o, receipt.GetOperation()) {
			t.Fatal("wrong attempt")
		}
		return string(result), err
	}
	if _, err := run(op); !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	retry := proto.CloneOf(op)
	retry.AttemptId = "b"
	retry.LeaseGeneration++
	for i := 0; i < 2; i++ {
		if s, err := run(retry); err != nil || s != "saved" || writes != 1 {
			t.Fatal(s, err, writes)
		}
	}
	if err := os.WriteFile(name, []byte("external edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(retry); err == nil {
		t.Fatal("acknowledged stale destination")
	}
	if _, err := run(op); err == nil {
		t.Fatal("obsolete lease accepted")
	}
	for _, change := range []func(*link.ImportOperation){
		func(v *link.ImportOperation) { v.RunnerId = "other" },
		func(v *link.ImportOperation) { v.SourceCommit = "other" },
		func(v *link.ImportOperation) { v.AssignmentId = "other" },
		func(v *link.ImportOperation) { v.ExpiresUnixMs = 1 },
		func(v *link.ImportOperation) { v.Prerequisites = [][]byte{hash[:]} },
	} {
		v := proto.CloneOf(retry)
		change(v)
		if _, err := run(v); err == nil {
			t.Fatal("accepted stale or substituted input")
		}
	}
	if writes != 1 {
		t.Fatal("repeated an edit")
	}
}

func TestRegeneratedDrawingUsesNewReceipt(t *testing.T) {
	input := []byte("render")
	sum := sha256.Sum256(input)
	op := &link.ImportOperation{Version: 1, Drawing: true, ProjectId: "p", RunnerId: "runner", OperationId: "draw", CheckoutGeneration: 1, LeaseGeneration: 1, AttemptId: "a", AssignmentId: "grant", ScopeRevision: "s", SourceCommit: "tip", InventorySize: uint64(len(input)), InventorySha256: sum[:], ExpiresUnixMs: time.Now().Add(time.Minute).UnixMilli()}
	c := Coordinator{Dir: t.TempDir(), Runner: op.RunnerId}
	for i := range 3 {
		op.LeaseGeneration++
		receipt, data, err := c.Run(t.Context(), op, "checkout", input, func(context.Context, bool, bool) ([]byte, error) { return []byte{byte(i)}, nil })
		if err != nil || !importlimits.MatchesPlan(op, receipt, data) || data[0] != byte(i) {
			t.Fatal("stale render receipt", i, err)
		}
	}
}
