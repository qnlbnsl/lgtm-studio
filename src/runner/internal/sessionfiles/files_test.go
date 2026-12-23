package sessionfiles

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotAndRestore(t *testing.T) {
	t.Parallel()
	const agent = "11111111-1111-7111-8111-111111111111"
	const session = "22222222-2222-4222-8222-222222222222"
	for _, tc := range []struct{ harness, dir, name string }{
		{"claude", "projects/-old-checkout", session + ".jsonl"},
		{"codex", "sessions/2026/12/12", "rollout-2026-12-12T01-02-03-" + session + ".jsonl"},
	} {
		t.Run(tc.harness, func(t *testing.T) {
			t.Parallel()
			source, dest := t.TempDir(), t.TempDir()
			if tc.harness == "claude" {
				tc.dir = filepath.Join("projects", projectChar.ReplaceAllString(filepath.VolumeName(source)+"/old/checkout", "-"))
			}
			relative := filepath.Join("harness-homes", agent)
			dir := filepath.Join(source, relative, tc.dir)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(dest, relative), 0700); err != nil {
				t.Fatal(err)
			}
			payload := []byte("{\"test\":true}\n")
			path := filepath.Join(dir, tc.name)
			if err := os.WriteFile(path, append(bytes.Clone(payload), '{'), 0600); err != nil {
				t.Fatal(err)
			}
			name, data, err := Snapshot(source, agent, tc.harness, session)
			if err != nil || name != tc.name || !bytes.Equal(data, payload) {
				t.Fatal("snapshot", err)
			}
			checkout := filepath.Join(dest, "checkout")
			for range 2 {
				if err := Restore(dest, agent, tc.harness, session, checkout, name, data); err != nil {
					t.Fatal("restore", err)
				}
			}
			if err := Restore(dest, agent, tc.harness, session, checkout, name, []byte("different\n")); err == nil {
				t.Fatal("overwrote an existing session")
			}
			_, again, err := Snapshot(dest, agent, tc.harness, session)
			if err != nil || !bytes.Equal(again, payload) {
				t.Fatal("destination", err)
			}
			// The local file has more bytes even when its last record is incomplete.
			if err := Restore(source, agent, tc.harness, session, filepath.VolumeName(source)+"/old/checkout", name, data); err == nil {
				t.Fatal("accepted an incomplete local record as an identical restore")
			}
			if err := os.Link(path, filepath.Join(dir, "extra")); err != nil {
				t.Fatal(err)
			}
			if _, _, err := Snapshot(source, agent, tc.harness, session); err == nil {
				t.Fatal("accepted a hard linked session")
			}
		})
	}
}
