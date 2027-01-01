package checkout

import (
	"strings"
	"testing"
)

func TestCommittedImportFacts(t *testing.T) {
	f := newFixture(t)
	for file, body := range map[string]string{
		"web/package.json":   `{"scripts":{"dev":"echo private-content"},"main":"view.tsx"}`,
		"web/pnpm-lock.yaml": "lockfileVersion: 9",
		"web/view.tsx":       "export default function Page(){ return <main/> }",
		"api/server_test.go": "package api\nfunc TestExample(){}\n",
	} {
		write(t, f.main+"/"+file, body)
	}
	run(t, f.main, "add", ".")
	run(t, f.main, "commit", "-m", "Committed facts")
	write(t, f.main+"/web/package.json", `{"scripts":{"start":"wrong"}}`)
	write(t, f.main+"/web/yarn.lock", "no")
	got, err := f.open(t, f.main).ImportSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, fact := range got.GetDiscovery().GetFacts() {
		if strings.Contains(fact.Value, "private-content") || fact.Source == "web/yarn.lock" || fact.Value == "start" {
			t.Fatal(fact)
		}
		found[fact.Source] = true
	}
	for _, path := range []string{"web/package.json", "web/pnpm-lock.yaml", "web/view.tsx", "api/server_test.go"} {
		if !found[path] {
			t.Fatal(path, got.GetDiscovery())
		}
	}
}
