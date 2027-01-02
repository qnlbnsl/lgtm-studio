package serve

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designroom"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/designsession"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/repositoryimport"
	"google.golang.org/protobuf/proto"
)

// Run real browser captures through the staged writer and the reopened
// editor. Every subsequent master must be available by its saved ID.
func checkRunnerDrawings(t *testing.T, dir string, masters map[string]json.RawMessage, page json.RawMessage) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	_, root := start(t)
	architectureCheckout(t, root)
	loc := checkout.Locator{Workspace: filepath.Dir(filepath.Dir(root)), StateDir: t.TempDir()}
	repo, err := loc.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	editor := designsession.New([]string{node, filepath.Join(dir, "openpencil-worker.mjs")})
	defer editor.Close()
	room := designroom.New(editor, loc)
	defer room.Close()
	s := New(Options{ImportStateDir: t.TempDir(), ImportEditor: editor, Designs: room})
	coordinator := repositoryimport.Coordinator{Dir: s.opts.ImportStateDir, Runner: "runner"}
	op := &link.ImportOperation{
		Version: 1, Drawing: true, RunnerId: "runner", AssignmentId: "assignment", AttemptId: "attempt",
		LeaseGeneration: 1, ExpiresUnixMs: time.Now().Add(5 * time.Minute).UnixMilli(), ProjectId: "project",
		CheckoutGeneration: 1, ScopeRevision: "scope", SourceCommit: strings.TrimSpace(architectureGit(t, root, "rev-parse", "HEAD")),
	}
	const file = "design/import-interface.fig"
	var base []byte
	run := func(body *link.ImportDrawing) *link.ImportDrawingResult {
		t.Helper()
		op.Apply = len(body.StagedSha256) > 0
		body.Path = file
		body.BaseSha256 = base
		raw, err := proto.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		op.InventorySha256, op.InventorySize = sum[:], uint64(len(raw))
		op.OperationId = fmt.Sprintf("draw-%x", sum[:])
		_, reply, err := coordinator.Run(t.Context(), op, repo.Path, raw, func(ctx context.Context, _, complete bool) ([]byte, error) {
			return s.importDrawing(ctx, repo, op, raw, complete)
		})
		if err != nil {
			t.Fatal(err)
		}
		var r link.ImportDrawingResult
		if proto.Unmarshal(reply, &r) != nil {
			t.Fatal("invalid worker response")
		}
		return &r
	}
	nodes := map[string]string{}
	type counts struct{ Linked, Overrides int }
	for index := 0; index <= len(masters); index++ {
		key := string(rune('A' + index))
		label := &link.ImportLabel{Cell: "web", SourcePath: "web/app.ts", State: "Default", Symbol: key}
		capture := masters[key]
		kind := "component"
		if index == len(masters) {
			kind = "screen"
			label.Symbol = ""
			label.Route = "/demo"
			capture = page
		}
		job := map[string]any{"Action": "capture", "Key": key, "Label": label, "Kind": kind, "Masters": nodes, "Links": map[string]string{}, "Capture": capture}
		args, err := json.Marshal(map[string]any{"Action": "capture", "Check": true, "Jobs": []any{job}})
		if err != nil {
			t.Fatal(err)
		}
		staged := run(&link.ImportDrawing{Arguments: args, CanSave: true})
		var r struct {
			Drawings []struct {
				Node        string
				Composition *counts
			}
			Checks []struct {
				Placement   bool
				Proof       string
				Composition *counts
			}
		}
		if json.Unmarshal(staged.Result, &r) != nil || len(r.Drawings) != 1 || len(r.Checks) != 1 || r.Drawings[0].Node == "" || !r.Checks[0].Placement || r.Checks[0].Proof == "" || len(staged.StagedSha256) != 32 {
			t.Fatalf("step %s: %.400s", key, staged.Result)
		}
		want := counts{Linked: index}
		if index == len(masters)-1 {
			want.Overrides = 1
		}
		for _, c := range []*counts{r.Drawings[0].Composition, r.Checks[0].Composition} {
			if c == nil || *c != want {
				t.Fatalf("%s got %+v, want %+v", key, c, want)
			}
		}
		applied := run(&link.ImportDrawing{StagedSha256: staged.StagedSha256})
		if !bytes.Equal(applied.StagedSha256, staged.StagedSha256) {
			t.Fatal("saved drawing changed")
		}
		base = applied.StagedSha256
		nodes[key] = r.Drawings[0].Node
	}
}

func TestProofSeparatesOwnerSaveAndWorkerExit(t *testing.T) {
	_, root := start(t)
	architectureCheckout(t, root)
	loc := checkout.Locator{Workspace: filepath.Dir(filepath.Dir(root)), StateDir: t.TempDir()}
	repo, err := loc.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	dir := t.TempDir()
	for _, n := range []string{"ui-worker.mjs", "ui-check.mjs", "openpencil-worker.mjs"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("process.exit(1)\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	editor := designsession.New([]string{"node", filepath.Join(dir, "openpencil-worker.mjs")})
	defer editor.Close()
	s := New(Options{ImportStateDir: t.TempDir(), ImportEditor: editor})
	const file = "design/import-interface.fig"
	if err := os.MkdirAll(filepath.Join(root, "design"), 0700); err != nil {
		t.Fatal(err)
	}
	old, next := []byte("drawing before the save"), []byte("drawing after the save")
	op := &link.ImportOperation{Drawing: true, ProjectId: "p", CheckoutGeneration: 1, ScopeRevision: "s",
		SourceCommit: strings.TrimSpace(architectureGit(t, root, "rev-parse", "HEAD")), ExpiresUnixMs: time.Now().Add(time.Minute).UnixMilli()}
	prove := func(base []byte) *link.CallError {
		sum := sha256.Sum256(base)
		raw, _ := proto.Marshal(&link.ImportDrawing{Path: file, BaseSha256: sum[:], Arguments: []byte(`{"Action":"prove","Proofs":{"1:1":"x"}}`)})
		_, err := s.importDrawing(context.Background(), repo, op, raw, false)
		if err == nil {
			t.Fatal("unexpected success")
		}

		return checkout.AsCallError(err)
	}
	if err := os.WriteFile(filepath.Join(root, file), next, 0600); err != nil {
		t.Fatal(err)
	}
	if got := prove(old); got.Kind != link.CallErrorKind_CALL_ERROR_KIND_CHANGED {
		t.Fatalf("owner save during prove: %v", got)
	}
	if got := prove(next); got.Kind != link.CallErrorKind_CALL_ERROR_KIND_WORKER_LOST {
		t.Fatalf("dead editor: %v", got)
	}
	t.Run("unavailable workspace", func(t *testing.T) {
		missing := filepath.Join(dir, "missing")
		for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
			t.Setenv(key, missing)
		}
		if got := prove(next); got.Kind != link.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED {
			t.Fatalf("workspace failure: %v", got)
		}
	})
	b, _ := os.ReadFile(filepath.Join(root, file))
	if !bytes.Equal(b, next) {
		t.Fatal("file changed")
	}
}
