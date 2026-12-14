package workflow

import (
	"bytes"
	"testing"
	"time"

	"connectrpc.com/connect"
)

func TestDeleteGenerationDistinguishesIdenticalReplacements(t *testing.T) {
	p := place{folder: "overrides"}
	old := override{version: 1, body: []byte("same"), savedAt: time.Unix(100, 0)}
	replacement := old
	replacement.savedAt = old.savedAt.Add(time.Microsecond)
	if bytes.Equal(deleteGeneration(p, old), deleteGeneration(p, replacement)) {
		t.Fatal("Two imports of the same file shared a delete receipt.")
	}
	replacement = old
	old.saveID, replacement.saveID = "first", "second"
	if bytes.Equal(deleteGeneration(p, old), deleteGeneration(p, replacement)) {
		t.Fatal("Two saves that shared a timestamp shared a delete receipt.")
	}
}

func TestDeleteOverrideFilesReplayOnlyChecksForAbsence(t *testing.T) {
	ctx := t.Context()
	f := folderFiles{dir: t.TempDir()}
	body := []byte("unchanged")
	if err := writeVersion(ctx, f, 1, body); err != nil {
		t.Fatal(err)
	}
	if err := deleteOverrideFiles(ctx, f, false); err != nil {
		t.Fatal(err)
	}
	if err := deleteOverrideFiles(ctx, f, true); err != nil {
		t.Fatalf("The retry could not confirm removal: %v", err)
	}
	if err := writeVersion(ctx, f, 1, body); err != nil {
		t.Fatal(err)
	}
	if err := deleteOverrideFiles(ctx, f, true); connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("The retry should refuse to delete a replacement, got %v", err)
	}
	for _, file := range []string{OverrideFile, VersionFile(1)} {
		if got, err := f.read(ctx, file); err != nil || !bytes.Equal(got, body) {
			t.Fatalf("The retry changed %s: %q, %v", file, got, err)
		}
	}
}
