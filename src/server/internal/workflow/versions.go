package workflow

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	// KeptVersions is the number of versions of each override that are kept as whole copies in the
	// folder versions beside its file, by the decision of 2026-11-23.
	KeptVersions = 20
	// versionsFolder is the folder beside an override's file that holds its versions.
	versionsFolder = "versions"
)

// versionName is the name of a version's copy in the versions folder.
var versionName = regexp.MustCompile(`^build-loop\.([1-9][0-9]{0,9})\.json$`)

// VersionFile returns the name of a version's copy, relative to the override's folder.
func VersionFile(version uint32) string {
	return fmt.Sprintf("%s/build-loop.%d.json", versionsFolder, version)
}

// versionOf returns the version that a file of the versions folder holds, or false.
func versionOf(name string) (uint32, bool) {
	match := versionName.FindStringSubmatch(name)
	if match == nil {
		return 0, false
	}
	n, err := strconv.ParseUint(match[1], 10, 32)
	return uint32(n), err == nil
}

// override is the record of an override's latest version.
type override struct {
	version     uint32
	body        []byte
	savedAt     time.Time
	saveID      string
	checkout    string
	fromProject bool
}

// Repository save identifiers include the checkout that owns the versions. An
// import has an empty receipt identifier but still needs a checkout. Service
// overrides and old rows keep their original receipt identifiers.
func scopedSaveID(f files, id string) string {
	m, ok := f.(machineFiles)
	if !ok {
		return id
	}
	scope := "checkout"
	if m.pinned {
		scope = "project"
	}
	return scope + ":" + m.checkoutKey() + ":" + id
}

func (o *override) splitSaveID() {
	scope, rest, ok := strings.Cut(o.saveID, ":")
	if !ok || (scope != "checkout" && scope != "project") {
		return
	}
	if key, id, ok := strings.Cut(rest, ":"); ok && len(key) == checkoutKeySize {
		o.checkout, o.fromProject, o.saveID = key, scope == "project", id
	}
}

// rowsQuerier reads rows. Both a write and a read transaction of the store are one.
type rowsQuerier interface {
	Querier
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// readOverride reads the record of an override, or false when it has none.
func readOverride(ctx context.Context, q Querier, p place, lock bool) (override, bool, error) {
	sql := `SELECT version, body, saved_at, save_id FROM workflow_overrides WHERE scope = $1 AND repository_id = $2`
	if lock {
		sql += " FOR UPDATE"
	}
	var o override
	var version int64
	err := q.QueryRow(ctx, sql, p.column(), p.repositoryID).Scan(&version, &o.body, &o.savedAt, &o.saveID)
	if errors.Is(err, pgx.ErrNoRows) {
		return override{}, false, nil
	}
	if err != nil {
		return override{}, false, err
	}
	o.version = uint32(version)
	if p.scope == webv1.WorkflowScope_WORKFLOW_SCOPE_REPOSITORY {
		o.splitSaveID()
	}
	return o, true, nil
}

// readVersions reads the kept versions of an override, newest first.
func readVersions(ctx context.Context, q rowsQuerier, p place) ([]*webv1.WorkflowVersion, error) {
	rows, err := q.Query(ctx, `
SELECT version, saved_at FROM workflow_override_versions WHERE scope = $1 AND repository_id = $2
ORDER BY version DESC`, p.column(), p.repositoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var versions []*webv1.WorkflowVersion
	for rows.Next() {
		var version int64
		var savedAt time.Time
		if err := rows.Scan(&version, &savedAt); err != nil {
			return nil, err
		}
		versions = append(versions, &webv1.WorkflowVersion{Version: uint32(version), SavedAt: timestamppb.New(savedAt)})
	}
	return versions, rows.Err()
}

// errVersionMoved reports that the latest version is not the one that a save edited.
var errVersionMoved = errors.New("the latest version moved")

// recordVersion records a new latest version of an override in the caller's write, when the latest
// is still base, and forgets the versions that are no longer kept. It returns errVersionMoved when
// another version came first.
func recordVersion(ctx context.Context, tx *store.Tx, p place, base, version uint32, body []byte, saveID string, at time.Time) error {
	current, exists, err := readOverride(ctx, tx, p, true)
	if err != nil {
		return err
	}
	if (exists && current.version != base) || (!exists && base != 0) {
		return errVersionMoved
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO workflow_overrides (scope, repository_id, version, body, saved_at, save_id)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (scope, repository_id) DO UPDATE
SET version = excluded.version, body = excluded.body, saved_at = excluded.saved_at, save_id = excluded.save_id`,
		p.column(), p.repositoryID, int64(version), body, at, saveID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO workflow_override_versions (scope, repository_id, version, saved_at) VALUES ($1, $2, $3, $4)
ON CONFLICT (scope, repository_id, version) DO UPDATE SET saved_at = excluded.saved_at`,
		p.column(), p.repositoryID, int64(version), at); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
DELETE FROM workflow_override_versions WHERE scope = $1 AND repository_id = $2 AND version <= $3`,
		p.column(), p.repositoryID, int64(version)-KeptVersions)
	return err
}

// forgetOverride removes the record of an override and of its versions in the caller's write.
func forgetOverride(ctx context.Context, tx *store.Tx, p place) error {
	_, err := tx.Exec(ctx, `DELETE FROM workflow_overrides WHERE scope = $1 AND repository_id = $2`, p.column(), p.repositoryID)
	return err
}

// writeVersion writes a new version's copy and the override's file, and removes the copies that are
// no longer kept. A copy that cannot be removed stays until the next save.
func writeVersion(ctx context.Context, f files, version uint32, body []byte) error {
	if err := f.write(ctx, VersionFile(version), body); err != nil {
		return err
	}
	if err := f.write(ctx, OverrideFile, body); err != nil {
		return err
	}
	names, err := f.list(ctx, versionsFolder)
	if err != nil {
		return nil
	}
	for _, name := range names {
		if kept, ok := versionOf(name); ok && int64(kept) <= int64(version)-KeptVersions {
			_ = f.remove(ctx, versionsFolder+"/"+name)
		}
	}
	return nil
}

// removeVersions removes the copies after the override file is gone.
func removeVersions(ctx context.Context, f files) error {
	names, err := f.list(ctx, versionsFolder)
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, name := range names {
		if _, ok := versionOf(name); ok {
			if err := f.remove(ctx, versionsFolder+"/"+name); err != nil {
				return err
			}
		}
	}
	return nil
}
