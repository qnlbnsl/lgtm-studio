package testruns

import (
	"context"
	"crypto/sha256"
	"errors"
	"math/rand/v2"
	"slices"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

// The parent is locked when a check ends. A child finishing on another
// machine takes that same lock before aggregating evidence from its siblings.
func (p *Part) finishMutations(ctx context.Context, tx *store.Tx, runID, class, outcome string) error {
	if class == "mutation" {
		return finishMutation(ctx, tx, runID, outcome)
	}
	if class != "check" || outcome != legPassed {
		return nil
	}

	return p.startMutationProof(ctx, tx, runID)
}

func (p *Part) startMutationProof(ctx context.Context, tx *store.Tx, runID string) error {
	var tree, repository, text string
	var known, current bool
	var selected testdefinition.Selection
	err := tx.QueryRow(ctx, `
SELECT tree_id, repository_id, definition, changed_paths_known,
       coalesce(selection, '{}'),
       EXISTS (SELECT FROM test_definitions d WHERE d.repository_id = r.repository_id
               AND d.sha256 = r.definition_sha256)
FROM test_runs r WHERE id = $1`, runID).Scan(&tree, &repository, &text, &known, &selected, &current)
	if err != nil {
		return err
	}
	unavailable := func(reason string) error {
		return saveMutationState(ctx, tx, runID, "unavailable", []string{reason})
	}
	if !current {
		return unavailable("The run has no current owner-approved definition.")
	}
	if !known {
		return unavailable("The run has no known changed paths.")
	}
	if len(selected.Logic) == 0 {
		return unavailable("No changed logic requires mutation testing.")
	}
	if len(selected.Uncovered) != 0 {
		return unavailable("An uncovered path needs an approved index entry.")
	}
	def, err := ParseDefinition(text)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(def.Suites, func(s Suite) bool {
		return s.Plugin != "" && len(s.Index) != 0 && len(selected.Suites[s.Key]) != 0
	}) {
		return unavailable("No approved indexed plugin covers the change.")
	}
	archive, err := heldArchive(ctx, tx, tree)
	if err != nil {
		return err
	}
	files, err := archiveFiles(archive)
	if err != nil {
		return saveMutationState(ctx, tx, runID, "inconclusive", []string{"The server could not read the held source."})
	}
	plan, reason := planMutations(def, selected.Logic, files)
	if len(plan) == 0 {
		if reason == "" {
			return unavailable("No changed source has a matching mutation plugin.")
		}
		return saveMutationState(ctx, tx, runID, "inconclusive", []string{reason})
	}

	// Produce one archive at a time. If even the last edit cannot be
	// prepared, discard the entire set while retaining the original run.
	err = tx.Savepoint(ctx, func(nested *store.Tx) error {
		return p.queueMutations(ctx, nested, runID, repository, archive, files, plan)
	})
	if errors.Is(err, errSourceMismatch) {
		return saveMutationState(ctx, tx, runID, "inconclusive", []string{"The server could not prepare every mutation within the archive limits."})
	}
	return err
}

func (p *Part) queueMutations(ctx context.Context, tx *store.Tx, runID, repository string, archive []byte, files map[string][]byte, plan []plannedMutation) error {
	if err := saveMutationState(ctx, tx, runID, "pending", nil); err != nil {
		return err
	}
	var children []string
	for _, m := range plan {
		variant, err := mutationArchive(archive, m.path, files[m.path], m.edit)
		if err != nil {
			return errSourceMismatch
		}
		id, err := store.NewID()
		if err != nil {
			return err
		}
		tree, digest, err := storeMutationSource(ctx, tx, id, variant)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO test_runs (id, repository_id, class, scope, tree_id, with_changes, source_bytes, source_sha256,
    definition, definition_sha256, definition_differs, changed_paths_known, changed_paths, selection, state)
SELECT $2, repository_id, 'mutation', 1, $3, true, $4, $5, definition, definition_sha256, false,
       true, ARRAY[$6::text], $7, 'queued' FROM test_runs WHERE id = $1`,
			runID, id, tree, len(variant), digest, m.path, m.selection)
		if err != nil {
			return err
		}
		hash := sha256.Sum256(files[m.path])
		_, err = tx.Exec(ctx, `
INSERT INTO test_mutations (parent_id, run_id, source_path, source_sha256, byte_offset, line_number, original, replacement)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, runID, id, m.path, hash[:], m.edit.offset, m.edit.line, m.edit.from, m.edit.to)
		if err != nil {
			return err
		}
		if _, err := p.makeLegs(ctx, tx, id, repository, m.suites, nil); err != nil {
			return err
		}
		children = append(children, id)
	}
	// makeLegs can terminate a leg immediately when there is no runner.
	for _, child := range children {
		if err := p.finishRunIfDone(ctx, tx, child); err != nil {
			return err
		}
	}
	return nil
}

func saveMutationState(ctx context.Context, tx *store.Tx, runID, state string, findings []string) error {
	_, err := tx.Exec(ctx, `
UPDATE test_runs SET mutation_state = $2, mutation_findings = $3,
       notice_pending = agent_id IS NOT NULL AND $2 <> 'pending'
WHERE id = $1`, runID, state, nonNil(findings))
	return err
}

type plannedMutation struct {
	path      string
	selection testdefinition.Selection
	suites    []Suite
	edit      mutationEdit
}

// Give each sampled file one edit before filling spare slots with additional
// edits. Resolve each path independently against the unmodified import graph.
func planMutations(def Definition, logic []string, files map[string][]byte) ([]plannedMutation, string) {
	paths := dedupe(logic)
	rand.New(rand.NewPCG(47, 29)).Shuffle(len(paths), func(i, j int) { paths[i], paths[j] = paths[j], paths[i] })
	selector := def.Prepare(files)
	var first, extra []plannedMutation
	var reason string
	inspected, candidates := 0, 0
	for _, name := range paths {
		lang := mutationLanguage(name)
		source, exists := files[name]
		if lang == "" || !exists {
			continue
		}
		// A path can traverse the entire import graph even if the file is
		// empty. Bound traversals independently of the source byte limit.
		candidates++
		if candidates > 64 {
			reason = "The server reached its mutation search limit."
			break
		}
		selected, err := selector.Select([]string{name})
		if err != nil {
			return nil, err.Error()
		}
		var suites []Suite
		for _, s := range def.Suites {
			if s.Plugin == lang && len(s.Index) != 0 && len(selected.Suites[s.Key]) != 0 {
				suites = append(suites, s)
			} else {
				delete(selected.Suites, s.Key)
			}
		}
		if len(suites) == 0 {
			continue
		}
		reason = "No supported mutation could be applied to the changed logic."
		inspected += len(source)
		if inspected > 4<<20 {
			break
		}
		if len(source) > 1<<20 {
			continue
		}
		for i, edit := range mutationEdits(lang, source) {
			m := plannedMutation{path: name, selection: selected, suites: suites, edit: edit}
			if i == 0 {
				first = append(first, m)
			} else {
				extra = append(extra, m)
			}
		}
		if len(first) == mutationLimit {
			break
		}
	}
	all := append(first, extra...)
	if len(all) != 0 {
		reason = ""
	}
	return all[:min(len(all), mutationLimit)], reason
}
