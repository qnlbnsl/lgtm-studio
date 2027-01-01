package repositoryimport

import (
	"maps"
	"slices"
)

func outputsByID(c Candidate) map[string]ReviewOutput {
	out := make(map[string]ReviewOutput, len(c.Outputs))
	for _, o := range c.Outputs {
		out[o.ID] = o
	}
	return out
}

// Affected returns the current outputs whose earlier checks may no longer
// apply. It only needs manifest metadata. Follow the union of old and new
// references so removed edges and cyclic navigation are both covered.
// Setup-only and commit-only changes still require a new integration review.
func Affected(before, after Candidate) []string {
	old, current := outputsByID(before), outputsByID(after)
	all := func() []string { return slices.Sorted(maps.Keys(current)) }
	if !before.valid() || !after.valid() || before.Project != after.Project || before.Scope != after.Scope || before.Source != after.Source || before.SourceDelta != after.SourceDelta {
		return all()
	}
	if before.Digest == after.Digest {
		return nil
	}
	users := map[string][]string{}
	tracked := map[string]bool{setupFile: true}
	changed := map[string]bool{}
	for _, outputs := range []map[string]ReviewOutput{old, current} {
		for id, o := range outputs {
			if o.Incomplete {
				return all()
			}
			for _, dep := range o.DependsOn {
				if _, ok := outputs[dep]; !ok {
					return all()
				}
				users[dep] = append(users[dep], id)
			}
			for _, file := range o.Files {
				tracked[file] = true
				if before.Files[file] != after.Files[file] {
					changed[id] = true
				}
			}
		}
	}
	// A newly discovered dependency with no recorded owner can affect any
	// output. This includes assets recorded by setup but absent from the plan.
	for _, files := range []map[string]string{before.Files, after.Files} {
		for path := range files {
			if !tracked[path] && before.Files[path] != after.Files[path] {
				return all()
			}
		}
	}
	for id, out := range current {
		if prev, ok := old[id]; !ok || manifestDigest(prev) != manifestDigest(out) {
			changed[id] = true
		}
	}
	for id := range old {
		if _, ok := current[id]; !ok {
			changed[id] = true
		}
	}
	queue := slices.Collect(maps.Keys(changed))
	for i := 0; i < len(queue); i++ {
		for _, id := range users[queue[i]] {
			if !changed[id] {
				changed[id] = true
				queue = append(queue, id)
			}
		}
	}
	for id := range changed {
		if _, ok := current[id]; !ok {
			delete(changed, id)
		}
	}
	return slices.Sorted(maps.Keys(changed))
}
