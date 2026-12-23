package addonpkg

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	plugintemplates "github.com/qnlbnsl/lgtm-studio/third_party/lgtm-studio-plugins"
	"google.golang.org/protobuf/proto"
)

// Computed independently from the five files in templates/widget. These
// include the hidden workflow and are archived in reverse order below.
const (
	widgetDigest = "a6d33715e4c3ce56420cace40c36ac98251a318f4462401e6a96abbea5063bea"
	revision     = "1234567890123456789012345678901234567890"
	source       = "https://github.com/example/widget"
)

func listedWidget(t *testing.T) []byte {
	t.Helper()
	data, err := plugintemplates.Files.ReadFile("templates/widget/addon.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func listIndex(t *testing.T) []byte {
	t.Helper()
	return fmt.Appendf(nil, `{"schema":1,"generated":"2026-12-14T00:00:00Z","recommended":["my-widget"],"addons":[{"source":%q,"tag":"v0.1.0","commit":%q,"sha256":%q,"published":"2026-12-14","manifest":%s}],"removed":[{"id":"old-widget","level":"critical","reason":"obsolete","since":"2026-12-01"}]}`, source, revision, widgetDigest, listedWidget(t))
}

func TestIndexChecks(t *testing.T) {
	t.Parallel()
	raw := listIndex(t)
	got, err := ParseIndex(raw)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	round, err := ParseIndex(data)
	if err != nil || !proto.Equal(got.Addons[0].Manifest, round.Addons[0].Manifest) {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{"my-widget", "missing"},
		{"old-widget", "studio-widget"},
		{"old-widget", "my-widget"},
		{"critical", "bad"},
		{"v0.1.0", "v0.1.1"},
		{revision, "main"},
		{widgetDigest, "bad"},
		{"2026-12-14", "bad"},
		{source, "https://user@github.com/example/widget"},
		{`"schema":1`, `"schema":1,"schem\u0061":1`},
	} {
		if _, err = ParseIndex(bytes.Replace(raw, []byte(pair[0]), []byte(pair[1]), 1)); err == nil {
			t.Errorf("accepted %v", pair)
		}
	}
}

func TestEquivalentManifests(t *testing.T) {
	t.Parallel()
	raw := listedWidget(t)
	if !Equivalent(raw, bytes.ReplaceAll(raw, []byte("\n"), []byte("\n "))) {
		t.Fatal("refused another layout of the same document")
	}
	if Equivalent(raw, bytes.Replace(raw, []byte(`"schema": 1`), []byte(`"schema":1,"needs":[]`), 1)) {
		t.Fatal("accepted a distinct manifest with an identical wire value")
	}
}
