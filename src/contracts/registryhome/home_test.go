package registryhome

import (
	"encoding/json"
	"testing"
)

func TestRegistrySessionSizeIncludesEncodingOverhead(t *testing.T) {
	t.Parallel()
	for _, size := range []int{FileBytes, FileBytes + 1} {
		doc, err := json.Marshal(Document{Agent: "fixture", Files: map[string][]byte{"auth.json": make([]byte, size)}})
		if err != nil {
			t.Fatal(err)
		}
		if len(doc) <= FileBytes || len(doc) > Limit {
			t.Fatal("fixture did not exercise the encoded document allowance")
		}
		if ValidSessionSize(doc) != (size == FileBytes) {
			t.Fatalf("incorrect admission for %d bytes of account files", size)
		}
	}
	if ValidSessionSize(make([]byte, FileBytes+1)) {
		t.Fatal("a non-registry session used the registry encoding allowance")
	}
}
