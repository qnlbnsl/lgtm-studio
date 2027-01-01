package repositoryimport

import (
	"testing"
)

func TestObservedImportCapture(t *testing.T) {
	const observation = "{\"path\":\"0/0\",\"tag\":\"button\",\"shape\":\"a\"}"
	const layer = "{\"occurrence\":\"0/0\"}"
	for _, test := range []struct {
		rows, layers string
		ok           bool
	}{
		{observation, layer, true}, {observation, "", false}, {"", layer, false},
		{observation, layer + "," + layer, false}, {observation + "," + observation, layer, false},
		{observation[:len(observation)-1] + ",\"atomic\":true}", "", true},
	} {
		data := []byte("{\"spec\":{\"children\":[" + test.layers + "]},\"observations\":[" + test.rows + "]}")
		_, err := Observations(data)
		if (err == nil) != test.ok {
			t.Fatalf("%s: %v", data, err)
		}
	}
}
