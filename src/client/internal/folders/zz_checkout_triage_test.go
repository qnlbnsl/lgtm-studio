package folders

import (
	"os"
	"testing"
	"time"
)

func TestLocalCheckoutTriage(t *testing.T) {
	p := os.Getenv("STUDIO_INSPECT_PROBE")
	if p == "" {
		t.Skip()
	}
	ctx := t.Context()
	before := time.Now()
	dir, physical, err := openFolderDirectory(ctx, p)
	if err != nil {
		t.Fatalf("open: %T", err)
	}
	paths, ref := locateCheckout(ctx, dir, physical)
	if ref != folderOK {
		t.Fatalf("locate: %s", ref)
	}
	t.Logf("locate in %s", time.Since(before))
	view, err := newCheckoutView(ctx, paths)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	t.Logf("inspection Git: %s", view.git)
	if err = view.makeSnapshot(); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	defer view.snapshot.cleanup()
	if err = view.prepare(); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if _, err = view.facts(paths.root); err != nil {
		t.Fatalf("facts: %v", err)
	}
	if !view.unchanged() {
		t.Fatal("source validation")
	}
	if _, err = workingTreeClean(ctx, paths); err != nil {
		t.Fatalf("status: %v", err)
	}
	t.Log(time.Since(before))
}

func TestLocalWorkspaceRoot(t *testing.T) {
	p := os.Getenv("STUDIO_INSPECT_ROOT")
	if p == "" {
		t.Skip()
	}
	dir, _, err := OpenRepositoryRoot(t.Context(), p)
	if err != nil {
		t.Fatalf("workspace root: %v", err)
	}
	defer dir.Close()
}
