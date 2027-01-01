package repositoryimport

import (
	"slices"
	"testing"
)

// One icon reaches a second screen via a link. The link back is intentional.
func reviewFixture(t *testing.T) Candidate {
	t.Helper()
	spec := CandidateSpec{Project: "sample", Source: "source", Scope: "scope", Authors: []string{"producer"}, Outputs: []ReviewOutput{
		{ID: "icon", Area: "links", Files: []string{"icon.svg"}, Authors: []string{"artist"}},
		{ID: "button", Area: "links", DependsOn: []string{"icon"}, Files: []string{"tokens.css"}},
		{ID: "sidebar", Area: "layout", DependsOn: []string{"button"}},
		{ID: "screen", Area: "layout", DependsOn: []string{"sidebar", "next"}, Files: []string{"font.ttf"}},
		{ID: "next", Area: "navigation", DependsOn: []string{"screen"}},
		{ID: "guide", Area: "guide", Files: []string{guideFile}},
		{ID: "tests", Area: "tests", Files: []string{"test.config"}},
	}}
	files := map[string]string{setupFile: "setup"}
	for i, o := range spec.Outputs {
		for _, path := range o.Files {
			files[path] = "original"
		}
		spec.Outputs[i].Evidence = map[string]string{"check": "original:" + o.ID}
	}
	spec, err := prepareSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	c := Candidate{CandidateSpec: spec, Commit: "first", Files: files}
	c.Digest = c.digest()
	return c
}

func TestRefreshTraversesBothGraphs(t *testing.T) {
	before := reviewFixture(t)
	for _, test := range []struct {
		path string
		want []string
	}{
		{"icon.svg", []string{"button", "icon", "next", "screen", "sidebar"}},
		{"tokens.css", []string{"button", "next", "screen", "sidebar"}},
		{"font.ttf", []string{"next", "screen"}},
		{"test.config", []string{"tests"}},
		{guideFile, []string{"guide"}},
		{setupFile, nil}, // the separate integration assignment covers every new commit
	} {
		next := reviewFixture(t)
		next.Files[test.path] = "new"
		next.Digest = next.digest()
		if got := Affected(before, next); !slices.Equal(got, test.want) {
			t.Fatalf("%s: %v", test.path, got)
		}
	}
	next := reviewFixture(t)
	next.Outputs[0].DependsOn = nil
	next.Digest = next.digest()
	if got := Affected(before, next); !slices.Equal(got, []string{"button", "next", "screen", "sidebar"}) {
		t.Fatalf("removed edge: %v", got)
	}
	for _, change := range []func(*Candidate){
		func(c *Candidate) { c.Outputs[0].Incomplete = true },
		func(c *Candidate) { c.Outputs[0].DependsOn = []string{"unknown"} },
		func(c *Candidate) { c.Files["unmapped"] = "new" },
		func(c *Candidate) { c.Scope = "new choices" },
	} {
		c := reviewFixture(t)
		change(&c)
		c.Digest = c.digest()
		if len(Affected(before, c)) != len(c.Outputs) {
			t.Fatal("Partial refresh with unbounded impact")
		}
	}
	if len(Affected(before, before)) != 0 {
		t.Fatal("identical candidate invalidated")
	}
}
