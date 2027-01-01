package repositoryimport

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestDrawingLabels(t *testing.T) {
	for _, tc := range []struct{ route, area, screen string }{
		{"/", "Screens", "Home"},
		{"/settings/notification-preferences?token=private#help", "Settings", "Notification preferences"},
		{"/?page=settings&tab=apiKeys&lang=en", "Settings", "Api Keys"},
		{"/#/orders/123/edit", "Orders", "Edit"},
		{"/teams/:teamId/billing.html", "Teams", "Billing"},
		{"/orders/deadbeef0011", "Screens", "Orders"},
		{"/?page=project-import-progress-end-dialog#/p/importlgtm/center/import", "Project", "Project import progress end dialog"},
		{"/?page=project-import-progress-complete#/p/importlgtm/center/import", "Project", "Project import progress complete"},
		{"/?page=design-architecture-map-flow#/r/hidden-id/design/architecture", "Design", "Design architecture map flow"},
		{"/#/p/importlgtm/center/import", "Center", "Import"},
		{"/r/some-account/design/architecture", "Design", "Architecture"},
		{"/accounts", "Screens", "Accounts"},
	} {
		if area, screen := routeLabels(tc.route); area != tc.area || screen != tc.screen {
			t.Errorf("%s got %q and %q", tc.route, area, screen)
		}
	}
	name := func(cell, file, symbol, route, state string) drawingLabels {
		return drawingName(&link.ImportLabel{Cell: cell, SourcePath: file, Symbol: symbol, Route: route, State: state})
	}
	button := name("web", "web/ui.ts", "SaveButton", "", "hovered [abc123abcdef]")
	if button.Kind != "component" || button.Name != "Save Button" || button.State != "Hovered" || button.Screen != "" {
		t.Fatalf("unexpected component labels %q %q", button.Name, button.State)
	}
	if name("web", "web/ui.ts", "SaveButton", "", "Default").GroupKey != button.GroupKey ||
		name("web", "web/other.ts", "SaveButton", "", "Default").GroupKey == button.GroupKey {
		t.Fatal("component group must follow its file and symbol")
	}
	home := name("web", "web/home.ts", "", "/", "Home")
	if home.State != "Default" || home.GroupKey == "" || home.GroupKey != name("web", "web/moved.ts", "", "/", "Loading").GroupKey ||
		home.GroupKey == name("other", "other/home.ts", "", "/", "Home").GroupKey {
		t.Fatal("route group must follow its product and route")
	}
}

func TestLabelDrawing(t *testing.T) {
	label := &link.ImportLabel{Cell: "web", SourcePath: "web/route.ts", Route: "/settings/profile?user=12345", State: "Signed in", ScreenId: "project-profile", Title: "Personal details"}
	rawJob := func(l *link.ImportLabel) json.RawMessage {
		t.Helper()
		data, err := json.Marshal(map[string]any{"Action": "capture", "Label": l, "Node": "1:7", "Name": "old", "GroupKey": "stale", "Capture": json.RawMessage(`{"spec":{"n":9223372036854775807}}`)})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	first := rawJob(label)
	got, err := LabelDrawing(first)
	var one drawingLabels
	if err != nil || json.Unmarshal(got, &one) != nil || one.Name != "Personal details" || one.Screen != one.Name || one.Area != "Project" || one.Kind != "screen" || one.State != "Signed in" || one.ScreenID != label.ScreenId || one.GroupKey != fmt.Sprintf("%x", sha256.Sum256([]byte("screen\x00web\x00project-profile"))) {
		t.Fatalf("unexpected labels %s (%v)", got, err)
	}
	if bytes.Contains(got, []byte(`"Label"`)) || bytes.Contains(got, []byte("user=12345")) || !bytes.Contains(got, []byte("9223372036854775807")) || !bytes.Contains(got, []byte(`"Node":"1:7"`)) {
		t.Fatal("editor facts changed or raw labels leaked", string(got))
	}
	label.State, label.Route, label.Title = "Signed out", "/?page=profile-signed-out", "My profile"
	button := &link.ImportLabel{Cell: "web", SourcePath: "web/button.ts", Symbol: "SaveButton"}
	input, err := json.Marshal(map[string]any{"Action": "capture", "Check": true, "Jobs": []json.RawMessage{first, rawJob(label), rawJob(button)}})
	if err != nil {
		t.Fatal(err)
	}
	got, err = LabelDrawing(input)
	var batch struct {
		Action string
		Check  bool
		Jobs   []drawingLabels
	}
	if err != nil || json.Unmarshal(got, &batch) != nil || batch.Action != "capture" || !batch.Check || len(batch.Jobs) != 3 || batch.Jobs[0] != one {
		t.Fatal("batch changed order or labels", string(got), err)
	}
	if two := batch.Jobs[1]; two.GroupKey != one.GroupKey || two.Area != one.Area || two.Screen != "My profile" || two.State != "Signed out" {
		t.Fatalf("title change or new state broke group identity %#v", two)
	}
	if three := batch.Jobs[2]; three.Name != "Save Button" || three.GroupKey != fmt.Sprintf("%x", sha256.Sum256([]byte("web/button.ts\x00SaveButton"))) {
		t.Fatalf("wrong component identity %#v", three)
	}
	proof := []byte(`{"Action":"prove","Proofs":[]}`)
	if got, err := LabelDrawing(proof); err != nil || !bytes.Equal(got, proof) {
		t.Fatal("proof request changed", err)
	}
	for _, bad := range []string{`null`, `{}`, `{"Jobs":[]}`, `{"Jobs":[null]}`, `{"Label":{},"Name":"stale"}`, `{"Kind":"component","Label":{"route":"/","cell":"web","source_path":"src/app.ts"}}`} {
		if _, err := LabelDrawing([]byte(bad)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}
