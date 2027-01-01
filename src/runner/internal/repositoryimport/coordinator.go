package repositoryimport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
	"google.golang.org/protobuf/proto"
)

// Coordinator serializes an import across reconnects and overlapping runner processes.
type Coordinator struct{ Dir, Runner string }

type fence struct {
	Checkout, Lease            uint64
	Grant, Path, Scope, Source string
}
type checkpoint struct {
	Input  [32]byte
	Output [32]byte
	Size   int
}

func durable(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func record(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return durable(path, b)
}
func prior(path string, v any) (bool, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(b, v)
}

// Run journals intent before invoking work. On interrupted operations work
// must reconcile the saved destination before performing another mutation.
// Recompute read-only results against current inputs, including source guards.
// Completed writes may only confirm their destination. Persist hashes instead
// of retaining every proof, image and inventory in the journal.
func (r Coordinator) Run(ctx context.Context, op *link.ImportOperation, path string, data []byte, work func(context.Context, bool, bool) ([]byte, error)) (*link.ImportReceipt, []byte, error) {
	if r.Dir == "" || path == "" || r.Runner != op.GetRunnerId() || !importlimits.MatchesInventory(op, data) {
		return nil, nil, invalid
	}
	ctx, cancel := context.WithDeadline(ctx, time.UnixMilli(op.ExpiresUnixMs))
	defer cancel()
	dir := filepath.Join(r.Dir, fmt.Sprintf("%x", sha256.Sum256([]byte(op.ProjectId))))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	lock := flock.New(filepath.Join(dir, "lock"))
	ok, err := lock.TryLockContext(ctx, 25*time.Millisecond)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, invalid
	}
	defer lock.Unlock()
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	active := filepath.Join(dir, "owner")
	var was fence
	exists, err := prior(active, &was)
	if err != nil {
		return nil, nil, err
	}
	now := fence{op.CheckoutGeneration, op.LeaseGeneration, op.AssignmentId, path, op.ScopeRevision, op.SourceCommit}
	if exists && (now.Checkout < was.Checkout || now.Checkout == was.Checkout && (now.Lease < was.Lease || now.Lease == was.Lease && now != was)) {
		return nil, nil, invalid
	}
	stable := proto.CloneOf(op)
	stable.AssignmentId, stable.AttemptId, stable.LeaseGeneration, stable.ExpiresUnixMs = "", "", 0, 0
	raw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(stable)
	if err != nil {
		return nil, nil, err
	}
	key := filepath.Join(dir, fmt.Sprintf("%d-%x", op.CheckoutGeneration, sha256.Sum256([]byte(op.OperationId))))
	stamp := sha256.Sum256(append(raw, []byte(path)...))
	var item checkpoint
	recovering, err := prior(key, &item)
	if err != nil {
		return nil, nil, err
	}
	if recovering && (stamp != item.Input || item.Size < 0 || item.Size > importlimits.PlanBytes) {
		return nil, nil, invalid
	}
	if now != was {
		if err = record(active, now); err != nil {
			return nil, nil, err
		}
	}
	item.Input = stamp
	if !recovering {
		if err = record(key, item); err != nil {
			return nil, nil, err
		}
	}
	result, err := work(ctx, recovering, item.Size > 0)
	if err != nil {
		return nil, nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, err
	}
	if len(result) == 0 || len(result) > importlimits.PlanBytes {
		return nil, nil, invalid
	}
	sum := sha256.Sum256(result)
	// A proposal has not touched the destination. A fresh render can
	// allocate different layer IDs. Bind its receipt to the new bytes.
	if item.Size > 0 && !(op.Drawing && !op.Apply) {
		if item.Size != len(result) || item.Output != sum {
			return nil, nil, invalid
		}
	} else {
		item.Output, item.Size = sum, len(result)
		if err = record(key, item); err != nil {
			return nil, nil, err
		}
	}
	return &link.ImportReceipt{Operation: proto.CloneOf(op), PlanSize: uint64(item.Size), PlanSha256: bytes.Clone(item.Output[:])}, result, nil
}

// StageDrawing flushes an editor proposal before a receipt can reference it.
func StageDrawing(name string, data []byte) error { return durable(name, data) }
