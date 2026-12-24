package checkout

import (
	"crypto/sha256"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A main checkout takes CreateEntry, WriteFile and DeleteEntry only under its .lgtm folder, where
// the server keeps a repository's workflow overrides (sprint D). Every other write there, and a
// write that a symbolic link carries out of .lgtm, is still refused.
func TestMainCheckoutWritesOnlyItsLgtmFolder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	main := f.open(t, f.main)
	if !main.ReadOnly {
		t.Fatal("the main checkout opened writable")
	}
	readOnlyKind := linkv1.CallErrorKind_CALL_ERROR_KIND_READ_ONLY

	// The server's steps of a save: the folders, the file, its content, and a deletion.
	for _, folder := range []string{".lgtm", ".lgtm/versions", ".lgtm/workflows"} {
		if err := main.CreateEntry(&linkv1.CreateEntry{Path: folder, Kind: linkv1.EntryKind_ENTRY_KIND_FOLDER}); err != nil {
			t.Fatalf("create the folder %s: %v", folder, err)
		}
	}
	file := ".lgtm/workflows/review.json"
	if err := main.CreateEntry(&linkv1.CreateEntry{Path: file, Kind: linkv1.EntryKind_ENTRY_KIND_FILE}); err != nil {
		t.Fatalf("create %s: %v", file, err)
	}
	body := []byte("{\"version\": 1}\n")
	empty := sha256.Sum256(nil)
	if _, err := main.WriteFile(&linkv1.WriteFile{Path: file, BaseSha256: empty[:], Size: uint64(len(body))}, body); err != nil {
		t.Fatalf("write %s: %v", file, err)
	}
	if got, _ := os.ReadFile(filepath.Join(f.main, file)); string(got) != string(body) {
		t.Fatalf("the file holds %q", got)
	}
	if err := main.DeleteEntry(&linkv1.DeleteEntry{Path: file}); err != nil {
		t.Fatalf("delete %s: %v", file, err)
	}
	// Without a checksum the write makes the file with its text, and never replaces one.
	fresh := &linkv1.WriteFile{Path: file, Size: uint64(len(body))}
	if _, err := main.WriteFile(fresh, body); err != nil {
		t.Fatalf("make %s: %v", file, err)
	}
	if _, err := main.WriteFile(fresh, []byte("{\"version\": 2}\n")); err == nil {
		t.Fatal("a write without a checksum replaced a file")
	}
	if got, _ := os.ReadFile(filepath.Join(f.main, file)); string(got) != string(body) {
		t.Fatalf("the new file holds %q", got)
	}
	if err := main.DeleteEntry(&linkv1.DeleteEntry{Path: file}); err != nil {
		t.Fatalf("delete %s: %v", file, err)
	}
	for _, folder := range []string{".lgtm/versions", ".lgtm/workflows"} {
		if err := main.DeleteEntry(&linkv1.DeleteEntry{Path: folder, ExpectedEntries: 0}); err != nil {
			t.Fatalf("delete the folder %s: %v", folder, err)
		}
	}

	// Writes outside .lgtm are refused as before.
	sum := sha256.Sum256([]byte("one\ntwo\nthree\n"))
	if _, err := main.WriteFile(&linkv1.WriteFile{Path: "notes.md", Size: 2}, []byte("x\n")); kindOf(err) != readOnlyKind {
		t.Errorf("new file notes.md: %v, want READ_ONLY", err)
	}
	if _, err := main.WriteFile(&linkv1.WriteFile{Path: "README.md", BaseSha256: sum[:], Size: 2}, []byte("x\n")); kindOf(err) != readOnlyKind {
		t.Errorf("save of README.md: %v, want READ_ONLY", err)
	}
	for _, path := range []string{"notes.txt", ".lgtm-old", "src/.lgtm", ".LGTM"} {
		if err := main.CreateEntry(&linkv1.CreateEntry{Path: path, Kind: linkv1.EntryKind_ENTRY_KIND_FILE}); kindOf(err) != readOnlyKind {
			t.Errorf("create %q: %v, want READ_ONLY", path, err)
		}
	}
	if err := main.DeleteEntry(&linkv1.DeleteEntry{Path: "README.md"}); kindOf(err) != readOnlyKind {
		t.Errorf("delete README.md: %v, want READ_ONLY", err)
	}
	if err := main.MoveEntry(&linkv1.MoveEntry{FromPath: ".lgtm", ToPath: ".lgtm-moved"}); kindOf(err) != readOnlyKind {
		t.Errorf("rename of .lgtm: %v, want READ_ONLY", err)
	}

	// A link in place of .lgtm, or inside it, that leads to another folder of the checkout carries
	// no write there.
	if err := os.Remove(filepath.Join(f.main, ".lgtm")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("src", filepath.Join(f.main, ".lgtm")); err != nil {
		t.Fatal(err)
	}
	if err := main.CreateEntry(&linkv1.CreateEntry{Path: ".lgtm/planted.go", Kind: linkv1.EntryKind_ENTRY_KIND_FILE}); kindOf(err) != readOnlyKind {
		t.Errorf("create through a linked .lgtm: %v, want READ_ONLY", err)
	}
	if err := main.DeleteEntry(&linkv1.DeleteEntry{Path: ".lgtm/app.go"}); kindOf(err) != readOnlyKind {
		t.Errorf("delete through a linked .lgtm: %v, want READ_ONLY", err)
	}
	if err := os.Remove(filepath.Join(f.main, ".lgtm")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(f.main, ".lgtm"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../src", filepath.Join(f.main, ".lgtm", "inner")); err != nil {
		t.Fatal(err)
	}
	if err := main.CreateEntry(&linkv1.CreateEntry{Path: ".lgtm/inner/planted.go", Kind: linkv1.EntryKind_ENTRY_KIND_FILE}); kindOf(err) != readOnlyKind {
		t.Errorf("create through a link inside .lgtm: %v, want READ_ONLY", err)
	}
	if _, err := os.Lstat(filepath.Join(f.main, "src", "planted.go")); !os.IsNotExist(err) {
		t.Error("a file was planted in src through a link")
	}
	if _, err := os.Stat(filepath.Join(f.main, "src", "app.go")); err != nil {
		t.Errorf("src/app.go is gone: %v", err)
	}

	// The facts of a file under .lgtm say that it is writable, and of any other file that it is not.
	if err := os.Mkdir(filepath.Join(f.main, ".lgtm", "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.main, ".lgtm", "workflows", "review.json"), "{}\n")
	read, err := main.ReadFile(t.Context(), &linkv1.ReadFile{Path: ".lgtm/workflows/review.json", Length: 10})
	if err != nil || read.Info.GetReadOnly() {
		t.Errorf("the facts of .lgtm/workflows/review.json: %v, %v", read, err)
	}
	read, err = main.ReadFile(t.Context(), &linkv1.ReadFile{Path: "README.md", Length: 10})
	if err != nil || !read.Info.GetReadOnly() {
		t.Errorf("the facts of README.md: %v, %v", read, err)
	}
}

// Another program saves the file after the runner compared it. No byte of it is deleted: its text goes back
// to its place, or, when a second edit landed during that, stays beside the file under a name that the
// refusal tells. A stop between the steps leaves it there too.
func TestWriteFileDeletesNoEditOfAnotherProgram(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edits map[string]string
		stop  bool
		left  map[bool]string
	}{
		"no edit":                              {left: map[bool]string{true: "studio"}},
		"an edit before the exchange":          {edits: map[string]string{"exchange": "one"}, left: map[bool]string{true: "one"}},
		"another edit before the restoration":  {edits: map[string]string{"exchange": "one", "restore": "two"}, left: map[bool]string{true: "one", false: "two"}},
		"a stop between the steps of the save": {edits: map[string]string{"exchange": "one"}, stop: true, left: map[bool]string{true: "studio", false: "one"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			main := f.open(t, f.main)
			folder := filepath.Join(f.main, ".lgtm", "workflows")
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			put := func(text string) {
				outside := filepath.Join(f.main, "outside")
				if err := errors.Join(os.WriteFile(outside, []byte(text), 0o600), os.Rename(outside, filepath.Join(folder, "review.json"))); err != nil {
					t.Error(err)
				}
			}
			put("first")
			main.between = func(step string) {
				if text := c.edits[step]; text != "" {
					put(text)
				}
				if c.stop && step == "restore" {
					runtime.Goexit()
				}
			}
			var err error
			done := make(chan struct{})
			go func() {
				defer close(done)
				sum := sha256.Sum256([]byte("first"))
				_, err = main.WriteFile(&linkv1.WriteFile{Path: ".lgtm/workflows/review.json", BaseSha256: sum[:], Size: 6}, []byte("studio"))
			}()
			<-done
			entries, _ := os.ReadDir(folder)
			left, kept := map[bool]string{}, ""
			for _, e := range entries {
				text, _ := os.ReadFile(filepath.Join(folder, e.Name()))
				target := e.Name() == "review.json"
				left[target] = string(text)
				if !target {
					kept = e.Name()
				}
			}
			if len(entries) != len(c.left) || !maps.Equal(left, c.left) || kept != "" && !strings.HasPrefix(kept, "review.json.lgtm-save-") {
				t.Fatalf("the folder holds %v beside %q, want %v", left, kept, c.left)
			}
			var refusal *Error
			if refused := errors.As(err, &refusal); refused != (len(c.edits) > 0 && !c.stop) {
				t.Fatalf("the save gave %v", err)
			}
			if refusal != nil && (refusal.Kind != linkv1.CallErrorKind_CALL_ERROR_KIND_CHANGED || refusal.Kept != kept) {
				t.Fatalf("the refusal is %+v, and the kept file is %q", refusal, kept)
			}
		})
	}
}
