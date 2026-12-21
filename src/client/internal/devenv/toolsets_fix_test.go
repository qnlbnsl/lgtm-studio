package devenv

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPythonVersionSpecifiers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		spec, match, reject string
	}{
		{"==3.11", "3.11.0", "3.11.9"},
		{"==3.11.*", "3.11.9", "3.12.0"},
		{"~=3.11", "3.12.0", "4.0.0"},
		{"~=3.11.2", "3.11.9", "3.12.0"},
		{"!=3.11", "3.11.9", "3.11.0"},
		{">=3.10, !=3.11.*, <3.13", "3.12.0", "3.11.9"},
		{">3.11", "3.11.1", "3.11.0"},
		{"<=3.11", "3.11.0", "3.11.1"},
	} {
		t.Run(tc.spec, func(t *testing.T) {
			t.Parallel()
			var req requirements
			manifest := fmt.Sprintf("[project]\nrequires-python = %q\n", tc.spec)
			if err := req.toolsetFile("pyproject.toml", []byte(manifest)); err != nil {
				t.Fatal(err)
			}
			python := req.named("python")
			if !python.matches(tc.match) || python.matches(tc.reject) {
				t.Fatalf("%s should match %s and exclude %s", tc.spec, tc.match, tc.reject)
			}
		})
	}
}

func TestCheckoutResolutionReusesUnchangedTools(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("The client resolves tools in the Linux worker on Windows.")
	}
	state := t.TempDir()
	checkout := manifestFixture(t, map[string]string{".nvmrc": "26"})
	probes := filepath.Join(state, "probes")
	bin := filepath.Join(state, "tools", "node", "26.14.2", "bin", "node")
	writeTool := func() {
		put(t, bin, fmt.Sprintf("#!/bin/sh\necho probe >> %q\necho v26.14.2\n", probes))
	}
	writeTool()
	env := []string{"HOME=" + state, "PATH="}
	opts := Options{StateDir: state, DisableInstall: true}
	check := func(want int) {
		t.Helper()
		selection, err := Resolve(t.Context(), checkout, env, opts)
		if err != nil || selection.Versions["node"] != "26.14.2" {
			t.Fatalf("selected %v: %v", selection, err)
		}
		selection.Versions["node"] = "changed by caller"
		log, err := os.ReadFile(probes)
		if err != nil || strings.Count(string(log), "probe\n") != want {
			t.Fatalf("probe log = %q (%v), want %d probes", log, err, want)
		}
	}
	check(1)
	check(1)
	manifest := filepath.Join(checkout, ".nvmrc")
	old, err := os.Stat(manifest)
	if err != nil {
		t.Fatal(err)
	}
	stamp := old.ModTime().Add(time.Second)
	if err := os.Chtimes(manifest, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	check(2)
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(t.Context(), checkout, env, opts); err == nil {
		t.Fatal("the cached selection survived removal of its executable")
	}
	writeTool()
	check(3)
}
