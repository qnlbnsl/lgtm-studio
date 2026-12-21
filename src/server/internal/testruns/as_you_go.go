package testruns

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RegisterTaskSuites runs in the same write as every board assignment. A
// registration proposes settings. Only a decision on Tests can approve them.
func RegisterTaskSuites(ctx context.Context, tx *store.Tx, project string, files []string) error {
	if len(files) == 0 {
		return nil
	}
	scope, err := importscope.ForWork(ctx, tx, project)
	if err != nil || !scope.Tests {
		return err
	}
	candidate, err := pinnedDefinition(ctx, tx, scope.Import)
	if err != nil || candidate == "" {
		return err
	}
	_, err = registerTouched(ctx, tx, scope, candidate, files, nil)
	return err
}

func pinnedDefinition(ctx context.Context, tx *store.Tx, id string) (string, error) {
	var text string
	err := tx.QueryRow(ctx, `SELECT coalesce((SELECT test_definition FROM import_options WHERE project_id=$1),'')`, id).Scan(&text)
	return text, err
}

// For an unchanged import candidate the ordinary file proposal would
// reintroduce every unrequested suite. Keep the worker waiting on the
// scoped proposal instead. A changed checkout file still gets normal review.
func deferredRun(ctx context.Context, tx *store.Tx, project string, req *link.RunTestsRequest) (bool, string, error) {
	scope, err := importscope.ForWork(ctx, tx, project)
	if err != nil || !scope.Tests {
		return false, "", err
	}
	text, err := pinnedDefinition(ctx, tx, scope.Import)
	if err != nil || text == "" || text != req.Source.GetDefinition() {
		return false, "", err
	}
	proposal, err := registerTouched(ctx, tx, scope, text, req.Source.GetChangedPaths(), req.Suites)
	return true, proposal, err
}

func touchesSuite(s Suite, files []string) bool {
	if len(files) == 0 {
		return false
	}
	if s.Kind != "go" || len(s.GoPackages) == 0 || slices.Contains(s.GoPackages, "./...") {
		return len(s.MatchingPaths(files)) > 0
	}
	// A changed-run glob alone cannot assign another component's Go packages.
	for _, pkg := range s.GoPackages {
		dir := strings.TrimSuffix(strings.TrimPrefix(pkg, "./"), "/...")
		for _, file := range files {
			if dir == "." && !strings.Contains(file, "/") || strings.HasPrefix(file, dir+"/") {
				return true
			}
		}
	}
	return false
}

type suiteList struct {
	Suites []json.RawMessage `json:"suites"`
}

// Keep the raw suite fields (including commands and flags) and the owner's
// current policies. Importing one suite must never replace an existing key.
func registerTouched(ctx context.Context, tx *store.Tx, scope importscope.Deferred, candidate string, files, keys []string) (string, error) {
	var touched []string
	for _, f := range files {
		f = strings.TrimPrefix(f, "./")
		if scope.Component(f, web.ImportPart_IMPORT_PART_TESTS) != "" {
			touched = append(touched, f)
		}
	}
	def, err := ParseDefinition(candidate)
	if err != nil {
		return "", err
	}
	if len(files) > 0 && len(touched) == 0 && len(keys) == 0 {
		return "", nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-test-runs:' || $1::text, 0))", scope.Repository); err != nil {
		return "", err
	}
	current, found, err := readApproved(ctx, tx, scope.Repository)
	if err != nil {
		return "", err
	}
	base := map[string]json.RawMessage{}
	var existing, raw suiteList
	if err := json.Unmarshal([]byte(candidate), &raw); err != nil {
		return "", err
	}
	known := map[string]bool{}
	if found {
		approved, err := ParseDefinition(current.Text)
		if err != nil {
			return "", err
		}
		for _, s := range approved.Suites {
			known[s.Key] = true
		}
		if err := json.Unmarshal([]byte(current.Text), &base); err != nil {
			return "", err
		}
		if err := json.Unmarshal([]byte(current.Text), &existing); err != nil {
			return "", err
		}
	}
	var added []string
	paths := scope.TestComponents()
	var proposal string
	for i, suite := range def.Suites {
		if known[suite.Key] || len(keys) > 0 && !slices.Contains(keys, suite.Key) {
			continue
		}
		// A clean tree has no changed paths. Its bounded Go packages
		// still identify which suites belong to the saved selection.
		matches := touchesSuite(suite, touched)
		if !matches && (len(keys) > 0 || len(files) == 0) && suite.Kind == "go" && len(suite.GoPackages) > 0 {
			matches = true
			for _, pkg := range suite.GoPackages {
				if !selectedPackage(pkg, paths) {
					matches = false
					break
				}
			}
		}
		var prior string
		if err := tx.QueryRow(ctx, "SELECT coalesce((SELECT proposal_id FROM import_suite_registrations WHERE import_id=$1 AND suite_key=$2),'')", scope.Import, suite.Key).Scan(&prior); err != nil {
			return "", err
		}
		if prior != "" {
			if matches || len(keys) > 0 || len(files) == 0 {
				proposal = prior
			}
			continue
		}
		if !matches {
			continue
		}
		existing.Suites = append(existing.Suites, raw.Suites[i])
		added = append(added, suite.Key)
	}
	if len(added) == 0 {
		return proposal, nil
	}
	base["suites"], err = json.Marshal(existing.Suites)
	if err != nil {
		return "", err
	}
	merged, err := json.Marshal(base)
	if err != nil {
		return "", err
	}
	if _, err = ParseDefinition(string(merged)); err != nil {
		return "", err
	}
	if err := RegisterDefinition(ctx, tx, scope.Repository, string(merged)); err != nil {
		return "", err
	}
	sum := sha256.Sum256(merged)
	if err := tx.QueryRow(ctx, "SELECT id FROM test_proposals WHERE repository_id=$1 AND sha256=$2", scope.Repository, sum[:]).Scan(&proposal); err != nil {
		return "", err
	}
	for _, key := range added {
		if _, err := tx.Exec(ctx, "INSERT INTO import_suite_registrations(import_id,suite_key,proposal_id) VALUES($1,$2,$3)", scope.Import, key, proposal); err != nil {
			return "", err
		}
	}
	return proposal, tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: scope.Import, Change: store.Saved})
}
