package selection

import "testing"

func TestEmbeddedModelListIsDetachedFromLegacyLaunches(t *testing.T) {
	t.Parallel()
	list, err := ShippedModelList()
	if err != nil {
		t.Fatal(err)
	}
	list.Models[0].Vendor = "changed"
	again, err := ShippedModelList()
	if err != nil {
		t.Fatal(err)
	}
	if again.Models[0].Vendor == "changed" {
		t.Fatal("caller changed the embedded list")
	}
}
