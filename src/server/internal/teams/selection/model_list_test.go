package selection

import "testing"

func TestEmbeddedModelListIsDetachedFromLegacyLaunches(t *testing.T) {
	t.Parallel()
	list, err := ShippedModelList()
	if err != nil {
		t.Fatal(err)
	}
	if list.ListVersion != "2026-12-22.1" || len(list.Guide) != 256 {
		t.Fatal("embedded release is incomplete")
	}
	list.Models[0].Vendor = "changed"
	again, err := ShippedModelList()
	if err != nil {
		t.Fatal(err)
	}
	if again.Models[0].Vendor == "changed" {
		t.Fatal("caller changed the embedded list")
	}
	// Existing callers retain their legacy registry through this bounded stage.
	if _, err := Parse(shipped); err != nil {
		t.Fatal(err)
	}
}
