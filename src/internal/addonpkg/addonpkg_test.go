package addonpkg

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	plugintemplates "github.com/qnlbnsl/lgtm-studio/third_party/lgtm-studio-plugins"
	"google.golang.org/protobuf/proto"
)

func TestTemplates(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"widget", "dashboard"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			folder := t.TempDir()
			if kind == "dashboard" {
				folder = filepath.Join(folder, "new")
			}
			m, err := CreateTemplate(t.Context(), folder, kind, "Queue age")
			if err != nil {
				t.Fatal(err)
			}
			if m.By != "You" || m.Id != "queue-age" || m.Name != "Queue age" || m.Kind != kind {
				t.Fatal(m)
			}
			for _, f := range []string{"addon.json", "README.md", "LICENSE", "CHANGELOG.md", ".github/workflows/check.yml"} {
				if _, err := os.Stat(filepath.Join(folder, f)); err != nil {
					t.Fatal(err)
				}
			}
			if err := Validate(m); err != nil {
				t.Fatal(err)
			}
			if _, err := CreateTemplate(t.Context(), folder, kind, "Overwrite"); err == nil {
				t.Fatal("overwrote an existing folder")
			}
			got, err := LoadFolder(t.Context(), folder)
			if err != nil || !proto.Equal(m, got) {
				t.Fatal(got, err)
			}
			w := got.Provides.Widgets[0].View
			if len(w.Where) != 1 || len(w.Sort) != 1 || w.Small.GetFigure().GetCount() == nil {
				t.Fatal(w)
			}
			w.Where[0].Field = "private"
			if Validate(got) == nil {
				t.Fatal("accepted a tampered manifest")
			}
		})
	}
}

func TestInvalidManifests(t *testing.T) {
	t.Parallel()
	raw, err := plugintemplates.Files.ReadFile("templates/widget/addon.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Parse(raw); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{`"schema": 1`, `"schema": 1, "schema": 1`},
		{`"schema": 1`, `"schema": 1, "run":{"where":"server"}`},
		{`"schema": 1`, `"schema": 1, "key":{"label":"a","vendor":"b"}`},
		{`"schema": 1`, `"schema": 1, "unknown":false`},
		{"my-widget", "studio-foo"},
		{">=0.1.0", "bad"},
		{"requests.read", "runs.read"},
		{"requests.read", `requests.read","agents.message`},
		{`"size": "M"`, `"size": "L"`},
		{`"S":`, `"L":`},
		{`"answered"`, `"cost"`},
		{"{title}", "{branch}"},
		{`"asc"`, `"foo"`},
		{`"count": []`, `"count": [["agent","within","1h"]]`},
	} {
		bad := strings.Replace(string(raw), pair[0], pair[1], 1)
		if _, err = Parse([]byte(bad)); err == nil || !strings.Contains(err.Error(), "addon.json") {
			t.Errorf("replacement %q: %v", pair, err)
		}
	}
	if _, err = Parse(bytes.Repeat([]byte(" "), MaxManifest+1)); err == nil {
		t.Fatal("accepted oversized file")
	}
}

func TestFolderBoundaries(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"traversal", "symlink", "special", "size", "case", "git"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			folder := t.TempDir()
			if _, err := CreateTemplate(t.Context(), folder, "widget", "Queue"); err != nil {
				t.Fatal(err)
			}
			path := func(file string) string { return filepath.Join(folder, file) }
			var err error
			switch name {
			case "traversal":
				folder += "/../" + filepath.Base(folder)
			case "symlink":
				if err = os.Symlink(t.TempDir(), path("unsafe")); err != nil {
					t.Skip(err)
				}
			case "special":
				if err = os.Remove(path("addon.json")); err == nil {
					err = os.Mkdir(path("addon.json"), 0700)
				}
			case "size":
				if err = os.WriteFile(path("large"), nil, 0600); err == nil {
					err = os.Truncate(path("large"), MaxBytes)
				}
			case "case":
				if _, err = os.Stat(path("Addon.json")); err == nil {
					t.Skip("case insensitive")
				}
				err = os.WriteFile(path("Addon.json"), nil, 0600)
			case "git":
				if err = os.Mkdir(path(".git"), 0700); err == nil {
					err = os.WriteFile(path(".git/large"), nil, 0600)
				}
				if err == nil {
					err = os.Truncate(path(".git/large"), MaxBytes)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			_, err = LoadFolder(t.Context(), folder)
			if (err == nil) != (name == "git") {
				t.Fatalf("unexpected result %v", err)
			}
		})
	}
}

func TestDocumentedWidgets(t *testing.T) {
	t.Parallel()
	doc, err := os.ReadFile("../../../docs/specs/2026-12-14-addon-interface.md")
	if err != nil {
		t.Fatal(err)
	}
	wanted := map[string]bool{"ci-runs": true, "release-watch": true}
	for _, block := range strings.Split(string(doc), "```json")[1:] {
		text, _, _ := strings.Cut(block, "```")
		var header struct{ ID string }
		if json.Unmarshal([]byte(text), &header) != nil || !wanted[header.ID] {
			continue
		}
		m, err := Parse([]byte(text))
		if err != nil {
			t.Fatal(header.ID, err)
		}
		if err := Validate(m); err != nil {
			t.Fatal(header.ID, err)
		}
		delete(wanted, header.ID)
	}
	for id := range wanted {
		t.Errorf("Missing or malformed example for %s.", id)
	}
}

func TestUsageGroupingAndSum(t *testing.T) {
	t.Parallel()
	raw := []byte(`{
 "schema":1,"id":"token-summary","name":"Usage","kind":"widget","version":"0.2.0",
 "line":"Token usage across accounts.","by":"Author","studio":">=0.1.0","may":["usage.read"],
 "provides":{"widgets":[{"id":"tokens","name":"Tokens","size":"M","sizes":["S","M"],
 "view":{"from":"usage","group_by":"account",
 "S":{"figure":{"sum":"tokens","line":"Tokens"}},
 "M":{"bars":{"label":"group","value":"tokens","limit":4}}}}]}}`)
	m, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = Validate(m); err != nil {
		t.Fatal(err)
	}
	v := m.Provides.Widgets[0].View
	if v.GetGroupBy() != "account" || v.Small.GetFigure().GetSum() != "tokens" {
		t.Fatal(v)
	}
	v.Medium.GetBars().Value = "group"
	if Validate(m) == nil {
		t.Fatal("accepted a text field for a number")
	}
}
