package designroom

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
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
			if !after.versions[old] || !after.versions[disk] || after.versions[version] != (step != "open") ||
				after.generation != j.generation || after.revision != j.revision || (after.saved == 1) != (disk == fresh) ||
				(len(updates) == 2) != (step != "compact" && step != "open") {
				t.Fatal(after)
			}
		})
	}
}
