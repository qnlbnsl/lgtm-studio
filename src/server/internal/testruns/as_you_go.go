package testruns

import (
	"context"
	"crypto/sha256"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	serverlink "github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RegisterTaskSuites runs in the same write as every board assignment. A
// registration proposes settings. Only a decision on Tests can approve them.
func RegisterTaskSuites(ctx context.Context, tx *store.Tx, project string, files []string) error {
	if len(files) == 0 {
		return nil
	}
	scope, err := importscope.ForWork(ctx, tx, project)
	if err != nil || !scope.Has(web.ImportPart_IMPORT_PART_TESTS) {
		return err
	}
	candidate, _, err := pinnedDefinition(ctx, tx, scope.Import)
	if err != nil || candidate == "" {
		return err
	}
	_, err = registerTouched(ctx, tx, scope, candidate, files, nil, false)
	return err
}

func pinnedDefinition(ctx context.Context, tx *store.Tx, id string) (string, bool, error) {
	var text string
	var preset bool
	err := tx.QueryRow(ctx, `SELECT test_definition,test_preset FROM import_options WHERE project_id=$1`, id).Scan(&text, &preset)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return text, preset, err
}

// For an unchanged import candidate the ordinary file proposal would
// reintroduce every unrequested suite. Keep the worker waiting on the
// scoped proposal instead. A changed checkout file still gets normal review.
func deferredRun(ctx context.Context, tx *store.Tx, project string, req *link.RunTestsRequest) (bool, string, error) {
	scope, err := importscope.ForWork(ctx, tx, project)
	if err != nil || !scope.Has(web.ImportPart_IMPORT_PART_TESTS) {
		return false, "", err
	}
	text, preset, err := pinnedDefinition(ctx, tx, scope.Import)
	if err != nil || text == "" || preset != (req.Source.Definition == nil) {
		return false, "", err
	}
	if preset {
		source, found, err := selectPreset(req.Source.GetMarkers())
		if err != nil || !found || source.Text != text {
			return false, "", err
		}
	} else if text != req.Source.GetDefinition() {
		return false, "", nil
	}
	proposal, err := registerTouched(ctx, tx, scope, text, req.Source.GetChangedPaths(), req.Suites, req.Scope == link.TestScope_TEST_SCOPE_ALL)
	return true, proposal, err
}

func matchesDeferredSuite(s Suite, files []string, paths map[string]bool, requested bool) bool {
	// Module-wide presets and other runners use changed paths for proposals.
	if s.Kind != "go" || len(s.GoPackages) == 0 || len(s.GoPackages) == 1 && s.GoPackages[0] == "./..." {
		return len(s.MatchingPaths(files)) > 0
	}
	// A touched file cannot bring in an excluded package of a Go suite.
	if !selectedPackages(s.GoPackages, paths) {
		return false
	}
	if requested {
		return true
	}
	for _, pkg := range s.GoPackages {
		dir, recursive := strings.CutSuffix(strings.TrimPrefix(pkg, "./"), "/...")
		for _, file := range files {
			if path.Dir(file) == dir || recursive && strings.HasPrefix(file, dir+"/") {
				return true
			}
		}
	}
	return false
}

func registerTouched(ctx context.Context, tx *store.Tx, scope importscope.Deferred, candidate string, files, keys []string, all bool) (string, error) {
	var touched []string
	for _, f := range files {
		f, _ = importpaths.File(f)
		if scope.Component(f, web.ImportPart_IMPORT_PART_TESTS) != "" {
			touched = append(touched, f)
		}
	}
	def, err := ParseDefinition(candidate)
	if err != nil {
		return "", err
	}
	if len(files) > 0 && len(touched) == 0 && len(keys) == 0 && !all {
		return "", nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-test-runs:' || $1::text, 0))", scope.Repository); err != nil {
		return "", err
	}
	current, _, err := readApproved(ctx, tx, scope.Repository)
	if err != nil {
		return "", err
	}
	known, err := approvedKeys(current.Text)
	if err != nil {
		return "", err
	}
	var added []string
	paths := scope.TestComponents()
	var proposal string
	for _, suite := range def.Suites {
		if known[suite.Key] || len(keys) > 0 && !slices.Contains(keys, suite.Key) {
			continue
		}
		matches := matchesDeferredSuite(suite, touched, paths, len(keys) > 0 || len(files) == 0)
		// Dismissing an error must allow a retry once there is space. A
		// rejected valid proposal still represents an owner's decision.
		var prior string
		if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT r.proposal_id
 FROM import_suite_registrations r JOIN test_proposals p ON p.id=r.proposal_id
 WHERE r.import_id=$1 AND r.suite_key=$2 AND (p.decision IS NULL OR (p.decision='rejected' AND p.error IS NULL))),'')`, scope.Import, suite.Key).Scan(&prior); err != nil {
			return "", err
		}
		if prior != "" {
			if all || matches || len(keys) > 0 || len(files) == 0 {
				proposal = prior
			}
			continue
		}
		if !matches {
			continue
		}
		added = append(added, suite.Key)
	}
	if len(added) == 0 {
		return proposal, nil
	}
	return proposeAddition(ctx, tx, scope.Repository, scope.Import, current.Text, candidate, added)
}

func approvedKeys(text string) (map[string]bool, error) {
	known := map[string]bool{}
	if text != "" {
		d, err := ParseDefinition(text)
		if err != nil {
			return nil, err
		}
		for _, suite := range d.Suites {
			known[suite.Key] = true
		}
	}
	return known, nil
}

// The caller holds the repository lock and only passes keys absent from
// current. Tests can show an invalid union without authorizing it or
// preventing an unrelated board write from committing.
func proposeAddition(ctx context.Context, tx *store.Tx, repo, project, current, candidate string, added []string) (string, error) {
	merged, validation := mergeImportSuites(current, candidate, added)
	if merged == "" {
		return "", validation
	}
	if len(merged) > serverlink.TestDefinitionLimit {
		// The proposal column has the same byte limit as an executable file.
		// Keep a bounded diagnostic. The pinned import still holds every suite.
		slices.Sort(added)
		merged = "The pending suites are " + strings.Join(added, ", ") + "."
		validation = errors.New("The combined test settings exceed the 16 KiB limit.")
	}
	sum := sha256.Sum256([]byte(merged))
	if err := insertProposal(ctx, tx, repo, "", merged, sum, validation, true); err != nil {
		return "", err
	}
	var proposal string
	err := tx.QueryRow(ctx, "SELECT id FROM test_proposals WHERE repository_id=$1 AND sha256=$2 AND decision IS NULL", repo, sum[:]).Scan(&proposal)
	if errors.Is(err, pgx.ErrNoRows) {
		// A rejected file has no pending review to register or wait for.
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for _, key := range added {
		if _, err := tx.Exec(ctx, `INSERT INTO import_suite_registrations(import_id,suite_key,proposal_id) VALUES($1,$2,$3)
 ON CONFLICT(import_id,suite_key) DO UPDATE SET proposal_id=excluded.proposal_id`, project, key, proposal); err != nil {
			return "", err
		}
	}
	return proposal, tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

// Both writers of approved settings call this under the same repository
// lock as registration. Replace pending additions now so an old decision
// can never approve a different definition under the same proposal ID.
func refreshAdditions(ctx context.Context, tx *store.Tx, repo, current, decision string) error {
	rows, err := tx.Query(ctx, `SELECT DISTINCT p.id,r.import_id,o.test_definition
 FROM test_proposals p JOIN import_suite_registrations r ON r.proposal_id=p.id
 JOIN import_options o ON o.project_id=r.import_id
 WHERE p.repository_id=$1 AND p.decision IS NULL`, repo)
	if err != nil {
		return err
	}
	type addition struct{ ID, Import, Candidate string }
	pending, err := pgx.CollectRows(rows, pgx.RowToStructByPos[addition])
	if err != nil || len(pending) == 0 {
		return err
	}
	known, err := approvedKeys(current)
	if err != nil {
		return err
	}
	for _, old := range pending {
		// Re-register only the keys the owner has not already supplied.
		keys, err := collectStrings(ctx, tx, `DELETE FROM import_suite_registrations
 WHERE import_id=$1 AND proposal_id=$2 RETURNING suite_key`, old.Import, old.ID)
		if err != nil {
			return err
		}
		keys = slices.DeleteFunc(keys, func(key string) bool { return known[key] })
		next := decision
		if len(keys) != 0 {
			next, err = proposeAddition(ctx, tx, repo, old.Import, current, old.Candidate, keys)
			if err != nil {
				return err
			}
		}
		if next == old.ID {
			continue
		}
		if next != "" {
			if _, err := tx.Exec(ctx, "UPDATE test_agent_waits SET proposal_id=$2 WHERE proposal_id=$1", old.ID, next); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM test_proposals WHERE id=$1 AND decision IS NULL", old.ID); err != nil {
			return err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: bellTopic, Key: old.ID, Change: store.Removed}); err != nil {
			return err
		}
	}
	return nil
}
