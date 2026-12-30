package mockups

import (
	"encoding/json"
	"testing"
)

func TestUIGroupFonts(t *testing.T) {
	var empty uiFonts
	if !empty.add([]byte("[]"), uiBytes) || empty.faces == nil {
		t.Fatal("missing empty font list")
	}
	var group uiFonts
	const primary = `{"family":"Page","data":"AA=="}`
	const tick = `{"family":"Page","from":"Symbols","characters":"✓","data":"AQ=="}`
	const arrow = `{"family":"Page","from":"Symbols","characters":"❯","data":"Ag=="}`
	for _, data := range []string{"[" + primary + "," + tick + "," + tick + "]", "[" + arrow + "," + primary + "]", "[" + primary + "," + tick + "]", "[" + primary + "]"} {
		if !group.add([]byte(data), uiBytes) {
			t.Fatal("split matching group", data)
		}
	}
	if group.add([]byte("["+tick+"]"), uiBytes) {
		t.Fatal("lost primary font")
	}
	if group.add([]byte("["+primary+",{\"from\":\"oversize\"}]"), 0) {
		t.Fatal("accepted oversize fonts")
	}
	got, _ := json.Marshal(group.faces)
	if string(got) != "["+primary+","+tick+","+arrow+"]" {
		t.Fatal(string(got))
	}
}
