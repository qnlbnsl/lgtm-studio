package testruns

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

// heldArchive reads only the canonical upload. A second packing of the same Git
// tree can have a different timestamp and must never replace these bytes.
func heldArchive(ctx context.Context, tx *store.Tx, treeID string) ([]byte, error) {
	var size int64
	var digest []byte
	var upload string
	if err := tx.QueryRow(ctx, "SELECT size_bytes, sha256, upload_id FROM test_sources WHERE tree_id = $1", treeID).Scan(&size, &digest, &upload); err != nil {
		return nil, err
	}
	if size < 1 || size > link.TestSourceLimit {
		return nil, errSourceMismatch
	}
	rows, err := tx.Query(ctx, "SELECT data FROM test_source_chunks WHERE upload_id = $1 ORDER BY number", upload)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	data := make([]byte, 0, size)
	for rows.Next() {
		var chunk []byte
		if err := rows.Scan(&chunk); err != nil {
			return nil, err
		}
		if int64(len(data)+len(chunk)) > size {
			return nil, errSourceMismatch
		}
		data = append(data, chunk...)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if int64(len(data)) != size || !bytes.Equal(digest, sum[:]) {
		return nil, errSourceMismatch
	}
	return data, nil
}

// No part of an archive is extracted or executed on the server. Bound both the
// expanded stream (including metadata) and the number of entries.
func archiveFiles(data []byte) (map[string][]byte, error) {
	return readArchive(data, nil)
}

// Record non-regular entries separately. A symlink replacing a source file
// is not proof that the path was deleted.
func readArchive(data []byte, nonRegular map[string]string) (map[string][]byte, error) {
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	stream := &io.LimitedReader{R: z, N: 128 << 20}
	reader := tar.NewReader(stream)
	files := map[string][]byte{}
	for count := 0; count < 100000; count++ {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			if _, err := io.Copy(io.Discard, stream); err != nil {
				return nil, err
			}
			if stream.N == 0 {
				return nil, errSourceMismatch
			}
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := strings.TrimPrefix(header.Name, "./")
		key := strings.TrimSuffix(name, "/")
		if _, dup := nonRegular[key]; dup {
			return nil, errSourceMismatch
		}
		if header.Typeflag != tar.TypeReg {
			if nonRegular != nil {
				if _, dup := files[key]; dup {
					return nil, errSourceMismatch
				}
				nonRegular[key] = ""
				if header.Typeflag == tar.TypeSymlink && header.Linkname != "" && name == key && fs.ValidPath(name) && name != "." {
					// Git records the link text. Never follow it, or let it
					// match property evidence for a former regular file.
					sum := sha256.Sum256([]byte(header.Linkname))
					nonRegular[key] = "symlink:" + hex.EncodeToString(sum[:])
				}
			}
			continue
		}
		if _, dup := files[name]; dup || name == "." || !fs.ValidPath(name) || header.Size >= stream.N {
			return nil, errSourceMismatch
		}
		data := make([]byte, header.Size)
		if _, err := io.ReadFull(reader, data); err != nil {
			return nil, err
		}
		files[name] = data
	}
	return nil, errSourceMismatch
}

// selectRun snapshots the entire approved index, even for an agent request
// naming just one suite. The gate can then detect a missing suite or platform.
func selectRun(ctx context.Context, tx *store.Tx, runID string, deleted map[string]bool) (testdefinition.Selection, bool, string, error) {
	var known, scoped bool
	var tree, definition, class string
	var changed []string
	var selection testdefinition.Selection
	err := tx.QueryRow(ctx, `
SELECT changed_paths_known, scope = 1, changed_paths, tree_id, definition, class, coalesce(selection, '{}')
FROM test_runs WHERE id = $1`, runID).Scan(&known, &scoped, &changed, &tree, &definition, &class, &selection)
	if err != nil || class == "mutation" {
		return selection, known && scoped, "", err
	}
	d, err := ParseDefinition(definition)
	if err != nil {
		return selection, false, "", err
	}
	var files map[string][]byte
	nonRegular := map[string]string{}
	var problem string
	hashes := map[string]string{}
	logicHashes := map[string]string{}
	testFiles := map[string]map[string][]string{}
	if len(d.Waivers) > 0 || slices.ContainsFunc(d.Suites, func(s Suite) bool { return len(s.Index) > 0 }) {
		archive, err := heldArchive(ctx, tx, tree)
		if err != nil {
			return selection, false, "", err
		}
		files, err = readArchive(archive, nonRegular)
		if err != nil {
			problem = "The held source could not be indexed within the archive limits."
		}
	}
	if problem == "" {
		selector := d.Prepare(files)
		selection, err = selector.Select(changed)
		if err != nil {
			problem = err.Error()
		}
		for _, name := range changed {
			if content, ok := files[name]; ok {
				sum := sha256.Sum256(content)
				logicHashes[name] = hex.EncodeToString(sum[:])
			} else if linkHash, present := nonRegular[name]; present {
				if files != nil && linkHash != "" {
					logicHashes[name] = linkHash
				}
			} else if known && deleted[name] && files != nil {
				// A missing archive entry alone can be export-ignore. Distinguish
				// explicit Git deletions from the old inferred "deleted" value.
				logicHashes[name] = "git-deleted"
			}
		}
		for _, suite := range d.Suites {
			if len(suite.Index) == 0 {
				continue
			}
			testFiles[suite.Key] = map[string][]string{}
			for _, entry := range suite.Index {
				for _, file := range selector.TestFiles(suite, entry) {
					testFiles[suite.Key][file] = append(testFiles[suite.Key][file], entry.Items...)
				}
			}
		}
		for _, name := range selector.Tests() {
			if content, ok := files[name]; ok {
				sum := sha256.Sum256(content)
				hashes[name] = hex.EncodeToString(sum[:])
			} else if !known || !scoped || slices.Contains(selection.Tests, name) {
				problem = fmt.Sprintf("The indexed test file %q is missing from the held source.", name)
				break
			}
		}
	}
	_, err = tx.Exec(ctx, `UPDATE test_runs SET selection = $2, test_hashes = $3, selection_error = $4, test_files = $5, logic_hashes = $6 WHERE id = $1`, runID, selection, hashes, problem, testFiles, logicHashes)
	return selection, known && scoped, problem, err
}

// A partial list must never silently shrink the required set. Full runs keep
// every discovered item, including ones that the approved index missed.
func selectedItems(listed, required []string, scoped bool) ([]string, string) {
	if len(required) == 0 {
		return listed, ""
	}
	available := make(map[string]bool, len(listed))
	for _, item := range listed {
		available[item] = true
	}
	for _, item := range required {
		if !available[item] {
			return nil, fmt.Sprintf("The runner did not list required test %q.", item)
		}
	}
	if scoped {
		return required, ""
	}
	return listed, ""
}

func filterListed(ctx context.Context, tx *store.Tx, job sentJob, listed []string) ([]string, string, error) {
	var scoped bool
	var definition string
	var selection testdefinition.Selection
	if err := tx.QueryRow(ctx, `SELECT scope = 1 AND changed_paths_known, definition, coalesce(selection, '{}') FROM test_runs WHERE id = $1`, job.RunID).Scan(&scoped, &definition, &selection); err != nil {
		return nil, "", err
	}
	required := selection.Suites[job.SuiteKey]
	if !scoped {
		d, err := ParseDefinition(definition)
		if err != nil {
			return nil, "", err
		}
		suite, _ := findSuite(d, job.SuiteKey)
		required = nil
		for _, entry := range suite.Index {
			required = append(required, entry.Items...)
		}
	}
	names, problem := selectedItems(listed, required, scoped)
	if problem != "" {
		_, err := tx.Exec(ctx, "UPDATE test_runs SET selection_error = $2 WHERE id = $1", job.RunID, problem)
		return nil, problem, err
	}
	return names, "", nil
}

func proofStatus(state string, findings []string, problem string, uncovered []string) string {
	var messages []string
	if problem != "" {
		messages = append(messages, problem)
	}
	if len(uncovered) > 0 {
		messages = append(messages, fmt.Sprintf("No approved test covers %q.", uncovered[0]))
	}
	if state == "passed" {
		messages = append(messages, "The tests caught every planted change.")
	} else if state != "" {
		messages = append(messages, "Mutation proof is "+state+".")
	}
	messages = append(messages, findings...)
	return strings.Join(messages, " ")
}

// A certified base run gives an initial index proposal a known test catalog.
// The proposal never replaces the definition that was used to run the tests.
func proposeFirstIndex(ctx context.Context, tx *store.Tx, runID, repositoryID string) error {
	var text, tree string
	var digest []byte
	err := tx.QueryRow(ctx, `
SELECT r.definition,r.tree_id,r.definition_sha256 FROM test_runs r
JOIN test_definitions d ON d.repository_id=r.repository_id AND d.sha256=r.definition_sha256
JOIN test_sources s ON s.tree_id=r.tree_id
WHERE r.id=$1 AND r.full_certified AND r.project_id IS NULL AND NOT r.definition_differs
AND NOT EXISTS (SELECT FROM test_proposals WHERE repository_id=r.repository_id AND decision IS NULL)`, runID).Scan(&text, &tree, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	d, err := ParseDefinition(text)
	if err != nil || !slices.ContainsFunc(d.Suites, func(s Suite) bool { return s.Plugin != "" && len(s.Index) == 0 }) {
		return nil
	}
	archive, err := heldArchive(ctx, tx, tree)
	if err != nil {
		return err
	}
	files, err := archiveFiles(archive)
	if err != nil {
		return nil
	}
	proposal, err := testdefinition.DraftText(text, files)
	if err != nil || proposal == "" {
		return nil
	}
	draft, err := ParseDefinition(proposal)
	if err != nil {
		return nil
	}
	// A repository may use build tags or a narrower package list. A draft
	// must not require an item that was absent on one of its platforms.
	for i, s := range draft.Suites {
		if len(d.Suites[i].Index) != 0 || len(s.Index) == 0 {
			continue
		}
		var items []string
		for _, entry := range s.Index {
			items = append(items, entry.Items...)
		}
		var complete bool
		if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (
SELECT FROM test_legs l CROSS JOIN unnest($3::text[]) names(item)
WHERE l.run_id=$1 AND l.suite_key=$2 AND NOT EXISTS (
SELECT FROM test_results i WHERE i.run_id=l.run_id AND i.suite_key=l.suite_key AND i.os=l.os AND i.item=names.item AND i.outcome=1))`, runID, s.Key, dedupe(items)).Scan(&complete); err != nil {
			return err
		}
		if !complete {
			return nil
		}
	}
	_, err = proposeDefinition(ctx, tx, repositoryID, runID, proposal, digest)
	return err
}
