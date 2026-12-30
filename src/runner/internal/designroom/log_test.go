package designroom

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLogCutsOnlyAnIncompleteOrDamagedTail(t *testing.T) {
	dir := t.TempDir()
	disk := sha256.Sum256([]byte("file"))
	j := journal{dir: dir, generation: generationID(), disk: disk[:]}
	if err := j.checkpoint([]byte("checkpoint")); err != nil {
		t.Fatal(err)
	}
	if err := j.append(record{Update: []byte("accepted")}); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "current")
	good, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	next := encoded(record{Update: []byte("later")})
	for n := 0; n <= len(next); n++ {
		if n == len(next) {
			next[n-1] ^= 1
		}
		if err = os.WriteFile(name, append(good, next[:n]...), 0600); err != nil {
			t.Fatal(err)
		}
		resumed := journal{dir: dir}
		replay, err := resumed.recover(disk[:])
		if err != nil || len(replay) != 2 || string(replay[1]) != "accepted" || resumed.generation != j.generation {
			t.Fatal(n, replay, err)
		}
		b, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(b, good) {
			t.Fatal("bad tail", n)
		}
	}
}

func TestInterruptedSaveAndCompaction(t *testing.T) {
	old := sha256.Sum256([]byte("file"))
	fresh := sha256.Sum256([]byte("new"))
	version := sha256.Sum256([]byte("proposal"))
	for _, step := range []string{"open", "edit", "intent", "replace", "saved", "compact"} {
		t.Run(step, func(t *testing.T) {
			j := journal{dir: t.TempDir(), generation: generationID(), disk: old[:]}
			must := func(err error) {
				if err != nil {
					t.Fatal(err)
				}
			}
			must(j.checkpoint([]byte("base")))
			must(j.remember(old[:]))
			disk := old
			if step != "open" {
				must(j.append(record{Update: []byte("edit"), Version: version[:]}))
			}
			if step != "open" && step != "edit" {
				must(j.append(record{Saving: fresh[:], Saved: 1}))
			}
			if step == "replace" || step == "saved" || step == "compact" {
				disk = fresh
			}
			if step == "saved" || step == "compact" {
				must(j.append(record{Disk: fresh[:], Saved: 1}))
			}
			if step == "compact" {
				must(j.checkpoint([]byte("base+edit")))
			}
			after := journal{dir: j.dir}
			updates, err := after.recover(disk[:])
			must(err)
			if !after.versions[old] || after.versions[fresh] || after.versions[version] != (step != "open") ||
				after.generation != j.generation || after.revision != j.revision || (after.saved == 1) != (disk == fresh) ||
				(len(updates) == 2) != (step != "compact" && step != "open") {
				t.Fatal(after)
			}
		})
	}
}

func TestCheckpointUsesLogBytesAndKeepsOnlyIssuedVersions(t *testing.T) {
	disk := sha256.Sum256([]byte("file"))
	j := journal{dir: t.TempDir(), generation: generationID(), disk: disk[:]}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(j.checkpoint([]byte("small")))
	for range 256 {
		must(j.append(record{Update: []byte("drag")}))
	}
	if j.needsCheckpoint() || len(j.versions) != 0 {
		t.Fatal("small edits filled the journal")
	}
	issued := j.head
	must(j.remember(issued))
	must(j.append(record{Update: make([]byte, 1<<20)}))
	if !j.needsCheckpoint() {
		t.Fatal("missed the floor")
	}
	must(j.checkpoint(make([]byte, 2<<20)))
	must(j.append(record{Update: make([]byte, 1<<20)}))
	recovered := journal{dir: j.dir}
	_, err := recovered.recover(disk[:])
	must(err)
	if recovered.needsCheckpoint() || recovered.growth != j.growth || recovered.checkpointSize != j.checkpointSize ||
		len(recovered.versions) != 1 || !recovered.versions[[32]byte(issued)] || !bytes.Equal(recovered.head, j.head) {
		t.Fatal("checkpoint lost a read or kept a drag", recovered)
	}
	must(recovered.append(record{Update: make([]byte, 2<<20)}))
	if !recovered.needsCheckpoint() {
		t.Fatal("log exceeded its checkpoint")
	}
}

func TestSetAsideWarnsOnceAndKeepsNewestFive(t *testing.T) {
	var messages bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&messages, nil)))
	defer slog.SetDefault(old)
	dir := t.TempDir()
	j := journal{dir: dir, filename: filepath.Join(dir, "shop.fig")}
	for n := 0; n < 7; n++ {
		j.generation = fmt.Sprint(7 - n)
		j.revision = 1
		current := filepath.Join(dir, "current")
		if err := os.WriteFile(current, []byte("edit"), 0600); err != nil {
			t.Fatal(err)
		}
		when := time.Unix(int64(n), 0)
		if err := os.Chtimes(current, when, when); err != nil {
			t.Fatal(err)
		}
		if err := j.setAside(); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Count(messages.String(), "design_unsaved_edits_kept") != 7 || strings.Count(messages.String(), "shop.fig") != 7 || strings.Contains(messages.String(), dir) {
		t.Fatal(messages.String())
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 5 {
		t.Fatal(files, err)
	}
	for i, file := range files {
		if file.Name() != fmt.Sprint("unsaved-", i+1) {
			t.Fatal(file.Name())
		}
	}
}
